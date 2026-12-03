package ledger_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

func TestOrdinaryFillsReturnNoWarnings(t *testing.T) {
	l := fundedLedger(t)

	for _, fill := range []ledger.Fill{
		aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01"),
		aaplFill("order-2", ledger.Sell, "4", "110.00", "0.02"),
	} {
		warnings, err := l.PostFill(fill)
		if err != nil {
			t.Fatalf("PostFill(%s): %v", fill.OrderID, err)
		}
		assertWarnings(t, warnings.Warnings)
	}
}

func TestAnOverfillIsPostedAndReturnsAWarningNamingTheOrder(t *testing.T) {
	l := fundedLedger(t)
	fill := aaplFill("order-1", ledger.Buy, "1", "100.00", "0")
	fill.CumulativeQty = decimal.RequireFromString("11")
	fill.OrderQty = decimal.RequireFromString("10")

	warnings, err := l.PostFill(fill)
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertWarnings(t, warnings.Warnings, ledger.Warning{Kind: ledger.Overfill, OrderID: "order-1"})
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-1")
	assertBalance(t, l, ledger.CustomerCash("jun"), "-4900")
}

func TestAFillThatExactlyCompletesItsOrderIsNotAnOverfill(t *testing.T) {
	l := fundedLedger(t)
	fill := aaplFill("order-1", ledger.Buy, "1", "100.00", "0")
	fill.CumulativeQty = decimal.RequireFromString("10")
	fill.OrderQty = decimal.RequireFromString("10")

	warnings, err := l.PostFill(fill)
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertWarnings(t, warnings.Warnings)
}

func TestASellOfMoreSharesThanHeldIsPostedAndReturnsANegativePositionWarning(t *testing.T) {
	l := fundedLedger(t)
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(buy): %v", err)
	}

	warnings, err := l.PostFill(aaplFill("order-2", ledger.Sell, "11", "100.00", "0"))
	if err != nil {
		t.Fatalf("PostFill(sell): %v", err)
	}

	assertWarnings(t, warnings.Warnings, ledger.Warning{Kind: ledger.NegativePosition, Customer: "jun", Symbol: AAPL})
	// Holding shares is a balance below zero, so one share short is +1.
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "1")
	assertBalance(t, l, ledger.Street(AAPL), "-1")
}

func TestASellOfEveryShareHeldReturnsNoWarning(t *testing.T) {
	l := fundedLedger(t)
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(buy): %v", err)
	}

	warnings, err := l.PostFill(aaplFill("order-2", ledger.Sell, "10", "100.00", "0"))
	if err != nil {
		t.Fatalf("PostFill(sell): %v", err)
	}

	assertWarnings(t, warnings.Warnings)
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "0")
}

func TestABuyThatCostsMoreThanTheCustomersCashIsPostedAndReturnsAnOverdrawnCashWarning(t *testing.T) {
	l := fundedLedger(t)

	// jun holds 5,000 and this buy costs 5,100.
	warnings, err := l.PostFill(aaplFill("order-1", ledger.Buy, "51", "100.00", "0"))
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertWarnings(t, warnings.Warnings, ledger.Warning{Kind: ledger.OverdrawnCash, Customer: "jun"})
	// Holding cash is a balance below zero, so 100 overdrawn is +100.
	assertBalance(t, l, ledger.CustomerCash("jun"), "100")
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-51")
}

func TestABuyThatSpendsExactlyTheCustomersCashReturnsNoWarning(t *testing.T) {
	l := fundedLedger(t)

	warnings, err := l.PostFill(aaplFill("order-1", ledger.Buy, "50", "100.00", "0"))
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertWarnings(t, warnings.Warnings)
	assertBalance(t, l, ledger.CustomerCash("jun"), "0")
}

func TestAFeeAloneCanOverdrawTheCustomersCash(t *testing.T) {
	l := fundedLedger(t)

	// The buy spends exactly 5,000, so only the Fee takes cash past zero.
	warnings, err := l.PostFill(aaplFill("order-1", ledger.Buy, "50", "100.00", "0.01"))
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertWarnings(t, warnings.Warnings, ledger.Warning{Kind: ledger.OverdrawnCash, Customer: "jun"})
	assertBalance(t, l, ledger.CustomerCash("jun"), "0.01")
}

