# Requirements Plan: Event-Driven Brokerage Backend (Alpaca Paper Trading)

Oct 30, 2026 · @Jun · revised Nov 5, 2026 after design review (see `GLOSSARY.md` and `docs/adr/`) · scope reduced Nov 14, 2026 (see "Left out on purpose")

## Purpose and goals

This project is an event-driven brokerage backend, built against Alpaca's paper-trading API, that proves production-style correctness skills for ledger, payments and trading engineering roles, at Alpaca first and at exchanges and other fintech companies after it.

It must demonstrate three outcomes:

1. **Correctness under failure:** a ledger that stays balanced when events are duplicated, reordered or lost, with lost events detected by reconciliation and recovered by backfill.
2. **Eventing fluency:** a transactional outbox, Kafka consumers and PostgreSQL, written in Go.
3. **Domain fluency:** the order lifecycle, double-entry accounting and reconciliation against a real brokerage API.

**Success measure:** a public repo, a design doc and a chaos-test writeup that a hiring manager can review in 10 minutes.

## Scope

The project covers the order-to-ledger path end to end, and nothing that needs real money or a front end.

**In scope**

- Order service, event backbone, double-entry ledger, reconciliation job
- Broker Gateway with a Fake Broker (used by all tests) and an Alpaca adapter
- Structured logs, a few metrics, docker compose, automated tests

**Out of scope**

- Real-money trading, live accounts, or any custody of funds
- Web or mobile UI (a CLI or curl scripts are enough)
- Tax, margin, options and crypto logic
- Real Customer deposits and withdrawals (Customers are funded by an admin operation)
- Live-account regulatory fees (SEC, TAF, CAT)

**Left out on purpose**

These were in the earlier plan. Each one is real production work, but none of them teaches the correctness concepts this project is for. The design doc says what each would add.

| Left out | What the project does instead |
| --- | --- |
| OAuth 2.0 with Keycloak (was FR-18) | The Customer is named by an `X-Customer-ID` header, with no authentication |
| Helm chart, kind cluster and in-cluster TLS (was FR-19) | docker compose only |
| Standby outbox relay with a Postgres advisory lock | One relay process, restarted if it dies |
| Dead-letter topic and replay tool (was FR-7) | A message the consumer can't process stops the consumer and is logged; C9 replays by resetting the consumer group |
| Balance query with an as-of timestamp (was FR-12) | Current balances only |
| Proposed adjusting entries (was FR-15) | Reconciliation reports drift and stops there |
| Market data streaming (was FR-16 and FR-17) | Nothing; it fits a separate project better |
| k6 load test and latency targets (was NFR-5) | No performance claim |
| Grafana dashboard | Metrics are exposed and read directly |

**Constraints**

- Alpaca paper-trading environment only; API keys come from environment variables and are never committed
- Alpaca's Trading API allows about 200 requests per minute per account; anything heavier runs against the Fake Broker
- Solo build, part-time
- Free or local tooling only (Docker, Redpanda or Kafka, PostgreSQL)

**Assumptions**

- Alpaca's paper API stays available for smoke tests; all chaos and load tests use the Fake Broker
- All Customers trade through one Alpaca paper account, the Omnibus Account (ADR 0001)
- Paper trading simulates no fees, so Fees in the ledger come only from the Fake Broker
- Go is the primary language; Java is acceptable for any component where it speeds delivery

## Functional requirements

There are 14 requirements across five areas, and all of them are Must-have. IDs keep their original numbers, so the gaps are the requirements that were left out.

