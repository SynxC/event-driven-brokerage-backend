# M1: Ledger core and Fake Broker

Status: ready-for-agent

## Problem Statement

The project exists to prove that a brokerage ledger stays correct when Fills are duplicated, reordered or partial. Nothing can be built or tested yet: there is no ledger, and there is no way to produce Fills on demand. Alpaca's paper account only fills during market hours, fills randomly, is limited to about 200 requests per minute and cannot be told to send a duplicate or out-of-order Fill. The developer needs the ledger's correctness proven first, without any infrastructure, and needs a Fake Broker that behaves like Alpaca closely enough that everything built on it later still holds against the real Broker.

## Solution

A ledger, usable as a plain library, that records Journal Entries made of signed Postings balanced per Unit, funds Customers from Firm Capital, posts each Fill exactly once by its Fill Identity, and corrects mistakes only with Reversing Entries. Alongside it, a Fake Broker that emits Fill messages in Alpaca's own `trade_updates` format, from scripted scenarios that can inject duplicates, reordering, partial Fills and Fees, and a single decoder that turns those messages into Fills. Real messages recorded from the Alpaca paper account are kept as fixtures, and the decoder is checked against both the fixtures and the Fake Broker's output, so the Fake Broker is proven to match the real wire format from week 1.

Duplicate (C1), out-of-order (C2, Fill half) and partial-Fill (C6) scenarios pass as tests with no database, Kafka or network.

## User Stories

