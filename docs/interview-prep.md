# Interview Prep & Design Defense Guide

Use this guide to walk interviewers through the project with confidence. Every answer ties directly to code and ADRs in this repo.

---

## 1. The 60-Second Elevator Pitch

> "I built an event-driven brokerage backend in Go targeting Alpaca's paper-trading API, focused on **financial correctness under failure** — duplicates, out-of-order events, broker timeouts, service crashes, and dropped WebSocket fills.
>
> It has four core pieces: an **idempotent Order Service** with fact-derived forward-only status and a transactional outbox; a **Kafka/Redpanda event backbone** partitioned by `customer_id`; an **immutable double-entry multi-unit Ledger** using signed exact-decimal Postings and composite Fill Identity deduplication; and a **persistence-based Reconciliation & Backfill job** that detects drift between our Street Accounts and the Broker.
>
> All 10 chaos scenarios (C1–C10) run deterministically under `go test -race` against a Fake Broker that speaks Alpaca's wire format."

---

## 2. High-Probability Interview Questions & Model Answers

### Q1: Why signed Postings balanced per Unit instead of traditional Debit/Credit columns?
- **Answer:** With traditional debit/credit, you have to remember normal-balance rules per account type (assets increase on debit, liabilities on credit). With signed Postings (ADR 0002), **one sign convention governs every account**: positive = firm holds it, negative = firm owes it. And because every Posting has a `Unit` (`USD`, `AAPL`, …), **one rule** (`sum(amount) == 0` for every Unit) validates both cash and share movements in a single `ZeroSumCheck`.
- **Tradeoff:** External accountants are used to debit/credit displays, so a reporting UI would map positive/negative to debit/credit at presentation time.

### Q2: Why composite Fill Identity `(BrokerOrderID, CumulativeFilledQty)` instead of `event_id` or `execution_id`?
- **Answer:** `event_id` changes if the outbox or backfill re-emits the same fill. And Alpaca's WebSocket `trade_updates` stream and REST `/v2/account/activities/FILL` endpoint don't guarantee a matching `execution_id` (ADR 0003). Both *always* report `order_id` and cumulative filled quantity, so `(order_id, cum_qty)` uniquely identifies each execution across stream, replay, and backfill.
- **Edge case:** What if the same Fill Identity arrives with a *different* price or fee? We don't silently skip it — we compare the Postings inside the same transaction (`samePostings`) and return `ErrFillConflict` so an operator investigates.
- **Formatting detail:** `decimal.String()` normalizes `10` and `10.0` to the same key so wire formatting differences between stream and REST never bypass deduplication.

### Q3: Why do you refuse Customer Funding when Firm Capital would go above zero, but *never* refuse a Fill that overdraws a Customer?
- **Answer (ADR 0006 — "Facts are flagged, decisions are refused"):** A Fill is a **fact** that already happened at the Broker. Refusing it wouldn't undo the trade — it would just make our ledger lie and drift from the Broker. So Fills are always posted and return structured `Warning`s (`Overfill`, `NegativePosition`, `OverdrawnCash`, `NegativeFee`). Customer Funding and Reversals are **our own decisions**, so refusing them is free and prevents promising Customers more cash than the Omnibus Account holds.

### Q4: How do you prevent two concurrent Customer Fundings (or Funding + Opening Reversal) from over-allocating Firm Capital?
- **Answer:** Inside `Store.Atomically`, we acquire a lock (`sync.Mutex` in `MemoryStore`, `pg_advisory_xact_lock` in `postgres.LedgerStore`) in the **same transaction** as reading Postings, checking `sum(FirmCapital) + delta <= 0`, and appending the entry.
- **Why not `SERIALIZABLE` isolation?** `SERIALIZABLE` aborts one transaction and pushes retry boilerplate onto every caller. Since funding/reversals are rare, queuing briefly on a transaction-scoped advisory lock is simpler, explicit in code, and has zero retry complexity.
- **Why not store a cached `firm_capital_balance` column?** Balances are always derived from Postings so the ledger can never have a cached balance disagree with its journal entries.

