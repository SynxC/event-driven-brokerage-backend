# Design Document: Event-Driven Brokerage Backend

This document records the core architectural decisions behind the brokerage backend, why each option was chosen, its pros and cons, and what was deliberately left out of scope.

---

## 1. Omnibus Account Model (ADR 0001)

- **Choice:** One Omnibus Account at Alpaca; individual Customers exist only inside our double-entry Ledger. Every Customer's cash and share positions are mirrored against firm-level **Street Accounts** (one per Unit: `Street(USD)`, `Street(AAPL)`, …) and **Firm Capital**.
- **Why it's the best choice here:** Alpaca's paper-trading API provides a single account without sub-accounts. Mirroring the Broker in Street Accounts lets Reconciliation compare `Street(Unit)` directly against Alpaca's cash and positions in `O(units)` time without summing every Customer.
- **Pros:** Exact 1:1 reconciliation boundary with the Broker; zero setup needed per Customer or symbol; clean separation between Firm Capital and Customer entitlements.
- **Cons:** Requires strict internal accounting (no real bank segregation at the broker); Firm Capital must be protected against over-allocation (solved via ADR 0006).

---

## 2. Signed Postings Balanced Per Unit & Immutable Entries (ADR 0002, FR-8, FR-9)

- **Choice:** Every `Posting` carries `(Account, SignedDecimalAmount)` where the Account carries its `Unit` (`USD`, `AAPL`, …). Positive means the firm holds it; negative means the firm owes it. A `JournalEntry` is accepted only if it has `≥ 2` Postings and sums to `0` in **every** Unit. Stored entries are immutable (enforced by a PostgreSQL `BEFORE UPDATE OR DELETE` trigger in `migrations/002_ledger.sql`); mistakes are corrected only with **Reversing Entries** carrying `Reverses: originalID` and unique `ReversalKey(originalID)`.
- **Why it's the best choice here:** Eliminates debit/credit sign confusion across asset vs liability accounts, brings share quantities under the exact same zero-sum invariant as cash, and guarantees any balance can be rebuilt from Postings at any time.
- **Pros:** Single invariant (`sum(amount) == 0 per Unit`); full audit trail; exact decimal arithmetic (`shopspring/decimal`, `NUMERIC(28,10)` in Postgres) avoids floating-point rounding on fractional shares.
- **Cons:** Querying a balance sums Postings (in production at scale, you'd add periodic balance snapshots/checkpoints while still keeping Postings as the source of truth).

---

## 3. Facts Are Flagged, Decisions Are Refused (ADR 0006)

- **Choice:**
  - **Fills** are facts that already happened at the Broker → **never refused** for business anomalies (overfills, negative positions, overdrawn cash, negative rebate fees). They are posted so the Ledger matches reality at the Broker, and returned as structured `Warning`s.
  - **Customer Funding** and **Reversing Entries** are our own decisions → **refused** if they would take `FirmCapital()` above zero, checked under an uninterrupted atomic lock (`sync.Mutex` in `MemoryStore`, `pg_advisory_xact_lock` in `postgres.LedgerStore`).
- **Why an explicit lock instead of `SERIALIZABLE` retries or a stored balance?**
  - `SERIALIZABLE` pushes retry loops onto every caller and hides correctness in a transaction isolation setting.
  - A stored balance violates "balances are always derived from Postings".
  - Funding and reversals are rare relative to Fills, so queuing briefly on a Firm Capital lock has negligible contention cost while guaranteeing zero over-allocation under concurrency.

---

## 4. Composite Fill Identity Over Execution ID (ADR 0003, FR-10)

- **Choice:** Deduplicate Fills by `(BrokerOrderID, CumulativeFilledQty)` enforced by a unique key constraint (`fill:<orderID>:<cumQty>`) inside the Store atomically with the insert.
  - Same identity + same Postings → idempotent skip (`Posted: false`, no error, no duplicate warning).
  - Same identity + different Postings → `ErrFillConflict` (refused so conflicting reports are surfaced, never silently ignored).
- **Why it's the best choice here:** Alpaca's `trade_updates` WebSocket stream and REST `/v2/account/activities/FILL` backfill do not guarantee a shared execution ID, whereas both always report `order_id` and `cum_qty`/`filled_qty`. Using `decimal.String()` normalizes `10` and `10.0` to the same key.
- **Pros:** Works identically across stream retries, Kafka replays, and REST backfill; no check-then-insert race condition (`SAVEPOINT` in Postgres keeps the tx usable on unique violation).
- **Cons:** Assumes cumulative filled quantity strictly increases per fill on an order (true for equity executions).

---

## 5. At-Least-Once Delivery + Idempotent Receivers vs. Kafka Exactly-Once (NFR-2)

- **Choice:** At-least-once delivery at every boundary, paired with idempotent receivers:
  1. **Client → Order API:** `Idempotency-Key` scoped per Customer (24h TTL, 409 in-flight, 422 payload mismatch).
  2. **Order Service → Broker:** Deterministic `ClientOrderID = sha256(customerID:idempotencyKey)` + `UNKNOWN` state resolved via lookup before resubmission (C5).
  3. **Order DB → Kafka:** Transactional Outbox (`orders` + `outbox` commit in one DB transaction) + single relay process (C4, C7).
  4. **Kafka → Ledger DB:** Consumer commits Kafka offset **only after** the Ledger DB commits; Fill Identity deduplicates redeliveries (C3, C9).
- **Why not Kafka Exactly-Once Semantics (EOS)?** Kafka EOS only covers Kafka-to-Kafka pipelines; it cannot span an external PostgreSQL transaction without 2PC. Since the Ledger DB must be idempotent anyway, at-least-once + idempotent writes is simpler, faster, and has zero distributed transaction coordinator risk.

---

## 6. Transactional Outbox & Single Relay vs. Dual Writes / Standby Advisory Lock (FR-5, NFR-3)

- **Choice:** Write Order state changes and `outbox` rows in one DB transaction; a single relay process polls unpublished rows in `id` order, publishes to Kafka keyed by `customer_id`, and sets `published_at`.
- **Why not dual writes (DB commit then Kafka publish in the request handler)?** A crash between DB commit and Kafka publish silently loses the event; reversing the order can publish an event for a rolled-back DB write.
- **Partition key choice (`customer_id`):** Keeps all events for one Customer strictly ordered on one Kafka partition while scaling horizontally across Customers.
- **Production upgrade (standby relay):** Running a single relay incurs a brief restart delay if it crashes. In production, a second standby instance competing for a Postgres session advisory lock (`pg_try_advisory_lock`) provides automatic failover while preserving single-writer ordering.

---

## 7. Fact-Derived, Forward-Only Order Status (ADR 0004, FR-4)

- **Choice:** Store monotonic facts (`accepted`, `filled_qty = max(...)`, `terminal_reason`, `ambiguous`) and derive `Status` deterministically via `DeriveStatus(Facts)`.
- **Why not a strict finite state machine (FSM)?** Network events arrive out of order (e.g., `canceled` before `new`, or Fill 2 before Fill 1). A strict FSM must either reject early events (losing data) or buffer them (leaving orders stuck forever if a predecessor is lost). Fact derivation is commutative and idempotent: arrival order cannot change the final Status.

---

## 8. Persistence-Based Drift Detection vs. Watermark Reconciliation (FR-13, FR-14)

- **Choice:** Reconciliation compares Ledger `Street(Unit)` against Broker cash/positions and reports drift **only when the identical non-zero difference persists across two consecutive runs**.
- **Why not a watermark?** A watermark protocol tags Broker events with sequence numbers/timestamps and compares snapshots at a synchronized cut-off. That requires every event source to share a monotonic clock or sequence cursor, which external broker REST APIs don't provide. Persistence across two runs tolerates in-flight events with zero coordination overhead.
- **Tradeoff:** Detection latency is 2× the reconciliation interval (acceptable for a background audit job), and continuous trading in the exact same symbol could shift the diff amount between runs (a production upgrade would combine a short quiet-window check or per-order fill-set comparison).

---

## 9. Left Out on Purpose (and What Production Would Add)

| Left Out | Current Implementation | What Production Would Add |
| --- | --- | --- |
| OAuth 2.0 / OIDC | `X-Customer-ID` header | JWT validation via IdP, RBAC separating admin funding from customer trading |
| Kubernetes / Helm / mTLS | `docker-compose.yml` | Deployment manifests, HPA, SPIFFE/mTLS, secret manager (Vault/AWS KMS) |
| Standby outbox relay | Single active relay | Active/standby leader election via Postgres advisory lock |
| Dead-letter topic (DLT) | Consumer halts + logs error | DLT with poison-pill isolation and an operator replay CLI |
| As-of historical balances | Current balances only | Snapshot table + indexed `posted_at` range scans |
| Automated adjusting entries | Report drift + stop | Human-in-the-loop approval workflow generating Reversing/Adjusting Entries |
