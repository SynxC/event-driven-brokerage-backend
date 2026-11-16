# 01: Open the Omnibus Account

**What to build:** the tracer bullet for the ledger. A Go module with an exact decimal type and a Ledger backed by an in-memory store. The developer can open the Omnibus Account with its starting cash, which posts Street USD +amount against Firm Capital −amount. They can then query any Ledger Account's balance, computed from its Postings, and run the invariant check. The Store refuses any Journal Entry with fewer than two Postings or whose Postings don't sum to zero in every Unit, and the Ledger refuses a second opening. See the M1 spec (ADR 0002).

**Blocked by:** None (can start immediately)

**Status:** ready-for-human

**Builder:** the developer writes the Ledger logic (learning mode). An agent may scaffold the Go module, the decimal dependency and the test wiring.

- [x] Opening the Omnibus Account with 100,000 USD leaves Street USD at +100,000 and Firm Capital at −100,000
- [x] A second opening is refused and changes no balance
- [x] A Journal Entry with one Posting is refused (tested by appending through the Store's `Atomically`)
- [x] A Journal Entry whose Postings don't sum to zero in some Unit is refused, and the refusal names the Unit (tested by appending through the Store's `Atomically`)
- [x] Balances are computed from Postings; no balance is stored
- [x] The invariant check reports clean after opening, and reports the Unit when the per-Unit sum isn't zero (tested through a stub store that returns unbalanced Postings)
- [x] Amounts use exact decimals; a test with fractional values (e.g. 0.1 + 0.2) balances exactly
- [x] `go test` runs the suite with no database, Kafka or network
