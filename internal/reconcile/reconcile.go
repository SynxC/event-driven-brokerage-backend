package reconcile

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/broker"
	"brokerage/internal/ledger"
	"brokerage/internal/orders"
)

// Drift reports a persistent mismatch between our Street Account (Expected)
// and the Broker's Omnibus Account (Actual) for one Unit (FR-13, FR-14).
type Drift struct {
	Unit       ledger.Unit     `json:"unit"`
	Expected   decimal.Decimal `json:"expected"`
	Actual     decimal.Decimal `json:"actual"`
	Difference decimal.Decimal `json:"difference"` // Actual - Expected
}

// Job compares Ledger Street Accounts against the Broker's Omnibus Account.
// To suppress false alerts from in-flight events, a difference is reported
// only when the identical non-zero difference persists across two consecutive
// runs (FR-14).
type Job struct {
	mu           sync.Mutex
	ledger       *ledger.Ledger
	gateway      broker.Gateway
	logger       *slog.Logger
	previousDiff map[ledger.Unit]decimal.Decimal
	activeDrift  []Drift
}

func NewJob(l *ledger.Ledger, gw broker.Gateway, logger *slog.Logger) *Job {
	if logger == nil {
		logger = slog.Default()
	}
	return &Job{
		ledger:       l,
		gateway:      gw,
		logger:       logger,
		previousDiff: map[ledger.Unit]decimal.Decimal{},
	}
}

// ActiveDrift returns the persistent drifts reported by the latest Run,
// exposed as a metric for observability (NFR-6).
func (j *Job) ActiveDrift() []Drift {
	j.mu.Lock()
	defer j.mu.Unlock()
	cp := make([]Drift, len(j.activeDrift))
	copy(cp, j.activeDrift)
	return cp
}

// Run executes one reconciliation pass and returns all persistent drifts.
func (j *Job) Run(ctx context.Context) ([]Drift, error) {
	street, err := j.ledger.StreetBalances()
	if err != nil {
		return nil, err
	}
	snap, err := j.gateway.AccountSnapshot(ctx)
	if err != nil {
		return nil, err
	}

	// Build Broker map: USD cash + every position symbol.
	actuals := map[ledger.Unit]decimal.Decimal{
		ledger.USD: snap.Cash,
	}
	for sym, qty := range snap.Positions {
		actuals[sym] = qty
	}

	// Union of all Units seen in either Ledger Street Accounts or Broker.
	unitSet := map[ledger.Unit]bool{ledger.USD: true}
	for u := range street {
		unitSet[u] = true
	}
	for u := range actuals {
		unitSet[u] = true
	}
	units := make([]ledger.Unit, 0, len(unitSet))
	for u := range unitSet {
		units = append(units, u)
	}
	slices.Sort(units)

	j.mu.Lock()
	defer j.mu.Unlock()

	currentDiff := map[ledger.Unit]decimal.Decimal{}
	var persistent []Drift

	for _, u := range units {
		expected := street[u]
		actual := actuals[u]
		diff := actual.Sub(expected)
		if diff.IsZero() {
			continue
		}
		currentDiff[u] = diff

		// Report only if the exact same difference was already seen on the previous run.
		if prev, hadPrev := j.previousDiff[u]; hadPrev && prev.Equal(diff) {
			d := Drift{
				Unit:       u,
				Expected:   expected,
				Actual:     actual,
				Difference: diff,
			}
			persistent = append(persistent, d)
			j.logger.Warn("reconciliation drift detected",
				"unit", d.Unit,
				"expected", d.Expected.String(),
				"actual", d.Actual.String(),
				"difference", d.Difference.String(),
			)
		}
	}

	j.previousDiff = currentDiff
	j.activeDrift = persistent
	return persistent, nil
}

// BackfillFills fetches REST FILL activities from the Broker since `after` and
// feeds them into the Order Service so missed stream Fills are emitted to the
// outbox and deduplicated by Fill Identity in the Ledger (FR-20, C10).
func BackfillFills(ctx context.Context, gw broker.Gateway, ordSvc *orders.Service, after time.Time) (int, error) {
	fills, err := gw.ListFillActivities(ctx, after)
	if err != nil {
		return 0, err
	}
	applied := 0
	for _, f := range fills {
		fillCopy := f
		evType := alpaca.EventPartialFill
		if f.OrderQty.IsPositive() && f.CumulativeQty.GreaterThanOrEqual(f.OrderQty) {
			evType = alpaca.EventFill
		}
		_, err := ordSvc.ApplyBrokerEvent(ctx, alpaca.DecodedEvent{
			Type:          evType,
			OrderID:       f.OrderID,
			ClientOrderID: f.ClientOrderID,
			Symbol:        f.Symbol,
			Side:          f.Side,
			OrderQty:      f.OrderQty,
			CumulativeQty: f.CumulativeQty,
			OccurredAt:    f.OccurredAt,
			Fill:          &fillCopy,
		})
		if err != nil {
			return applied, err
		}
		applied++
	}
	return applied, nil
}
