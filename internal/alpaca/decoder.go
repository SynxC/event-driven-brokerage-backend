package alpaca

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/broker"
	"brokerage/internal/ledger"
)

// EventType is the normalized Alpaca trade_updates event type.
type EventType string

const (
	EventNew         EventType = "new"
	EventPartialFill EventType = "partial_fill"
	EventFill        EventType = "fill"
	EventCanceled    EventType = "canceled"
	EventRejected    EventType = "rejected"
	EventExpired     EventType = "expired"
)

// ErrMalformedMessage is returned when a wire message cannot be parsed or is
// missing required fields. The decoder never guesses.
var ErrMalformedMessage = errors.New("alpaca: malformed message")

// DecodedEvent is the result of decoding one Alpaca trade_updates message.
// Fill is non-nil only for EventFill and EventPartialFill.
type DecodedEvent struct {
	Type          EventType
	OrderID       string
	ClientOrderID string
	Symbol        ledger.Unit
	Side          ledger.Side
	OrderQty      decimal.Decimal
	CumulativeQty decimal.Decimal
	OccurredAt    time.Time
	Fill          *DecodedFill
}

// DecodedFill is an alias for broker.DecodedFill so callers of the alpaca
// decoder and broker.Gateway share one type without an import cycle.
type DecodedFill = broker.DecodedFill

// TradeUpdateWire matches Alpaca's trade_updates WebSocket payload shape.
type TradeUpdateWire struct {
	Event       string    `json:"event"`
	Qty         string    `json:"qty,omitempty"`
	Price       string    `json:"price,omitempty"`
	Fee         string    `json:"fee,omitempty"`
	ExecutionID string    `json:"execution_id,omitempty"`
	Timestamp   string    `json:"timestamp,omitempty"`
	Order       OrderWire `json:"order"`
}

// OrderWire is the embedded order object in Alpaca trade_updates and REST
// order responses.
type OrderWire struct {
	ID            string `json:"id"`
	ClientOrderID string `json:"client_order_id"`
	Symbol        string `json:"symbol"`
	Side          string `json:"side"`
	Qty           string `json:"qty"`
	FilledQty     string `json:"filled_qty"`
	Status        string `json:"status,omitempty"`
}

// ActivityWire matches Alpaca's REST /v2/account/activities/FILL payload shape.
type ActivityWire struct {
	ID              string `json:"id"`
	ActivityType    string `json:"activity_type"`
	OrderID         string `json:"order_id"`
	Symbol          string `json:"symbol"`
	Side            string `json:"side"`
	Qty             string `json:"qty"`
	Price           string `json:"price"`
	CumQty          string `json:"cum_qty"`
	LeavesQty       string `json:"leaves_qty"`
	Fee             string `json:"fee,omitempty"`
	TransactionTime string `json:"transaction_time"`
}

// DecodeTradeUpdate parses one Alpaca trade_updates JSON message into a
// DecodedEvent. Non-fill events (new, canceled, rejected, expired) are parsed
// and validated with Fill == nil so they never reach the Ledger as Fills.
func DecodeTradeUpdate(raw []byte) (DecodedEvent, error) {
	var wire TradeUpdateWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return DecodedEvent{}, fmt.Errorf("%w: %v", ErrMalformedMessage, err)
	}

	evType, err := parseEventType(wire.Event)
	if err != nil {
		return DecodedEvent{}, err
	}
	if wire.Order.ID == "" || wire.Order.Symbol == "" {
		return DecodedEvent{}, fmt.Errorf("%w: missing order.id or order.symbol", ErrMalformedMessage)
	}
	side, err := parseSide(wire.Order.Side)
	if err != nil {
		return DecodedEvent{}, err
	}
	orderQty, err := parseRequiredDecimal("order.qty", wire.Order.Qty)
	if err != nil {
		return DecodedEvent{}, err
	}
	cumQty, err := parseOptionalDecimal("order.filled_qty", wire.Order.FilledQty)
	if err != nil {
		return DecodedEvent{}, err
	}
	occurredAt, err := parseOptionalTime(wire.Timestamp)
	if err != nil {
		return DecodedEvent{}, err
	}

	decoded := DecodedEvent{
		Type:          evType,
		OrderID:       wire.Order.ID,
		ClientOrderID: wire.Order.ClientOrderID,
		Symbol:        ledger.Unit(wire.Order.Symbol),
		Side:          side,
		OrderQty:      orderQty,
		CumulativeQty: cumQty,
		OccurredAt:    occurredAt,
	}

	if evType == EventFill || evType == EventPartialFill {
		qty, err := parseRequiredDecimal("qty", wire.Qty)
		if err != nil {
			return DecodedEvent{}, err
		}
		price, err := parseRequiredDecimal("price", wire.Price)
		if err != nil {
			return DecodedEvent{}, err
		}
		if !cumQty.IsPositive() {
			return DecodedEvent{}, fmt.Errorf("%w: fill missing positive order.filled_qty", ErrMalformedMessage)
		}
		fee, err := parseOptionalDecimal("fee", wire.Fee)
		if err != nil {
			return DecodedEvent{}, err
		}
		decoded.Fill = &DecodedFill{
			OrderID:       wire.Order.ID,
			ClientOrderID: wire.Order.ClientOrderID,
			Symbol:        ledger.Unit(wire.Order.Symbol),
			Side:          side,
			Quantity:      qty,
			Price:         price,
			Fee:           fee,
			CumulativeQty: cumQty,
			OrderQty:      orderQty,
			ExecutionID:   wire.ExecutionID,
			OccurredAt:    occurredAt,
		}
	}

	return decoded, nil
}

