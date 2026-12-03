package alpaca_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/broker"
	"brokerage/internal/ledger"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestAlpacaClientSubmitLookupSnapshotAndActivities(t *testing.T) {
	hc := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("APCA-API-KEY-ID") != "test-key" || r.Header.Get("APCA-API-SECRET-KEY") != "test-secret" {
				return jsonResp(http.StatusUnauthorized, `{}`), nil
			}
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v2/orders":
				return jsonResp(http.StatusOK, `{"id":"alp-1","client_order_id":"cli-1","symbol":"AAPL","side":"buy","qty":"10","filled_qty":"0","status":"new"}`), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v2/orders:by_client_order_id":
				if r.URL.Query().Get("client_order_id") == "missing" {
					return jsonResp(http.StatusNotFound, `{}`), nil
				}
				return jsonResp(http.StatusOK, `{"id":"alp-1","client_order_id":"cli-1","symbol":"AAPL","side":"buy","qty":"10","filled_qty":"10","status":"filled"}`), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v2/account":
				return jsonResp(http.StatusOK, `{"cash":"98999.99"}`), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v2/positions":
				return jsonResp(http.StatusOK, `[{"symbol":"AAPL","qty":"10"}]`), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v2/account/activities/FILL":
				return jsonResp(http.StatusOK, `[{"id":"act-1","activity_type":"FILL","order_id":"alp-1","symbol":"AAPL","side":"buy","qty":"10","price":"100.00","cum_qty":"10","leaves_qty":"0","transaction_time":"2026-11-16T14:30:01Z"}]`), nil
			case r.Method == http.MethodDelete && r.URL.Path == "/v2/orders/alp-1":
				return jsonResp(http.StatusNoContent, ""), nil
			default:
				return jsonResp(http.StatusTooManyRequests, `{}`), nil
			}
		}),
	}

	c := alpaca.NewClient("https://paper-api.alpaca.markets", "test-key", "test-secret", hc)
	ctx := context.Background()

	snap, err := c.SubmitOrder(ctx, broker.SubmitOrderRequest{
		ClientOrderID: "cli-1", Symbol: "AAPL", Side: ledger.Buy, Qty: decimal.RequireFromString("10"),
	})
	if err != nil || snap.BrokerOrderID != "alp-1" {
		t.Fatalf("SubmitOrder = (%+v, %v)", snap, err)
	}

	foundSnap, found, err := c.LookupByClientOrderID(ctx, "cli-1")
	if err != nil || !found || !foundSnap.FilledQty.Equal(decimal.RequireFromString("10")) {
		t.Fatalf("LookupByClientOrderID = (%+v, %v, %v)", foundSnap, found, err)
	}
	if _, found, err := c.LookupByClientOrderID(ctx, "missing"); err != nil || found {
		t.Fatalf("Lookup missing = (%v, %v), want (false, nil)", found, err)
	}

	acct, err := c.AccountSnapshot(ctx)
	if err != nil || !acct.Cash.Equal(decimal.RequireFromString("98999.99")) || !acct.Positions["AAPL"].Equal(decimal.RequireFromString("10")) {
		t.Fatalf("AccountSnapshot = (%+v, %v)", acct, err)
	}

	acts, err := c.ListFillActivities(ctx, time.Time{})
	if err != nil || len(acts) != 1 || acts[0].OrderID != "alp-1" {
		t.Fatalf("ListFillActivities = (%+v, %v)", acts, err)
	}

	if err := c.CancelOrder(ctx, "alp-1"); err != nil {
		t.Fatalf("CancelOrder: %v", err)
	}
	if err := c.CancelOrder(ctx, "rate-limited"); !errors.Is(err, broker.ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
}
