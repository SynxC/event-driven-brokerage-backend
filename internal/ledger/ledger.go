package ledger

import "github.com/shopspring/decimal"

type Ledger struct {
	store Store
}

func New(store Store) *Ledger {
	return &Ledger{store: store}
}

// OpenOmnibusAccount posts the opening Journal Entry: Street USD +amount
// against Firm Capital −amount.
func (l *Ledger) OpenOmnibusAccount(amount decimal.Decimal) error {
	entry := JournalEntry{
		Postings: []Posting{
			{Account: Street(USD), Amount: amount},
			{Account: FirmCapital(), Amount: amount.Neg()},
		},
	}
	return l.store.Append(entry)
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
