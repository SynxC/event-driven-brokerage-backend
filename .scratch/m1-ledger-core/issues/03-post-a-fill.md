# 03: Post a Fill

**What to build:** the Ledger posts a Fill for a Customer as one Journal Entry balanced per Unit (ADR 0002).
- **Buy:** Customer position −q in the symbol's Unit; Street Account (symbol) +q; Customer cash +q·p; Street USD −q·p.
- **Sell:** negates the quantity and cash Postings.
- **Fee:** when it isn't zero, adds Customer cash +f and Street USD −f, for both sides. A zero Fee adds no Postings.

Position and Street Ledger Accounts are created on first use. A Fill carries the Customer, Broker Order ID, symbol, side, per-execution quantity, price, Fee, the cumulative filled quantity after it, the Order quantity, an optional execution ID and when it occurred. See the M1 spec.

**Blocked by:** 01: Open the Omnibus Account

**Status:** ready-for-human

**Builder:** the developer writes the posting function (learning mode); an agent may review.

- [x] The worked example passes as a named test: a buy of 10 AAPL at 100.00 with a 0.01 Fee leaves Customer cash +1,000.01, Street USD −1,000.01, Street AAPL +10 and Customer AAPL −10 relative to before; USD and AAPL each sum to zero
- [x] A sell of 4 AAPL at 110.00 with no Fee posts Customer AAPL +4, Street AAPL −4, Customer cash −440, Street USD +440, and no Fee Postings
- [x] A sell with a Fee charges the Fee to Customer cash against Street USD
- [x] Fractional share quantities post exactly
- [x] All Postings for one Fill land in a single Journal Entry
- [x] The invariant check is clean after every Fill
