package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/events"
	"brokerage/internal/ledger"
	"brokerage/internal/orders"
)

// OrderStore implements orders.Store backed by PostgreSQL (migrations/001_order_service.sql).
// Order updates, idempotency_keys, and outbox rows commit in one ACID transaction (FR-2, FR-5).
type OrderStore struct {
	db *sql.DB
}

func NewOrderStore(db *sql.DB) *OrderStore {
	return &OrderStore{db: db}
}

func (s *OrderStore) Atomically(fn func(tx orders.Tx) error) error {
	sqlTx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = sqlTx.Rollback() }()

	if err := fn(&pgOrderTx{tx: sqlTx}); err != nil {
		return err
	}
	return sqlTx.Commit()
}

func (s *OrderStore) GetOrder(customerID, orderID string) (orders.Order, bool, error) {
	return scanOrderRow(s.db.QueryRow(
		`SELECT id, COALESCE(broker_order_id,''), client_order_id, customer_id, symbol, side,
		        qty::text, filled_qty::text, accepted, ambiguous, terminal_reason, status, version, created_at
		 FROM orders WHERE id = $1 AND customer_id = $2`,
		orderID, customerID,
	))
}

func (s *OrderStore) FindByBrokerOrderID(brokerOrderID string) (orders.Order, bool, error) {
	return scanOrderRow(s.db.QueryRow(
		`SELECT id, COALESCE(broker_order_id,''), client_order_id, customer_id, symbol, side,
		        qty::text, filled_qty::text, accepted, ambiguous, terminal_reason, status, version, created_at
		 FROM orders WHERE broker_order_id = $1`,
		brokerOrderID,
	))
}

