package scenario_test

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/consumer"
	"brokerage/internal/events"
	"brokerage/internal/fakebroker"
	"brokerage/internal/ledger"
	"brokerage/internal/orders"
	"brokerage/internal/outbox"
)

func setupM3Pipeline(t *testing.T) (*orders.Service, *orders.MemoryStore, *fakebroker.Gateway, *events.MemoryBroker, *outbox.Relay, *consumer.LedgerConsumer, *ledger.Ledger) {
	t.Helper()
	l := newFundedLedger(t, "jun", "mei")
	ordStore := orders.NewMemoryStore()
	gw := fakebroker.NewGateway(decimal.RequireFromString("100000"))
	ordSvc := orders.NewService(ordStore, gw, orders.DefaultConfig())
	bus := events.NewMemoryBroker(4)
	relay := outbox.NewRelay(ordStore, bus, nil)
	cons := consumer.NewLedgerConsumer("ledger-group", bus, l, nil)

	// Wire Fake Broker trade_updates stream -> decoder -> Order Service outbox.
	gw.OnStreamMessage(func(raw []byte) {
		ev, err := alpaca.DecodeTradeUpdate(raw)
		if err != nil {
			t.Errorf("DecodeTradeUpdate: %v", err)
			return
		}
		if _, err := ordSvc.ApplyBrokerEvent(context.Background(), ev); err != nil {
			t.Errorf("ApplyBrokerEvent: %v", err)
		}
	})

	return ordSvc, ordStore, gw, bus, relay, cons, l
}

func TestC3ConsumerCrashAfterDBCommitBeforeOffsetCommitNoDoubleCount(t *testing.T) {
	// Predicted outcome (C3): killing the ledger consumer after Ledger.PostFill
	// commits and before Kafka offset commit causes redelivery on restart; Fill
	// Identity deduplicates the redelivered Fill; lag drains to 0; invariants clean.
	ordSvc, _, gw, _, relay, cons, l := setupM3Pipeline(t)

	ord, _, err := ordSvc.CreateOrder(context.Background(), "jun", "c3-key", orders.CreateOrderRequest{
		Symbol: AAPL, Side: ledger.Buy, Qty: decimal.RequireFromString("10"),
	})
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if _, err := gw.SimulateFill(ord.BrokerOrderID, decimal.RequireFromString("10"), decimal.RequireFromString("100.00"), decimal.RequireFromString("0.01")); err != nil {
		t.Fatalf("SimulateFill: %v", err)
	}
	if _, err := relay.FlushOnce(context.Background()); err != nil {
		t.Fatalf("FlushOnce: %v", err)
	}

	// Arm crash before offset commit on the Fill event.
	cons.CrashBeforeCommitOnce = true
	_, err = cons.Drain(context.Background())
	if !errors.Is(err, consumer.ErrSimulatedCrash) {
		t.Fatalf("Drain = %v, want ErrSimulatedCrash", err)
	}
	if cons.Lag() == 0 {
		t.Fatalf("expected non-zero lag right after crash before offset commit")
	}

	// Restart consumer and drain: redelivered Fill must be deduplicated.
	if _, err := cons.Drain(context.Background()); err != nil {
		t.Fatalf("Drain after restart: %v", err)
	}
	if cons.Lag() != 0 {
		t.Fatalf("Lag after recovery = %d, want 0", cons.Lag())
	}

	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBal(t, l, ledger.CustomerCash("jun"), "-18999.99")
	assertBal(t, l, ledger.Street(ledger.USD), "98999.99")
	assertClean(t, l)
}

func TestC4OutboxRelayCrashBeforeAndAfterPublishNoLossOrDoubleCount(t *testing.T) {
	// Predicted outcome (C4): killing the relay after publish (before marking
	// published_at) causes re-publish on restart; consumer deduplicates by Fill
	// Identity; zero events lost, exact balances, invariants clean.
	ordSvc, ordStore, gw, _, relay, cons, l := setupM3Pipeline(t)

	ord, _, err := ordSvc.CreateOrder(context.Background(), "jun", "c4-key", orders.CreateOrderRequest{
		Symbol: AAPL, Side: ledger.Buy, Qty: decimal.RequireFromString("10"),
	})
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if _, err := gw.SimulateFill(ord.BrokerOrderID, decimal.RequireFromString("10"), decimal.RequireFromString("100.00"), decimal.Zero); err != nil {
		t.Fatalf("SimulateFill: %v", err)
	}

	// Simulate relay crash right after publishing the first row.
	relay.CrashAfterPublishOnce = true
	_, err = relay.FlushOnce(context.Background())
	if !errors.Is(err, outbox.ErrSimulatedCrash) {
		t.Fatalf("FlushOnce = %v, want ErrSimulatedCrash", err)
	}

	// Restart relay: unpublished rows (including the crashed one) are published cleanly.
	if _, err := relay.FlushOnce(context.Background()); err != nil {
		t.Fatalf("FlushOnce after restart: %v", err)
	}
	rem, _ := ordStore.UnpublishedOutbox(10)
	if len(rem) != 0 {
		t.Fatalf("remaining unpublished rows = %d, want 0", len(rem))
	}

	if _, err := cons.Drain(context.Background()); err != nil {
		t.Fatalf("Drain: %v", err)
	}
	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBal(t, l, ledger.CustomerCash("jun"), "-19000")
	assertClean(t, l)
}

