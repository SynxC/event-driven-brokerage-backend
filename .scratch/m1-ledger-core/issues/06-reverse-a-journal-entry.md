# 06: Reverse a Journal Entry

**What to build:** the developer can correct a mistake by reversing a Journal Entry. This posts a Reversing Entry that negates every Posting of the original and references it. Reversing an entry that has already been reversed is refused. Stored Journal Entries and Postings never change. See the M1 spec (FR-9).

**Blocked by:** 01: Open the Omnibus Account

**Status:** ready-for-human

**Builder:** the developer (learning mode); an agent may review.

- [ ] Reversing a Journal Entry restores every affected balance to its value before the original
- [ ] The Reversing Entry references the entry it reverses
- [ ] Reversing the same entry twice is refused and changes no balance
- [ ] Reversing an unknown entry is refused
- [ ] The original entry and its Postings are unchanged after reversal
- [ ] The invariant check is clean after a reversal
