package ledger

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type Side string

const (
	Buy  Side = "buy"
	Sell Side = "sell"
)

type Fill struct {
	Customer      string
	OrderID       string
	Symbol        Unit
	Side          Side
	Quantity      decimal.Decimal
	Price         decimal.Decimal
	Fee           decimal.Decimal
	CumulativeQty decimal.Decimal
	OrderQty      decimal.Decimal
	ExecutionID   string
	OccurredAt    time.Time
}

var ErrMalformedFill = errors.New("ledger: malformed fill")

func (l *Ledger) PostFill(fill Fill) error {
	// Refusing a malformed fill
	if !fill.Quantity.IsPositive() || !fill.Price.IsPositive() || fill.Customer == "" || fill.Symbol == "" {
		return ErrMalformedFill
	}

	// Working out the signed amounts
	quantity := fill.Quantity
	cash := fill.Quantity.Mul(fill.Price)

	switch {
	case Buy == fill.Side:
		{
			quantity = quantity.Neg()
			cash = cash.Neg()
		}
	case Sell == fill.Side:
		// no need to change any signs
	default:
		return ErrMalformedFill
	}

	// assign the posting to the entry
	entry := JournalEntry{
		Postings: []Posting{
			{Account: CustomerPosition(fill.Customer, fill.Symbol), Amount: quantity},
			{Account: Street(fill.Symbol), Amount: quantity.Neg()},
			{Account: CustomerCash(fill.Customer), Amount: cash.Neg()},
			{Account: Street(USD), Amount: cash},
		},
	}

	// check the fees if not zero we add it into the entry
	if !fill.Fee.IsZero() {
		entry.Postings = append(entry.Postings, Posting{Account: CustomerCash(fill.Customer), Amount: fill.Fee}, Posting{Account: Street(USD), Amount: fill.Fee.Neg()})
	}

	return l.store.Atomically(func(tx Tx) error {
		return tx.Append(entry)
	})
}
