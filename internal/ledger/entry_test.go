package ledger_test

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

const AAPL ledger.Unit = "AAPL"

// posting builds a Posting from a decimal written as text, so test amounts
// stay exact.
func posting(account ledger.Account, amount string) ledger.Posting {
	return ledger.Posting{Account: account, Amount: decimal.RequireFromString(amount)}
}

func TestZeroSumCheck(t *testing.T) {
	tests := []struct {
		name     string
		postings []ledger.Posting
		// wantErr is the exact error expected, if any.
		wantErr error
		// wantUnit is the Unit a UnitSumNotZeroError must name, if any.
		wantUnit ledger.Unit
	}{
		{
			name: "balanced entry in one Unit passes",
			postings: []ledger.Posting{
				posting(ledger.Street(ledger.USD), "100000"),
				posting(ledger.FirmCapital(), "-100000"),
			},
		},
		{
			name: "balanced entry in two Units passes",
			postings: []ledger.Posting{
				posting(ledger.Street(ledger.USD), "-1500"),
				posting(ledger.FirmCapital(), "1500"),
				posting(ledger.Street(AAPL), "10"),
				posting(ledger.Street(AAPL), "-10"),
			},
		},
		{
			name: "fractional amounts balance exactly",
			postings: []ledger.Posting{
				posting(ledger.Street(ledger.USD), "0.1"),
				posting(ledger.Street(ledger.USD), "0.2"),
				posting(ledger.FirmCapital(), "-0.3"),
			},
		},
		{
			name:     "no Postings is refused",
			postings: nil,
			wantErr:  ledger.ErrTooFewPostings,
		},
		{
			name: "one Posting is refused",
			postings: []ledger.Posting{
				posting(ledger.Street(ledger.USD), "100"),
			},
			wantErr: ledger.ErrTooFewPostings,
		},
		{
			name: "unbalanced USD is refused and named",
			postings: []ledger.Posting{
				posting(ledger.Street(ledger.USD), "100"),
				posting(ledger.FirmCapital(), "-90"),
			},
			wantUnit: ledger.USD,
		},
		{
			name: "balanced USD with unbalanced AAPL names AAPL",
			postings: []ledger.Posting{
				posting(ledger.Street(ledger.USD), "-1500"),
				posting(ledger.FirmCapital(), "1500"),
				posting(ledger.Street(AAPL), "10"),
				posting(ledger.Street(AAPL), "-9"),
			},
			wantUnit: AAPL,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ledger.ZeroSumCheck(ledger.JournalEntry{Postings: tt.postings})

			switch {
			case tt.wantUnit != "":
				var notZero *ledger.UnitSumNotZeroError
				if !errors.As(err, &notZero) {
					t.Fatalf("ZeroSumCheck = %v, want UnitSumNotZeroError", err)
				}
				if notZero.Unit != tt.wantUnit {
					t.Errorf("error names Unit %s, want %s", notZero.Unit, tt.wantUnit)
				}
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ZeroSumCheck = %v, want %v", err, tt.wantErr)
				}
			default:
				if err != nil {
					t.Fatalf("ZeroSumCheck = %v, want no error", err)
				}
			}
		})
	}
}
