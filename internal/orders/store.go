package orders

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/events"
	"brokerage/internal/ledger"
)

var (
	ErrOrderNotFound       = errors.New("orders: order not found")
	ErrIdempotencyInFlight = errors.New("orders: idempotency key in flight")
	ErrIdempotencyMismatch = errors.New("orders: idempotency key reused with different request body")
	ErrVersionConflict     = errors.New("orders: optimistic concurrency version conflict")
)

// Order is the persisted representation of a Customer's order.
type Order struct {
	ID            string          `json:"id"`
	BrokerOrderID string          `json:"broker_order_id,omitempty"`
	ClientOrderID string          `json:"client_order_id"`
	CustomerID    string          `json:"customer_id"`
	Symbol        ledger.Unit     `json:"symbol"`
	Side          ledger.Side     `json:"side"`
	Qty           decimal.Decimal `json:"qty"`
	FilledQty     decimal.Decimal `json:"filled_qty"`
	Accepted      bool            `json:"accepted"`
	Ambiguous     bool            `json:"ambiguous"`
	Terminal      TerminalReason  `json:"terminal_reason,omitempty"`
	Status        Status          `json:"status"`
	Version       int64           `json:"version"`
	CreatedAt     time.Time       `json:"created_at"`
}

// RecomputeStatus updates Status from the Order's recorded Facts (ADR 0004).
func (o *Order) RecomputeStatus() {
	o.Status = DeriveStatus(Facts{
		OrderQty:       o.Qty,
		FilledQty:      o.FilledQty,
		Accepted:       o.Accepted,
		Ambiguous:      o.Ambiguous,
		TerminalReason: o.Terminal,
	})
}

// IdempotencyState tracks whether a keyed request is in flight or completed.
type IdempotencyState string

const (
	IdemInFlight  IdempotencyState = "in_flight"
	IdemCompleted IdempotencyState = "completed"
)

// IdempotencyRecord enforces FR-2 per (CustomerID, Key) for 24 hours.
type IdempotencyRecord struct {
	CustomerID  string
	Key         string
	RequestHash string
	State       IdempotencyState
	StatusCode  int
	Response    []byte
	CreatedAt   time.Time
}

// OutboxRow is written in the same transaction as the Order state change (FR-5).
type OutboxRow struct {
	ID          int64
	AggregateID string
	CustomerID  string
	EventType   events.Type
	Payload     []byte // marshaled events.Envelope
	CreatedAt   time.Time
	PublishedAt *time.Time
}

// Store persists Orders, IdempotencyRecords, and OutboxRows atomically.
type Store interface {
	Atomically(fn func(tx Tx) error) error
	GetOrder(customerID, orderID string) (Order, bool, error)
	FindByBrokerOrderID(brokerOrderID string) (Order, bool, error)
	UnpublishedOutbox(limit int) ([]OutboxRow, error)
	MarkOutboxPublished(id int64, publishedAt time.Time) error
}

// Tx operates inside a single atomic database transaction.
type Tx interface {
	ClaimIdempotencyKey(customerID, key, requestHash string, now time.Time, ttl time.Duration) (existing *IdempotencyRecord, claimed bool, err error)
	CompleteIdempotencyKey(customerID, key string, statusCode int, response []byte) error
	ReleaseIdempotencyKey(customerID, key string) error
	SaveOrder(o Order) (Order, error)
	GetOrder(customerID, orderID string) (Order, bool, error)
	FindByBrokerOrderID(brokerOrderID string) (Order, bool, error)
	FindByClientOrderID(clientOrderID string) (Order, bool, error)
	AppendOutbox(row OutboxRow) (int64, error)
}

// MemoryStore is an in-memory transactional Store for tests and local runs.
type MemoryStore struct {
	mu           sync.Mutex
	nextOrderSeq int64
	nextOutboxID int64
	orders       map[string]Order
	idem         map[string]IdempotencyRecord
	outbox       []OutboxRow
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		orders: map[string]Order{},
		idem:   map[string]IdempotencyRecord{},
	}
}