func TestANegativeFeeIsPostedAndReturnsAWarningNamingTheOrder(t *testing.T) {
	l := fundedLedger(t)

	warnings, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "-0.01"))
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertWarnings(t, warnings.Warnings, ledger.Warning{Kind: ledger.NegativeFee, OrderID: "order-1"})
	assertBalance(t, l, ledger.CustomerCash("jun"), "-4000.01")
}

func TestOneFillCanReturnSeveralWarnings(t *testing.T) {
	l := fundedLedger(t)

	// jun holds no AAPL, the Order was for 10 and the Broker pays a rebate.
	fill := aaplFill("order-1", ledger.Sell, "1", "100.00", "-0.01")
	fill.CumulativeQty = decimal.RequireFromString("11")
	fill.OrderQty = decimal.RequireFromString("10")

	warnings, err := l.PostFill(fill)
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	assertWarnings(t, warnings.Warnings,
		ledger.Warning{Kind: ledger.Overfill, OrderID: "order-1"},
		ledger.Warning{Kind: ledger.NegativePosition, Customer: "jun", Symbol: AAPL},
		ledger.Warning{Kind: ledger.NegativeFee, OrderID: "order-1"},
	)
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "1")
}

func TestAWarningIsOnlyAboutTheCustomerAndSymbolOfTheFill(t *testing.T) {
	l := fundedLedger(t)
	if _, err := l.FundCustomer("mei", decimal.RequireFromString("5000")); err != nil {
		t.Fatalf("FundCustomer(mei): %v", err)
	}
	// Leave jun overdrawn and short of AAPL.
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "51", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(jun buy): %v", err)
	}
	if _, err := l.PostFill(aaplFill("order-2", ledger.Sell, "52", "1.00", "0")); err != nil {
		t.Fatalf("PostFill(jun sell): %v", err)
	}

	meiFill := aaplFill("order-3", ledger.Buy, "10", "100.00", "0")
	meiFill.Customer = "mei"
	warnings, err := l.PostFill(meiFill)
	if err != nil {
		t.Fatalf("PostFill(mei): %v", err)
	}

	assertWarnings(t, warnings.Warnings)
}

func TestARefusedFillReturnsNoWarnings(t *testing.T) {
	l := fundedLedger(t)

	// Everything about this Fill would warn, but it has no Side, so it is
	// refused and nothing was posted to warn about.
	fill := aaplFill("order-1", ledger.Sell, "1", "100.00", "-0.01")
	fill.CumulativeQty = decimal.RequireFromString("11")
	fill.OrderQty = decimal.RequireFromString("10")
	fill.Side = ""

	warnings, err := l.PostFill(fill)
	if !errors.Is(err, ledger.ErrMalformedFill) {
		t.Fatalf("PostFill = %v, want ErrMalformedFill", err)
	}
	assertWarnings(t, warnings.Warnings)
}

func TestTheInvariantCheckReportsANegativePositionWhileEveryUnitStillSumsToZero(t *testing.T) {
	l := fundedLedger(t)
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(buy): %v", err)
	}
	if _, err := l.PostFill(aaplFill("order-2", ledger.Sell, "11", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(sell): %v", err)
	}

	report := checkInvariants(t, l)

	assertAccounts(t, "NegativePositions", report.NegativePositions, ledger.CustomerPosition("jun", AAPL))
	assertAccounts(t, "OverdrawnCash", report.OverdrawnCash)
	if len(report.UnbalancedUnits) != 0 {
		t.Errorf("UnbalancedUnits = %v, want none", report.UnbalancedUnits)
	}
	if report.Clean() {
		t.Error("Clean() = true with a negative position")
	}
}

func TestTheInvariantCheckReportsOverdrawnCashWhileEveryUnitStillSumsToZero(t *testing.T) {
	l := fundedLedger(t)
	// jun holds 5,000 and this buy costs 5,100.
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "51", "100.00", "0")); err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	report := checkInvariants(t, l)

	assertAccounts(t, "OverdrawnCash", report.OverdrawnCash, ledger.CustomerCash("jun"))
	assertAccounts(t, "NegativePositions", report.NegativePositions)
	if len(report.UnbalancedUnits) != 0 {
		t.Errorf("UnbalancedUnits = %v, want none", report.UnbalancedUnits)
	}
	if report.Clean() {
		t.Error("Clean() = true with overdrawn cash")
	}
}

