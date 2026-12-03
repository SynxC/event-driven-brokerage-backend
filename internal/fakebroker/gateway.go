package fakebroker

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/broker"
	"brokerage/internal/ledger"
)

// Gateway is a stateful, deterministic in-memory Fake Broker implementing
// broker.Gateway with injectable faults for M2-M4 chaos scenarios (C5, C8, C10).
type Gateway struct {
	mu              sync.Mutex
	nextOrderNum    int64
	nextExecNum     int64
	cash            decimal.Decimal
	positions       map[ledger.Unit]decimal.Decimal
	ordersByClient  map[string]*broker.OrderSnapshot
	ordersByID      map[string]*broker.OrderSnapshot
	activities      []alpaca.DecodedFill
	submitCount     map[string]int
	timeoutAfterAcc map[string]bool
	timeoutBeforeAc map[string]bool
	rateLimitOnce   map[string]bool
	streamHandler   func(raw []byte)
	dropNextFill    bool
}

// NewGateway creates a Fake Broker Omnibus Account with startingCash USD.
func NewGateway(startingCash decimal.Decimal) *Gateway {
	return &Gateway{
		cash:            startingCash,
		positions:       map[ledger.Unit]decimal.Decimal{},
		ordersByClient:  map[string]*broker.OrderSnapshot{},
		ordersByID:      map[string]*broker.OrderSnapshot{},
		submitCount:     map[string]int{},
		timeoutAfterAcc: map[string]bool{},
		timeoutBeforeAc: map[string]bool{},
		rateLimitOnce:   map[string]bool{},
	}
}

// OnStreamMessage registers a callback invoked whenever the Fake Broker emits
// a trade_updates wire message.
func (g *Gateway) OnStreamMessage(fn func(raw []byte)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.streamHandler = fn
}

// InjectTimeoutAfterAccept makes the first SubmitOrder for clientOrderID
// actually accept and store the order, then return broker.ErrTimeout (C5).
func (g *Gateway) InjectTimeoutAfterAccept(clientOrderID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.timeoutAfterAcc[clientOrderID] = true
}

// InjectTimeoutBeforeAccept makes the first SubmitOrder for clientOrderID
// return broker.ErrTimeout without creating the order, so lookup returns not
// found and the subsequent resubmit succeeds.
func (g *Gateway) InjectTimeoutBeforeAccept(clientOrderID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.timeoutBeforeAc[clientOrderID] = true
}

// InjectRateLimitOnce makes the first SubmitOrder for clientOrderID return
// broker.ErrRateLimited (429).
func (g *Gateway) InjectRateLimitOnce(clientOrderID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rateLimitOnce[clientOrderID] = true
}

// DropNextStreamFill causes the next SimulateFill to omit the stream message
// while still updating Broker balances and REST activities (C10).
func (g *Gateway) DropNextStreamFill() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.dropNextFill = true
}

// OrderCount returns the total number of distinct orders accepted by the Broker.
func (g *Gateway) OrderCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.ordersByID)
}

func (g *Gateway) SubmitOrder(_ context.Context, req broker.SubmitOrderRequest) (broker.OrderSnapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.submitCount[req.ClientOrderID]++

	if g.rateLimitOnce[req.ClientOrderID] {
		delete(g.rateLimitOnce, req.ClientOrderID)
		return broker.OrderSnapshot{}, broker.ErrRateLimited
	}
	if g.timeoutBeforeAc[req.ClientOrderID] {
		delete(g.timeoutBeforeAc, req.ClientOrderID)
		return broker.OrderSnapshot{}, broker.ErrTimeout
	}

	// Alpaca enforces uniqueness on client_order_id; return existing order if
	// already accepted (idempotent receiver).
	if existing, ok := g.ordersByClient[req.ClientOrderID]; ok {
		return *existing, nil
	}

	g.nextOrderNum++
	snap := &broker.OrderSnapshot{
		BrokerOrderID: fmt.Sprintf("fake-ord-%d", g.nextOrderNum),
		ClientOrderID: req.ClientOrderID,
		Symbol:        req.Symbol,
		Side:          req.Side,
		Qty:           req.Qty,
		FilledQty:     decimal.Zero,
		Status:        "new",
	}
	g.ordersByClient[req.ClientOrderID] = snap
	g.ordersByID[snap.BrokerOrderID] = snap

	if g.timeoutAfterAcc[req.ClientOrderID] {
		delete(g.timeoutAfterAcc, req.ClientOrderID)
		return broker.OrderSnapshot{}, broker.ErrTimeout
	}

	return *snap, nil
}

