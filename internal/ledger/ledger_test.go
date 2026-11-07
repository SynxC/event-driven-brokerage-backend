package ledger_test

import (
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

func TestOpeningTheOmnibusAccountPostsStreetUSDAgainstFirmCapital(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())

	if err := l.OpenOmnibusAccount(decimal.RequireFromString("100000")); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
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
