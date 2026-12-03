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

// WarningKind says which situation a Warning reports. Each kind sets only
// the Warning fields that name its subject and leaves the rest empty.
type WarningKind string

const (
	// Overfill means the Order's cumulative filled quantity is above the
	// Order quantity. It sets OrderID.
	Overfill WarningKind = "overfill"
	// NegativePosition means the Customer is left holding fewer than zero
	// shares of the symbol. It sets Customer and Symbol.
	NegativePosition WarningKind = "negative_position"
	// OverdrawnCash means the Customer is left with less than zero cash.
	// It sets Customer.
	OverdrawnCash WarningKind = "overdrawn_cash"
	// NegativeFee means the Broker paid the Customer a rebate instead of
	// charging a Fee. It sets OrderID.
	NegativeFee WarningKind = "negative_fee"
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

// ErrFillConflict is returned when a Fill's Fill Identity has already been
// posted with a different quantity, price, Fee, Customer, symbol or Side.
// Two reports of the same Fill disagree, so neither is trusted over the
// other and the one already posted stays as it is.
var ErrFillConflict = errors.New("ledger: fill conflict")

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
// no Customer or symbol (ADR 0006). A Fill with no Order ID, or whose
// cumulative quantity isn't positive, is refused too: it has no Fill
// Identity, so a second delivery of it would be posted twice.
//
// Each Fill Identity is posted at most once (ADR 0003). A Fill whose
// identity was already posted with the same Postings is skipped: the
// result says it was not posted, and there is no error and no Warning.
// One whose Postings differ is refused with ErrFillConflict.
//
// Anything else that shouldn't happen is posted and reported as a Warning:
// an overfill, a negative Fee, a negative position or overdrawn cash. One
// Fill can return several, in no particular order. A non-nil error always
// means the Fill was not posted, and then no Warnings are returned.
func (l *Ledger) PostFill(fill Fill) (PostResult, error) {
	if !fill.Quantity.IsPositive() || !fill.Price.IsPositive() || fill.Customer == "" || fill.Symbol == "" || fill.OrderID == "" || !fill.CumulativeQty.IsPositive() {
		return PostResult{}, ErrMalformedFill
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
		return PostResult{}, ErrMalformedFill
	}

	entry := JournalEntry{
		Key: FillKey(fill.OrderID, fill.CumulativeQty),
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

	// These two need only the Fill itself. They are returned only if the
	// append below succeeds.
	warn := []Warning{}
	if fill.Fee.IsNegative() {
		warn = append(warn, Warning{
			Kind:    NegativeFee,
			OrderID: fill.OrderID,
		})
	}

	if fill.CumulativeQty.GreaterThan(fill.OrderQty) {
		warn = append(warn, Warning{
			Kind:    Overfill,
			OrderID: fill.OrderID,
		})
	}

	// skipped is set inside the step when this Fill was already posted with
	// the same Postings, so the step saved nothing.
	skipped := false
	var entryID EntryID

	err := l.store.Atomically(func(tx Tx) error {
		// The append is what decides whether this Fill is new, so two posts
		// of the same Fill can't both find it missing and both save it.
		id, err := tx.Append(entry)

		var dupErr *DuplicateEntryKeyError
		if errors.As(err, &dupErr) {
			old, _, err := tx.Entry(entry.Key)
			if err != nil {
				return err
			}
			if !samePostings(old.Postings, entry.Postings) {
				return ErrFillConflict
			}
			entryID = old.ID
			skipped = true
			return nil
		}
		if err != nil {
			return err
		}
		entryID = id

		// The balances are read after the append and in the same step, so
		// they already include this Fill and no other Fill can land in
		// between. A failed read returns its error, which undoes the append.
		postings, err := tx.Postings()
		if err != nil {
			return err
		}

		// A Customer's holdings are negative balances, so above zero means
		// the Customer holds less than nothing. Exactly zero is fine.
		position := sumAccount(CustomerPosition(fill.Customer, fill.Symbol), postings)

		if position.IsPositive() {
			warn = append(warn, Warning{
				Kind:     NegativePosition,
				Customer: fill.Customer,
				Symbol:   fill.Symbol,
			})
		}

		cashBalance := sumAccount(CustomerCash(fill.Customer), postings)

		if cashBalance.IsPositive() {
			warn = append(warn, Warning{
				Kind:     OverdrawnCash,
				Customer: fill.Customer,
			})
		}

		return nil
	})
	if err != nil {
		return PostResult{}, err
	}
	if skipped {
		return PostResult{EntryID: entryID}, nil
	}

	return PostResult{EntryID: entryID, Posted: true, Warnings: warn}, nil
}

// Warning reports something that shouldn't happen but was posted anyway,
// because a Fill is a fact and is never refused for it (ADR 0006). Which
// of Customer, OrderID and Symbol are set depends on Kind. Warnings can be
// compared with ==.
type Warning struct {
	Kind     WarningKind
	Customer string
	OrderID  string
	Symbol   Unit
}

// sumAccount is the account's balance within the given Postings.
func sumAccount(account Account, postings []Posting) decimal.Decimal {
	sum := decimal.Zero
	for _, posting := range postings {
		if posting.Account == account {
			sum = sum.Add(posting.Amount)
		}
	}
	return sum
}

// PostResult is what PostFill did with a Fill it didn't refuse.
type PostResult struct {
	// EntryID is the ID of the Fill's Journal Entry (newly created, or the
	// existing one when skipped as a duplicate).
	EntryID EntryID
	// Posted is false when the Fill was a duplicate and was skipped.
	Posted bool
	// Warnings is empty when the Fill was skipped, so an anomaly is
	// reported once, by the post that recorded it.
	Warnings []Warning
}

// samePostings reports whether a and b hold the same Postings in the same
// order. Amounts are compared with Equal, so 10 and 10.0 count as the same.
func samePostings(a, b []Posting) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Account != b[i].Account || !a[i].Amount.Equal(b[i].Amount) {
			return false
		}
	}
	return true
}
