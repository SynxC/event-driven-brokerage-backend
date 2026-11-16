# 05: Deduplicate Fills by Fill Identity

**What to build:** each Fill is posted at most once, identified by its Fill Identity: the Broker Order ID plus the Order's cumulative filled quantity after the Fill (ADR 0003).
- **Same identity, same content:** skipped without error, and no balance changes.
- **Same identity, different quantity, price or Fee:** refused and reported as a conflict.

The in-memory store enforces uniqueness in the same step as the insert, with the same semantics Postgres's unique constraint will have in M3, never as a check followed by an insert. Fills of the same Order with different cumulative quantities are independent. See the M1 spec (FR-10).

**Blocked by:** 03: Post a Fill

**Status:** ready-for-human

**Builder:** the developer (learning mode); an agent may review.

- [ ] Posting the same Fill three times creates exactly one Journal Entry, and balances equal those after the first post
- [ ] A Fill with an already-posted identity but a different price is refused as a conflict and changes no balance
- [ ] Two Fills of the same Order with different cumulative quantities both post
- [ ] Two Fills of different Orders with the same cumulative quantity both post
- [ ] Concurrent posts of the same Fill (run in parallel in a test) produce exactly one Journal Entry
