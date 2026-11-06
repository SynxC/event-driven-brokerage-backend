# 10: Decoder checked against real Alpaca

**What to build:** proof that the Fake Broker matches the real Broker's wire format.
- **Fixture test:** runs the decoder over every recorded fixture from ticket 09 and asserts the decoded Fills and order events.
- **Shape test:** runs the decoder over the Fake Broker's output for every scenario.

Both tests fail on any unreadable message. Adjust the Fake Broker wherever its messages differ from the real ones. Record the execution-ID finding from ticket 09 in ADR 0003. See the M1 spec (Seam 2).

**Blocked by:** 07: Fake Broker → decoder → Ledger; 09: Record paper fixtures

**Status:** ready-for-agent

**Builder:** an agent.

- [ ] Every recorded `trade_updates` fixture decodes without error; Fill fixtures decode to Fills with the expected quantity, price, cumulative quantity and Order
- [ ] The Fake Broker's output for every scenario decodes without error through the same decoder
- [ ] Any field-name or type differences found between the Fake Broker and the fixtures are fixed in the Fake Broker, not worked around in the decoder
- [ ] ADR 0003 notes whether the stream's execution ID matches the REST activity ID
- [ ] The full M1 suite still passes
