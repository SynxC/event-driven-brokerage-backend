package ledger

import "github.com/shopspring/decimal"

// EntryKey makes a Journal Entry unique in the Store;
// the zero value means the entry has no key.
type EntryKey struct{ value string }

// OpeningKey is the key for the opening entry.
func OpeningKey() EntryKey {
	return EntryKey{value: "opening"}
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
	Key      EntryKey
	Postings []Posting
}