1. As the developer, I want to open the Omnibus Account with its starting cash, so that the ledger begins from a known balance that matches the Broker.
2. As the developer, I want the opening entry to post the starting cash to Street USD against Firm Capital, so that the firm's stake is recorded as double-entry from the first entry.
3. As the developer, I want a second attempt to open the Omnibus Account to be refused, so that starting cash can never be counted twice.
4. As an admin, I want to fund a Customer with an amount of USD, so that the Customer has cash to trade with.
5. As an admin, I want Customer Funding to move cash from Firm Capital to the Customer's cash Ledger Account, so that every allocated dollar is traceable to the firm's stake.
6. As an admin, I want Customer Funding refused when it would allocate more than Firm Capital holds, so that the firm can never promise Customers more cash than it has at the Broker.
7. As an admin, I want Customer Funding refused for a zero or negative amount, so that funding cannot be used to take cash away from a Customer.
8. As the developer, I want a Customer's Ledger Accounts to be created the first time they are needed, so that funding or a first Fill in a new symbol needs no setup step.
9. As the developer, I want one cash Ledger Account per Customer and one position Ledger Account per Customer per symbol, so that each balance has exactly one home.
10. As the developer, I want one Street Account per Unit, so that what the Broker holds in each Unit is mirrored in one place.
11. As the ledger, I want every Journal Entry to have at least two Postings, so that nothing changes on one side only.
12. As the ledger, I want to refuse any Journal Entry whose Postings do not sum to zero in every Unit, so that money or shares can never appear or disappear.
13. As the ledger, I want every Posting to carry a signed amount and a Unit, so that one rule (sum to zero per Unit) checks correctness.
14. As the developer, I want amounts held as exact decimals, never floating point, so that cents and fractional shares are never rounded away.
15. As the developer, I want positive balances to mean the firm holds something and negative balances to mean the firm owes it, so that every Ledger Account reads the same way.
16. As the ledger, I want a buy Fill to post the Customer's position up and the Street Account for that symbol down in shares, and the Customer's cash and Street USD the opposite way in dollars, so that both the share movement and the cash movement are balanced.
17. As the ledger, I want a sell Fill to post the reverse movements of a buy, so that selling reduces the Customer's position and pays them the proceeds.
18. As the ledger, I want a Fill's Fee posted as its own Postings, charged to the Customer's cash against Street USD, so that Fees are visible separately from the trade amount and the Street Account still matches the cash the Broker deducted.
19. As the ledger, I want a Fill with a zero Fee to post no Fee Postings, so that Fills from the paper account produce no empty lines.
20. As the ledger, I want to identify each Fill by its Order plus the Order's cumulative filled quantity after it, so that the same Fill is recognised whether it arrives from the stream or the backfill.
21. As the ledger, I want a Fill whose Fill Identity has already been posted to be skipped without error, so that duplicates are harmless.
22. As the ledger, I want a Fill whose Fill Identity has been posted but whose quantity, price or Fee differs to be refused and reported, so that conflicting reports of the same Fill are noticed rather than silently ignored.
23. As the ledger, I want each Fill posted independently of the others for the same Order, so that Fills arriving out of order produce the same balances as Fills in order.
24. As the ledger, I want to post every new Fill whatever is known about the Order, so that the ledger always matches what really moved at the Broker.
25. As the ledger, I want a Fill that takes the Order's cumulative filled quantity above the Order quantity to be posted and reported as an overfill, so that money that moved is recorded and the impossible case is flagged.
26. As the ledger, I want a Fill that would leave a Customer holding fewer than zero shares to be posted and reported, so that the ledger matches the Broker while the anomaly is flagged.
27. As the developer, I want to reverse a Journal Entry by posting a Reversing Entry with every Posting negated, so that mistakes are corrected without editing history.
28. As the developer, I want a Reversing Entry to reference the entry it reverses, so that the correction is traceable.
29. As the developer, I want reversing an entry that has already been reversed to be refused, so that a correction cannot be applied twice.
30. As the developer, I want stored Journal Entries and Postings never to change after they are posted, so that the ledger is an audit trail and balances can always be rebuilt.
31. As the developer, I want to query the balance of any Ledger Account, computed from its Postings, so that balances are always derived and never stored separately.
32. As the developer, I want an invariant check that reports every Unit whose Postings do not sum to zero and every Customer position below zero shares, so that every test and chaos run can end by asserting NFR-1.
33. As the developer, I want replaying the same set of Fills in any order into a fresh ledger to produce identical balances, so that replay (C9 later) is proven at the ledger level now.
34. As the developer, I want the Fake Broker to accept a scripted scenario describing an Order and its executions, so that any Fill sequence can be produced on demand at any time of day.
35. As the developer, I want the Fake Broker to emit messages in Alpaca's `trade_updates` format, so that the code that reads them is the same code that will read the real Broker.
36. As the developer, I want a scenario to split an Order into several partial Fills, so that partial-Fill handling (C6) can be tested.
37. As the developer, I want a scenario to deliver any message more than once, so that duplicate handling (C1) can be tested.
38. As the developer, I want a scenario to deliver messages in any chosen order, so that out-of-order handling (C2) can be tested.
39. As the developer, I want a scenario to drop a chosen message, so that a lost Fill can be produced for later milestones (C10).
40. As the developer, I want a scenario to attach a Fee to any Fill, so that Fee posting can be tested even though the paper account charges none.
41. As the developer, I want a scenario to produce cancel, reject and expire messages as well as Fills, so that the full message vocabulary is available to the order service in M2.
42. As the developer, I want Fake Broker scenarios to be deterministic, so that a failing test fails the same way every time.
43. As the developer, I want a decoder that turns a `trade_updates` message into a Fill, so that one piece of code owns the Broker's wire format.
44. As the developer, I want the decoder to read the per-execution quantity and price, the Order's cumulative filled quantity, the Order quantity, side and symbol, and the execution ID when present, so that a Fill carries everything the ledger needs.
45. As the developer, I want the decoder to report messages it cannot read rather than guess, so that a format change at the Broker is noticed immediately.
46. As the developer, I want the decoder to ignore message types that are not Fills, while still parsing them, so that non-Fill events don't reach the ledger as Fills.
47. As the developer, I want real `trade_updates` messages and REST FILL activities recorded from the paper account and kept as fixtures, so that the decoder is tested against what Alpaca really sends.
48. As the developer, I want the fixtures to include at least a full fill, a partial fill if one occurs, a cancel and a lookup by Client Order ID, so that the main message shapes are covered.
49. As the developer, I want a test that runs the decoder over every recorded fixture, so that the decoder is proven against real messages.
50. As the developer, I want a test that runs the decoder over the Fake Broker's output for every scenario, so that the Fake Broker is proven to produce the same message shape as the real Broker.
51. As the developer, I want to record whether the stream's execution ID matches the REST activity ID, so that ADR 0003 can note the answer.
52. As the developer, I want the fixtures to contain no API keys or secrets, so that they can be committed to a public repo.
53. As a reviewer, I want C1, C2 (Fill half) and C6 to run as ordinary tests with no database, Kafka or network, so that the core correctness claims can be checked by running the test suite on a clean machine.
54. As a reviewer, I want every scenario test to end by asserting the invariant check, so that NFR-1 is shown to hold after each one.
55. As the developer, I want the ledger's storage to sit behind the ledger's interface, so that a Postgres store can replace the in-memory one in M3 without changing any test.

