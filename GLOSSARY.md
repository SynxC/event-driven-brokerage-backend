# Event-Driven Brokerage

An introducing broker that takes orders from its own Customers, executes them through one omnibus account at Alpaca, and keeps a double-entry ledger that is reconciled against Alpaca.

## Parties

**Customer**:
A person whose orders, cash and positions the system tracks. Alpaca never sees Customers individually.
_Avoid_: Account, user, client

**Broker**:
The external firm that executes orders, holds the Omnibus Account and reports Fills (Alpaca).
_Avoid_: Exchange, Alpaca (in domain language)

**Omnibus Account**:
The single account at the Broker through which every Customer's orders are executed and in which all Customers' cash and shares are held together.
_Avoid_: Alpaca account, brokerage account, master account

## Orders

**Order**:
A Customer's instruction to buy or sell a quantity of a symbol, forwarded to the Broker under its Client Order ID.
_Avoid_: Trade, request

**Client Order ID**:
The identifier this system assigns to an Order and sends to the Broker, used to find the Order at the Broker when a submission outcome is unclear.

**Broker Order ID**:
The identifier the Broker assigns to an Order when it accepts it, and the one the Broker reports with every Fill.
_Avoid_: Order ID (unqualified), Alpaca order ID

**Fill**:
One execution of part or all of an Order at the Broker, with its own quantity, price and fee.
_Avoid_: Trade, execution, partial (as a noun)

**Fill Identity**:
What makes a Fill the same Fill however many times or from whichever source it is reported: its Order plus the Order's cumulative filled quantity after it.
_Avoid_: Fill ID, execution ID

**Order Status**:
Where an Order stands, derived from the facts known about it so far; it only moves forward, never back.

## Ledger

**Ledger Account**:
A named balance in one Unit held by a Customer or by the firm, such as a Customer's USD cash or a Customer's AAPL position.
_Avoid_: Account (unqualified), wallet

**Street Account**:
The firm's Ledger Account, one per Unit, that mirrors what the Broker holds in the Omnibus Account; it is the other side of every Fill.
_Avoid_: Contra account, broker account

**Unit**:
What an amount is counted in: a currency such as USD or a symbol such as AAPL.
_Avoid_: Currency (when shares are meant), asset

**Journal Entry**:
An immutable record of one business event, made of Postings that sum to zero in every Unit.
_Avoid_: Transaction, ledger entry

**Posting**:
One line of a Journal Entry that changes one Ledger Account by an amount in that account's Unit.
_Avoid_: Line item, leg

**Reversing Entry**:
A Journal Entry that cancels an earlier one; the only way a mistake in the ledger is corrected.
_Avoid_: Adjustment, correction, edit

**Fee**:
An amount the Broker charges for a Fill. A negative Fee is a rebate: the Broker pays instead of charging.
_Avoid_: Commission, rebate (as a separate term)

**Firm Capital**:
The firm's own stake in the Omnibus Account, from which Customers are funded.
_Avoid_: Equity, house account

**Customer Funding**:
Giving a Customer cash to trade with by moving it from Firm Capital to the Customer's cash Ledger Account.
_Avoid_: Deposit, top-up

## Reconciliation

**Reconciliation**:
Comparing each Street Account with what the Broker reports for the Omnibus Account.

**Drift**:
A difference between a Street Account and the Broker that persists across consecutive Reconciliation runs.
_Avoid_: Mismatch, break, discrepancy
