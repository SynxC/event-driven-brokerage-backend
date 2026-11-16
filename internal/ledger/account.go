package ledger

// Unit is what an amount is counted in: a currency such as USD or a symbol
// such as AAPL.
type Unit string

const USD Unit = "USD"

type Kind string

const (
	KindStreet           Kind = "street"
	KindFirmCapital      Kind = "firm_capital"
	KindCustomerCash     Kind = "customer_cash"
	KindCustomerPosition Kind = "customer_position"
)

const firm = "firm"

// Account identifies one Ledger Account. It holds only strings so that it
// can be compared with == and used as a map key.
type Account struct {
	Owner string
	Kind  Kind
	Unit  Unit
}

// Street is the firm's Ledger Account that mirrors what the Broker holds in
// the Omnibus Account, one per Unit.
func Street(unit Unit) Account {
	return Account{Owner: firm, Kind: KindStreet, Unit: unit}
}

// FirmCapital is the firm's own stake in the Omnibus Account, held in USD.
func FirmCapital() Account {
	return Account{Owner: firm, Kind: KindFirmCapital, Unit: USD}
}

// CustomerCash is the customer's own stake in the Omnibus Account, held in USD.
func CustomerCash(customer string) Account {
	return Account{Owner: customer, Kind: KindCustomerCash, Unit: USD}
}

// CustomerPosition is the Customer's holding of one symbol, counted in that symbol's Unit.
func CustomerPosition(customer string, unit Unit) Account {
	return Account{Owner: customer, Kind: KindCustomerPosition, Unit: unit}
}
