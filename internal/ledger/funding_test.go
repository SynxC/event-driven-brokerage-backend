package ledger_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

func TestFundingACustomerMovesFirmCapitalToTheirCash(t *testing.T) {
	l := openedLedger(t, "100000")

	if _, err := l.FundCustomer("jun", decimal.RequireFromString("5000")); err != nil {
		t.Fatalf("FundCustomer: %v", err)
	}

	assertBalance(t, l, ledger.FirmCapital(), "-95000")
	assertBalance(t, l, ledger.CustomerCash("jun"), "-5000")
	assertBalance(t, l, ledger.Street(ledger.USD), "100000")
}

func TestEachCustomerGetsTheirOwnCashAccountWithNoSetupStep(t *testing.T) {
	l := openedLedger(t, "100000")

	if _, err := l.FundCustomer("jun", decimal.RequireFromString("5000")); err != nil {
		t.Fatalf("FundCustomer(jun): %v", err)
	}
	if _, err := l.FundCustomer("mei", decimal.RequireFromString("7000")); err != nil {
		t.Fatalf("FundCustomer(mei): %v", err)
	}

	assertBalance(t, l, ledger.CustomerCash("jun"), "-5000")
	assertBalance(t, l, ledger.CustomerCash("mei"), "-7000")
	assertBalance(t, l, ledger.FirmCapital(), "-88000")
}

func TestFundingACustomerTwiceAddsUp(t *testing.T) {
	l := openedLedger(t, "100000")

	for range 2 {
		if _, err := l.FundCustomer("jun", decimal.RequireFromString("5000")); err != nil {
			t.Fatalf("FundCustomer: %v", err)
		}
	}

	assertBalance(t, l, ledger.CustomerCash("jun"), "-10000")
	assertBalance(t, l, ledger.FirmCapital(), "-90000")
}

func TestFundingAnAmountThatIsNotPositiveIsRefusedAndChangesNoBalance(t *testing.T) {
	for _, amount := range []string{"0", "-5000"} {
		t.Run(amount, func(t *testing.T) {
			l := openedLedger(t, "100000")

			_, err := l.FundCustomer("jun", decimal.RequireFromString(amount))
			if !errors.Is(err, ledger.ErrFundingAmountNotPositive) {
				t.Fatalf("FundCustomer = %v, want ErrFundingAmountNotPositive", err)
			}

			assertBalance(t, l, ledger.FirmCapital(), "-100000")
			assertBalance(t, l, ledger.CustomerCash("jun"), "0")
		})
	}
}

func TestFundingMoreThanFirmCapitalHoldsIsRefusedAndChangesNoBalance(t *testing.T) {
	l := openedLedger(t, "100000")

	_, err := l.FundCustomer("jun", decimal.RequireFromString("100000.01"))
	if !errors.Is(err, ledger.ErrInsufficientFirmCapital) {
		t.Fatalf("FundCustomer = %v, want ErrInsufficientFirmCapital", err)
	}

	assertBalance(t, l, ledger.FirmCapital(), "-100000")
	assertBalance(t, l, ledger.CustomerCash("jun"), "0")
}

func TestFundingExactlyTheRemainingFirmCapitalSucceeds(t *testing.T) {
	l := openedLedger(t, "100000")
	if _, err := l.FundCustomer("jun", decimal.RequireFromString("60000")); err != nil {
		t.Fatalf("FundCustomer(jun): %v", err)
	}

	if _, err := l.FundCustomer("mei", decimal.RequireFromString("40000")); err != nil {
		t.Fatalf("FundCustomer(mei): %v", err)
	}

	assertBalance(t, l, ledger.FirmCapital(), "0")
	assertBalance(t, l, ledger.CustomerCash("mei"), "-40000")
}

func TestFundingBeforeTheOmnibusAccountIsOpenIsRefused(t *testing.T) {
	l := ledger.New(ledger.NewMemoryStore())

	_, err := l.FundCustomer("jun", decimal.RequireFromString("5000"))
	if !errors.Is(err, ledger.ErrInsufficientFirmCapital) {
		t.Fatalf("FundCustomer = %v, want ErrInsufficientFirmCapital", err)
	}

	assertBalance(t, l, ledger.CustomerCash("jun"), "0")
}

func TestOfTwoConcurrentFundingsThatTogetherExceedFirmCapitalExactlyOneSucceeds(t *testing.T) {
	// One round can pass by luck when the two calls happen not to overlap,
	// so the race is run many times.
	for range 200 {
		l := openedLedger(t, "100000")

		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, customer := range []string{"jun", "mei"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = l.FundCustomer(customer, decimal.RequireFromString("60000"))
			}()
		}
		close(start)
		wg.Wait()

		succeeded := 0
		for _, err := range errs {
			switch {
			case err == nil:
				succeeded++
			case !errors.Is(err, ledger.ErrInsufficientFirmCapital):
				t.Fatalf("FundCustomer = %v, want nil or ErrInsufficientFirmCapital", err)
			}
		}
		if succeeded != 1 {
			t.Fatalf("%d fundings succeeded, want exactly 1", succeeded)
		}
		assertBalance(t, l, ledger.FirmCapital(), "-40000")
	}
}

func TestTheInvariantCheckIsCleanAfterEveryFunding(t *testing.T) {
	l := openedLedger(t, "100000")

	for _, customer := range []string{"jun", "mei", "jun"} {
		if _, err := l.FundCustomer(customer, decimal.RequireFromString("5000")); err != nil {
			t.Fatalf("FundCustomer(%s): %v", customer, err)
		}

		report, err := l.CheckInvariants()
		if err != nil {
			t.Fatalf("CheckInvariants: %v", err)
		}
		if !report.Clean() {
			t.Fatalf("after funding %s: report = %+v, want clean", customer, report)
		}
	}
}

// openedLedger returns a Ledger on an empty MemoryStore with the Omnibus
// Account opened with amount.
func openedLedger(t *testing.T, amount string) *ledger.Ledger {
	t.Helper()
	l := ledger.New(ledger.NewMemoryStore())
	if _, err := l.OpenOmnibusAccount(decimal.RequireFromString(amount)); err != nil {
		t.Fatalf("OpenOmnibusAccount: %v", err)
	}
	return l
}
