package fakebroker

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/ledger"
)

// Execution scripts one fill (or partial fill) of a ScenarioOrder.
type Execution struct {
	Qty   decimal.Decimal
	Price decimal.Decimal
	Fee   decimal.Decimal
}

// ScenarioOrder describes one Order and its scripted lifecycle events.
type ScenarioOrder struct {
	OrderID       string
	ClientOrderID string
	Customer      string
	Symbol        ledger.Unit
	Side          ledger.Side
	OrderQty      decimal.Decimal
	// EmitNew emits a "new" trade_update before executions when true.
	EmitNew    bool
	Executions []Execution
	// TerminalEvent optionally emits "canceled", "rejected", or "expired"
	// after any executions.
	TerminalEvent alpaca.EventType
}

// Faults transforms the emitted wire messages deterministically.
type Faults struct {
	// Duplicate maps a 0-based message index to the number of extra copies to emit.
	Duplicate map[int]int
	// Order overrides delivery order with explicit 0-based indices into the
	// generated message slice (applied before Drop and Duplicate).
	Order []int
	// Drop omits the specified 0-based message indices from the stream output
	// (they remain in REST activities so C10 backfill can recover them).
	Drop map[int]bool
}

// Scenario is a deterministic script of Orders and optional Faults.
type Scenario struct {
	Orders []ScenarioOrder
	Faults Faults
}

// ScriptOutput holds the stream messages (with faults applied) and the
// ground-truth REST FILL activities (never dropped, for backfill).
type ScriptOutput struct {
	StreamMessages [][]byte
	Activities     [][]byte
}

var baseTime = time.Date(2026, 11, 16, 14, 30, 0, 0, time.UTC)

// Run executes a Scenario deterministically and returns wire-format JSON
// messages matching Alpaca's trade_updates and REST FILL activity shapes.
func Run(sc Scenario) (ScriptOutput, error) {
	var rawMsgs [][]byte
	var activities [][]byte
	seq := 0

	for _, ord := range sc.Orders {
		cumQty := decimal.Zero

		if ord.EmitNew {
			seq++
			msg, err := marshalTradeUpdate(alpaca.TradeUpdateWire{
				Event:     string(alpaca.EventNew),
				Timestamp: baseTime.Add(time.Duration(seq) * time.Second).Format(time.RFC3339Nano),
				Order: alpaca.OrderWire{
					ID:            ord.OrderID,
					ClientOrderID: ord.ClientOrderID,
					Symbol:        string(ord.Symbol),
					Side:          string(ord.Side),
					Qty:           ord.OrderQty.String(),
					FilledQty:     "0",
					Status:        "new",
				},
			})
			if err != nil {
				return ScriptOutput{}, err
			}
			rawMsgs = append(rawMsgs, msg)
		}

		for i, exec := range ord.Executions {
			seq++
			cumQty = cumQty.Add(exec.Qty)
			evType := alpaca.EventPartialFill
			status := "partially_filled"
			if cumQty.GreaterThanOrEqual(ord.OrderQty) && i == len(ord.Executions)-1 {
				evType = alpaca.EventFill
				status = "filled"
			}
			ts := baseTime.Add(time.Duration(seq) * time.Second).Format(time.RFC3339Nano)
			feeStr := ""
			if !exec.Fee.IsZero() {
				feeStr = exec.Fee.String()
			}
			msg, err := marshalTradeUpdate(alpaca.TradeUpdateWire{
				Event:       string(evType),
				Qty:         exec.Qty.String(),
				Price:       exec.Price.String(),
				Fee:         feeStr,
				ExecutionID: fmt.Sprintf("exec-%s-%d", ord.OrderID, i+1),
				Timestamp:   ts,
				Order: alpaca.OrderWire{
					ID:            ord.OrderID,
					ClientOrderID: ord.ClientOrderID,
					Symbol:        string(ord.Symbol),
					Side:          string(ord.Side),
					Qty:           ord.OrderQty.String(),
					FilledQty:     cumQty.String(),
					Status:        status,
				},
			})
			if err != nil {
				return ScriptOutput{}, err
			}
			rawMsgs = append(rawMsgs, msg)

			leaves := ord.OrderQty.Sub(cumQty)
			if leaves.IsNegative() {
				leaves = decimal.Zero
			}
			act, err := json.Marshal(alpaca.ActivityWire{
				ID:              fmt.Sprintf("act-%s-%d", ord.OrderID, i+1),
				ActivityType:    "FILL",
				OrderID:         ord.OrderID,
				Symbol:          string(ord.Symbol),
				Side:            string(ord.Side),
				Qty:             exec.Qty.String(),
				Price:           exec.Price.String(),
				CumQty:          cumQty.String(),
				LeavesQty:       leaves.String(),
				Fee:             feeStr,
				TransactionTime: ts,
			})
			if err != nil {
				return ScriptOutput{}, err
			}
			activities = append(activities, act)
		}

		if ord.TerminalEvent != "" {
			seq++
			msg, err := marshalTradeUpdate(alpaca.TradeUpdateWire{
				Event:     string(ord.TerminalEvent),
				Timestamp: baseTime.Add(time.Duration(seq) * time.Second).Format(time.RFC3339Nano),
				Order: alpaca.OrderWire{
					ID:            ord.OrderID,
					ClientOrderID: ord.ClientOrderID,
					Symbol:        string(ord.Symbol),
					Side:          string(ord.Side),
					Qty:           ord.OrderQty.String(),
					FilledQty:     cumQty.String(),
					Status:        string(ord.TerminalEvent),
				},
			})
			if err != nil {
				return ScriptOutput{}, err
			}
			rawMsgs = append(rawMsgs, msg)
		}
	}

	// Build delivery index list.
	indices := make([]int, len(rawMsgs))
	if len(sc.Faults.Order) > 0 {
		indices = sc.Faults.Order
	} else {
		for i := range rawMsgs {
			indices[i] = i
		}
	}

	var delivered [][]byte
	for _, idx := range indices {
		if sc.Faults.Drop[idx] {
			continue
		}
		delivered = append(delivered, rawMsgs[idx])
		for range sc.Faults.Duplicate[idx] {
			delivered = append(delivered, rawMsgs[idx])
		}
	}

	return ScriptOutput{
		StreamMessages: delivered,
		Activities:     activities,
	}, nil
}

func marshalTradeUpdate(w alpaca.TradeUpdateWire) ([]byte, error) {
	return json.Marshal(w)
}
