package ledger

import (
	"cmp"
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
// against Firm Capital −amount. It is refused while an opening entry is live,
// and allowed again after the previous opening entry has been reversed.
func (l *Ledger) OpenOmnibusAccount(amount decimal.Decimal) (EntryID, error) {
	var id EntryID
	err := l.store.Atomically(func(tx Tx) error {
		for n := 1; ; n++ {
			key := OpeningKey(n)
			existing, ok, err := tx.Entry(key)
			if err != nil {
				return err
			}
			if !ok {
				entry := JournalEntry{
					Key: key,
					Postings: []Posting{
						{Account: Street(USD), Amount: amount},
						{Account: FirmCapital(), Amount: amount.Neg()},
					},
				}
				id, err = tx.Append(entry)
				return err
			}
			_, reversed, err := tx.Entry(ReversalKey(existing.ID))
			if err != nil {
				return err
			}
			if !reversed {
				return ErrOmnibusAccountAlreadyOpen
			}
		}
	})

	var dupErr *DuplicateEntryKeyError
	if errors.As(err, &dupErr) {
		return "", ErrOmnibusAccountAlreadyOpen
	}
	return id, err
}

// Entry returns the stored Journal Entry with this ID, or false if none exists.
func (l *Ledger) Entry(id EntryID) (JournalEntry, bool, error) {
	return l.store.EntryByID(id)
}

// Balance is the sum of the account's Postings. It is never stored.
func (l *Ledger) Balance(account Account) (decimal.Decimal, error) {
	postings, err := l.store.Postings()
	if err != nil {
		return decimal.Zero, err
	}
	return sumAccount(account, postings), nil
}

// StreetBalances returns the derived balance of every Street Account (one per
// Unit) from stored Postings, used by Reconciliation (FR-13).
func (l *Ledger) StreetBalances() (map[Unit]decimal.Decimal, error) {
	postings, err := l.store.Postings()
	if err != nil {
		return nil, err
	}
	out := map[Unit]decimal.Decimal{}
	for _, p := range postings {
		if p.Account.Kind == KindStreet {
			out[p.Account.Unit] = out[p.Account.Unit].Add(p.Amount)
		}
	}
	return out, nil
}

// ErrFundingAmountNotPositive is returned when funding a Customer with a
// zero or negative amount.
var ErrFundingAmountNotPositive = errors.New("ledger: funding amount is not positive")

// ErrInsufficientFirmCapital is returned when a Customer Funding would
// allocate more than Firm Capital holds, which includes funding before the
// Omnibus Account is open.
var ErrInsufficientFirmCapital = errors.New("ledger: insufficient firm capital")

// FundCustomer posts a Customer Funding: Firm Capital +amount against the
// Customer's cash −amount (FR-21). The Customer's cash Ledger Account is
// created on first use. The cap is checked and the entry appended in one
// atomic step, so concurrent fundings can't together exceed Firm Capital.
func (l *Ledger) FundCustomer(customer string, amount decimal.Decimal) (EntryID, error) {
	if !amount.IsPositive() {
		return "", ErrFundingAmountNotPositive
	}

	entry := JournalEntry{
		Postings: []Posting{
			{Account: FirmCapital(), Amount: amount},
			{Account: CustomerCash(customer), Amount: amount.Neg()},
		},
	}

	var id EntryID
	err := l.store.Atomically(func(tx Tx) error {
		postings, err := tx.Postings()
		if err != nil {
			return err
		}

		// Firm Capital's balance must come from tx, not l.Balance, so that
		// no other funding can land between this read and the append.
		sum := sumAccount(FirmCapital(), postings)

		// Firm Capital is negative while there is cash left to allocate.
		// Reaching exactly zero allocates the last of it and is allowed;
		// going above zero would promise cash the firm doesn't have.
		if sum.Add(amount).IsPositive() {
			return ErrInsufficientFirmCapital
		}

		id, err = tx.Append(entry)
		return err
	})
	return id, err
}

// ErrEntryNotFound is returned when trying to reverse an unknown EntryID.
var ErrEntryNotFound = errors.New("ledger: journal entry not found")

// ErrAlreadyReversed is returned when trying to reverse a Journal Entry that
// has already been reversed.
var ErrAlreadyReversed = errors.New("ledger: journal entry already reversed")

// ReverseResult is what Reverse returns when the Reversing Entry was posted.
type ReverseResult struct {
	EntryID  EntryID
	Warnings []Warning
}

// Reverse posts a Reversing Entry that negates every Posting of the target
// Journal Entry and references it (FR-9). Stored entries are never modified.
//
// A reversal is our own decision (ADR 0006), so one that would take Firm
// Capital above zero is refused under the same uninterrupted step as Customer
// Funding. A reversal that leaves a Customer with overdrawn cash or a negative
// position is posted and returns Warnings naming the affected Customer.
func (l *Ledger) Reverse(id EntryID) (ReverseResult, error) {
	var res ReverseResult
	err := l.store.Atomically(func(tx Tx) error {
		orig, ok, err := tx.EntryByID(id)
		if err != nil {
			return err
		}
		if !ok {
			return ErrEntryNotFound
		}

		revPostings := make([]Posting, len(orig.Postings))
		firmCapitalDelta := decimal.Zero
		for i, p := range orig.Postings {
			neg := p.Amount.Neg()
			revPostings[i] = Posting{Account: p.Account, Amount: neg}
			if p.Account == FirmCapital() {
				firmCapitalDelta = firmCapitalDelta.Add(neg)
			}
		}

		if firmCapitalDelta.IsPositive() {
			postings, err := tx.Postings()
			if err != nil {
				return err
			}
			if sumAccount(FirmCapital(), postings).Add(firmCapitalDelta).IsPositive() {
				return ErrInsufficientFirmCapital
			}
		}

		revEntry := JournalEntry{
			Key:      ReversalKey(id),
			Reverses: id,
			Postings: revPostings,
		}
		revID, err := tx.Append(revEntry)
		var dupErr *DuplicateEntryKeyError
		if errors.As(err, &dupErr) {
			return ErrAlreadyReversed
		}
		if err != nil {
			return err
		}

		postings, err := tx.Postings()
		if err != nil {
			return err
		}

		seen := map[Account]bool{}
		var warnings []Warning
		for _, p := range revPostings {
			if seen[p.Account] {
				continue
			}
			seen[p.Account] = true

			switch p.Account.Kind {
			case KindCustomerCash:
				if sumAccount(p.Account, postings).IsPositive() {
					warnings = append(warnings, Warning{
						Kind:     OverdrawnCash,
						Customer: p.Account.Owner,
					})
				}
			case KindCustomerPosition:
				if sumAccount(p.Account, postings).IsPositive() {
					warnings = append(warnings, Warning{
						Kind:     NegativePosition,
						Customer: p.Account.Owner,
						Symbol:   p.Account.Unit,
					})
				}
			}
		}

		res = ReverseResult{EntryID: revID, Warnings: warnings}
		return nil
	})
	if err != nil {
		return ReverseResult{}, err
	}
	return res, nil
}

// InvariantReport is what CheckInvariants found. Later checks add fields
// here, so callers should ask Clean rather than inspect every field.
type InvariantReport struct {
	// UnbalancedUnits lists every Unit whose Postings don't sum to zero,
	// in sorted order.
	UnbalancedUnits []Unit
	// NegativePositions lists every Customer position Ledger Account left
	// holding fewer than zero shares, sorted by Customer, then symbol.
	NegativePositions []Account
	// OverdrawnCash lists every Customer cash Ledger Account left with
	// less than zero cash, sorted by Customer.
	OverdrawnCash []Account
}

// Clean reports whether the check found nothing wrong. It is computed from
// the findings, never stored, so it can't disagree with them.
func (r InvariantReport) Clean() bool {
	return len(r.UnbalancedUnits) == 0 && len(r.NegativePositions) == 0 && len(r.OverdrawnCash) == 0
}

// CheckInvariants audits everything stored: every Unit's Postings must sum
// to zero, and no Customer may hold fewer than zero shares or less than
// zero cash (NFR-1). It reports the Ledger as it stands now, so a position
// or cash balance that has since recovered is not reported. A finding is
// not an error; the error return means the Store couldn't be read.
func (l *Ledger) CheckInvariants() (InvariantReport, error) {
	postings, err := l.store.Postings()
	if err != nil {
		return InvariantReport{}, err
	}

	// Units can't be added together, so each gets its own running total.
	totals := map[Unit]decimal.Decimal{}
	// Each Ledger Account's balance, built in the same pass.
	accounts := map[Account]decimal.Decimal{}
	for _, posting := range postings {
		unit := posting.Unit()
		totals[unit] = totals[unit].Add(posting.Amount)

		account := posting.Account
		accounts[account] = accounts[account].Add(posting.Amount)
	}

	var unbalanced []Unit
	for unit, total := range totals {
		if !total.IsZero() {
			unbalanced = append(unbalanced, unit)
		}
	}

	// A Customer's holdings are negative balances, so above zero is the
	// wrong side. Fills are never refused, so these can't be prevented,
	// only reported (ADR 0006).
	var negativePositions, overdrawnCash []Account
	for account, sum := range accounts {
		if account.Kind == KindCustomerPosition && sum.IsPositive() {
			negativePositions = append(negativePositions, account)
		}

		if account.Kind == KindCustomerCash && sum.IsPositive() {
			overdrawnCash = append(overdrawnCash, account)
		}
	}

	// Maps iterate in random order; sorting keeps the report stable.
	slices.Sort(unbalanced)
	slices.SortFunc(negativePositions, compareAccounts)
	slices.SortFunc(overdrawnCash, compareAccounts)
	return InvariantReport{
		UnbalancedUnits:   unbalanced,
		NegativePositions: negativePositions,
		OverdrawnCash:     overdrawnCash,
	}, nil
}

// compareAccounts orders Ledger Accounts by Owner, then by Unit, for
// slices.SortFunc. It ignores Kind, so it gives a fixed order only among
// accounts of one Kind.
func compareAccounts(a, b Account) int {
	if c := cmp.Compare(a.Owner, b.Owner); c != 0 {
		return c
	}
	return cmp.Compare(a.Unit, b.Unit)
}
