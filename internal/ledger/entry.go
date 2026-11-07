package ledger

import "github.com/shopspring/decimal"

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
	Postings []Posting
}
