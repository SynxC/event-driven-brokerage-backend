package scenario_test

import (
	"bytes"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/fakebroker"
	"brokerage/internal/ledger"
)

const AAPL ledger.Unit = "AAPL"
const MSFT ledger.Unit = "MSFT"

// runScenario pipes Fake Broker messages through the Alpaca decoder into the
// Ledger, mapping each OrderID to its Customer, and returns the count of
// newly posted Fill entries and non-fill events decoded.
func runScenario(t *testing.T, l *ledger.Ledger, sc fakebroker.Scenario) (postedFills, nonFillEvents int) {
	t.Helper()
	customerByOrder := map[string]string{}
	for _, o := range sc.Orders {
		customerByOrder[o.OrderID] = o.Customer
	}

	out, err := fakebroker.Run(sc)
	if err != nil {
		t.Fatalf("fakebroker.Run: %v", err)
	}

	for i, raw := range out.StreamMessages {
		ev, err := alpaca.DecodeTradeUpdate(raw)
		if err != nil {
			t.Fatalf("DecodeTradeUpdate[%d]: %v", i, err)
		}
		if ev.Fill == nil {
			nonFillEvents++
			continue
		}
		customer := customerByOrder[ev.OrderID]
		res, err := l.PostFill(ev.Fill.ToLedgerFill(customer))
		if err != nil {
			t.Fatalf("PostFill[%d]: %v", i, err)
		}
		if res.Posted {
			postedFills++
		}
	}
	return postedFills, nonFillEvents
}

func newFundedLedger(t *testing.T, customers ...string) *ledger.Ledger {
	t.Helper()
	l := ledger.New(ledger.NewMemoryStore())
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}
	for _, c := range customers {
		if _, err := l.FundCustomer(c, decimal.RequireFromString("20000")); err != nil {
			t.Fatalf("FundCustomer(%s): %v", c, err)
		}
	}
	return l
}

func assertBal(t *testing.T, l *ledger.Ledger, acct ledger.Account, want string) {
	t.Helper()
	got, err := l.Balance(acct)
	if err != nil {
		t.Fatalf("Balance(%v): %v", acct, err)
	}
	if !got.Equal(decimal.RequireFromString(want)) {
		t.Errorf("Balance(%v) = %s, want %s", acct, got, want)
	}
}

func assertClean(t *testing.T, l *ledger.Ledger) {
	t.Helper()
	rep, err := l.CheckInvariants()
	if err != nil {
		t.Fatalf("CheckInvariants: %v", err)
	}
	if !rep.Clean() {
		t.Fatalf("CheckInvariants not clean: %+v", rep)
	}
}

func TestWorkedExampleEndToEndFakeBrokerToDecoderToLedger(t *testing.T) {
	// Predicted outcome: 10 AAPL bought at 100.00 with 0.01 fee leaves jun
	// with -10 AAPL, -18999.99 USD cash; Street USD 98999.99, Street AAPL 10;
	// invariants clean.
	l := newFundedLedger(t, "jun")
	sc := fakebroker.Scenario{
		Orders: []fakebroker.ScenarioOrder{{
			OrderID:       "ord-1",
			ClientOrderID: "jun:idem-1",
			Customer:      "jun",
			Symbol:        AAPL,
			Side:          ledger.Buy,
			OrderQty:      decimal.RequireFromString("10"),
			Executions: []fakebroker.Execution{{
				Qty:   decimal.RequireFromString("10"),
				Price: decimal.RequireFromString("100.00"),
				Fee:   decimal.RequireFromString("0.01"),
			}},
		}},
	}

	posted, nonFills := runScenario(t, l, sc)
	if posted != 1 || nonFills != 0 {
		t.Fatalf("posted=%d, nonFills=%d, want 1, 0", posted, nonFills)
	}

	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBal(t, l, ledger.Street(AAPL), "10")
	assertBal(t, l, ledger.CustomerCash("jun"), "-18999.99")
	assertBal(t, l, ledger.Street(ledger.USD), "98999.99")
	assertClean(t, l)
}

func TestNonFillEventsAreDecodedAndNeverPostedAsFills(t *testing.T) {
	l := newFundedLedger(t, "jun")
	sc := fakebroker.Scenario{
		Orders: []fakebroker.ScenarioOrder{
			{OrderID: "o-cancel", Customer: "jun", Symbol: AAPL, Side: ledger.Buy, OrderQty: decimal.RequireFromString("5"), EmitNew: true, TerminalEvent: alpaca.EventCanceled},
			{OrderID: "o-reject", Customer: "jun", Symbol: AAPL, Side: ledger.Buy, OrderQty: decimal.RequireFromString("5"), TerminalEvent: alpaca.EventRejected},
			{OrderID: "o-expire", Customer: "jun", Symbol: AAPL, Side: ledger.Buy, OrderQty: decimal.RequireFromString("5"), TerminalEvent: alpaca.EventExpired},
		},
	}

	posted, nonFills := runScenario(t, l, sc)
	if posted != 0 || nonFills != 4 {
		t.Fatalf("posted=%d, nonFills=%d, want 0, 4", posted, nonFills)
	}
	assertBal(t, l, ledger.CustomerCash("jun"), "-20000")
	assertClean(t, l)
}

