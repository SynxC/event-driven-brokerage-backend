package orders

import "github.com/shopspring/decimal"

// Status is the derived lifecycle state of an Order (FR-4, ADR 0004).
type Status string

const (
	StatusUnknown         Status = "UNKNOWN"
	StatusNew             Status = "NEW"
	StatusAccepted        Status = "ACCEPTED"
	StatusPartiallyFilled Status = "PARTIALLY_FILLED"
	StatusFilled          Status = "FILLED"
	StatusCanceled        Status = "CANCELED"
	StatusRejected        Status = "REJECTED"
	StatusExpired         Status = "EXPIRED"
)

// TerminalReason records a terminal non-fill fact reported by the Broker.
type TerminalReason string

const (
	TerminalNone     TerminalReason = ""
	TerminalCanceled TerminalReason = "CANCELED"
	TerminalRejected TerminalReason = "REJECTED"
	TerminalExpired  TerminalReason = "EXPIRED"
)

// Facts are the monotonic, order-independent facts recorded about an Order.
// Order Status is always derived from Facts rather than transitioned by a
// strict state machine, so out-of-order events (e.g. cancel before accept)
// converge to the exact same Status without blocking or buffering (ADR 0004).
type Facts struct {
	OrderQty       decimal.Decimal
	FilledQty      decimal.Decimal
	Accepted       bool
	Ambiguous      bool
	TerminalReason TerminalReason
}

// DeriveStatus computes Order Status from Facts. Because Facts only grow
// monotonically, Status only moves forward.
func DeriveStatus(f Facts) Status {
	// A fully filled order is always FILLED, even if a cancel arrived late or early.
	if f.OrderQty.IsPositive() && f.FilledQty.GreaterThanOrEqual(f.OrderQty) {
		return StatusFilled
	}
	switch f.TerminalReason {
	case TerminalCanceled:
		return StatusCanceled
	case TerminalRejected:
		return StatusRejected
	case TerminalExpired:
		return StatusExpired
	}
	if f.FilledQty.IsPositive() {
		return StatusPartiallyFilled
	}
	if f.Accepted {
		return StatusAccepted
	}
	if f.Ambiguous {
		return StatusUnknown
	}
	return StatusNew
}

// ApplyAccepted records that the Broker accepted the Order.
func (f *Facts) ApplyAccepted() {
	f.Accepted = true
	f.Ambiguous = false
}

// ApplyFill records a cumulative filled quantity from the Broker. Because
// fills can arrive out of order, FilledQty takes the maximum seen so far.
func (f *Facts) ApplyFill(cumulativeQty decimal.Decimal) {
	f.Accepted = true
	f.Ambiguous = false
	if cumulativeQty.GreaterThan(f.FilledQty) {
		f.FilledQty = cumulativeQty
	}
}

// ApplyTerminal records a terminal reason (canceled, rejected, expired).
func (f *Facts) ApplyTerminal(reason TerminalReason) {
	f.Ambiguous = false
	if f.TerminalReason == TerminalNone {
		f.TerminalReason = reason
	}
}
