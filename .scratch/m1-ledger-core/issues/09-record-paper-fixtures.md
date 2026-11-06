# 09: Record paper fixtures

**What to build:** real messages from the Alpaca paper account, recorded as test fixtures, so that the decoder and the Fake Broker can be checked against what Alpaca actually sends. During US market hours (9:30–16:00 ET):
- listen to the paper `trade_updates` stream;
- place a market buy of 1 share of a liquid stock;
- place a larger order (or several) for a chance of a partial fill;
- place a limit order far from the price and cancel it;
- look up one order by its Client Order ID;
- fetch the REST FILL activities and the order list.

Save everything as fixtures with no secrets. See the M1 spec (fixtures).

**Blocked by:** None (can start immediately; needs market hours)

**Status:** ready-for-human

**Builder:** the developer (needs API keys and a live session). An agent may write a small recorder script, or generate a `/wizard` to guide the session.

- [ ] Paper API keys come from environment variables and never appear in any committed file
- [ ] Fixtures include stream messages for at least `new`, `fill` and `canceled`, plus `partial_fill` if one occurred
- [ ] Fixtures include REST FILL activities for the same Orders, and one order fetched by Client Order ID
- [ ] Recorded files are checked for keys, secrets and account identifiers before they're committed
- [ ] A short note records whether stream Fills carried `execution_id` and whether it matches the REST activity `id`
