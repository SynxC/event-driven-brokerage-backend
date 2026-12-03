package ledger

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

// EntryID uniquely identifies a stored Journal Entry, assigned by the Store
// when the entry is appended.
type EntryID string

// EntryKey makes a Journal Entry unique in the Store;
// the zero value means the entry has no key.
type EntryKey struct{ value string }

// OpeningKey is the key for the n-th opening entry (1-based). Reversing an
// opening entry allows the Omnibus Account to be opened again under the next
// number while keeping the original entry immutable.
func OpeningKey(n int) EntryKey {
	return EntryKey{value: fmt.Sprintf("opening:%d", n)}
}

// ReversalKey is the key for the Reversing Entry that reverses target.
// Enforcing uniqueness on this key guarantees an entry can be reversed at
// most once.
func ReversalKey(target EntryID) EntryKey {
	return EntryKey{value: "reversal:" + string(target)}
}

// FillKey is the key for a Fill's entry, made from its Fill Identity: the
// Broker Order ID plus the Order's cumulative filled quantity after the Fill
// (ADR 0003). The quantity is written by String, which gives one text per
// value, so 10 and 10.0 make the same key. It comes last because it never
// contains a colon, so no two identities make the same key.
func FillKey(orderID string, cumulativeQty decimal.Decimal) EntryKey {
	return EntryKey{value: "fill:" + orderID + ":" + cumulativeQty.String()}
}

// String returns the key's text, so a Store can save it.
func (k EntryKey) String() string {
	return k.value
}

// Posting is one line of a Journal Entry: a signed amount that changes one
// Ledger Account.
type Posting struct {
	Account Account
	Amount  decimal.Decimal
}

// Unit is the Unit of the Posting's Ledger Account (ADR 0002).
func (p Posting) Unit() Unit {
	return p.Account.Unit
}

// JournalEntry records one business event. Its Postings must sum to zero in
// every Unit.
type JournalEntry struct {
	ID       EntryID
	Key      EntryKey
	Reverses EntryID
	Postings []Posting
}

// ZeroSumCheck returns ErrTooFewPostings when the entry has fewer than two
// Postings, and a *UnitSumNotZeroError when the Postings of some Unit don't
// sum to zero (ADR 0002). It only inspects the entry; it saves nothing.
func ZeroSumCheck(entry JournalEntry) error {
	if len(entry.Postings) < 2 {
		return ErrTooFewPostings
	}

	// Units can't be added together, so each gets its own running total.
	totals := map[Unit]decimal.Decimal{}
	for _, posting := range entry.Postings {
		unit := posting.Unit()
		totals[unit] = totals[unit].Add(posting.Amount)
	}

	for unit, total := range totals {
		if !total.IsZero() {
			return &UnitSumNotZeroError{Unit: unit}
		}
	}
	return nil
}

// ErrTooFewPostings is returned when a Journal Entry has fewer than two
// Postings.
var ErrTooFewPostings = errors.New("ledger: fewer than two Postings in Journal Entry")

// UnitSumNotZeroError is returned when a Journal Entry's Postings don't sum
// to zero in Unit.
type UnitSumNotZeroError struct {
	Unit Unit
}

func (e *UnitSumNotZeroError) Error() string {
	return fmt.Sprintf("ledger: %s does not sum to zero", e.Unit)
}
