package ledger_test

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

func TestWorkedExampleABuyOf10AAPLAt100WithA1CentFee(t *testing.T) {
	l := fundedLedger(t)

	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01")); err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	// Before: Customer cash −5,000 and Street USD 100,000.
	assertBalance(t, l, ledger.CustomerCash("jun"), "-3999.99")
	assertBalance(t, l, ledger.Street(ledger.USD), "98999.99")
	assertBalance(t, l, ledger.Street(AAPL), "10")
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertInvariantsClean(t, l)
}

func TestASellWithNoFeePostsTheReverseOfABuyAndNoFeePostings(t *testing.T) {
	store := ledger.NewMemoryStore()
	l := fundedLedgerOn(t, store)
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(buy): %v", err)
	}
	before := countPostings(t, store)

	if _, err := l.PostFill(aaplFill("order-2", ledger.Sell, "4", "110.00", "0")); err != nil {
		t.Fatalf("PostFill(sell): %v", err)
	}

	// After the buy: Customer AAPL −10, Street AAPL 10, Customer cash
	// −4,000 and Street USD 99,000.
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-6")
	assertBalance(t, l, ledger.Street(AAPL), "6")
	assertBalance(t, l, ledger.CustomerCash("jun"), "-4440")
	assertBalance(t, l, ledger.Street(ledger.USD), "99440")
	if added := countPostings(t, store) - before; added != 4 {
		t.Errorf("the sell added %d Postings, want 4", added)
	}
}

func TestASellWithAFeeChargesTheFeeToCustomerCashAgainstStreetUSD(t *testing.T) {
	l := fundedLedger(t)
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(buy): %v", err)
	}

	if _, err := l.PostFill(aaplFill("order-2", ledger.Sell, "4", "110.00", "0.02")); err != nil {
		t.Fatalf("PostFill(sell): %v", err)
	}

	// The Fee moves the same way as on a buy: the Customer is owed 0.02
	// less than the 440 proceeds, and the Broker kept 0.02 of them.
	assertBalance(t, l, ledger.CustomerCash("jun"), "-4439.98")
	assertBalance(t, l, ledger.Street(ledger.USD), "99439.98")
}

func TestFractionalShareQuantitiesPostExactly(t *testing.T) {
	l := fundedLedger(t)

	// 0.1 + 0.2 is the sum floating point gets wrong.
	first := aaplFill("order-1", ledger.Buy, "0.1", "100.00", "0")
	first.OrderQty = decimal.RequireFromString("0.3")
	second := aaplFill("order-1", ledger.Buy, "0.2", "100.00", "0")
	second.CumulativeQty = decimal.RequireFromString("0.3")
	second.OrderQty = decimal.RequireFromString("0.3")
	for _, fill := range []ledger.Fill{first, second} {
		if _, err := l.PostFill(fill); err != nil {
			t.Fatalf("PostFill: %v", err)
		}
	}

	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-0.3")
	assertBalance(t, l, ledger.Street(AAPL), "0.3")
	assertBalance(t, l, ledger.CustomerCash("jun"), "-4970")
	assertBalance(t, l, ledger.Street(ledger.USD), "99970")
}

func TestAllPostingsForOneFillLandInASingleJournalEntry(t *testing.T) {
	store := &countingStore{Store: ledger.NewMemoryStore()}
	l := fundedLedgerOn(t, store)
	store.appends = 0

	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01")); err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	if store.appends != 1 {
		t.Errorf("PostFill appended %d Journal Entries, want 1", store.appends)
	}
}

func TestAZeroFeeAddsNoPostings(t *testing.T) {
	store := ledger.NewMemoryStore()
	l := fundedLedgerOn(t, store)
	before := countPostings(t, store)

	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0")); err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	if added := countPostings(t, store) - before; added != 4 {
		t.Errorf("the Fill added %d Postings, want 4", added)
	}
}

func TestEachCustomerGetsTheirOwnPositionAccountPerSymbolWithNoSetupStep(t *testing.T) {
	l := fundedLedger(t)
	if _, err := l.FundCustomer("mei", decimal.RequireFromString("5000")); err != nil {
		t.Fatalf("FundCustomer(mei): %v", err)
	}

	meiFill := aaplFill("order-2", ledger.Buy, "3", "100.00", "0")
	meiFill.Customer = "mei"
	msftFill := aaplFill("order-3", ledger.Buy, "2", "400.00", "0")
	msftFill.Symbol = "MSFT"
	for _, fill := range []ledger.Fill{
		aaplFill("order-1", ledger.Buy, "10", "100.00", "0"),
		meiFill,
		msftFill,
	} {
		if _, err := l.PostFill(fill); err != nil {
			t.Fatalf("PostFill: %v", err)
		}
	}

	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBalance(t, l, ledger.CustomerPosition("mei", AAPL), "-3")
	assertBalance(t, l, ledger.CustomerPosition("jun", "MSFT"), "-2")
	assertBalance(t, l, ledger.Street(AAPL), "13")
	assertBalance(t, l, ledger.Street("MSFT"), "2")
}

func TestTheInvariantCheckIsCleanAfterEveryFill(t *testing.T) {
	l := fundedLedger(t)

	for _, fill := range []ledger.Fill{
		aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01"),
		aaplFill("order-2", ledger.Buy, "0.5", "101.25", "0"),
		aaplFill("order-3", ledger.Sell, "4", "110.00", "0.02"),
		aaplFill("order-4", ledger.Sell, "6.5", "99.50", "0"),
	} {
		if _, err := l.PostFill(fill); err != nil {
			t.Fatalf("PostFill(%s): %v", fill.OrderID, err)
		}
		assertInvariantsClean(t, l)
	}
}