func (g *Gateway) CancelOrder(_ context.Context, brokerOrderID string) error {
	g.mu.Lock()
	ord, ok := g.ordersByID[brokerOrderID]
	if !ok {
		g.mu.Unlock()
		return broker.ErrOrderNotFound
	}
	ord.Status = "canceled"
	handler := g.streamHandler
	msg, _ := marshalTradeUpdate(alpaca.TradeUpdateWire{
		Event:     string(alpaca.EventCanceled),
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		Order: alpaca.OrderWire{
			ID:            ord.BrokerOrderID,
			ClientOrderID: ord.ClientOrderID,
			Symbol:        string(ord.Symbol),
			Side:          string(ord.Side),
			Qty:           ord.Qty.String(),
			FilledQty:     ord.FilledQty.String(),
			Status:        "canceled",
		},
	})
	g.mu.Unlock()

	if handler != nil {
		handler(msg)
	}
	return nil
}

func (g *Gateway) LookupByClientOrderID(_ context.Context, clientOrderID string) (broker.OrderSnapshot, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ord, ok := g.ordersByClient[clientOrderID]
	if !ok {
		return broker.OrderSnapshot{}, false, nil
	}
	return *ord, true, nil
}

func (g *Gateway) AccountSnapshot(_ context.Context) (broker.AccountSnapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	pos := make(map[ledger.Unit]decimal.Decimal, len(g.positions))
	for k, v := range g.positions {
		if !v.IsZero() {
			pos[k] = v
		}
	}
	return broker.AccountSnapshot{
		Cash:      g.cash,
		Positions: pos,
	}, nil
}

func (g *Gateway) ListFillActivities(_ context.Context, after time.Time) ([]alpaca.DecodedFill, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []alpaca.DecodedFill
	for _, a := range g.activities {
		if after.IsZero() || !a.OccurredAt.Before(after) {
			out = append(out, a)
		}
	}
	return out, nil
}

// SimulateFill executes a fill on an existing order, updates Broker cash &
// positions, records the REST FILL activity, and emits a trade_update unless
// DropNextStreamFill was armed.
func (g *Gateway) SimulateFill(brokerOrderID string, qty, price, fee decimal.Decimal) (alpaca.DecodedFill, error) {
	g.mu.Lock()
	ord, ok := g.ordersByID[brokerOrderID]
	if !ok {
		g.mu.Unlock()
		return alpaca.DecodedFill{}, broker.ErrOrderNotFound
	}

	g.nextExecNum++
	ord.FilledQty = ord.FilledQty.Add(qty)
	evType := alpaca.EventPartialFill
	if ord.FilledQty.GreaterThanOrEqual(ord.Qty) {
		evType = alpaca.EventFill
		ord.Status = "filled"
	} else {
		ord.Status = "partially_filled"
	}

	notional := qty.Mul(price)
	if ord.Side == ledger.Buy {
		g.cash = g.cash.Sub(notional).Sub(fee)
		g.positions[ord.Symbol] = g.positions[ord.Symbol].Add(qty)
	} else {
		g.cash = g.cash.Add(notional).Sub(fee)
		g.positions[ord.Symbol] = g.positions[ord.Symbol].Sub(qty)
	}

	ts := time.Now().UTC()
	fill := alpaca.DecodedFill{
		OrderID:       ord.BrokerOrderID,
		ClientOrderID: ord.ClientOrderID,
		Symbol:        ord.Symbol,
		Side:          ord.Side,
		Quantity:      qty,
		Price:         price,
		Fee:           fee,
		CumulativeQty: ord.FilledQty,
		OrderQty:      ord.Qty,
		ExecutionID:   fmt.Sprintf("fake-exec-%d", g.nextExecNum),
		OccurredAt:    ts,
	}
	g.activities = append(g.activities, fill)

	drop := g.dropNextFill
	g.dropNextFill = false
	handler := g.streamHandler

	feeStr := ""
	if !fee.IsZero() {
		feeStr = fee.String()
	}
	msg, _ := marshalTradeUpdate(alpaca.TradeUpdateWire{
		Event:       string(evType),
		Qty:         qty.String(),
		Price:       price.String(),
		Fee:         feeStr,
		ExecutionID: fill.ExecutionID,
		Timestamp:   ts.Format(time.RFC3339Nano),
		Order: alpaca.OrderWire{
			ID:            ord.BrokerOrderID,
			ClientOrderID: ord.ClientOrderID,
			Symbol:        string(ord.Symbol),
			Side:          string(ord.Side),
			Qty:           ord.Qty.String(),
			FilledQty:     ord.FilledQty.String(),
			Status:        ord.Status,
		},
	})
	g.mu.Unlock()

	if handler != nil && !drop {
		handler(msg)
	}
	return fill, nil
}