func TestFakeBrokerScenariosAreDeterministic(t *testing.T) {
	sc := fakebroker.Scenario{
		Orders: []fakebroker.ScenarioOrder{{
			OrderID:       "ord-det",
			ClientOrderID: "jun:det",
			Customer:      "jun",
			Symbol:        AAPL,
			Side:          ledger.Buy,
			OrderQty:      decimal.RequireFromString("10"),
			EmitNew:       true,
			Executions: []fakebroker.Execution{
				{Qty: decimal.RequireFromString("4"), Price: decimal.RequireFromString("100.00")},
				{Qty: decimal.RequireFromString("6"), Price: decimal.RequireFromString("101.00"), Fee: decimal.RequireFromString("0.02")},
			},
		}},
	}
	out1, err := fakebroker.Run(sc)
	if err != nil {
		t.Fatalf("Run 1: %v", err)
	}
	out2, err := fakebroker.Run(sc)
	if err != nil {
		t.Fatalf("Run 2: %v", err)
	}
	if len(out1.StreamMessages) != len(out2.StreamMessages) {
		t.Fatalf("len mismatch: %d vs %d", len(out1.StreamMessages), len(out2.StreamMessages))
	}
	for i := range out1.StreamMessages {
		if !bytes.Equal(out1.StreamMessages[i], out2.StreamMessages[i]) {
			t.Errorf("message[%d] differed between runs", i)
		}
	}
}

func TestC1DuplicateFillDeliveredThreeTimesPostsExactlyOnce(t *testing.T) {
	// Predicted outcome (C1): delivering the same Fill 3 times creates exactly
	// 1 Journal Entry; balances stay identical to a single delivery; invariants clean.
	l := newFundedLedger(t, "jun")
	sc := fakebroker.Scenario{
		Orders: []fakebroker.ScenarioOrder{{
			OrderID:  "ord-c1",
			Customer: "jun",
			Symbol:   AAPL,
			Side:     ledger.Buy,
			OrderQty: decimal.RequireFromString("10"),
			Executions: []fakebroker.Execution{{
				Qty:   decimal.RequireFromString("10"),
				Price: decimal.RequireFromString("100.00"),
				Fee:   decimal.RequireFromString("0.01"),
			}},
		}},
		Faults: fakebroker.Faults{
			Duplicate: map[int]int{0: 2}, // 1 original + 2 duplicates = 3 deliveries
		},
	}

	posted, _ := runScenario(t, l, sc)
	if posted != 1 {
		t.Fatalf("posted = %d, want 1", posted)
	}
	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBal(t, l, ledger.CustomerCash("jun"), "-18999.99")
	assertBal(t, l, ledger.Street(ledger.USD), "98999.99")
	assertClean(t, l)
}

func TestC2OutOfOrderFillsConvergeToIdenticalBalances(t *testing.T) {
	// Predicted outcome (C2, Fill half): delivering Fill 2 before Fill 1 produces
	// the exact same final balances as in-order delivery; invariants clean.
	orders := []fakebroker.ScenarioOrder{{
		OrderID:  "ord-c2",
		Customer: "jun",
		Symbol:   AAPL,
		Side:     ledger.Buy,
		OrderQty: decimal.RequireFromString("10"),
		Executions: []fakebroker.Execution{
			{Qty: decimal.RequireFromString("4"), Price: decimal.RequireFromString("100.00")},
			{Qty: decimal.RequireFromString("6"), Price: decimal.RequireFromString("102.00"), Fee: decimal.RequireFromString("0.05")},
		},
	}}

	inOrder := newFundedLedger(t, "jun")
	runScenario(t, inOrder, fakebroker.Scenario{Orders: orders})

	reordered := newFundedLedger(t, "jun")
	runScenario(t, reordered, fakebroker.Scenario{
		Orders: orders,
		Faults: fakebroker.Faults{Order: []int{1, 0}},
	})

	for _, acct := range []ledger.Account{
		ledger.CustomerCash("jun"),
		ledger.CustomerPosition("jun", AAPL),
		ledger.Street(ledger.USD),
		ledger.Street(AAPL),
	} {
		b1, _ := inOrder.Balance(acct)
		b2, _ := reordered.Balance(acct)
		if !b1.Equal(b2) {
			t.Errorf("account %v: in-order=%s, reordered=%s", acct, b1, b2)
		}
	}
	assertClean(t, reordered)
}

