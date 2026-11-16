package ledger

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// Side is whether a Fill bought or sold. The zero value is neither, so a
// Fill built without a Side is refused rather than posted as one of them.
type Side string

const (
	Buy  Side = "buy"
	Sell Side = "sell"
)

// Fill is one execution of part or all of an Order at the Broker, as the
// Ledger receives it.
type Fill struct {
	Customer string
	// OrderID is the Broker Order ID, which both the stream and the REST
	// backfill report (ADR 0003).
	OrderID string
	Symbol  Unit
	Side    Side
	// Quantity is what this execution filled. It is always positive; Side
	// carries the direction.
	Quantity decimal.Decimal
	Price    decimal.Decimal
	// Fee is what the Broker charged for this Fill. Zero means no Fee and
	// negative means a rebate.
	Fee decimal.Decimal
	// CumulativeQty is the Order's filled quantity after this Fill.
	CumulativeQty decimal.Decimal
	OrderQty      decimal.Decimal
	// ExecutionID is the Broker's ID for this execution, or "" when it gave
	// none. It is only recorded, never compared (ADR 0003).
	ExecutionID string
	// OccurredAt is only recorded, so a zero time is accepted.
	OccurredAt time.Time
}

// ErrMalformedFill is returned when a Fill can't be posted because its
// Postings would be wrong or impossible.
var ErrMalformedFill = errors.New("ledger: malformed fill")

// PostFill posts a Fill as one Journal Entry balanced per Unit (ADR 0002).
// A buy posts the Customer's position −q against the symbol's Street
// Account +q, and the Customer's cash +q·p against Street USD −q·p; a sell
// negates all four. A Fee that isn't zero adds the Customer's cash +f
// against Street USD −f, for both sides. Position and Street Ledger
// Accounts are created on first use.
//
// A Fill is a fact that already happened at the Broker, so it is refused
// only when posting it would produce wrong or impossible Postings: a Side
// that is neither Buy nor Sell, a quantity or price that isn't positive, or
// no Customer or symbol (ADR 0006).
func (l *Ledger) PostFill(fill Fill) error {
	if !fill.Quantity.IsPositive() || !fill.Price.IsPositive() || fill.Customer == "" || fill.Symbol == "" {
		return ErrMalformedFill
	}

	// quantity is the amount for the Customer's position and cash is the
	// amount for Street USD. Each one's other side is its negation, which
	// is why the Customer's cash below gets cash.Neg().
	quantity := fill.Quantity
	cash := fill.Quantity.Mul(fill.Price)

	switch {
	case Buy == fill.Side:
		{
			quantity = quantity.Neg()
			cash = cash.Neg()
		}
	case Sell == fill.Side:
		// The amounts above already have a sell's signs.
	default:
		return ErrMalformedFill
	}

	entry := JournalEntry{
		Postings: []Posting{
			{Account: CustomerPosition(fill.Customer, fill.Symbol), Amount: quantity},
			{Account: Street(fill.Symbol), Amount: quantity.Neg()},
			{Account: CustomerCash(fill.Customer), Amount: cash.Neg()},
			{Account: Street(USD), Amount: cash},
		},
	}

	// The Fee moves the same way for a buy and a sell. The test is "not
	// zero" rather than "positive" so that a rebate is posted too.
	if !fill.Fee.IsZero() {
		entry.Postings = append(entry.Postings, Posting{Account: CustomerCash(fill.Customer), Amount: fill.Fee}, Posting{Account: Street(USD), Amount: fill.Fee.Neg()})
	}

	return l.store.Atomically(func(tx Tx) error {
		return tx.Append(entry)
	})
}