// DecodeFillActivity parses one Alpaca REST FILL activity JSON payload into a
// DecodedFill. Because it uses (OrderID, CumQty) as Fill Identity, it
// deduplicates seamlessly against Fills received from trade_updates (ADR 0003).
func DecodeFillActivity(raw []byte) (DecodedFill, error) {
	var wire ActivityWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return DecodedFill{}, fmt.Errorf("%w: %v", ErrMalformedMessage, err)
	}
	if wire.ActivityType != "FILL" {
		return DecodedFill{}, fmt.Errorf("%w: expected FILL activity, got %q", ErrMalformedMessage, wire.ActivityType)
	}
	if wire.OrderID == "" || wire.Symbol == "" {
		return DecodedFill{}, fmt.Errorf("%w: missing order_id or symbol", ErrMalformedMessage)
	}
	side, err := parseSide(wire.Side)
	if err != nil {
		return DecodedFill{}, err
	}
	qty, err := parseRequiredDecimal("qty", wire.Qty)
	if err != nil {
		return DecodedFill{}, err
	}
	price, err := parseRequiredDecimal("price", wire.Price)
	if err != nil {
		return DecodedFill{}, err
	}
	cumQty, err := parseRequiredDecimal("cum_qty", wire.CumQty)
	if err != nil {
		return DecodedFill{}, err
	}
	leavesQty, err := parseOptionalDecimal("leaves_qty", wire.LeavesQty)
	if err != nil {
		return DecodedFill{}, err
	}
	fee, err := parseOptionalDecimal("fee", wire.Fee)
	if err != nil {
		return DecodedFill{}, err
	}
	ts, err := parseOptionalTime(wire.TransactionTime)
	if err != nil {
		return DecodedFill{}, err
	}

	return DecodedFill{
		OrderID:       wire.OrderID,
		Symbol:        ledger.Unit(wire.Symbol),
		Side:          side,
		Quantity:      qty,
		Price:         price,
		Fee:           fee,
		CumulativeQty: cumQty,
		OrderQty:      cumQty.Add(leavesQty),
		ExecutionID:   wire.ID,
		OccurredAt:    ts,
	}, nil
}

func parseEventType(s string) (EventType, error) {
	switch EventType(s) {
	case EventNew, EventPartialFill, EventFill, EventCanceled, EventRejected, EventExpired:
		return EventType(s), nil
	default:
		return "", fmt.Errorf("%w: unknown event %q", ErrMalformedMessage, s)
	}
}

func parseSide(s string) (ledger.Side, error) {
	switch s {
	case "buy":
		return ledger.Buy, nil
	case "sell":
		return ledger.Sell, nil
	default:
		return "", fmt.Errorf("%w: unknown side %q", ErrMalformedMessage, s)
	}
}

func parseRequiredDecimal(field, raw string) (decimal.Decimal, error) {
	if raw == "" {
		return decimal.Zero, fmt.Errorf("%w: missing %s", ErrMalformedMessage, field)
	}
	d, err := decimal.NewFromString(raw)
	if err != nil {
		return decimal.Zero, fmt.Errorf("%w: invalid %s %q", ErrMalformedMessage, field, raw)
	}
	return d, nil
}

func parseOptionalDecimal(field, raw string) (decimal.Decimal, error) {
	if raw == "" {
		return decimal.Zero, nil
	}
	d, err := decimal.NewFromString(raw)
	if err != nil {
		return decimal.Zero, fmt.Errorf("%w: invalid %s %q", ErrMalformedMessage, field, raw)
	}
	return d, nil
}

func parseOptionalTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid timestamp %q", ErrMalformedMessage, raw)
	}
	return t, nil
}
