package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/shopspring/decimal"

	"brokerage/internal/alpaca"
	"brokerage/internal/broker"
	"brokerage/internal/consumer"
	"brokerage/internal/events"
	"brokerage/internal/fakebroker"
	"brokerage/internal/ledger"
	"brokerage/internal/orders"
	"brokerage/internal/outbox"
	"brokerage/internal/reconcile"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	addr := envOr("HTTP_ADDR", ":8080")
	startingCash := decimal.RequireFromString(envOr("OMNIBUS_STARTING_CASH", "100000"))

	l := ledger.New(ledger.NewMemoryStore())
	if _, err := l.OpenOmnibusAccount(startingCash); err != nil {
		logger.Error("failed to open omnibus account", "error", err)
		os.Exit(1)
	}

	var gw broker.Gateway
	var fakeGW *fakebroker.Gateway
	if os.Getenv("BROKER_MODE") == "alpaca" {
		client, err := alpaca.NewClientFromEnv()
		if err != nil {
			logger.Error("failed to init alpaca client", "error", err)
			os.Exit(1)
		}
		gw = client
		logger.Info("using Alpaca paper-trading gateway")
	} else {
		fakeGW = fakebroker.NewGateway(startingCash)
		gw = fakeGW
		logger.Info("using Fake Broker gateway", "starting_cash", startingCash.String())
	}

	ordStore := orders.NewMemoryStore()
	ordSvc := orders.NewService(ordStore, gw, orders.DefaultConfig())
	bus := events.NewMemoryBroker(4)
	relay := outbox.NewRelay(ordStore, bus, logger)
	cons := consumer.NewLedgerConsumer("ledger-consumer", bus, l, logger)
	recon := reconcile.NewJob(l, gw, logger)

	if fakeGW != nil {
		fakeGW.OnStreamMessage(func(raw []byte) {
			ev, err := alpaca.DecodeTradeUpdate(raw)
			if err != nil {
				logger.Error("decode trade_update failed", "error", err)
				return
			}
			if _, err := ordSvc.ApplyBrokerEvent(context.Background(), ev); err != nil {
				logger.Error("apply broker event failed", "error", err)
			}
		})
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Background outbox relay, ledger consumer, and reconciliation loops.
	go func() { _ = relay.Run(ctx, 200*time.Millisecond) }()
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := cons.Drain(ctx); err != nil {
				logger.Error("ledger consumer drain failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			if _, err := recon.Run(ctx); err != nil {
				logger.Error("reconciliation run failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	mux := http.NewServeMux()
	ordHandler := orders.NewHandler(ordSvc)
	mux.Handle("/v1/orders", ordHandler)
	mux.Handle("/v1/orders/", ordHandler)
	mux.Handle("/healthz", ordHandler)

	// Admin Customer Funding endpoint (FR-21).
	mux.HandleFunc("POST /v1/admin/fund", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			CustomerID string          `json:"customer_id"`
			Amount     decimal.Decimal `json:"amount"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		id, err := l.FundCustomer(req.CustomerID, req.Amount)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"entry_id": id})
	})

	// Ledger invariants audit endpoint (NFR-1).
	mux.HandleFunc("GET /v1/ledger/invariants", func(w http.ResponseWriter, _ *http.Request) {
		rep, err := l.CheckInvariants()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"clean":  rep.Clean(),
			"report": rep,
		})
	})

	// Prometheus-format metrics endpoint (NFR-6: consumer lag + reconciliation drift).
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "# HELP ledger_consumer_lag Uncommitted records in the ledger consumer group.\n")
		fmt.Fprintf(w, "# TYPE ledger_consumer_lag gauge\n")
		fmt.Fprintf(w, "ledger_consumer_lag %d\n", cons.Lag())
		fmt.Fprintf(w, "# HELP reconciliation_drift_units Number of Units with persistent reconciliation drift.\n")
		fmt.Fprintf(w, "# TYPE reconciliation_drift_units gauge\n")
		fmt.Fprintf(w, "reconciliation_drift_units %d\n", len(recon.ActiveDrift()))
	})

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	logger.Info("brokerage service listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
