# Event-Driven Brokerage Backend

A Go brokerage backend demonstrating **production-style financial correctness under failure**: a double-entry multi-unit ledger, an idempotent Order Service with fact-derived Order Status, a transactional outbox + Kafka/Redpanda event backbone, an Alpaca paper-trading adapter + deterministic Fake Broker, and a persistence-based Reconciliation & Backfill loop.

> **For reviewers (10-minute walkthrough):** Start with the architecture below, inspect the 10 automated chaos scenarios in [docs/chaos-writeup.md](docs/chaos-writeup.md), and read the design tradeoffs in [docs/design.md](docs/design.md) and [docs/adr/](docs/adr/).

## Why this project exists

Brokerage and payments systems fail in ways that silently corrupt money or share balances: duplicate fill events, out-of-order cancels/fills, upstream broker timeouts, consumer crashes between DB commit and Kafka offset commit, and dropped WebSocket events.

This project proves three invariants end to end:
1. **Correctness under failure:** Postings sum to zero in every Unit (USD and every stock symbol) at all times; duplicate, reordered, or replayed events never double-count; lost fills are detected by reconciliation and recovered via REST backfill.
2. **At-least-once + idempotent receivers everywhere:** Client Order ID at the Broker, Idempotency-Key at the Order API, Transactional Outbox at the DB/Kafka boundary, and composite Fill Identity `(BrokerOrderID, CumulativeFilledQty)` at the Ledger.
3. **Domain fluency:** Omnibus accounting (Street Accounts, Firm Capital, Customer cash & positions), immutable Journal Entries with Reversing Entries, exact decimal arithmetic (`shopspring/decimal`), and Alpaca paper API wire compatibility.

## Architecture

```mermaid
flowchart LR
    client["Client (CLI / curl)"]
    subgraph ordersvc["Order Service"]
        api["REST API (Idempotency-Key)"]
        fills["Fill Ingestion (Stream + Backfill)"]
        relay["Outbox Relay"]
    end
    orderdb[("Order DB\norders, idempotency_keys, outbox")]
    subgraph broker["Broker Gateway"]
        fake["Fake Broker (chaos tests)"]
        alpaca["Alpaca Paper Adapter"]
    end
    kafka[["Kafka / Redpanda\npartitioned by customer_id"]]
    ledger["Ledger Consumer"]
    ledgerdb[("Ledger DB\naccounts, journal_entries, postings")]
    recon["Reconciliation Job"]

    client -->|"X-Customer-ID + Idempotency-Key"| api
    api -->|"Order + Outbox (1 tx)"| orderdb
    api -->|"Submit / Cancel / Lookup"| broker
    broker -->|"trade_updates / REST FILL"| fills
    fills -->|"Facts + Outbox (1 tx)"| orderdb
    relay -->|"Poll unpublished"| orderdb
    relay -->|"Publish"| kafka
    kafka -->|"order.* events"| ledger
    ledger -->|"Unique Fill Identity"| ledgerdb
    recon -->|"Street Accounts"| ledgerdb
    recon -->|"Cash + Positions"| broker
```

## Quickstart

### Run all unit & chaos tests (C1–C10, zero external infrastructure)
```bash
go test -race -v ./...
```

### Run the local service
```bash
go run ./cmd/brokerage
```

### Run the full stack with Postgres + Redpanda (Docker Compose)
```bash
docker compose up --build
```

### Example API flow
```bash
# Fund a Customer from Firm Capital (FR-21)
curl -X POST http://localhost:8080/v1/admin/fund \
  -H 'Content-Type: application/json' \
  -d '{"customer_id":"jun","amount":"5000"}'

# Submit an idempotent order (FR-1, FR-2)
curl -X POST http://localhost:8080/v1/orders \
  -H 'Content-Type: application/json' \
  -H 'X-Customer-ID: jun' \
  -H 'Idempotency-Key: ord-2026-001' \
  -d '{"symbol":"AAPL","side":"buy","qty":"10"}'

# Verify ledger invariants (NFR-1) and Prometheus metrics (NFR-6)
curl http://localhost:8080/v1/ledger/invariants
curl http://localhost:8080/metrics
```

## Requirements & Verification Matrix

| Requirement | Implementation | Verified By |
| --- | --- | --- |
| **FR-1 / FR-2** REST API + Idempotency-Key (24h, 409, 422) | `internal/orders/http.go`, `store.go`, `docs/openapi.yaml` | `internal/orders/orders_test.go` |
| **FR-3** Broker retry/429 + UNKNOWN resolution by Client Order ID | `internal/orders/service.go`, `internal/broker/gateway.go` | `TestC5UpstreamTimeoutAfterAccept...` |
| **FR-4** Fact-derived forward-only Order Status (ADR 0004) | `internal/orders/status.go` | `TestDerivedOrderStatusIsOrderIndependent...` |
| **FR-5 / FR-6** Transactional outbox + Customer-keyed events | `internal/outbox/relay.go`, `internal/events/` | `scenario/chaos_m3_test.go` (C4, C7) |
| **FR-8 / FR-9** Double-entry per Unit + Reversing Entries (ADR 0002) | `internal/ledger/entry.go`, `ledger.go` | `internal/ledger/entry_test.go`, `reversal_test.go` |
| **FR-10 / FR-11** Composite Fill Identity + anomaly warnings (ADR 0003, 0006) | `internal/ledger/fill.go`, `internal/consumer/` | `dedupe_test.go`, `warning_test.go`, C1/C2/C3/C6/C9 |
| **FR-13 / FR-14 / FR-20** Reconciliation + persistent drift + backfill | `internal/reconcile/reconcile.go`, `internal/alpaca/` | `scenario/chaos_m4_test.go` (C8, C10) |
| **FR-21** Omnibus opening + atomic Firm Capital funding cap | `internal/ledger/ledger.go`, `internal/store/postgres/` | `internal/ledger/funding_test.go`, `reversal_test.go` |

## Documentation

- [Design Doc & Tradeoffs](docs/design.md)
- [Chaos Test Writeup (C1–C10)](docs/chaos-writeup.md)
- [Architecture Decision Records](docs/adr/)
- [Domain Glossary](GLOSSARY.md)
- [OpenAPI 3.0 Spec](docs/openapi.yaml)
- [Interview Prep & Design Defense Guide](docs/interview-prep.md)
