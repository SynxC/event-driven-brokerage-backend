# 06: Reverse a Journal Entry

**What to build:** the developer can correct a mistake by reversing a Journal Entry. This posts a Reversing Entry that negates every Posting of the original and references it. Reversing an entry that has already been reversed is refused. Stored Journal Entries and Postings never change. A reversal is our own decision, so one that would take Firm Capital above zero is refused, under the same uninterrupted step as Customer Funding. A reversal that overdraws a Customer's cash is posted and returns a warning. After the opening entry is reversed, the Omnibus Account can be opened again, so the opening key carries a number. See the M1 spec (FR-9) and ADR 0006.

**Blocked by:** 01: Open the Omnibus Account; 02: Fund a Customer; 04: Warn on overfills and negative positions

**Status:** ready-for-human

**Builder:** the developer (learning mode); an agent may review.

- [ ] Reversing a Journal Entry restores every affected balance to its value before the original
- [ ] The Reversing Entry references the entry it reverses
- [ ] Reversing the same entry twice is refused and changes no balance
- [ ] Reversing an unknown entry is refused
- [ ] The original entry and its Postings are unchanged after reversal
- [ ] Reversing the opening entry after a Customer is funded is refused and changes no balance, because Firm Capital would go above zero
- [ ] After the opening entry is reversed with no Customer funded, the Omnibus Account can be opened again; a second opening while one is live is still refused
- [ ] Reversing a Customer Funding after the cash is spent is posted, and returns an overdrawn-cash warning naming the Customer
- [ ] The invariant check is clean after a reversal that returns no warning