| ID | Area | Requirement | Priority |
| --- | --- | --- | --- |
| FR-1 | Orders | REST API (OpenAPI 3.0) to create, get and cancel orders; the Customer is named by the `X-Customer-ID` header | Must |
| FR-2 | Orders | Idempotency-Key header, scoped per Customer: the same key returns the original result and never creates a second order; a request still in flight returns 409; the same key with a different body returns 422; keys are kept for 24 hours | Must |
| FR-3 | Orders | Forward orders through the Broker Gateway with timeout, retry and backoff (including 429s); the Client Order ID is derived from the Customer and Idempotency-Key; an ambiguous outcome sets UNKNOWN, resolved by looking up the Client Order ID with backoff for about 30 s and, if still not found, resubmitting with the same Client Order ID; an order is never marked REJECTED on a guess | Must |
| FR-4 | Orders | Order Status (UNKNOWN, NEW, ACCEPTED, PARTIALLY\_FILLED, FILLED, CANCELED, REJECTED, EXPIRED) is derived from recorded facts and only moves forward; a late event is recorded but never moves Status backward (ADR 0004) | Must |
| FR-5 | Events | Transactional outbox: the state change and its event commit in one DB transaction; a single relay process publishes unpublished rows to Kafka in order and picks up where it left off after a restart | Must |
| FR-6 | Events | Versioned event schemas, keyed by Customer ID so each Customer's events stay ordered | Must |
| FR-8 | Ledger | Double-entry journal: each Journal Entry has at least 2 Postings with signed amounts, and Postings sum to zero in every Unit; shares move against a Street Account (ADR 0002) | Must |
| FR-9 | Ledger | Journal Entries are immutable; corrections are made with Reversing Entries | Must |
| FR-10 | Ledger | Each Fill is posted exactly once, keyed by its Fill Identity (Order plus cumulative filled quantity) under a unique constraint; the consumer commits its Kafka offset only after the DB commit; replaying any event range gives identical balances (ADR 0003) | Must |
| FR-11 | Ledger | Post every new Fill whatever the Order Status, including partial Fills, Fees and out-of-order Fills; Fills beyond the Order quantity are posted and raise an alert | Must |
| FR-13 | Reconciliation | Scheduled job compares each Street Account with the Omnibus Account at Alpaca: cash, and position quantity per symbol | Must |
| FR-14 | Reconciliation | Report drift per Unit (expected, actual, difference) as a metric and a structured log, only when the identical difference persists across consecutive runs | Must |
| FR-20 | Fills | Ingest Fills from Alpaca's `trade_updates` stream; after every reconnect and on a timer, backfill missed Fills from the REST FILL activities | Must |
| FR-21 | Ledger | Opening entry for the Omnibus Account's starting cash against Firm Capital; an admin-only Customer Funding operation that is refused if it would allocate more than Firm Capital holds | Must |

## Non-functional requirements

Correctness comes first, and the project makes no performance claim.

| ID | Category | Requirement | How it is verified |
| --- | --- | --- | --- |
| NFR-1 | Correctness | Postings sum to zero in every Unit at all times, and no Customer position goes negative | Invariant check after every test and chaos run |
| NFR-2 | Delivery | At-least-once delivery at every boundary, with idempotent receivers; no reliance on exactly-once | Duplicate-injection tests |
| NFR-3 | Ordering | Per-Customer ordering via the Kafka partition key and a single active relay; out-of-order Fills must still converge to the right balance | Reordering tests |
| NFR-4 | Recovery | Any consumer or the relay can be killed and restarted without losing or double-counting events | Crash tests |
| NFR-6 | Observability | Structured logs with correlation IDs; two metrics exposed for scraping: ledger consumer lag and reconciliation drift | Chaos tests read the metrics and logs |
| NFR-7 | Security | No secrets in the repo | Secret scan in CI |
| NFR-8 | Testability | At least 80% line coverage on the ledger and Order Status derivation; integration tests run against real Postgres and Kafka containers | CI coverage report |
| NFR-9 | Reproducibility | One docker compose command starts the full stack locally | README walkthrough on a clean machine |

## Architecture overview