### Q5: How do you handle reversing the opening entry and re-opening the Omnibus Account without mutating stored rows?
- **Answer:** Stored entries are immutable (enforced by a Postgres trigger). Reversing an entry posts a new Reversing Entry with `Reverses: originalID`, negated Postings, and unique `Key: ReversalKey(originalID)` (which prevents double-reversal atomically). Because the first opening entry stays in the store, `OpeningKey(n)` is numbered (`opening:1`, `opening:2`, …). `OpenOmnibusAccount` checks inside `Atomically` whether the latest `opening:n` has a `ReversalKey(entry.ID)` — if not, it refuses with `ErrOmnibusAccountAlreadyOpen`; if it was reversed, it opens under `opening:n+1`.

### Q6: Walk me through what happens when the Broker call times out (Scenario C5).
- **Answer:**
  1. `CreateOrder` derives a deterministic `ClientOrderID = sha256(customerID:idempotencyKey)` and claims the `Idempotency-Key` as `in_flight` in DB.
  2. `SubmitOrder` times out → ambiguous outcome (the Broker *may* have accepted it!).
  3. We **never guess `REJECTED`**. We mark the order `UNKNOWN` and call `LookupByClientOrderID` with backoff.
  4. If found at the Broker → we record its `BrokerOrderID`, mark `ACCEPTED`, write the outbox row, and complete the Idempotency-Key. Zero duplicate orders!
  5. If not found after lookup backoff → safe to resubmit using the **exact same `ClientOrderID`** (which Alpaca enforces as unique).

### Q7: Why use a Transactional Outbox instead of publishing to Kafka right after the DB commit?
- **Answer:** Publishing after DB commit is the **dual-write problem**: if the process crashes between DB commit and Kafka publish, the order exists in Postgres but the Ledger never hears about it. Publishing *before* DB commit can emit an event for a rolled-back transaction. Writing the Order update and the `outbox` row in **one ACID transaction** makes them atomic; the relay polls unpublished rows in ID order and publishes to Kafka.
- **What if the relay crashes after Kafka `Produce` but before setting `published_at` (Scenario C4)?** On restart, it re-publishes the row. That's fine because every downstream consumer is idempotent (Fill Identity deduplicates it).

### Q8: Why partition Kafka by `customer_id`?
- **Answer:** All events for one Customer land on the same partition in strict order (NFR-3), while different Customers scale horizontally across partitions.

### Q9: What happens if the Ledger Consumer crashes after committing to Postgres but before committing the Kafka offset (Scenario C3)?
- **Answer:** On restart, Kafka redelivers the message from the last committed offset. The consumer calls `Ledger.PostFill` again; the Store hits the unique constraint on `FillKey(orderID, cumQty)`, verifies `samePostings`, skips the insert (`Posted: false`), and commits the Kafka offset. Zero double-counting, zero lost events.

### Q10: Why derive Order Status from facts instead of a state machine (ADR 0004, Scenario C2)?
- **Answer:** Broker events can arrive out of order (e.g., `canceled` before `new`, or Fill 2 before Fill 1). A strict FSM has to reject or buffer out-of-order events, risking stuck orders if a predecessor never arrives. By recording monotonic facts (`accepted`, `filled_qty = max(...)`, `terminal_reason`) and computing `DeriveStatus(facts)` every time, the result is **order-independent and forward-only** (a late `new` never moves a `CANCELED` order backward).

### Q11: Why report reconciliation drift only after two consecutive runs instead of immediately (or using watermarks)?
- **Answer:** A Fill that just executed at Alpaca may still be in flight through Kafka when Reconciliation snapshots the Broker and Ledger. Reporting immediately would page on-call for every active trade. Requiring the **exact same non-zero difference** across two consecutive runs suppresses transient in-flight noise with zero coordination.
- **Watermark alternative:** Tagging snapshots with a synchronized cursor is more precise and detects drift in 1 run, but external brokerage REST APIs don't expose a global monotonic sequence number across `/v2/account` and `/v2/positions`.

### Q12: How do you recover a Fill that was dropped during a WebSocket disconnect (Scenario C10)?
- **Answer:** Two layers of defense:
  1. **Reconciliation** detects persistent drift in `Street(USD)` and `Street(symbol)` after 2 consecutive runs.
  2. **Backfill (`BackfillFills`)** polls Alpaca's REST `/v2/account/activities/FILL` endpoint (on reconnect and on a timer) and feeds every activity into `OrderService.ApplyBrokerEvent` → Outbox → Ledger Consumer. Already-posted Fills are deduplicated by Fill Identity; the missing Fill posts cleanly, and the next reconciliation run returns to zero drift.