func TestTheInvariantCheckIsCleanWhenACustomerHoldsExactlyNothing(t *testing.T) {
	l := fundedLedger(t)
	// Spend exactly the 5,000, then sell every share at a loss, so the
	// position is zero and the cash never went past zero.
	for _, fill := range []ledger.Fill{
		aaplFill("order-1", ledger.Buy, "50", "100.00", "0"),
		aaplFill("order-2", ledger.Sell, "50", "90.00", "0"),
	} {
		if _, err := l.PostFill(fill); err != nil {
			t.Fatalf("PostFill(%s): %v", fill.OrderID, err)
		}
		assertInvariantsClean(t, l)
	}
}

func TestTheInvariantCheckStopsReportingAPositionOnceItIsNoLongerNegative(t *testing.T) {
	l := fundedLedger(t)
	if _, err := l.PostFill(aaplFill("order-1", ledger.Sell, "1", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(sell): %v", err)
	}
	assertAccounts(t, "NegativePositions", checkInvariants(t, l).NegativePositions, ledger.CustomerPosition("jun", AAPL))

	// The check reports the Ledger as it stands, not what once happened.
	if _, err := l.PostFill(aaplFill("order-2", ledger.Buy, "1", "100.00", "0")); err != nil {
		t.Fatalf("PostFill(buy): %v", err)
	}
	assertInvariantsClean(t, l)
}

func TestTheInvariantCheckReportsEveryFindingSortedByCustomerThenUnit(t *testing.T) {
	l := fundedLedger(t)
	meiSell := aaplFill("order-1", ledger.Sell, "1", "100.00", "0")
	meiSell.Customer = "mei"
	junMSFT := aaplFill("order-2", ledger.Sell, "1", "400.00", "0")
	junMSFT.Symbol = "MSFT"
	// mei was never funded, so this buy overdraws mei's cash; it costs
	// more than mei's sell brought in.
	meiBuy := aaplFill("order-4", ledger.Buy, "1", "500.00", "0")
	meiBuy.Customer = "mei"
	meiBuy.Symbol = "MSFT"
	// jun's sells brought in 500, so 5,500 is all of jun's cash and this
	// buy costs 5,600.
	junBuy := aaplFill("order-5", ledger.Buy, "56", "100.00", "0")
	junBuy.Symbol = "TSLA"
	for _, fill := range []ledger.Fill{
		meiSell,
		junMSFT,
		aaplFill("order-3", ledger.Sell, "1", "100.00", "0"),
		meiBuy,
		junBuy,
	} {
		if _, err := l.PostFill(fill); err != nil {
			t.Fatalf("PostFill(%s): %v", fill.OrderID, err)
		}
	}

	report := checkInvariants(t, l)

	assertAccounts(t, "NegativePositions", report.NegativePositions,
		ledger.CustomerPosition("jun", AAPL),
		ledger.CustomerPosition("jun", "MSFT"),
		ledger.CustomerPosition("mei", AAPL),
	)
	assertAccounts(t, "OverdrawnCash", report.OverdrawnCash,
		ledger.CustomerCash("jun"),
		ledger.CustomerCash("mei"),
	)
}

func checkInvariants(t *testing.T, l *ledger.Ledger) ledger.InvariantReport {
	t.Helper()
	report, err := l.CheckInvariants()
	if err != nil {
		t.Fatalf("CheckInvariants: %v", err)
	}
	return report
}

// assertAccounts checks that got holds exactly the wanted accounts, in
// that order.
func assertAccounts(t *testing.T, field string, got []ledger.Account, want ...ledger.Account) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %+v, want %+v", field, got, want)
	}
}

// assertWarnings checks that got holds exactly the wanted warnings, in any
// order.
func assertWarnings(t *testing.T, got []ledger.Warning, want ...ledger.Warning) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("warnings = %+v, want %+v", got, want)
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Fatalf("warnings = %+v, want %+v", got, want)
		}
	}
}