func (s *MemoryStore) Atomically(fn func(tx Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Snapshot state for atomic rollback on error.
	origOrders := make(map[string]Order, len(s.orders))
	for k, v := range s.orders {
		origOrders[k] = v
	}
	origIdem := make(map[string]IdempotencyRecord, len(s.idem))
	for k, v := range s.idem {
		origIdem[k] = v
	}
	origOutbox := make([]OutboxRow, len(s.outbox))
	copy(origOutbox, s.outbox)
	origOrderSeq := s.nextOrderSeq
	origOutboxID := s.nextOutboxID

	if err := fn(&memoryTx{store: s}); err != nil {
		s.orders = origOrders
		s.idem = origIdem
		s.outbox = origOutbox
		s.nextOrderSeq = origOrderSeq
		s.nextOutboxID = origOutboxID
		return err
	}
	return nil
}

func (s *MemoryStore) GetOrder(customerID, orderID string) (Order, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[orderID]
	if !ok || o.CustomerID != customerID {
		return Order{}, false, nil
	}
	return o, true, nil
}

func (s *MemoryStore) FindByBrokerOrderID(brokerOrderID string) (Order, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.orders {
		if o.BrokerOrderID == brokerOrderID {
			return o, true, nil
		}
	}
	return Order{}, false, nil
}

func (s *MemoryStore) UnpublishedOutbox(limit int) ([]OutboxRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rows []OutboxRow
	for _, r := range s.outbox {
		if r.PublishedAt == nil {
			rows = append(rows, r)
			if limit > 0 && len(rows) >= limit {
				break
			}
		}
	}
	return rows, nil
}

func (s *MemoryStore) MarkOutboxPublished(id int64, publishedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.outbox {
		if s.outbox[i].ID == id {
			ts := publishedAt
			s.outbox[i].PublishedAt = &ts
			return nil
		}
	}
	return nil
}

type memoryTx struct {
	store *MemoryStore
}

func idemMapKey(customerID, key string) string {
	return customerID + "\x00" + key
}

func (tx *memoryTx) ClaimIdempotencyKey(customerID, key, requestHash string, now time.Time, ttl time.Duration) (*IdempotencyRecord, bool, error) {
	mk := idemMapKey(customerID, key)
	if rec, ok := tx.store.idem[mk]; ok && now.Sub(rec.CreatedAt) < ttl {
		if rec.RequestHash != requestHash {
			return nil, false, ErrIdempotencyMismatch
		}
		if rec.State == IdemInFlight {
			return nil, false, ErrIdempotencyInFlight
		}
		cp := rec
		return &cp, false, nil
	}
	tx.store.idem[mk] = IdempotencyRecord{
		CustomerID:  customerID,
		Key:         key,
		RequestHash: requestHash,
		State:       IdemInFlight,
		CreatedAt:   now,
	}
	return nil, true, nil
}

func (tx *memoryTx) CompleteIdempotencyKey(customerID, key string, statusCode int, response []byte) error {
	mk := idemMapKey(customerID, key)
	rec := tx.store.idem[mk]
	rec.State = IdemCompleted
	rec.StatusCode = statusCode
	rec.Response = append([]byte(nil), response...)
	tx.store.idem[mk] = rec
	return nil
}

func (tx *memoryTx) ReleaseIdempotencyKey(customerID, key string) error {
	delete(tx.store.idem, idemMapKey(customerID, key))
	return nil
}

func (tx *memoryTx) SaveOrder(o Order) (Order, error) {
	if o.ID == "" {
		tx.store.nextOrderSeq++
		o.ID = fmt.Sprintf("ord-%d", tx.store.nextOrderSeq)
		o.Version = 1
	} else if existing, ok := tx.store.orders[o.ID]; ok {
		if o.Version != existing.Version {
			return Order{}, ErrVersionConflict
		}
		o.Version++
	}
	o.RecomputeStatus()
	tx.store.orders[o.ID] = o
	return o, nil
}

func (tx *memoryTx) GetOrder(customerID, orderID string) (Order, bool, error) {
	o, ok := tx.store.orders[orderID]
	if !ok || o.CustomerID != customerID {
		return Order{}, false, nil
	}
	return o, true, nil
}

func (tx *memoryTx) FindByBrokerOrderID(brokerOrderID string) (Order, bool, error) {
	for _, o := range tx.store.orders {
		if o.BrokerOrderID == brokerOrderID {
			return o, true, nil
		}
	}
	return Order{}, false, nil
}

func (tx *memoryTx) FindByClientOrderID(clientOrderID string) (Order, bool, error) {
	for _, o := range tx.store.orders {
		if o.ClientOrderID == clientOrderID {
			return o, true, nil
		}
	}
	return Order{}, false, nil
}

func (tx *memoryTx) AppendOutbox(row OutboxRow) (int64, error) {
	tx.store.nextOutboxID++
	row.ID = tx.store.nextOutboxID
	tx.store.outbox = append(tx.store.outbox, row)
	return row.ID, nil
}
