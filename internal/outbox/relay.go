package outbox

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"brokerage/internal/events"
	"brokerage/internal/orders"
)

// ErrSimulatedCrash is returned when a chaos test triggers a relay crash (C4).
var ErrSimulatedCrash = errors.New("outbox: simulated relay crash")

// Relay reads unpublished rows from the Order Service outbox in order and
// publishes them to Kafka keyed by CustomerID (FR-5, NFR-3, NFR-4).
// Running a single active relay preserves per-Customer ordering without dual writes.
type Relay struct {
	store     orders.Store
	producer  events.Producer
	logger    *slog.Logger
	batchSize int
	now       func() time.Time

	// CrashAfterPublishOnce simulates a crash after Kafka accepts the message
	// but before published_at is updated in the DB (C4). On restart the relay
	// re-publishes the row and the idempotent consumer deduplicates it.
	CrashAfterPublishOnce bool
}

func NewRelay(store orders.Store, producer events.Producer, logger *slog.Logger) *Relay {
	if logger == nil {
		logger = slog.Default()
	}
	return &Relay{
		store:     store,
		producer:  producer,
		logger:    logger,
		batchSize: 100,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// FlushOnce publishes all currently unpublished outbox rows in ID order.
// Returns the number of rows marked published.
func (r *Relay) FlushOnce(ctx context.Context) (int, error) {
	rows, err := r.store.UnpublishedOutbox(r.batchSize)
	if err != nil {
		return 0, err
	}
	published := 0
	for _, row := range rows {
		partition, offset, err := r.producer.Produce(ctx, row.CustomerID, row.Payload)
		if err != nil {
			// Leave published_at NULL so the next tick retries (C7).
			return published, err
		}
		if r.CrashAfterPublishOnce {
			r.CrashAfterPublishOnce = false
			return published, ErrSimulatedCrash
		}
		if err := r.store.MarkOutboxPublished(row.ID, r.now()); err != nil {
			return published, err
		}
		published++
		r.logger.Info("outbox row published",
			"outbox_id", row.ID,
			"event_type", row.EventType,
			"customer_id", row.CustomerID,
			"partition", partition,
			"offset", offset,
		)
	}
	return published, nil
}

// Run polls and flushes the outbox until ctx is canceled.
func (r *Relay) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if _, err := r.FlushOnce(ctx); err != nil && !errors.Is(err, events.ErrBrokerUnavailable) {
			r.logger.Error("outbox flush failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
