package ledger_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

func TestReversingAJournalEntryRestoresEveryAffectedBalance(t *testing.T) {
	l := fundedLedger(t)
	res, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01"))
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	rev, err := l.Reverse(res.EntryID)
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}
	assertWarnings(t, rev.Warnings)

	assertBalance(t, l, ledger.CustomerCash("jun"), "-5000")
	assertBalance(t, l, ledger.Street(ledger.USD), "100000")
	assertBalance(t, l, ledger.Street(AAPL), "0")
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "0")
	assertInvariantsClean(t, l)
}

func TestTheReversingEntryReferencesTheEntryItReversesAndOriginalIsUnchanged(t *testing.T) {
	l := fundedLedger(t)
	res, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01"))
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	origBefore, ok, err := l.Entry(res.EntryID)
	if err != nil || !ok {
		t.Fatalf("Entry(orig) before = (%v, %v), want found", ok, err)
	}

	rev, err := l.Reverse(res.EntryID)
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	revEntry, ok, err := l.Entry(rev.EntryID)
	if err != nil || !ok {
		t.Fatalf("Entry(rev) = (%v, %v), want found", ok, err)
	}
	if revEntry.Reverses != res.EntryID {
		t.Errorf("revEntry.Reverses = %q, want %q", revEntry.Reverses, res.EntryID)
	}
	if len(revEntry.Postings) != len(origBefore.Postings) {
		t.Fatalf("len(revEntry.Postings) = %d, want %d", len(revEntry.Postings), len(origBefore.Postings))
	}
	for i := range origBefore.Postings {
		if revEntry.Postings[i].Account != origBefore.Postings[i].Account {
			t.Errorf("posting[%d].Account = %v, want %v", i, revEntry.Postings[i].Account, origBefore.Postings[i].Account)
		}
		if !revEntry.Postings[i].Amount.Equal(origBefore.Postings[i].Amount.Neg()) {
			t.Errorf("posting[%d].Amount = %s, want %s", i, revEntry.Postings[i].Amount, origBefore.Postings[i].Amount.Neg())
		}
	}

	origAfter, ok, err := l.Entry(res.EntryID)
	if err != nil || !ok {
		t.Fatalf("Entry(orig) after = (%v, %v), want found", ok, err)
	}
	if len(origAfter.Postings) != len(origBefore.Postings) {
		t.Fatalf("original Postings length changed: %d vs %d", len(origAfter.Postings), len(origBefore.Postings))
	}
	for i := range origBefore.Postings {
		if origAfter.Postings[i].Account != origBefore.Postings[i].Account || !origAfter.Postings[i].Amount.Equal(origBefore.Postings[i].Amount) {
			t.Errorf("original posting[%d] changed: got %+v, want %+v", i, origAfter.Postings[i], origBefore.Postings[i])
		}
	}
}

func TestReversingTheSameEntryTwiceIsRefusedAndChangesNoBalance(t *testing.T) {
	l := fundedLedger(t)
	res, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01"))
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	if _, err := l.Reverse(res.EntryID); err != nil {
		t.Fatalf("first Reverse: %v", err)
	}

	_, err = l.Reverse(res.EntryID)
	if !errors.Is(err, ledger.ErrAlreadyReversed) {
		t.Fatalf("second Reverse = %v, want ErrAlreadyReversed", err)
	}

	assertBalance(t, l, ledger.CustomerCash("jun"), "-5000")
	assertBalance(t, l, ledger.Street(ledger.USD), "100000")
	assertBalance(t, l, ledger.Street(AAPL), "0")
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "0")
	assertInvariantsClean(t, l)
}

func TestReversingAnUnknownEntryIsRefused(t *testing.T) {
	l := fundedLedger(t)

	_, err := l.Reverse(ledger.EntryID("99999"))
	if !errors.Is(err, ledger.ErrEntryNotFound) {
		t.Fatalf("Reverse(unknown) = %v, want ErrEntryNotFound", err)
	}
}

