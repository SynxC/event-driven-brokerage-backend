package orders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/broker"
	"brokerage/internal/events"
	"brokerage/internal/ledger"
)

var (
	ErrInvalidOrder = errors.New("orders: invalid order request")
)

// CreateOrderRequest is the JSON payload for POST /v1/orders.
type CreateOrderRequest struct {
	Symbol ledger.Unit     `json:"symbol"`
	Side   ledger.Side     `json:"side"`
	Qty    decimal.Decimal `json:"qty"`
}

// Config tunes retries, idempotency TTL, and UNKNOWN-resolution backoff (FR-2, FR-3).
type Config struct {
	IdempotencyTTL     time.Duration
	MaxSubmitRetries   int
	RetryBackoff       time.Duration
	LookupMaxAttempts  int
	LookupBackoff      time.Duration
	Now                func() time.Time
}

func DefaultConfig() Config {
	return Config{
		IdempotencyTTL:    24 * time.Hour,
		MaxSubmitRetries:  3,
		RetryBackoff:      50 * time.Millisecond,
		LookupMaxAttempts: 5,
		LookupBackoff:     50 * time.Millisecond,
		Now:               func() time.Time { return time.Now().UTC() },
	}
}

// Service implements Order lifecycle management, Idempotency-Key handling,
// Broker Gateway forwarding with UNKNOWN resolution, and transactional outbox
// event emission (FR-1 through FR-5).
type Service struct {
	store   Store
	gateway broker.Gateway
	cfg     Config
}