```mermaid
flowchart LR
    client["Client (CLI / curl)"]

    subgraph ordersvc["Order service"]
        api["Order API"]
        fills["Fill ingestion<br/>stream + backfill"]
        relay["Outbox relay"]
    end

    orderdb[("Order DB<br/>orders, idempotency_keys, outbox")]

    subgraph broker["Broker Gateway"]
        fake["Fake Broker<br/>(all tests)"]
        alpaca["Alpaca adapter<br/>(paper Omnibus Account)"]
    end

    kafka[["Kafka / Redpanda<br/>keyed by customer_id"]]
    ledger["Ledger consumer"]
    ledgerdb[("Ledger DB<br/>ledger_accounts, journal_entries, postings")]
    recon["Reconciliation job"]
    obs["Logs + metrics"]

    client -->|"request + X-Customer-ID"| api
    api -->|"Order + outbox row, one transaction"| orderdb
    api -->|"submit / cancel / look up by Client Order ID"| broker
    broker -->|"Fills"| fills
    fills -->|"Order facts + outbox row, one transaction"| orderdb
    relay -->|"read unpublished rows"| orderdb
    relay -->|"publish"| kafka
    kafka -->|"order events"| ledger
    ledger -->|"Journal Entry, unique Fill Identity"| ledgerdb
    recon -->|"Street Account balances"| ledgerdb
    recon -->|"cash + positions"| broker
    recon -->|"drift metric + log"| obs
```

An Order and its event commit together in the order database; the relay publishes the event to Kafka. Fills arrive from the Broker Gateway (the stream, plus backfill), the ledger consumer turns each new Fill into a balanced Journal Entry, and reconciliation checks the Street Accounts against the Omnibus Account at Alpaca.

**Key design decisions**

| Decision | Choice | Why |
| --- | --- | --- |
| Account model | One Omnibus Account at Alpaca; Customers exist only in our ledger (ADR 0001) | Paper trading has no sub-accounts; the Broker API sandbox adds setup and its eligibility is unclear |
| Delivery semantics | At-least-once delivery plus idempotent receivers | Exactly-once does not extend to an external database, so idempotent writes are needed either way |
| Event publishing | Transactional outbox, one relay process | Avoids the dual-write problem; one relay keeps each Customer's events in order. A standby under a Postgres advisory lock would remove the restart delay; the design doc covers it |
| Partition key | customer\_id | Keeps one Customer's events in order while spreading load across Customers |
| Ledger design | Signed Postings balanced per Unit, immutable Journal Entries, Reversing Entries for corrections (ADR 0002) | Auditable, puts share quantities under the zero-sum check, and any balance can be rebuilt by replaying entries |
| Fill dedupe | Fill Identity = Order plus cumulative filled quantity (ADR 0003) | The stream and the REST backfill share no documented ID |
| Order Status | Derived from facts, forward-only (ADR 0004) | Arrival order cannot change the result; nothing gets stuck waiting for a missing event |
| Broker access | Broker Gateway interface; Fake Broker first, Alpaca adapter later | Fills on demand, any time, with injectable faults; avoids rate limits and market hours |
| Drift detection | Report only differences that persist across consecutive runs | In-flight events vanish between runs; a watermark is more precise but costs more (design doc covers it) |
| Language | Go for the services | Simple concurrency, small static binaries and mature Kafka and Postgres clients suit small networked services |
| Message broker | Redpanda or Kafka | Same client protocol; Redpanda is lighter to run locally |

## Data model

The order service's database holds three tables; the ledger's holds three.

| Table | Key columns | Notes |
| --- | --- | --- |
| orders | id, client\_order\_id (unique), customer\_id, symbol, side, qty, filled\_qty, accepted, terminal\_reason, status, version, created\_at | One row per Order; Status is computed from the fact columns; `version` guards concurrent updates |
| idempotency\_keys | customer\_id, key, request\_hash, response, state, created\_at | Unique on (customer\_id, key); kept for 24 hours |
| outbox | id, aggregate\_id, event\_type, payload, created\_at, published\_at | Written in the same transaction as the Order change; the relay sets `published_at` |
| ledger\_accounts | id, owner (a Customer or the firm), kind (cash, position, street, firm\_capital), unit | One cash Ledger Account per Customer, one position Ledger Account per Customer per symbol, one Street Account per Unit; Fees pass through from Customer cash to Street USD, so there is no fees account |
| journal\_entries | id, order\_id, cum\_filled\_qty, source\_event\_id, description, posted\_at | Unique on (order\_id, cum\_filled\_qty) for Fill entries: the Fill Identity that makes posting idempotent |
| postings | id, entry\_id, ledger\_account\_id, unit, amount (signed) | At least 2 per entry; amounts sum to zero per Unit, enforced in the posting function |

