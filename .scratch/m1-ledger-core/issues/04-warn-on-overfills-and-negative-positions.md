# 04: Warn on overfills and negative positions

**What to build:** posting a Fill never refuses it because of what's known about the Order: money that moved at the Broker is always recorded. But four situations that should not happen are reported as warnings from the post command:
- an **overfill**, where the cumulative filled quantity exceeds the Order quantity;
- a **negative position**, where the Fill would leave the Customer holding fewer than zero shares;
- **overdrawn cash**, where the Fill would leave the Customer's cash on the wrong side of zero (a buy that costs more than they hold);
- a **negative Fee**, where the Broker pays the Customer instead of charging them (a rebate). It is posted as it stands: Customer cash +f and Street USD −f with a negative f.

The invariant check also reports any Customer position below zero shares and any overdrawn Customer cash (NFR-1). Customer cash can't be a hard rule the way the funding cap is, because Fills move it and are never refused. See the M1 spec (FR-11) and ADR 0006.

**Blocked by:** 03: Post a Fill

**Status:** ready-for-human

**Builder:** the developer (learning mode); an agent may review.

- [x] A Fill taking cumulative quantity to 11 on a 10-share Order is posted, and the post returns an overfill warning naming the Order
- [x] A sell of more shares than the Customer holds is posted, and returns a negative-position warning naming the Customer and symbol
- [x] After that sell, the invariant check reports the negative position while the per-Unit sums remain zero
- [x] A buy that costs more than the Customer's cash is posted, and returns an overdrawn-cash warning naming the Customer
- [x] After that buy, the invariant check reports the overdrawn cash while the per-Unit sums remain zero
- [x] A Fill with a Fee of −0.01 is posted, and returns a negative-Fee warning naming the Order
- [x] Ordinary Fills return no warnings