func TestReversingTheOpeningEntryAfterACustomerIsFundedIsRefused(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())
	openID, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000"))
	if err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}
	if _, err := l.FundCustomer("jun", decimal.RequireFromString("5000")); err != nil {
		t.Fatalf("FundCustomer: %v", err)
	}

	_, err = l.Reverse(openID)
	if !errors.Is(err, ledger.ErrInsufficientFirmCapital) {
		t.Fatalf("Reverse(opening) = %v, want ErrInsufficientFirmCapital", err)
	}

	assertBalance(t, l, ledger.FirmCapital(), "-95000")
	assertBalance(t, l, ledger.Street(ledger.USD), "100000")
	assertBalance(t, l, ledger.CustomerCash("jun"), "-5000")
}

func TestReversingTheOpeningEntryAllowsReopeningAndStillRefusesASecondLiveOpening(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())
	openID, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000"))
	if err != nil {
		t.Fatalf("first OpenOmnibusAccount: %v", err)
	}

	rev, err := l.Reverse(openID)
	if err != nil {
		t.Fatalf("Reverse(opening): %v", err)
	}
	assertWarnings(t, rev.Warnings)
	assertBalance(t, l, ledger.Street(ledger.USD), "0")
	assertBalance(t, l, ledger.FirmCapital(), "0")
	assertInvariantsClean(t, l)

	// Re-open with a different starting amount.
	openID2, err := l.OpenOmnibusAccount(decimal.RequireFromString("250000"))
	if err != nil {
		t.Fatalf("re-OpenOmnibusAccount: %v", err)
	}
	if openID2 == openID {
		t.Errorf("second opening reused EntryID %q", openID)
	}
	assertBalance(t, l, ledger.Street(ledger.USD), "250000")
	assertBalance(t, l, ledger.FirmCapital(), "-250000")
	assertInvariantsClean(t, l)

	// A second opening while one is live is still refused.
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("50000")); !errors.Is(err, ledger.ErrOmnibusAccountAlreadyOpen) {
		t.Fatalf("second live OpenOmnibusAccount = %v, want ErrOmnibusAccountAlreadyOpen", err)
	}
	assertBalance(t, l, ledger.Street(ledger.USD), "250000")
	assertBalance(t, l, ledger.FirmCapital(), "-250000")
}

func TestReversingCustomerFundingAfterCashIsSpentPostsAndReturnsOverdrawnCashWarning(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}
	fundID, err := l.FundCustomer("jun", decimal.RequireFromString("5000"))
	if err != nil {
		t.Fatalf("FundCustomer: %v", err)
	}
	// jun spends 1,000 buying 10 AAPL.
	if _, err := l.PostFill(aaplFill("order-1", ledger.Buy, "10", "100.00", "0")); err != nil {
		t.Fatalf("PostFill: %v", err)
	}

	rev, err := l.Reverse(fundID)
	if err != nil {
		t.Fatalf("Reverse(funding): %v", err)
	}

	assertWarnings(t, rev.Warnings, ledger.Warning{Kind: ledger.OverdrawnCash, Customer: "jun"})
	assertBalance(t, l, ledger.CustomerCash("jun"), "1000")
	assertBalance(t, l, ledger.FirmCapital(), "-100000")
}

func TestConcurrentFundingAndOpeningReversalNeverTakeFirmCapitalAboveZero(t *testing.T) {
	for range 200 {
		l := ledger.New(ledger.NewMemoryStore())
		openID, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000"))
		if err != nil {
			t.Fatalf("OpenOmnibusAccount: %v", err)
		}

		start := make(chan struct{})
		var fundErr, revErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, fundErr = l.FundCustomer("jun", decimal.RequireFromString("5000"))
		}()
		go func() {
			defer wg.Done()
			<-start
			_, revErr = l.Reverse(openID)
		}()
		close(start)
		wg.Wait()

		// Exactly one of the two must succeed; both succeeding would take Firm Capital to +5000.
		if fundErr == nil && revErr == nil {
			t.Fatalf("both FundCustomer and Reverse(opening) succeeded")
		}
		if fundErr != nil && revErr != nil {
			t.Fatalf("both failed: fundErr=%v, revErr=%v", fundErr, revErr)
		}
		fc, err := l.Balance(ledger.FirmCapital())
		if err != nil {
			t.Fatalf("Balance(FirmCapital): %v", err)
		}
		if fc.IsPositive() {
			t.Fatalf("FirmCapital = %s, want <= 0", fc)
		}
	}
}