**Event envelope** (all events): `event_id`, `event_type`, `schema_version`, `customer_id`, `occurred_at`, `order_id`, `payload`. Core types are `order.accepted`, `order.fill`, `order.canceled`, `order.rejected` and `order.expired`. Each Fill event carries the per-execution quantity, price and Fee, the Order's cumulative filled quantity after it, and the Broker's execution ID when present. Fills are deduplicated by Fill Identity, not by `event_id` or execution ID.

**Sign convention:** positive means the firm holds it, negative means the firm owes it. Customer balances are therefore negative.

**Worked example:** a 10-share AAPL buy filled at 100.00 with a 0.01 Fee from the Fake Broker posts:

| Ledger Account | USD | AAPL |
| --- | --- | --- |
| Customer cash | +1,000.01 | |
| Street USD | −1,000.01 | |
| Street AAPL | | +10 |
| Customer AAPL | | −10 |

USD sums to zero and AAPL sums to zero.

## Failure scenarios and chaos tests

Each scenario below becomes an automated test, and the results become the chaos-test writeup. Every test ends by asserting NFR-1; every test except C8 and C10 also ends with a reconciliation run showing zero drift. All scenarios run against the Fake Broker.

| # | Scenario | Injected fault | Expected behavior |
| --- | --- | --- | --- |
| C1 | Duplicate events | Publish the same Fill event 3 times | Exactly one Journal Entry; balances unchanged after the first |
| C2 | Out-of-order events | Deliver Fill 2 before Fill 1, and a cancel before its accept | Balances and Order Status converge to the same result as in-order delivery |
| C3 | Consumer crash | Kill the ledger consumer after the DB commit but before the offset commit, then restart | No lost or double-counted events; lag drains to 0 |
| C4 | Outbox relay crash | Kill the relay after commit but before publish, then restart it | The restarted relay publishes the event; no event lost, and a re-published event is deduplicated by the consumer |
| C5 | Upstream timeout | Broker call times out after the order was actually accepted | Order marked UNKNOWN, then resolved by Client Order ID; no duplicate order |
| C6 | Partial fills | Three partial Fills summing to the order quantity | Position and cash match the sum of Fills; Order ends FILLED |
| C7 | Kafka outage | Stop Kafka for 60 s while orders are being submitted | Orders still commit with their outbox rows; the relay retries and publishes them once Kafka is back; no data loss or manual action |
| C8 | Drift injection | Post a balanced but wrong Journal Entry against a Street Account | Reconciliation reports the exact Unit and difference after two consecutive runs |
| C9 | Replay | Reset the consumer group and replay all events | Final balances are identical to the original run |
| C10 | Lost Fill | Drop a Fill during a stream disconnect | Reconciliation reports the drift; backfill posts the missing Fill and drift returns to zero |

Each test records the fault, the observed behavior and the outcome, so the writeup shows real evidence, including any bugs the tests exposed and how they were fixed.

## Acceptance criteria and definition of done

A milestone is done only when its criteria pass in CI, not when the code merely exists.

