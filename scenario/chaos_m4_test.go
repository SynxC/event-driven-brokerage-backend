package scenario_test

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
	"brokerage/internal/orders"
	"brokerage/internal/reconcile"
)

func TestC8DriftInjectionDetectedAfterTwoConsecutiveRuns(t *testing.T) {
	// Predicted outcome (C8): posting a balanced but wrong Journal Entry against
	// Street USD creates a 500.00 USD mismatch vs Broker. Run 1 suppresses the
	// alert (in-flight tolerance); Run 2 reports exact Unit=USD, Difference=+500.
	store := ledger.NewMemoryStore()
	l := ledger.New(store)
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}
	_, _, gw, _, _, _, _ := setupM3Pipeline(t)

	job := reconcile.NewJob(l, gw, nil)

	// Clean baseline: zero drift.
	if drifts, err := job.Run(context.Background()); err != nil || len(drifts) != 0 {
		t.Fatalf("baseline Run = (%+v, %v), want zero drift", drifts, err)
	}

	// Inject a balanced but wrong entry: Street USD -500 against Firm Capital +500.
	err := store.Atomically(func(tx ledger.Tx) error {
		_, err := tx.Append(ledger.JournalEntry{
			Postings: []ledger.Posting{
				{Account: ledger.Street(ledger.USD), Amount: decimal.RequireFromString("-500")},
				{Account: ledger.FirmCapital(), Amount: decimal.RequireFromString("500")},
			},
		})
		return err
	})
	if err != nil {
		t.Fatalf("inject drift entry: %v", err)
	}

	// Run 1: transient tolerance — no persistent drift yet.
	drifts1, err := job.Run(context.Background())
	if err != nil {
		t.Fatalf("Run 1: %v", err)
	}
	if len(drifts1) != 0 {
		t.Fatalf("Run 1 reported %+v, want 0 (must persist across consecutive runs)", drifts1)
	}

	// Run 2: identical diff persists -> reported with exact Unit and Difference.
	drifts2, err := job.Run(context.Background())
	if err != nil {
		t.Fatalf("Run 2: %v", err)
	}
	if len(drifts2) != 1 {
		t.Fatalf("Run 2 reported %d drifts (%+v), want 1", len(drifts2), drifts2)
	}
	d := drifts2[0]
	if d.Unit != ledger.USD || !d.Expected.Equal(decimal.RequireFromString("99500")) || !d.Actual.Equal(decimal.RequireFromString("100000")) || !d.Difference.Equal(decimal.RequireFromString("500")) {
		t.Errorf("unexpected drift: %+v", d)
	}
	assertClean(t, l)
}

func TestC10LostFillDetectedByReconciliationAndRecoveredByBackfill(t *testing.T) {
	// Predicted outcome (C10): stream drops a Fill for 10 AAPL @ 100.00 ->
	// Reconciliation detects persistent drift in AAPL (+10) and USD (-1000) ->
	// Backfill fetches REST FILL activities, posts the missing Fill via outbox
	// and consumer -> Reconciliation returns to zero drift; invariants clean.
	ordSvc, _, gw, _, relay, cons, l := setupM3Pipeline(t)
	job := reconcile.NewJob(l, gw, nil)

	ord, _, err := ordSvc.CreateOrder(context.Background(), "jun", "c10-key", orders.CreateOrderRequest{
		Symbol: AAPL, Side: ledger.Buy, Qty: decimal.RequireFromString("10"),
	})
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}

	// Drop the Fill from the stream; Broker still executes it and records REST activity.
	gw.DropNextStreamFill()
	if _, err := gw.SimulateFill(ord.BrokerOrderID, decimal.RequireFromString("10"), decimal.RequireFromString("100.00"), decimal.Zero); err != nil {
		t.Fatalf("SimulateFill: %v", err)
	}
	_, _ = relay.FlushOnce(context.Background())
	_, _ = cons.Drain(context.Background())

	// Two consecutive reconciliation runs detect persistent drift in AAPL and USD.
	_, _ = job.Run(context.Background())
	drifts, err := job.Run(context.Background())
	if err != nil {
		t.Fatalf("Run 2: %v", err)
	}
	if len(drifts) != 2 {
		t.Fatalf("drifts = %+v, want 2 (AAPL and USD)", drifts)
	}

	// Backfill recovers the missing Fill from REST FILL activities.
	applied, err := reconcile.BackfillFills(context.Background(), gw, ordSvc, time.Time{})
	if err != nil || applied != 1 {
		t.Fatalf("BackfillFills = (%d, %v), want (1, nil)", applied, err)
	}
	if _, err := relay.FlushOnce(context.Background()); err != nil {
		t.Fatalf("FlushOnce after backfill: %v", err)
	}
	if _, err := cons.Drain(context.Background()); err != nil {
		t.Fatalf("Drain after backfill: %v", err)
	}

	// Drift returns to zero and invariants are clean.
	driftsAfter, err := job.Run(context.Background())
	if err != nil {
		t.Fatalf("Run after backfill: %v", err)
	}
	if len(driftsAfter) != 0 {
		t.Fatalf("drifts after backfill = %+v, want none", driftsAfter)
	}
	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBal(t, l, ledger.CustomerCash("jun"), "-19000")
	assertClean(t, l)
}
