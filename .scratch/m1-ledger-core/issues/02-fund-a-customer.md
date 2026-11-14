# 02: Fund a Customer

**What to build:** an admin can fund a Customer with USD. Customer Funding posts Firm Capital +amount against the Customer's cash −amount. The Customer's cash Ledger Account is created the first time it's needed. Funding is refused if the amount isn't positive, or if it would allocate more than Firm Capital holds (Firm Capital's balance would go above zero). The cap must hold when two requests arrive at once, so the Store gains a method that runs a read, a decision and an append as one uninterrupted step, and funding uses it. See the M1 spec (FR-21) and ADR 0006.

**Blocked by:** 01: Open the Omnibus Account

**Status:** ready-for-human

**Builder:** the developer (learning mode); an agent may review.

- [ ] After opening with 100,000 and funding Jun with 5,000: Firm Capital −95,000, Jun cash −5,000, Street USD +100,000
- [ ] Funding a new Customer creates their cash Ledger Account with no separate setup step
- [ ] Funding zero or a negative amount is refused and changes no balance
- [ ] Funding that would take Firm Capital above zero is refused; funding exactly the remaining Firm Capital succeeds
- [ ] The Store can run a read, a decision and an append as one uninterrupted step, and Customer Funding checks the cap inside it
- [ ] Two concurrent fundings that together exceed Firm Capital: exactly one succeeds and Firm Capital never goes above zero
- [ ] The invariant check is clean after every successful funding
