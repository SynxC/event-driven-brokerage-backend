package ledger

import (
	"errors"
	"slices"

	"github.com/shopspring/decimal"
)

type Ledger struct {
	store Store
}

func New(store Store) *Ledger {
	return &Ledger{store: store}
}

// ErrOmnibusAccountAlreadyOpen is returned when trying to open
// the Omnibus Account more than once.
var ErrOmnibusAccountAlreadyOpen = errors.New("ledger: omnibus account already open")

// OpenOmnibusAccount posts the opening Journal Entry: Street USD +amount
// against Firm Capital −amount.
func (l *Ledger) OpenOmnibusAccount(amount decimal.Decimal) error {
	entry := JournalEntry{
		Key: OpeningKey(),
		Postings: []Posting{
			{Account: Street(USD), Amount: amount},
			{Account: FirmCapital(), Amount: amount.Neg()},
		},
	}
	err := l.store.Append(entry)
	var dupErr *DuplicateEntryKeyError
	if errors.As(err, &dupErr) {
		return ErrOmnibusAccountAlreadyOpen
	}
	return err
}

// Balance is the sum of the account's Postings. It is never stored.
func (l *Ledger) Balance(account Account) (decimal.Decimal, error) {
	postings, err := l.store.Postings()
	if err != nil {
		return decimal.Zero, err
	}
	sum := decimal.Zero
	for _, posting := range postings {
		if posting.Account == account {
			sum = sum.Add(posting.Amount)
		}
	}
	return sum, nil
}

// InvariantReport is what CheckInvariants found. Later checks add fields
// here, so callers should ask Clean rather than inspect every field.
type InvariantReport struct {
	// UnbalancedUnits lists every Unit whose Postings don't sum to zero,
	// in sorted order.
	UnbalancedUnits []Unit
}

// Clean reports whether the check found nothing wrong. It is computed from
// the findings, never stored, so it can't disagree with them.
func (r InvariantReport) Clean() bool {
	return len(r.UnbalancedUnits) == 0
}

// CheckInvariants audits everything stored: every Unit's Postings must sum
// to zero (NFR-1). A finding is not an error; the error return means the
// Store couldn't be read.
func (l *Ledger) CheckInvariants() (InvariantReport, error) {
	postings, err := l.store.Postings()
	if err != nil {
		return InvariantReport{}, err
	}

	// Units can't be added together, so each gets its own running total.
	totals := map[Unit]decimal.Decimal{}
	for _, posting := range postings {
		unit := posting.Unit()
		totals[unit] = totals[unit].Add(posting.Amount)
	}

	var unbalanced []Unit
	for unit, total := range totals {
		if !total.IsZero() {
			unbalanced = append(unbalanced, unit)
		}
	}
	// Maps iterate in random order; sorting keeps the report stable.
	slices.Sort(unbalanced)
	return InvariantReport{UnbalancedUnits: unbalanced}, nil
}
