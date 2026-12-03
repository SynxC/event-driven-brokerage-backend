package events

import (
	"encoding/json"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

const SchemaVersionV1 = 1

// Type names the core domain events published through the transactional outbox.
type Type string

const (
	TypeOrderAccepted Type = "order.accepted"
	TypeOrderFill     Type = "order.fill"
	TypeOrderCanceled Type = "order.canceled"
	TypeOrderRejected Type = "order.rejected"
	TypeOrderExpired  Type = "order.expired"
)

// Envelope is the versioned event wire format keyed by CustomerID (FR-6).
// Partitioning Kafka by CustomerID preserves per-Customer ordering (NFR-3)
// while scaling horizontally across Customers.
type Envelope struct {
	EventID       string          `json:"event_id"`
	EventType     Type            `json:"event_type"`
	SchemaVersion int             `json:"schema_version"`
	CustomerID    string          `json:"customer_id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	OrderID       string          `json:"order_id"`
	Payload       json.RawMessage `json:"payload"`
}

// FillPayload is the payload for TypeOrderFill events.
// Fills are deduplicated by Fill Identity (BrokerOrderID, CumulativeQty),
// never by EventID or ExecutionID (ADR 0003).
type FillPayload struct {
	BrokerOrderID string          `json:"broker_order_id"`
	Symbol        ledger.Unit     `json:"symbol"`
	Side          ledger.Side     `json:"side"`
	Quantity      decimal.Decimal `json:"quantity"`
	Price         decimal.Decimal `json:"price"`
	Fee           decimal.Decimal `json:"fee"`
	CumulativeQty decimal.Decimal `json:"cumulative_qty"`
	OrderQty      decimal.Decimal `json:"order_qty"`
	ExecutionID   string          `json:"execution_id,omitempty"`
}

// OrderStatePayload is the payload for non-fill lifecycle events.
type OrderStatePayload struct {
	BrokerOrderID string `json:"broker_order_id"`
	ClientOrderID string `json:"client_order_id"`
	Status        string `json:"status"`
}
