# Postings balance per Unit, with shares in the ledger

Reconciliation compares share quantities with Alpaca, so those quantities have to live somewhere we can trust. Every Posting carries a signed amount and a Unit (USD, AAPL, …), every Journal Entry must sum to zero in each Unit, and shares move against a Street Account just as cash does. Keeping positions in a separate table instead would put them outside double-entry, so a lost or duplicated share movement would slip past the zero-sum check (NFR-1).