func NewService(store Store, gateway broker.Gateway, cfg Config) *Service {
	if cfg.IdempotencyTTL == 0 {
		cfg.IdempotencyTTL = 24 * time.Hour
	}
	if cfg.MaxSubmitRetries == 0 {
		cfg.MaxSubmitRetries = 3
	}
	if cfg.LookupMaxAttempts == 0 {
		cfg.LookupMaxAttempts = 5
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Service{store: store, gateway: gateway, cfg: cfg}
}

// DeriveClientOrderID deterministically maps (customerID, idempotencyKey) to a
// Broker Client Order ID so retries and UNKNOWN resubmissions are idempotent
// at the Broker boundary (FR-3).
func DeriveClientOrderID(customerID, idempotencyKey string) string {
	sum := sha256.Sum256([]byte(customerID + ":" + idempotencyKey))
	return "cli-" + hex.EncodeToString(sum[:12])
}

func hashRequest(req CreateOrderRequest) string {
	raw, _ := json.Marshal(req)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// CreateOrder creates an order idempotently, forwards it to the Broker Gateway,
// resolves any ambiguous timeout via Client Order ID lookup before resubmitting,
// and records the resulting event in the transactional outbox.
func (s *Service) CreateOrder(ctx context.Context, customerID, idempotencyKey string, req CreateOrderRequest) (Order, bool, error) {
	if customerID == "" || idempotencyKey == "" || req.Symbol == "" || !req.Qty.IsPositive() || (req.Side != ledger.Buy && req.Side != ledger.Sell) {
		return Order{}, false, ErrInvalidOrder
	}

	reqHash := hashRequest(req)
	now := s.cfg.Now()
	clientOrderID := DeriveClientOrderID(customerID, idempotencyKey)

	var replayed *Order
	var ord Order

	// Step 1: Atomically claim Idempotency-Key and persist initial NEW Order.
	err := s.store.Atomically(func(tx Tx) error {
		existing, claimed, err := tx.ClaimIdempotencyKey(customerID, idempotencyKey, reqHash, now, s.cfg.IdempotencyTTL)
		if err != nil {
			return err
		}
		if !claimed {
			var cached Order
			if err := json.Unmarshal(existing.Response, &cached); err != nil {
				return err
			}
			replayed = &cached
			return nil
		}
		ord, err = tx.SaveOrder(Order{
			ClientOrderID: clientOrderID,
			CustomerID:    customerID,
			Symbol:        req.Symbol,
			Side:          req.Side,
			Qty:           req.Qty,
			CreatedAt:     now,
		})
		return err
	})
	if err != nil {
		return Order{}, false, err
	}
	if replayed != nil {
		return *replayed, true, nil
	}

	// Step 2: Forward to Broker Gateway with 429 retry/backoff and UNKNOWN resolution (FR-3, C5).
	snap, submitErr := s.submitWithRecovery(ctx, ord, req)

	// Step 3: Persist final Order state + Outbox event + Idempotency response in one tx.
	var finalOrd Order
	err = s.store.Atomically(func(tx Tx) error {
		current, ok, err := tx.GetOrder(customerID, ord.ID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrOrderNotFound
		}

		if errors.Is(submitErr, broker.ErrBrokerRejected) {
			current.Ambiguous = false
			current.Terminal = TerminalRejected
			finalOrd, err = tx.SaveOrder(current)
			if err != nil {
				return err
			}
			if err := s.appendStateOutbox(tx, finalOrd, events.TypeOrderRejected); err != nil {
				return err
			}
		} else if submitErr != nil {
			// Ambiguous failure that couldn't be resolved yet: keep UNKNOWN,
			// never guess REJECTED (FR-3).
			current.Ambiguous = true
			finalOrd, err = tx.SaveOrder(current)
			if err != nil {
				return err
			}
			// Release idempotency lock so caller can retry safely with the same key.
			return tx.ReleaseIdempotencyKey(customerID, idempotencyKey)
		} else {
			current.BrokerOrderID = snap.BrokerOrderID
			current.Accepted = true
			current.Ambiguous = false
			if snap.FilledQty.GreaterThan(current.FilledQty) {
				current.FilledQty = snap.FilledQty
			}
			finalOrd, err = tx.SaveOrder(current)
			if err != nil {
				return err
			}
			if err := s.appendStateOutbox(tx, finalOrd, events.TypeOrderAccepted); err != nil {
				return err
			}
		}

		respBytes, err := json.Marshal(finalOrd)
		if err != nil {
			return err
		}
		return tx.CompleteIdempotencyKey(customerID, idempotencyKey, 201, respBytes)
	})
	if err != nil {
		return Order{}, false, err
	}
	if submitErr != nil && !errors.Is(submitErr, broker.ErrBrokerRejected) {
		return finalOrd, false, submitErr
	}
	return finalOrd, false, nil
}

func (s *Service) submitWithRecovery(ctx context.Context, ord Order, req CreateOrderRequest) (broker.OrderSnapshot, error) {
	brokerReq := broker.SubmitOrderRequest{
		ClientOrderID: ord.ClientOrderID,
		Symbol:        req.Symbol,
		Side:          req.Side,
		Qty:           req.Qty,
	}

	var lastErr error
	for attempt := 0; attempt < s.cfg.MaxSubmitRetries; attempt++ {
		snap, err := s.gateway.SubmitOrder(ctx, brokerReq)
		if err == nil {
			return snap, nil
		}
		if errors.Is(err, broker.ErrBrokerRejected) {
			return broker.OrderSnapshot{}, err
		}
		if errors.Is(err, broker.ErrRateLimited) {
			lastErr = err
			if err := sleepCtx(ctx, s.cfg.RetryBackoff*time.Duration(attempt+1)); err != nil {
				return broker.OrderSnapshot{}, err
			}
			continue
		}
		// Ambiguous outcome (timeout / network error): mark UNKNOWN and resolve
		// by Client Order ID before ever resubmitting (FR-3, C5).
		_ = s.markUnknown(ord.CustomerID, ord.ID)

		resolved, found, lookupErr := s.lookupWithBackoff(ctx, ord.ClientOrderID)
		if lookupErr == nil && found {
			return resolved, nil
		}
		// Not found at Broker after lookup backoff -> safe to resubmit with the
		// exact same ClientOrderID.
		lastErr = err
	}
	return broker.OrderSnapshot{}, lastErr
}

func (s *Service) markUnknown(customerID, orderID string) error {
	return s.store.Atomically(func(tx Tx) error {
		o, ok, err := tx.GetOrder(customerID, orderID)
		if err != nil || !ok {
			return err
		}
		o.Ambiguous = true
		_, err = tx.SaveOrder(o)
		return err
	})
}

func (s *Service) lookupWithBackoff(ctx context.Context, clientOrderID string) (broker.OrderSnapshot, bool, error) {
	for attempt := 0; attempt < s.cfg.LookupMaxAttempts; attempt++ {
		snap, found, err := s.gateway.LookupByClientOrderID(ctx, clientOrderID)
		if err == nil && found {
			return snap, true, nil
		}
		if attempt < s.cfg.LookupMaxAttempts-1 {
			if err := sleepCtx(ctx, s.cfg.LookupBackoff); err != nil {
				return broker.OrderSnapshot{}, false, err
			}
		}
	}
	return broker.OrderSnapshot{}, false, nil
}

func (s *Service) GetOrder(_ context.Context, customerID, orderID string) (Order, error) {
	o, ok, err := s.store.GetOrder(customerID, orderID)
	if err != nil {
		return Order{}, err
	}
	if !ok {
		return Order{}, ErrOrderNotFound
	}
	return o, nil
}

func (s *Service) CancelOrder(ctx context.Context, customerID, orderID string) (Order, error) {
	o, ok, err := s.store.GetOrder(customerID, orderID)
	if err != nil {
		return Order{}, err
	}
	if !ok {
		return Order{}, ErrOrderNotFound
	}
	if o.BrokerOrderID != "" {
		if err := s.gateway.CancelOrder(ctx, o.BrokerOrderID); err != nil {
			return Order{}, err
		}
	}
	var updated Order
	err = s.store.Atomically(func(tx Tx) error {
		cur, ok, err := tx.GetOrder(customerID, orderID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrOrderNotFound
		}
		facts := Facts{
			OrderQty:       cur.Qty,
			FilledQty:      cur.FilledQty,
			Accepted:       cur.Accepted,
			Ambiguous:      cur.Ambiguous,
			TerminalReason: cur.Terminal,
		}
		facts.ApplyTerminal(TerminalCanceled)
		cur.Terminal = facts.TerminalReason
		cur.Ambiguous = facts.Ambiguous
		updated, err = tx.SaveOrder(cur)
		if err != nil {
			return err
		}
		return s.appendStateOutbox(tx, updated, events.TypeOrderCanceled)
	})
	return updated, err
}

// ApplyBrokerEvent records facts from an incoming Broker trade_update (or
// backfill) and appends the corresponding domain event to the outbox in one
// atomic transaction (FR-4, FR-5, ADR 0004).
func (s *Service) ApplyBrokerEvent(_ context.Context, ev alpaca.DecodedEvent) (Order, error) {
	var updated Order
	err := s.store.Atomically(func(tx Tx) error {
		var (
			cur Order
			ok  bool
			err error
		)
		if ev.OrderID != "" {
			cur, ok, err = tx.FindByBrokerOrderID(ev.OrderID)
			if err != nil {
				return err
			}
		}
		if !ok && ev.ClientOrderID != "" {
			cur, ok, err = tx.FindByClientOrderID(ev.ClientOrderID)
			if err != nil {
				return err
			}
		}
		if !ok {
			return ErrOrderNotFound
		}

		if cur.BrokerOrderID == "" && ev.OrderID != "" {
			cur.BrokerOrderID = ev.OrderID
		}

		facts := Facts{
			OrderQty:       cur.Qty,
			FilledQty:      cur.FilledQty,
			Accepted:       cur.Accepted,
			Ambiguous:      cur.Ambiguous,
			TerminalReason: cur.Terminal,
		}

		var evType events.Type
		switch ev.Type {
		case alpaca.EventNew:
			facts.ApplyAccepted()
			evType = events.TypeOrderAccepted
		case alpaca.EventPartialFill, alpaca.EventFill:
			facts.ApplyFill(ev.CumulativeQty)
			evType = events.TypeOrderFill
		case alpaca.EventCanceled:
			facts.ApplyTerminal(TerminalCanceled)
			evType = events.TypeOrderCanceled
		case alpaca.EventRejected:
			facts.ApplyTerminal(TerminalRejected)
			evType = events.TypeOrderRejected
		case alpaca.EventExpired:
			facts.ApplyTerminal(TerminalExpired)
			evType = events.TypeOrderExpired
		default:
			return fmt.Errorf("orders: unsupported event type %q", ev.Type)
		}

		cur.Accepted = facts.Accepted
		cur.FilledQty = facts.FilledQty
		cur.Terminal = facts.TerminalReason
		cur.Ambiguous = facts.Ambiguous

		updated, err = tx.SaveOrder(cur)
		if err != nil {
			return err
		}

		if evType == events.TypeOrderFill && ev.Fill != nil {
			return s.appendFillOutbox(tx, updated, *ev.Fill)
		}
		return s.appendStateOutbox(tx, updated, evType)
	})
	return updated, err
}

func (s *Service) appendFillOutbox(tx Tx, ord Order, fill alpaca.DecodedFill) error {
	payload, err := json.Marshal(events.FillPayload{
		BrokerOrderID: fill.OrderID,
		Symbol:        fill.Symbol,
		Side:          fill.Side,
		Quantity:      fill.Quantity,
		Price:         fill.Price,
		Fee:           fill.Fee,
		CumulativeQty: fill.CumulativeQty,
		OrderQty:      fill.OrderQty,
		ExecutionID:   fill.ExecutionID,
	})
	if err != nil {
		return err
	}
	occurred := fill.OccurredAt
	if occurred.IsZero() {
		occurred = s.cfg.Now()
	}
	env := events.Envelope{
		EventID:       fmt.Sprintf("evt-%s-fill-%s", ord.ID, fill.CumulativeQty.String()),
		EventType:     events.TypeOrderFill,
		SchemaVersion: events.SchemaVersionV1,
		CustomerID:    ord.CustomerID,
		OccurredAt:    occurred,
		OrderID:       ord.ID,
		Payload:       payload,
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	_, err = tx.AppendOutbox(OutboxRow{
		AggregateID: ord.ID,
		CustomerID:  ord.CustomerID,
		EventType:   events.TypeOrderFill,
		Payload:     raw,
		CreatedAt:   s.cfg.Now(),
	})
	return err
}

func (s *Service) appendStateOutbox(tx Tx, ord Order, evType events.Type) error {
	payload, err := json.Marshal(events.OrderStatePayload{
		BrokerOrderID: ord.BrokerOrderID,
		ClientOrderID: ord.ClientOrderID,
		Status:        string(ord.Status),
	})
	if err != nil {
		return err
	}
	now := s.cfg.Now()
	env := events.Envelope{
		EventID:       fmt.Sprintf("evt-%s-%s-v%d", ord.ID, evType, ord.Version),
		EventType:     evType,
		SchemaVersion: events.SchemaVersionV1,
		CustomerID:    ord.CustomerID,
		OccurredAt:    now,
		OrderID:       ord.ID,
		Payload:       payload,
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	_, err = tx.AppendOutbox(OutboxRow{
		AggregateID: ord.ID,
		CustomerID:  ord.CustomerID,
		EventType:   evType,
		Payload:     raw,
		CreatedAt:   now,
	})
	return err
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