## Implementation Decisions

- **Modules.** Three modules are built: the Ledger, the Fake Broker, and the `trade_updates` decoder. A scenario harness used by tests sits on top of all three.
- **Ledger interface.** The Ledger exposes commands to open the Omnibus Account with a starting amount, fund a Customer, post a Fill and reverse a Journal Entry, and queries for a Ledger Account's balance and for the invariant check. Callers never see storage.
- **Ledger Accounts.** Each has an owner (a Customer or the firm), a kind (cash, position, street, firm capital) and a Unit. They are created on first use. There is no fees Ledger Account: Fees are a pass-through charge between the Customer's cash and Street USD.
- **Signed amounts per Unit (ADR 0002).** A Posting has a Ledger Account, a Unit and a signed exact-decimal amount. There is no debit/credit column. A Journal Entry is accepted only if it has at least two Postings and its Postings sum to zero in every Unit. Positive means the firm holds it; negative means the firm owes it.
- **Opening entry.** Street USD plus the starting amount, Firm Capital minus the same. Allowed once.
- **Customer Funding (FR-21).** Firm Capital plus the amount, the Customer's cash minus the amount. Refused if the amount is not positive, or if Firm Capital's balance would go above zero.
- **Posting a Fill.** For a buy of quantity q at price p with Fee f:
  - Customer position: −q in the symbol's Unit;
  - Street Account (symbol): +q;
  - Customer cash: +q·p in USD;
  - Street USD: −q·p;
  - when f is not zero, Customer cash +f and Street USD −f.

  A sell negates the quantity and cash Postings; the Fee Postings stay the same. All Postings for one Fill form one Journal Entry.
- **Fill as the Ledger receives it.** It carries: the Customer, Broker Order ID, symbol, side, per-execution quantity, price, Fee, the Order's cumulative filled quantity after this Fill, the Order quantity, the Broker's execution ID if present, and when it occurred. In M1 the scenario harness supplies the Customer for each Order; in M2 the order service does.
- **Fill Identity (ADR 0003).** It is the Broker Order ID plus the cumulative filled quantity, enforced as a uniqueness rule inside the store, atomically with the insert. There is never a check-then-insert in the Ledger.
  - **Same identity, same content:** skipped without error.
  - **Same identity, different quantity, price or Fee:** refused and reported as a conflict.
