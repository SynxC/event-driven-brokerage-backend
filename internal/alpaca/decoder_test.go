package alpaca_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/ledger"
)

func TestDecodeFixtures(t *testing.T) {
	t.Run("full fill", func(t *testing.T) {
		raw := readFixture(t, "trade_update_fill.json")
		ev, err := alpaca.DecodeTradeUpdate(raw)
		if err != nil {
			t.Fatalf("DecodeTradeUpdate: %v", err)
		}
		if ev.Type != alpaca.EventFill || ev.Fill == nil {
			t.Fatalf("got %+v, want fill", ev)
		}
		if ev.OrderID != "alpaca-ord-001" || ev.ClientOrderID != "jun:idem-001" {
			t.Errorf("IDs = (%s, %s)", ev.OrderID, ev.ClientOrderID)
		}
		if !ev.Fill.Quantity.Equal(decimal.RequireFromString("10")) || !ev.Fill.Price.Equal(decimal.RequireFromString("100.00")) {
			t.Errorf("fill = %+v", ev.Fill)
		}
	})

	t.Run("partial fill", func(t *testing.T) {
		raw := readFixture(t, "trade_update_partial_fill.json")
		ev, err := alpaca.DecodeTradeUpdate(raw)
		if err != nil {
			t.Fatalf("DecodeTradeUpdate: %v", err)
		}
		if ev.Type != alpaca.EventPartialFill || ev.Fill == nil {
			t.Fatalf("got %+v, want partial_fill", ev)
		}
		if !ev.Fill.CumulativeQty.Equal(decimal.RequireFromString("4")) || !ev.Fill.OrderQty.Equal(decimal.RequireFromString("10")) {
			t.Errorf("fill = %+v", ev.Fill)
		}
	})

	t.Run("canceled non-fill", func(t *testing.T) {
		raw := readFixture(t, "trade_update_canceled.json")
		ev, err := alpaca.DecodeTradeUpdate(raw)
		if err != nil {
			t.Fatalf("DecodeTradeUpdate: %v", err)
		}
		if ev.Type != alpaca.EventCanceled || ev.Fill != nil {
			t.Fatalf("got %+v, want canceled with nil Fill", ev)
		}
	})

	t.Run("REST FILL activity matches stream Fill Identity", func(t *testing.T) {
		streamEv, err := alpaca.DecodeTradeUpdate(readFixture(t, "trade_update_fill.json"))
		if err != nil {
			t.Fatalf("DecodeTradeUpdate: %v", err)
		}
		actFill, err := alpaca.DecodeFillActivity(readFixture(t, "activity_fill.json"))
		if err != nil {
			t.Fatalf("DecodeFillActivity: %v", err)
		}
		streamKey := ledger.FillKey(streamEv.Fill.OrderID, streamEv.Fill.CumulativeQty)
		actKey := ledger.FillKey(actFill.OrderID, actFill.CumulativeQty)
		if streamKey != actKey {
			t.Errorf("FillKey mismatch: stream=%s, activity=%s", streamKey, actKey)
		}
	})
}

func TestDecodeTradeUpdateRefusesMalformedMessages(t *testing.T) {
	cases := map[string]string{
		"invalid json":       `{not json`,
		"unknown event":      `{"event":"mystery","order":{"id":"o1","symbol":"AAPL","side":"buy","qty":"10"}}`,
		"missing order id":   `{"event":"new","order":{"symbol":"AAPL","side":"buy","qty":"10"}}`,
		"missing symbol":     `{"event":"new","order":{"id":"o1","side":"buy","qty":"10"}}`,
		"unknown side":       `{"event":"new","order":{"id":"o1","symbol":"AAPL","side":"short","qty":"10"}}`,
		"missing order qty":  `{"event":"new","order":{"id":"o1","symbol":"AAPL","side":"buy"}}`,
		"fill missing price": `{"event":"fill","qty":"10","order":{"id":"o1","symbol":"AAPL","side":"buy","qty":"10","filled_qty":"10"}}`,
		"fill missing qty":   `{"event":"fill","price":"100","order":{"id":"o1","symbol":"AAPL","side":"buy","qty":"10","filled_qty":"10"}}`,
		"fill zero cum qty":  `{"event":"fill","qty":"10","price":"100","order":{"id":"o1","symbol":"AAPL","side":"buy","qty":"10","filled_qty":"0"}}`,
		"bad timestamp":      `{"event":"new","timestamp":"yesterday","order":{"id":"o1","symbol":"AAPL","side":"buy","qty":"10"}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := alpaca.DecodeTradeUpdate([]byte(body))
			if !errors.Is(err, alpaca.ErrMalformedMessage) {
				t.Fatalf("DecodeTradeUpdate(%s) = %v, want ErrMalformedMessage", name, err)
			}
		})
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "alpaca", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}
