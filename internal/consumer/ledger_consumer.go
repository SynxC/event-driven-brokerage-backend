package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"brokerage/internal/events"
	"brokerage/internal/ledger"
)

// ErrSimulatedCrash is returned when a chaos test kills the consumer after
// the Ledger DB commit and before the Kafka offset commit (C3).
var ErrSimulatedCrash = errors.New("consumer: simulated crash before offset commit")

// LedgerConsumer reads order events from the event backbone, posts each Fill
// to the Ledger by Fill Identity, and commits the offset only after the Ledger
// write succeeds (FR-10, NFR-2, NFR-4).
type LedgerConsumer struct {
	group  string
	bus    events.ConsumerGroup
	ledger *ledger.Ledger
	logger *slog.Logger

	// CrashBeforeCommitOnce simulates a crash immediately after Ledger.PostFill
	// commits and before bus.Commit runs (C3).
	CrashBeforeCommitOnce bool
}

func NewLedgerConsumer(group string, bus events.ConsumerGroup, l *ledger.Ledger, logger *slog.Logger) *LedgerConsumer {
	if logger == nil {
		logger = slog.Default()
	}
	return &LedgerConsumer{
		group:  group,
		bus:    bus,
		ledger: l,
		logger: logger,
	}
}

// Lag exposes the consumer group's current backlog for observability (NFR-6).
func (c *LedgerConsumer) Lag() int64 {
	return c.bus.Lag(c.group)
}

// Drain processes all currently available records until the queue is empty or
// an error occurs. Returns the number of records processed.
func (c *LedgerConsumer) Drain(ctx context.Context) (int, error) {
	processed := 0
	for {
		rec, ok, err := c.bus.Poll(ctx, c.group)
		if err != nil {
			return processed, err
		}
		if !ok {
			return processed, nil
		}
		if err := c.processRecord(ctx, rec); err != nil {
			return processed, err
		}
		processed++
	}
}

func (c *LedgerConsumer) processRecord(ctx context.Context, rec events.Record) error {
	var env events.Envelope
	if err := json.Unmarshal(rec.Value, &env); err != nil {
		c.logger.Error("unparseable event envelope; stopping consumer", "partition", rec.Partition, "offset", rec.Offset, "error", err)
		return err
	}

	if env.EventType == events.TypeOrderFill {
		var fp events.FillPayload
		if err := json.Unmarshal(env.Payload, &fp); err != nil {
			c.logger.Error("unparseable fill payload; stopping consumer", "event_id", env.EventID, "error", err)
			return err
		}
		res, err := c.ledger.PostFill(ledger.Fill{
			Customer:      env.CustomerID,
			OrderID:       fp.BrokerOrderID,
			Symbol:        fp.Symbol,
			Side:          fp.Side,
			Quantity:      fp.Quantity,
			Price:         fp.Price,
			Fee:           fp.Fee,
			CumulativeQty: fp.CumulativeQty,
			OrderQty:      fp.OrderQty,
			ExecutionID:   fp.ExecutionID,
			OccurredAt:    env.OccurredAt,
		})
		if err != nil {
			c.logger.Error("ledger PostFill failed", "event_id", env.EventID, "order_id", fp.BrokerOrderID, "error", err)
			return err
		}
		for _, w := range res.Warnings {
			c.logger.Warn("ledger fill anomaly", "event_id", env.EventID, "kind", w.Kind, "customer", w.Customer, "order_id", w.OrderID, "symbol", w.Symbol)
		}
		if c.CrashBeforeCommitOnce {
			c.CrashBeforeCommitOnce = false
			return ErrSimulatedCrash
		}
	}

	return c.bus.Commit(ctx, c.group, rec.Partition, rec.Offset+1)
}
