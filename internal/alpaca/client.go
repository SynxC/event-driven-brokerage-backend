package alpaca

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/broker"
	"brokerage/internal/ledger"
)

const DefaultPaperBaseURL = "https://paper-api.alpaca.markets"

// Client implements broker.Gateway against Alpaca's Paper Trading REST API.
// Credentials are supplied strictly via environment variables (NFR-7).
type Client struct {
	baseURL    string
	apiKey     string
	apiSecret  string
	httpClient *http.Client
}

// NewClientFromEnv constructs an Alpaca paper client from APCA_API_KEY_ID,
// APCA_API_SECRET_KEY, and optional ALPACA_BASE_URL.
func NewClientFromEnv() (*Client, error) {
	key := os.Getenv("APCA_API_KEY_ID")
	secret := os.Getenv("APCA_API_SECRET_KEY")
	if key == "" || secret == "" {
		return nil, errors.New("alpaca: APCA_API_KEY_ID and APCA_API_SECRET_KEY must be set")
	}
	baseURL := os.Getenv("ALPACA_BASE_URL")
	if baseURL == "" {
		baseURL = DefaultPaperBaseURL
	}
	return NewClient(baseURL, key, secret, nil), nil
}

func NewClient(baseURL, apiKey, apiSecret string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{
		baseURL:    baseURL,
		apiKey:     apiKey,
		apiSecret:  apiSecret,
		httpClient: httpClient,
	}
}

func (c *Client) SubmitOrder(ctx context.Context, req broker.SubmitOrderRequest) (broker.OrderSnapshot, error) {
	body := map[string]string{
		"symbol":          string(req.Symbol),
		"qty":             req.Qty.String(),
		"side":            string(req.Side),
		"type":            "market",
		"time_in_force":   "day",
		"client_order_id": req.ClientOrderID,
	}
	var wire OrderWire
	if err := c.doJSON(ctx, http.MethodPost, "/v2/orders", body, &wire); err != nil {
		return broker.OrderSnapshot{}, err
	}
	return wireToSnapshot(wire)
}

func (c *Client) CancelOrder(ctx context.Context, brokerOrderID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/v2/orders/"+url.PathEscape(brokerOrderID), nil, nil)
}

func (c *Client) LookupByClientOrderID(ctx context.Context, clientOrderID string) (broker.OrderSnapshot, bool, error) {
	var wire OrderWire
	err := c.doJSON(ctx, http.MethodGet, "/v2/orders:by_client_order_id?client_order_id="+url.QueryEscape(clientOrderID), nil, &wire)
	if errors.Is(err, broker.ErrOrderNotFound) {
		return broker.OrderSnapshot{}, false, nil
	}
	if err != nil {
		return broker.OrderSnapshot{}, false, err
	}
	snap, err := wireToSnapshot(wire)
	if err != nil {
		return broker.OrderSnapshot{}, false, err
	}
	return snap, true, nil
}

func (c *Client) AccountSnapshot(ctx context.Context) (broker.AccountSnapshot, error) {
	var acct struct {
		Cash string `json:"cash"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v2/account", nil, &acct); err != nil {
		return broker.AccountSnapshot{}, err
	}
	cash, err := decimal.NewFromString(acct.Cash)
	if err != nil {
		return broker.AccountSnapshot{}, fmt.Errorf("alpaca: parse account cash %q: %w", acct.Cash, err)
	}

	var rawPositions []struct {
		Symbol string `json:"symbol"`
		Qty    string `json:"qty"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v2/positions", nil, &rawPositions); err != nil {
		return broker.AccountSnapshot{}, err
	}
	positions := make(map[ledger.Unit]decimal.Decimal, len(rawPositions))
	for _, p := range rawPositions {
		q, err := decimal.NewFromString(p.Qty)
		if err != nil {
			return broker.AccountSnapshot{}, fmt.Errorf("alpaca: parse position qty %q: %w", p.Qty, err)
		}
		positions[ledger.Unit(p.Symbol)] = q
	}
	return broker.AccountSnapshot{Cash: cash, Positions: positions}, nil
}

func (c *Client) ListFillActivities(ctx context.Context, after time.Time) ([]DecodedFill, error) {
	path := "/v2/account/activities/FILL"
	if !after.IsZero() {
		path += "?after=" + url.QueryEscape(after.UTC().Format(time.RFC3339Nano))
	}
	var rawList []json.RawMessage
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &rawList); err != nil {
		return nil, err
	}
	fills := make([]DecodedFill, 0, len(rawList))
	for _, raw := range rawList {
		f, err := DecodeFillActivity(raw)
		if err != nil {
			return nil, err
		}
		fills = append(fills, f)
	}
	return fills, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, respOut any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("APCA-API-KEY-ID", c.apiKey)
	req.Header.Set("APCA-API-SECRET-KEY", c.apiSecret)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", broker.ErrTimeout, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return broker.ErrRateLimited
	case resp.StatusCode == http.StatusNotFound:
		return broker.ErrOrderNotFound
	case resp.StatusCode == http.StatusUnprocessableEntity || resp.StatusCode == http.StatusForbidden:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%w: %s", broker.ErrBrokerRejected, string(msg))
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", broker.ErrTimeout, resp.StatusCode)
	case resp.StatusCode >= 400:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("alpaca: status %d: %s", resp.StatusCode, string(msg))
	}

	if respOut != nil && resp.StatusCode != http.StatusNoContent {
		return json.NewDecoder(resp.Body).Decode(respOut)
	}
	return nil
}

func wireToSnapshot(w OrderWire) (broker.OrderSnapshot, error) {
	side, err := parseSide(w.Side)
	if err != nil {
		return broker.OrderSnapshot{}, err
	}
	qty, err := parseRequiredDecimal("qty", w.Qty)
	if err != nil {
		return broker.OrderSnapshot{}, err
	}
	filled, err := parseOptionalDecimal("filled_qty", w.FilledQty)
	if err != nil {
		return broker.OrderSnapshot{}, err
	}
	return broker.OrderSnapshot{
		BrokerOrderID: w.ID,
		ClientOrderID: w.ClientOrderID,
		Symbol:        ledger.Unit(w.Symbol),
		Side:          side,
		Qty:           qty,
		FilledQty:     filled,
		Status:        w.Status,
	}, nil
}
