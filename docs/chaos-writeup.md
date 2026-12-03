# Chaos Test Writeup (C1–C10)

Every failure scenario in `docs/requirements.md` is automated as a deterministic Go test runnable with zero external infrastructure:

```bash
go test -race -v ./scenario/... ./internal/orders/...
```

Every scenario ends by asserting **NFR-1** (`Ledger.CheckInvariants().Clean()` — zero unbalanced Units, no negative Customer positions, no overdrawn Customer cash).

## Scenario Results

| # | Scenario | Test Function | Injected Fault | Observed Behavior & Outcome |
| --- | --- | --- | --- | --- |
| **C1** | Duplicate events | `scenario.TestC1DuplicateFillDeliveredThreeTimesPostsExactlyOnce` | Same Fill message delivered 3× by Fake Broker | Composite Fill Identity `(orderID, cumQty)` accepted the 1st delivery and skipped the 2nd and 3rd without error. Exactly 1 Journal Entry persisted; balances unchanged; invariants clean. |
| **C2** | Out-of-order events | `scenario.TestC2OutOfOrderFillsConvergeToIdenticalBalances` & `orders.TestDerivedOrderStatusIsOrderIndependentAndForwardOnly` | Fill 2 delivered before Fill 1; `canceled` delivered before `new` | Ledger balances matched the in-order run identically. Order Status converged to `CANCELED` and did not regress when the late `new` arrived. Invariants clean. |
| **C3** | Consumer crash | `scenario.TestC3ConsumerCrashAfterDBCommitBeforeOffsetCommitNoDoubleCount` | Ledger consumer killed after `PostFill` DB commit and before Kafka offset commit | Lag remained > 0 on crash; restarted consumer re-polled the same record, deduplicated via Fill Identity, committed offset, lag drained to 0, exact balances, invariants clean. |
| **C4** | Outbox relay crash | `scenario.TestC4OutboxRelayCrashBeforeAndAfterPublishNoLossOrDoubleCount` | Relay killed after Kafka `Produce` and before `MarkOutboxPublished` | Restarted relay re-published the unpublished row; consumer deduplicated the duplicate Fill; 0 rows left unpublished; exact balances; invariants clean. |
| **C5** | Upstream timeout | `orders.TestC5UpstreamTimeoutAfterAcceptResolvesWithoutDuplicateOrder` | Broker accepts order then returns `ErrTimeout` | Order marked `UNKNOWN`, resolved via `LookupByClientOrderID` with backoff, returned `ACCEPTED` with `BrokerOrderID` populated. Broker `OrderCount == 1` (zero duplicates). |
| **C6** | Partial fills | `scenario.TestC6ThreePartialFillsSumToOrderPositionAndCash` | 3 partial Fills (2@100, 3@101 + 0.03 fee, 5@102) | All 3 Fills posted under distinct cumulative quantities (`2`, `5`, `10`); Fee posted once; final position `-10 AAPL`, cash `-18986.97 USD`; invariants clean. |
| **C7** | Kafka outage | `scenario.TestC7KafkaOutageOrdersCommitAndRelayRecoversWithoutLoss` | Message broker set unavailable while orders & fills arrive | Orders and outbox rows still committed in Order DB; relay returned `ErrBrokerUnavailable` without marking published; once Kafka recovered, relay flushed all rows and Ledger converged cleanly. |
| **C8** | Drift injection | `scenario.TestC8DriftInjectionDetectedAfterTwoConsecutiveRuns` | Balanced-but-wrong Journal Entry (`Street USD -500` vs `FirmCapital +500`) | Run 1 suppressed the alert (transient in-flight tolerance). Run 2 saw the identical `+500 USD` diff persist and reported `Drift{Unit: USD, Expected: 99500, Actual: 100000, Difference: 500}`. |
| **C9** | Replay | `scenario.TestC9ConsumerGroupResetAndReplayYieldsIdenticalBalances` | Consumer group offset reset to 0 and all events replayed into same Ledger and fresh Ledger | Replaying into the existing Ledger was a complete no-op; replaying into a fresh Ledger produced byte-for-byte identical balances across all accounts and Units. Invariants clean. |
| **C10** | Lost Fill | `scenario.TestC10LostFillDetectedByReconciliationAndRecoveredByBackfill` | Fake Broker dropped a Fill from `trade_updates` stream while executing it and recording REST activity | Two reconciliation runs detected persistent drift in `AAPL` and `USD`. `BackfillFills` fetched REST FILL activities, emitted to outbox → consumer → Ledger, and the next reconciliation run returned zero drift. Invariants clean. |

## Notable Bug Caught During Development

- **Import cycle between `internal/broker` and `internal/alpaca`:** Initially `broker.Gateway` referenced `alpaca.DecodedFill`, which created a cycle once `alpaca.Client` implemented `broker.Gateway`. Inverting the dependency so `broker` owns `DecodedFill` (port) and both `alpaca` and `fakebroker` depend on `broker` (adapters) resolved the cycle cleanly and enforced ADR 0005's boundary.
