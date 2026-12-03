package broker

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

// DecodedFill carries the per-execution data extracted from a Broker stream
// fill message or REST FILL activity. The caller attaches Customer to produce
// a ledger.Fill.
type DecodedFill struct {
	OrderID       string
	ClientOrderID string
	Symbol        ledger.Unit
	Side          ledger.Side
	Quantity      decimal.Decimal
	Price         decimal.Decimal
	Fee           decimal.Decimal
	CumulativeQty decimal.Decimal
	OrderQty      decimal.Decimal
	ExecutionID   string
	OccurredAt    time.Time
}

// ToLedgerFill attaches the Customer (owned by the Order Service) to produce a
// ledger.Fill ready for Ledger.PostFill.
func (f DecodedFill) ToLedgerFill(customer string) ledger.Fill {
	return ledger.Fill{
		Customer:      customer,
		OrderID:       f.OrderID,
		Symbol:        f.Symbol,
		Side:          f.Side,
		Quantity:      f.Quantity,
		Price:         f.Price,
		Fee:           f.Fee,
		CumulativeQty: f.CumulativeQty,
		OrderQty:      f.OrderQty,
		ExecutionID:   f.ExecutionID,
		OccurredAt:    f.OccurredAt,
	}
}

var (
	// ErrTimeout indicates an ambiguous upstream outcome: the Broker may or
	// may not have accepted the order (FR-3, C5).
	ErrTimeout = errors.New("broker: upstream timeout")
	// ErrRateLimited indicates HTTP 429 from the Broker; callers should retry
	// with backoff (FR-3).
	ErrRateLimited = errors.New("broker: rate limited")
	// ErrOrderNotFound indicates the Broker has no record of the order.
	ErrOrderNotFound = errors.New("broker: order not found")
	// ErrBrokerRejected indicates a definite rejection from the Broker.
	ErrBrokerRejected = errors.New("broker: order rejected")
)

// SubmitOrderRequest is what the Order Service sends to the Broker Gateway.
type SubmitOrderRequest struct {
	ClientOrderID string
	Symbol        ledger.Unit
	Side          ledger.Side
	Qty           decimal.Decimal
}

// OrderSnapshot is the Broker's view of an order returned by submit or lookup.
type OrderSnapshot struct {
	BrokerOrderID string
	ClientOrderID string
	Symbol        ledger.Unit
	Side          ledger.Side
	Qty           decimal.Decimal
	FilledQty     decimal.Decimal
	Status        string
}

// AccountSnapshot is the Omnibus Account's ground-truth balances at the Broker,
// used by Reconciliation (FR-13).
type AccountSnapshot struct {
	Cash      decimal.Decimal
	Positions map[ledger.Unit]decimal.Decimal
}

// Gateway is the single boundary between our services and the Broker
// (Fake Broker in tests, Alpaca paper adapter in production).
type Gateway interface {
	SubmitOrder(ctx context.Context, req SubmitOrderRequest) (OrderSnapshot, error)
	CancelOrder(ctx context.Context, brokerOrderID string) error
	LookupByClientOrderID(ctx context.Context, clientOrderID string) (OrderSnapshot, bool, error)
	AccountSnapshot(ctx context.Context) (AccountSnapshot, error)
	ListFillActivities(ctx context.Context, after time.Time) ([]DecodedFill, error)
}
