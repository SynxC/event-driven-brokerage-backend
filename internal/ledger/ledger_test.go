package ledger_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

func TestOpeningTheOmnibusAccountPostsStreetUSDAgainstFirmCapital(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())

	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}

	assertBalance(t, l, ledger.Street("USD"), "100000")
	assertBalance(t, l, ledger.FirmCapital(), "-100000")
}

func TestASecondOpeningIsRefusedAndChangesNoBalance(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("first OpenOmnibusAccount: %v", err)
	}

	_, err := l.OpenOmnibusAccount(decimal.RequireFromString("50000"))
	if !errors.Is(err, ledger.ErrOmnibusAccountAlreadyOpen) {
		t.Fatalf("second OpenOmnibusAccount = %v, want ErrOmnibusAccountAlreadyOpen", err)
	}

	assertBalance(t, l, ledger.Street("USD"), "100000")
	assertBalance(t, l, ledger.FirmCapital(), "-100000")
}

func assertBalance(t *testing.T, l *ledger.Ledger, account ledger.Account, want string) {
	t.Helper()
	got, err := l.Balance(account)
	if err != nil {
		t.Fatalf("Balance(%v): %v", account, err)
	}
	if !got.Equal(decimal.RequireFromString(want)) {
		t.Errorf("Balance(%v) = %s, want %s", account, got, want)
	}
}

func TestTheInvariantCheckIsCleanAfterOpening(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}

	report, err := l.CheckInvariants()
	if err != nil {
		t.Fatalf("CheckInvariants: %v", err)
	}
	if !report.Clean() {
		t.Errorf("report = %+v, want clean", report)
	}
}

func TestTheInvariantCheckReportsEveryUnitThatDoesNotSumToZero(t *testing.T) {
	// A real Store refuses unbalanced entries, so a stub hands the Ledger
	// Postings that could only exist if something bypassed the Store.
	l := ledger.New(stubStore{postings: []ledger.Posting{
		posting(ledger.Street(ledger.USD), "100"),
		posting(ledger.FirmCapital(), "-90"),
		posting(ledger.Street(AAPL), "10"),
		posting(ledger.Street(AAPL), "-9"),
		posting(ledger.Street("MSFT"), "5"),
		posting(ledger.Street("MSFT"), "-5"),
	}})

	report, err := l.CheckInvariants()
	if err != nil {
		t.Fatalf("CheckInvariants: %v", err)
	}
	if report.Clean() {
		t.Fatalf("report is clean, want AAPL and USD reported")
	}
	want := []ledger.Unit{AAPL, ledger.USD}
	if !slices.Equal(report.UnbalancedUnits, want) {
		t.Errorf("UnbalancedUnits = %v, want %v", report.UnbalancedUnits, want)
	}
}

func TestTheInvariantCheckPassesOnAStoreFailure(t *testing.T) {
	failure := errors.New("store unavailable")
	l := ledger.New(stubStore{err: failure})

	if _, err := l.CheckInvariants(); !errors.Is(err, failure) {
		t.Fatalf("CheckInvariants = %v, want the Store's error", err)
	}
}

// stubStore hands back fixed Postings, or a fixed error, and saves nothing.
type stubStore struct {
	postings []ledger.Posting
	err      error
}

func (s stubStore) Atomically(func(ledger.Tx) error) error { return s.err }

func (s stubStore) Postings() ([]ledger.Posting, error) {
	return s.postings, s.err
}

func (s stubStore) EntryByID(ledger.EntryID) (ledger.JournalEntry, bool, error) {
	return ledger.JournalEntry{}, false, s.err
}
