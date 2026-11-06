# 04: Warn on overfills and negative positions

**What to build:** posting a Fill never refuses it because of what's known about the Order: money that moved at the Broker is always recorded. But two impossible situations are reported as warnings from the post command:
- an **overfill**, where the cumulative filled quantity exceeds the Order quantity;
- a **negative position**, where the Fill would leave the Customer holding fewer than zero shares.

The invariant check also reports any Customer position below zero shares (NFR-1). See the M1 spec (FR-11).

**Blocked by:** 03: Post a Fill

**Status:** ready-for-human

**Builder:** the developer (learning mode); an agent may review.

- [ ] A Fill taking cumulative quantity to 11 on a 10-share Order is posted, and the post returns an overfill warning naming the Order
- [ ] A sell of more shares than the Customer holds is posted, and returns a negative-position warning naming the Customer and symbol
- [ ] After that sell, the invariant check reports the negative position while the per-Unit sums remain zero
- [ ] Ordinary Fills return no warnings
