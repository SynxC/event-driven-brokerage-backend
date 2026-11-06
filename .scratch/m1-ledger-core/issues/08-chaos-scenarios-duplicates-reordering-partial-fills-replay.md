# 08: Chaos scenarios: duplicates, reordering, partial Fills and replay

**What to build:** Fake Broker faults that can be scripted per scenario:
- split an Order into partial Fills;
- duplicate any message;
- deliver messages in a chosen order;
- drop a message (the dropped-message fault is for C10 in M4);
- attach a Fee to any Fill.

Scenario tests then prove the ledger's core correctness claims with no infrastructure:
- **C1:** a Fill delivered three times produces one Journal Entry.
- **C2, Fill half:** Fills delivered out of order produce the same balances as in order.
- **C6:** three partial Fills produce a position and cash equal to the sum of the Fills.
- **Replay:** shuffled replay into a fresh Ledger produces identical balances.

See the M1 spec (testing decisions).

**Blocked by:** 05: Deduplicate Fills by Fill Identity; 07: Fake Broker → decoder → Ledger

**Status:** ready-for-agent

**Builder:** an agent builds the faults and the test wiring. Before each scenario test is first run, the developer writes down the predicted outcome in the test's description. Any gap between prediction and result goes into the chaos-test writeup.

- [ ] C1 passes: the same Fill message delivered three times → exactly one Journal Entry; balances unchanged after the first
- [ ] C2 (Fill half) passes: Fill 2 delivered before Fill 1 → final balances equal the in-order run
- [ ] C6 passes: three partial Fills summing to the Order quantity → Customer position and cash equal the sum of the Fills
- [ ] Replay passes: every Fill of a multi-Order scenario delivered in a shuffled order into a fresh Ledger → identical balances
- [ ] A scenario with a Fee on one partial Fill posts the Fee exactly once
- [ ] The drop-message fault exists and is covered by a test showing the dropped Fill is not posted
- [ ] Every scenario test ends with a clean invariant check
- [ ] Each scenario test records the developer's predicted outcome