- **Anomalies.** An overfill (cumulative quantity above the Order quantity) and a Customer position below zero shares are posted, never refused, and reported as warnings returned from the post command. In M3 they become metrics and logs.
- **Reversing Entries (FR-9).** A Reversing Entry negates every Posting of the original and references it. Reversing an already-reversed entry is refused. Stored entries are never modified.
- **Balances** are always computed from Postings and never stored.
- **Store.** M1 has one in-memory store. It enforces Fill Identity uniqueness, entry immutability and the zero-sum rule with the same semantics Postgres will (FR-10). Postgres arrives in M3 behind the same interface.
- **Fake Broker.** It takes a deterministic scenario describing one or more Orders and their executions, plus faults: duplicate a message, reorder messages, drop a message, attach a Fee. It emits cancel, reject and expire messages as well as Fills. Its output is a sequence of messages in Alpaca's `trade_updates` wire format, modelled on the recorded fixtures: per-execution `qty` and `price`, the embedded `order` object with `filled_qty`, `qty`, `side`, `symbol` and `client_order_id`, and `execution_id`. M1 builds no Broker Gateway submit, cancel or lookup operations; those arrive in M2.
- **Decoder.** It turns one `trade_updates` message into either a Fill or a non-Fill order event, and returns an error for any message it can't read. It is the Alpaca adapter's decoding logic, built early; M4 adds only the stream connection, REST calls and backfill.
- **Fixtures.** A one-off recording session during US market hours on the paper account captures:
  - `trade_updates` messages for a market buy, an attempted partial fill, and a limit order that is cancelled;
  - REST FILL activities;
  - an order looked up by Client Order ID.

  Keys come from environment variables. Recorded files are checked for secrets before they're committed. The session also notes whether the stream's execution ID matches the REST activity ID, for ADR 0003.
- **Money and quantity** use an exact decimal type throughout. Fractional shares are supported.

## Testing Decisions

- **What makes a good test here:** it drives a public interface and asserts observable outcomes (balances, the invariant check, refusals and warnings, decoded Fills). It never inspects stored rows or private state. A test should survive replacing the in-memory store with Postgres unchanged.
- **Seam 1, the Ledger interface plus scenario harness.** This is the main seam.
  - Unit-level tests cover each Ledger command and each refusal: unbalanced entry, over-funding, second opening, double reversal, conflicting Fill.
  - Scenario tests run Fake Broker scenarios through the decoder into the Ledger and assert final balances. They cover C1 (a Fill delivered three times → one Journal Entry), C2 Fill half (Fills reordered → same balances as in order), C6 (three partial Fills → position and cash equal the sum) and replay in shuffled order (→ identical balances).
  - Every scenario test ends by asserting the invariant check is clean, except tests that deliberately produce an anomaly; those assert the expected warning.
  - The worked example from the requirements (10 AAPL at 100.00 with a 0.01 Fee) is a named test.
- **Seam 2, the decoder.**
  - A fixture test runs the decoder over every recorded fixture and asserts the decoded Fills and events.
  - A shape test runs the decoder over the Fake Broker's output for every scenario.
  - Decoding failures fail both tests.
- **Store parity.** The Seam 1 suite is written so it can run against any store implementation. M3 runs it again against Postgres and must pass unchanged.
- **Prior art:** none. This is the first code in the repo, so these tests set the pattern for later milestones.
- **Coverage:** NFR-8 asks for at least 80% line coverage on the Ledger. M1 should meet it.

## Out of Scope

- Postgres, Kafka, the outbox and the ledger consumer (M3)
- The order service, Idempotency-Key, Order Status and the cancel-before-accept half of C2 (M2)
- Broker Gateway submit, cancel and lookup; the Alpaca stream connection, REST calls and backfill (M4)
- Reconciliation (M4)
- The balance-as-of query (dropped from the project; see "Left out on purpose" in the requirements)
- Metrics, logs and alerts for anomalies; M1 returns warnings only
- Live-account regulatory fees; real Customer deposits and withdrawals

## Further Notes

- **Learning mode:** the developer hand-writes the core logic: the Fill posting function, the per-Unit zero-sum check, Fill Identity handling, Customer Funding and Reversing Entries. Agents may scaffold plumbing, test harness wiring and the fixture-recording script, and review the core logic, but should not write it.
- **Glossary terms** are used throughout (`GLOSSARY.md`). ADRs 0002 and 0003 govern this milestone.
- **Sign check for review:** after the worked example, Customer cash is −(funded − 1,000.01) and Street USD is opening − 1,000.01. The USD total stays zero.
- **The fixture session needs a human** (API keys, market hours). A `/wizard` or a small recorder script can guide it.