func (s *OrderStore) UnpublishedOutbox(limit int) ([]orders.OutboxRow, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(
		`SELECT id, aggregate_id, customer_id, event_type, payload, created_at
		 FROM outbox
		 WHERE published_at IS NULL
		 ORDER BY id ASC
		 LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []orders.OutboxRow
	for rows.Next() {
		var r orders.OutboxRow
		var evType string
		if err := rows.Scan(&r.ID, &r.AggregateID, &r.CustomerID, &evType, &r.Payload, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.EventType = events.Type(evType)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *OrderStore) MarkOutboxPublished(id int64, publishedAt time.Time) error {
	_, err := s.db.Exec(`UPDATE outbox SET published_at = $1 WHERE id = $2`, publishedAt, id)
	return err
}

type pgOrderTx struct {
	tx *sql.Tx
}

func (t *pgOrderTx) ClaimIdempotencyKey(customerID, key, requestHash string, now time.Time, ttl time.Duration) (*orders.IdempotencyRecord, bool, error) {
	// Clean up expired key for this (customer_id, key) before attempting insert.
	_, err := t.tx.Exec(
		`DELETE FROM idempotency_keys WHERE customer_id = $1 AND key = $2 AND created_at <= $3`,
		customerID, key, now.Add(-ttl),
	)
	if err != nil {
		return nil, false, err
	}

	res, err := t.tx.Exec(
		`INSERT INTO idempotency_keys (customer_id, key, request_hash, state, created_at)
		 VALUES ($1, $2, $3, 'in_flight', $4)
		 ON CONFLICT (customer_id, key) DO NOTHING`,
		customerID, key, requestHash, now,
	)
	if err != nil {
		return nil, false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil, true, nil
	}

	var rec orders.IdempotencyRecord
	var state string
	err = t.tx.QueryRow(
		`SELECT customer_id, key, request_hash, state, status_code, response, created_at
		 FROM idempotency_keys WHERE customer_id = $1 AND key = $2`,
		customerID, key,
	).Scan(&rec.CustomerID, &rec.Key, &rec.RequestHash, &state, &rec.StatusCode, &rec.Response, &rec.CreatedAt)
	if err != nil {
		return nil, false, err
	}
	rec.State = orders.IdempotencyState(state)
	if rec.RequestHash != requestHash {
		return nil, false, orders.ErrIdempotencyMismatch
	}
	if rec.State == orders.IdemInFlight {
		return nil, false, orders.ErrIdempotencyInFlight
	}
	return &rec, false, nil
}

func (t *pgOrderTx) CompleteIdempotencyKey(customerID, key string, statusCode int, response []byte) error {
	_, err := t.tx.Exec(
		`UPDATE idempotency_keys SET state = 'completed', status_code = $1, response = $2
		 WHERE customer_id = $3 AND key = $4`,
		statusCode, response, customerID, key,
	)
	return err
}

func (t *pgOrderTx) ReleaseIdempotencyKey(customerID, key string) error {
	_, err := t.tx.Exec(
		`DELETE FROM idempotency_keys WHERE customer_id = $1 AND key = $2`,
		customerID, key,
	)
	return err
}

func (t *pgOrderTx) SaveOrder(o orders.Order) (orders.Order, error) {
	o.RecomputeStatus()
	var brokerID any
	if o.BrokerOrderID != "" {
		brokerID = o.BrokerOrderID
	}

	if o.ID == "" {
		o.ID = newOrderID()
		o.Version = 1
		_, err := t.tx.Exec(
			`INSERT INTO orders
			 (id, broker_order_id, client_order_id, customer_id, symbol, side, qty, filled_qty, accepted, ambiguous, terminal_reason, status, version, created_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			o.ID, brokerID, o.ClientOrderID, o.CustomerID, string(o.Symbol), string(o.Side),
			o.Qty.String(), o.FilledQty.String(), o.Accepted, o.Ambiguous, string(o.Terminal), string(o.Status), o.Version, o.CreatedAt,
		)
		return o, err
	}

	nextVersion := o.Version + 1
	res, err := t.tx.Exec(
		`UPDATE orders
		 SET broker_order_id = $1, filled_qty = $2, accepted = $3, ambiguous = $4, terminal_reason = $5, status = $6, version = $7
		 WHERE id = $8 AND version = $9`,
		brokerID, o.FilledQty.String(), o.Accepted, o.Ambiguous, string(o.Terminal), string(o.Status), nextVersion, o.ID, o.Version,
	)
	if err != nil {
		return orders.Order{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return orders.Order{}, orders.ErrVersionConflict
	}
	o.Version = nextVersion
	return o, nil
}

func (t *pgOrderTx) GetOrder(customerID, orderID string) (orders.Order, bool, error) {
	return scanOrderRow(t.tx.QueryRow(
		`SELECT id, COALESCE(broker_order_id,''), client_order_id, customer_id, symbol, side,
		        qty::text, filled_qty::text, accepted, ambiguous, terminal_reason, status, version, created_at
		 FROM orders WHERE id = $1 AND customer_id = $2`,
		orderID, customerID,
	))
}

func (t *pgOrderTx) FindByBrokerOrderID(brokerOrderID string) (orders.Order, bool, error) {
	return scanOrderRow(t.tx.QueryRow(
		`SELECT id, COALESCE(broker_order_id,''), client_order_id, customer_id, symbol, side,
		        qty::text, filled_qty::text, accepted, ambiguous, terminal_reason, status, version, created_at
		 FROM orders WHERE broker_order_id = $1`,
		brokerOrderID,
	))
}

func (t *pgOrderTx) FindByClientOrderID(clientOrderID string) (orders.Order, bool, error) {
	return scanOrderRow(t.tx.QueryRow(
		`SELECT id, COALESCE(broker_order_id,''), client_order_id, customer_id, symbol, side,
		        qty::text, filled_qty::text, accepted, ambiguous, terminal_reason, status, version, created_at
		 FROM orders WHERE client_order_id = $1`,
		clientOrderID,
	))
}

func (t *pgOrderTx) AppendOutbox(row orders.OutboxRow) (int64, error) {
	var id int64
	err := t.tx.QueryRow(
		`INSERT INTO outbox (aggregate_id, customer_id, event_type, payload, created_at)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id`,
		row.AggregateID, row.CustomerID, string(row.EventType), row.Payload, row.CreatedAt,
	).Scan(&id)
	return id, err
}

func scanOrderRow(row *sql.Row) (orders.Order, bool, error) {
	var (
		o                           orders.Order
		symbol, side, qty, filled   string
		terminal, status            string
	)
	err := row.Scan(
		&o.ID, &o.BrokerOrderID, &o.ClientOrderID, &o.CustomerID, &symbol, &side,
		&qty, &filled, &o.Accepted, &o.Ambiguous, &terminal, &status, &o.Version, &o.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return orders.Order{}, false, nil
	}
	if err != nil {
		return orders.Order{}, false, err
	}
	o.Symbol = ledger.Unit(symbol)
	o.Side = ledger.Side(side)
	o.Qty, err = decimal.NewFromString(qty)
	if err != nil {
		return orders.Order{}, false, fmt.Errorf("postgres: parse qty: %w", err)
	}
	o.FilledQty, err = decimal.NewFromString(filled)
	if err != nil {
		return orders.Order{}, false, fmt.Errorf("postgres: parse filled_qty: %w", err)
	}
	o.Terminal = orders.TerminalReason(terminal)
	o.Status = orders.Status(status)
	return o, true, nil
}

func newOrderID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "ord-" + hex.EncodeToString(b[:])
}
