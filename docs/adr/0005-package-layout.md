# Package layout: internal packages, in-package memory store, test-only scenario harness

Nothing outside this repo should import the ledger, so every package lives under `internal/` (`internal/ledger`, later `internal/fakebroker` and `internal/alpaca`), with services under `cmd/` from M2. A flat layout would be shorter, but it would make the packages look like a public library. `internal/` only blocks other modules, though; what protects the ledger logic inside this repo is a small exported interface, with Journal Entries posted only through the Ledger's methods.

The in-memory Store stays inside the `ledger` package until Postgres arrives in M3, when both stores move to their own subpackages. A separate package now would add structure before anything needs it. The risk is that the in-package memory store could quietly use unexported fields or helpers that the Postgres store will not have, so the suite would pass in memory and fail on Postgres (Store parity). To prevent that, the memory store uses only the exported types of the Store interface.

The scenario harness is its own test-only package, `scenario/`, because it is the only place that depends on the Ledger, the Fake Broker and the decoder together. Putting it in one of those packages would make a production package import the Fake Broker. No production package may import `fakebroker`.