func TestC6ThreePartialFillsSumToOrderPositionAndCash(t *testing.T) {
	// Predicted outcome (C6): 3 partial fills (2@100, 3@101, 5@102 + 0.03 fee)
	// total 10 AAPL and 1013.03 USD; fee posted once; invariants clean.
	l := newFundedLedger(t, "jun")
	sc := fakebroker.Scenario{
		Orders: []fakebroker.ScenarioOrder{{
			OrderID:  "ord-c6",
			Customer: "jun",
			Symbol:   AAPL,
			Side:     ledger.Buy,
			OrderQty: decimal.RequireFromString("10"),
			Executions: []fakebroker.Execution{
				{Qty: decimal.RequireFromString("2"), Price: decimal.RequireFromString("100.00")},
				{Qty: decimal.RequireFromString("3"), Price: decimal.RequireFromString("101.00"), Fee: decimal.RequireFromString("0.03")},
				{Qty: decimal.RequireFromString("5"), Price: decimal.RequireFromString("102.00")},
			},
		}},
	}

	posted, _ := runScenario(t, l, sc)
	if posted != 3 {
		t.Fatalf("posted = %d, want 3", posted)
	}
	// Total cash spent: 200 + 303 + 0.03 + 510 = 1013.03
	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBal(t, l, ledger.Street(AAPL), "10")
	assertBal(t, l, ledger.CustomerCash("jun"), "-18986.97")
	assertBal(t, l, ledger.Street(ledger.USD), "98986.97")
	assertClean(t, l)
}

func TestReplayShuffledMultiOrderScenarioProducesIdenticalBalances(t *testing.T) {
	// Predicted outcome (Replay): replaying all Fills from multiple Customers
	// and symbols in a shuffled order into a fresh Ledger produces identical
	// balances to in-order execution; invariants clean.
	orders := []fakebroker.ScenarioOrder{
		{
			OrderID: "ord-r1", Customer: "jun", Symbol: AAPL, Side: ledger.Buy,
			OrderQty: decimal.RequireFromString("10"),
			Executions: []fakebroker.Execution{
				{Qty: decimal.RequireFromString("4"), Price: decimal.RequireFromString("100.00")},
				{Qty: decimal.RequireFromString("6"), Price: decimal.RequireFromString("101.00"), Fee: decimal.RequireFromString("0.01")},
			},
		},
		{
			OrderID: "ord-r2", Customer: "mei", Symbol: MSFT, Side: ledger.Buy,
			OrderQty: decimal.RequireFromString("5"),
			Executions: []fakebroker.Execution{
				{Qty: decimal.RequireFromString("5"), Price: decimal.RequireFromString("400.00"), Fee: decimal.RequireFromString("0.02")},
			},
		},
		{
			OrderID: "ord-r3", Customer: "jun", Symbol: AAPL, Side: ledger.Sell,
			OrderQty: decimal.RequireFromString("3"),
			Executions: []fakebroker.Execution{
				{Qty: decimal.RequireFromString("3"), Price: decimal.RequireFromString("110.00")},
			},
		},
	}

	orig := newFundedLedger(t, "jun", "mei")
	runScenario(t, orig, fakebroker.Scenario{Orders: orders})

	replayed := newFundedLedger(t, "jun", "mei")
	runScenario(t, replayed, fakebroker.Scenario{
		Orders: orders,
		Faults: fakebroker.Faults{Order: []int{3, 1, 2, 0}},
	})

	for _, acct := range []ledger.Account{
		ledger.CustomerCash("jun"),
		ledger.CustomerCash("mei"),
		ledger.CustomerPosition("jun", AAPL),
		ledger.CustomerPosition("mei", MSFT),
		ledger.Street(ledger.USD),
		ledger.Street(AAPL),
		ledger.Street(MSFT),
	} {
		b1, _ := orig.Balance(acct)
		b2, _ := replayed.Balance(acct)
		if !b1.Equal(b2) {
			t.Errorf("account %v: orig=%s, replayed=%s", acct, b1, b2)
		}
	}
	assertClean(t, replayed)
}

func TestDropFaultOmitsFillFromStream(t *testing.T) {
	// Predicted outcome: dropping message 1 leaves only Fill 0 posted;
	// REST activities still contain both fills for C10 backfill.
	l := newFundedLedger(t, "jun")
	sc := fakebroker.Scenario{
		Orders: []fakebroker.ScenarioOrder{{
			OrderID:  "ord-drop",
			Customer: "jun",
			Symbol:   AAPL,
			Side:     ledger.Buy,
			OrderQty: decimal.RequireFromString("10"),
			Executions: []fakebroker.Execution{
				{Qty: decimal.RequireFromString("4"), Price: decimal.RequireFromString("100.00")},
				{Qty: decimal.RequireFromString("6"), Price: decimal.RequireFromString("100.00")},
			},
		}},
		Faults: fakebroker.Faults{Drop: map[int]bool{1: true}},
	}

	posted, _ := runScenario(t, l, sc)
	if posted != 1 {
		t.Fatalf("posted = %d, want 1", posted)
	}
	assertBal(t, l, ledger.CustomerPosition("jun", AAPL), "-4")
	assertClean(t, l)
}