| Milestone | Acceptance criteria |
| --- | --- |
| M1: Ledger core and Fake Broker | FR-8 to FR-11 and FR-21 pass as unit tests; C1, C2 and C6 pass without infrastructure; NFR-1 holds after every test; real paper `trade_updates` messages and REST FILL activities are recorded as fixtures under `testdata/alpaca/`, and the Fake Broker's messages match their shape |
| M2: Order service | FR-1 to FR-4 pass against the Fake Broker; the same Idempotency-Key twice yields one order; C5 passes |
| M3: Events | FR-5, FR-6 and FR-20 pass; C3, C4, C7 and C9 pass; events for one Customer always land on one partition in order |
| M4: Reconciliation and Alpaca adapter | FR-13 and FR-14 pass; C8 and C10 are detected with the correct Unit and amount; the Alpaca adapter passes a smoke test on paper |
| M5: Proof | The full stack starts with one command (NFR-9); all chaos scenarios (C1 to C10) written up; README and design doc complete |

**Project-level definition of done**

- All 14 requirements pass automated tests in CI
- Public repo with a clean commit history, no secrets, and a passing build badge
- Design doc covering the decisions in the architecture section, the watermark alternative to persistence-based drift detection, and what each item under "Left out on purpose" would add in production
- Chaos-test writeup with real results

## Timeline, risks and mitigations

```mermaid
gantt
    title Five-milestone plan (part-time)
    dateFormat YYYY-MM-DD
    axisFormat %b %d
    section Build
    M1 Ledger core + Fake Broker + fixtures :m1, 2026-11-09, 7d
    M2 Order service                        :m2, after m1, 7d
    M3 Events + Fill ingestion              :m3, after m2, 7d
    M4 Reconciliation + Alpaca adapter      :m4, after m3, 7d
    MVP gate - all requirements pass        :milestone, mvp, after m4, 0d
    M5 Proof - compose, chaos writeup, docs :m5, after m4, 7d
```

The plan has five milestones in the order above: the ledger and Fake Broker come first because everything else needs Fills on demand, and Alpaca is not called until M4 apart from recording fixtures in M1. The chart shows one week per milestone, which M1 has already shown to be too short in learning mode; re-date it once M1 is done. Nothing left in the plan is optional: the ledger, chaos tests and reconciliation are what the project is for.

**Risks**

| Risk | Likelihood | Impact | Mitigation |
| --- | --- | --- | --- |
| Scope creep into extra features (margin, options, UI, or anything under "Left out on purpose") | High | High | Both lists are fixed; new ideas go to a backlog until M5 is done |
| Fake Broker diverges from real Alpaca behavior | Medium | High | Record real paper messages as fixtures in M1 and check the Fake Broker against them; smoke-test the adapter in M4 |
| Alpaca paper API rate limits or downtime slow testing | Medium | Medium | All chaos and load tests run against the Fake Broker; only smoke-test the live API |
| Go learning curve slows the first milestones | Medium | Medium | Keep services small and idiomatic; fall back to Java for one component if it is blocking |
| Out-of-order Fills are harder than expected | Medium | High | Built in M1 with C2 written first; Order Status is derived from facts (ADR 0004) |
| Local Kafka setup eats days | Medium | Low | Start from a docker compose file early; use Redpanda; time-box setup to one day |
| Project stalls after the first weeks | Medium | High | Work in the weekly milestones above and push to the public repo after each one |

## Portfolio deliverables

The code is only half the value; these artifacts are what a hiring manager will actually read.

- **README:** problem, architecture diagram, one-command quickstart, and a table of requirements against test results
- **Design doc:** key decisions with trade-offs, including at-least-once plus idempotency versus exactly-once, outbox versus dual writes, one relay versus an active relay with a standby, partition key choice, the omnibus model, Fill Identity, how out-of-order events are handled, persistence versus watermark reconciliation, and what was left out and why
- **Chaos-test writeup:** the C1 to C10 results, including any bugs found and fixed
- **CI pipeline:** build, unit and integration tests, coverage, and a secret scan on every push

**Interview talking points**

- Every boundary is at-least-once and every receiver is idempotent: the Broker (Client Order ID), the relay (idempotent consumers) and the ledger (Fill Identity)
- Why a ledger needs idempotent consumers, and the concrete duplicate-event bug the test caught
- How the UNKNOWN order state avoids double orders after a timeout
- Why the ledger posts a Fill that arrives after a cancel
