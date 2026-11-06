# 07: Fake Broker → decoder → Ledger

**What to build:** the first end-to-end pipeline.
- **Fake Broker:** runs a deterministic scripted scenario (one Order, one full execution) and emits messages in Alpaca's `trade_updates` wire format: per-execution `qty` and `price`; an embedded `order` object with `filled_qty`, `qty`, `side`, `symbol` and `client_order_id`; and `execution_id`.
- **Decoder:** turns each message into a Fill, or into a non-Fill order event, and returns an error for any message it can't read.
- **Scenario harness:** maps each Order to a Customer, posts the Fills to the Ledger, and lets tests assert balances and the invariant check.

Model the message shape on Alpaca's documented `trade_updates` format until the real fixtures from ticket 09 exist. See the M1 spec (Seam 1 and Seam 2).

**Blocked by:** 03: Post a Fill

**Status:** ready-for-agent

**Builder:** an agent (plumbing and test tooling).

- [ ] A scenario test with one 10-share buy filled in full runs from Fake Broker to Ledger and asserts the resulting balances
- [ ] The Fake Broker can also emit `new`, `canceled`, `rejected` and `expired` messages, which the decoder parses as non-Fill order events that never reach the Ledger as Fills
- [ ] Running the same scenario twice produces identical messages
- [ ] The decoder returns an error, not a guess, for a message with a missing or malformed required field
- [ ] The scenario test ends with a clean invariant check