func TestC7KafkaOutageOrdersCommitAndRelayRecoversWithoutLoss(t *testing.T) {
	// Predicted outcome (C7): while Kafka is down, orders still commit with
	// outbox rows; relay fails gracefully without marking published; once Kafka
	// returns, relay publishes everything and ledger reaches exact balances.
	ordSvc, ordStore, gw, bus, relay, cons, l := setupM3Pipeline(t)

	bus.SetUnavailable(true)

	ord, _, err := ordSvc.CreateOrder(context.Background(), "jun", "c7-key", orders.CreateOrderRequest{
		Symbol: AAPL, Side: ledger.Buy, Qty: decimal.RequireFromString("5"),
	})
	if err != nil {
		t.Fatalf("CreateOrder during Kafka outage: %v", err)
	}
	if _, err := gw.SimulateFill(ord.BrokerOrderID, decimal.RequireFromString("5"), decimal.RequireFromString("100.00"), decimal.Zero); err != nil {
		t.Fatalf("SimulateFill during Kafka outage: %v", err)
	}

	// Relay attempt while Kafka is down returns ErrBrokerUnavailable and preserves outbox rows.
	if _, err := relay.FlushOnce(context.Background()); !errors.Is(err, events.ErrBrokerUnavailable) {
		t.Fatalf("FlushOnce during outage = %v, want ErrBrokerUnavailable", err)
	}
	pending, _ := ordStore.UnpublishedOutbox(10)
	if len(pending) != 2 {
		t.Fatalf("pending outbox rows = %d, want 2", len(pending))
	}

	// Kafka recovers.
	bus.SetUnavailable(false)
	if _, err := relay.FlushOnce(context.Background()); err != nil {
		t.Fatalf("FlushOnce after recovery: %v", err)
	}
	if _, err := cons.Drain(context.Background()); err != nil {
		t.Fatalf("Drain after recovery: %v", err)
	}

	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-5")
	assertBal(t, l, ledger.CustomerCash("jun"), "-19500")
	assertClean(t, l)
}

func TestC9ConsumerGroupResetAndReplayYieldsIdenticalBalances(t *testing.T) {
	// Predicted outcome (C9): resetting the consumer group offset to 0 and
	// replaying all events into the same Ledger (and into a fresh Ledger) yields
	// identical balances with zero double-counting; invariants clean.
	ordSvc, _, gw, bus, relay, cons, l := setupM3Pipeline(t)

	ord1, _, _ := ordSvc.CreateOrder(context.Background(), "jun", "c9-1", orders.CreateOrderRequest{
		Symbol: AAPL, Side: ledger.Buy, Qty: decimal.RequireFromString("10"),
	})
	ord2, _, _ := ordSvc.CreateOrder(context.Background(), "mei", "c9-2", orders.CreateOrderRequest{
		Symbol: MSFT, Side: ledger.Buy, Qty: decimal.RequireFromString("4"),
	})
	_, _ = gw.SimulateFill(ord1.BrokerOrderID, decimal.RequireFromString("4"), decimal.RequireFromString("100.00"), decimal.Zero)
	_, _ = gw.SimulateFill(ord1.BrokerOrderID, decimal.RequireFromString("6"), decimal.RequireFromString("101.00"), decimal.RequireFromString("0.01"))
	_, _ = gw.SimulateFill(ord2.BrokerOrderID, decimal.RequireFromString("4"), decimal.RequireFromString("400.00"), decimal.Zero)

	if _, err := relay.FlushOnce(context.Background()); err != nil {
		t.Fatalf("FlushOnce: %v", err)
	}
	if _, err := cons.Drain(context.Background()); err != nil {
		t.Fatalf("initial Drain: %v", err)
	}

	// Reset group and replay into the same Ledger -> idempotent, zero balance drift.
	bus.ResetGroup("ledger-group")
	if _, err := cons.Drain(context.Background()); err != nil {
		t.Fatalf("replay Drain: %v", err)
	}
	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBal(t, l, ledger.CustomerPosition("mei", MSFT), "-4")
	assertBal(t, l, ledger.CustomerCash("jun"), "-18993.99")
	assertBal(t, l, ledger.CustomerCash("mei"), "-18400")
	assertClean(t, l)

	// Replay the same log into a brand-new Ledger -> identical balances.
	fresh := newFundedLedger(t, "jun", "mei")
	freshCons := consumer.NewLedgerConsumer("replay-fresh-group", bus, fresh, nil)
	if _, err := freshCons.Drain(context.Background()); err != nil {
		t.Fatalf("fresh replay Drain: %v", err)
	}
	for _, acct := range []ledger.Account{
		ledger.CustomerCash("jun"),
		ledger.CustomerCash("mei"),
		ledger.CustomerPosition("jun", AAPL),
		ledger.CustomerPosition("mei", MSFT),
		ledger.Street(ledger.USD),
		ledger.Street(AAPL),
		ledger.Street(MSFT),
	} {
		b1, _ := l.Balance(acct)
		b2, _ := fresh.Balance(acct)
		if !b1.Equal(b2) {
			t.Errorf("account %v: orig=%s, freshReplay=%s", acct, b1, b2)
		}
	}
	assertClean(t, fresh)
}