func TestANegativeFeeIsPostedAsARebateToTheCustomer(t *testing.T) {
	l := fundedLedger(t)

	// A rebate could really happen at the Broker, so it is a fact to
	// record, not a malformed Fill (ADR 0006).
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "-0.01")); err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertBalance(t, l, ledger.CustomerCash("jun"), "-4000.01")
	assertBalance(t, l, ledger.Street(ledger.USD), "99000.01")
	assertInvariantsClean(t, l)
}

func TestAFillWithNoTimeOrExecutionIDIsPosted(t *testing.T) {
	l := fundedLedger(t)
	fill := aaplFill("order-1", ledger.Buy, "10", "100.00", "0")
	fill.OccurredAt = time.Time{}
	fill.ExecutionID = ""

	if _, err := l.PostFill(fill); err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
}

func TestAMalformedFillIsRefusedAndChangesNoBalance(t *testing.T) {
	// Each case breaks one field that the Postings, their Ledger Accounts
	// or the Fill Identity are built from. A Fill with no identity can't be
	// deduplicated, so a redelivery would post it twice.
	cases := map[string]func(fill *ledger.Fill){
		"no order ID":                  func(fill *ledger.Fill) { fill.OrderID = "" },
		"zero cumulative quantity":     func(fill *ledger.Fill) { fill.CumulativeQty = decimal.Zero },
		"negative cumulative quantity": func(fill *ledger.Fill) { fill.CumulativeQty = decimal.RequireFromString("-10") },
		"no side":                      func(fill *ledger.Fill) { fill.Side = "" },
		"unknown side":                 func(fill *ledger.Fill) { fill.Side = "hold" },
		"zero quantity":                func(fill *ledger.Fill) { fill.Quantity = decimal.Zero },
		"negative quantity":            func(fill *ledger.Fill) { fill.Quantity = decimal.RequireFromString("-10") },
		"zero price":                   func(fill *ledger.Fill) { fill.Price = decimal.Zero },
		"negative price":               func(fill *ledger.Fill) { fill.Price = decimal.RequireFromString("-100") },
		"no customer":                  func(fill *ledger.Fill) { fill.Customer = "" },
		"no symbol":                    func(fill *ledger.Fill) { fill.Symbol = "" },
	}
	for name, breakFill := range cases {
		t.Run(name, func(t *testing.T) {
			l := fundedLedger(t)
			fill := aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01")
			breakFill(&fill)

			_, err := l.PostFill(fill)
			if !errors.Is(err, ledger.ErrMalformedFill) {
				t.Fatalf("PostFill = %v, want ErrMalformedFill", err)
			}

			assertBalance(t, l, ledger.CustomerCash("jun"), "-5000")
			assertBalance(t, l, ledger.Street(ledger.USD), "100000")
			assertBalance(t, l, ledger.Street(AAPL), "0")
			assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "0")
		})
	}
}

// fundedLedger returns a Ledger with the Omnibus Account opened with
// 100,000 and the Customer jun funded with 5,000.
func fundedLedger(t *testing.T) *ledger.Ledger {
	t.Helper()
	return fundedLedgerOn(t, ledger.NewMemoryStore())
}

// fundedLedgerOn is fundedLedger on a Store the test keeps hold of.
func fundedLedgerOn(t *testing.T, store ledger.Store) *ledger.Ledger {
	t.Helper()
	l := ledger.New(store)
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}
	if _, err := l.FundCustomer("jun", decimal.RequireFromString("5000")); err != nil {
		t.Fatalf("FundCustomer: %v", err)
	}
	return l
}

// aaplFill is a Fill of AAPL for the Customer jun that fills its whole
// Order in one execution.
func aaplFill(orderID string, side ledger.Side, quantity, price, fee string) ledger.Fill {
	return ledger.Fill{
		Customer:      "jun",
		OrderID:       orderID,
		Symbol:        AAPL,
		Side:          side,
		Quantity:      decimal.RequireFromString(quantity),
		Price:         decimal.RequireFromString(price),
		Fee:           decimal.RequireFromString(fee),
		CumulativeQty: decimal.RequireFromString(quantity),
		OrderQty:      decimal.RequireFromString(quantity),
		ExecutionID:   "exec-" + orderID,
		OccurredAt:    time.Date(2026, 11, 16, 14, 30, 0, 0, time.UTC),
	}
}

func assertInvariantsClean(t *testing.T, l *ledger.Ledger) {
	t.Helper()
	report, err := l.CheckInvariants()
	if err != nil {
		t.Fatalf("CheckInvariants: %v", err)
	}
	if !report.Clean() {
		t.Fatalf("report = %+v, want clean", report)
	}
}

func countPostings(t *testing.T, store ledger.Store) int {
	t.Helper()
	postings, err := store.Postings()
	if err != nil {
		t.Fatalf("Postings: %v", err)
	}
	return len(postings)
}

// countingStore counts the Journal Entries appended to the Store it wraps.
type countingStore struct {
	ledger.Store
	appends int
}

func (s *countingStore) Atomically(fn func(tx ledger.Tx) error) error {
	return s.Store.Atomically(func(tx ledger.Tx) error {
		return fn(countingTx{Tx: tx, store: s})
	})
}

type countingTx struct {
	ledger.Tx
	store *countingStore
}

func (tx countingTx) Append(entry ledger.JournalEntry) (ledger.EntryID, error) {
	tx.store.appends++
	return tx.Tx.Append(entry)
}
