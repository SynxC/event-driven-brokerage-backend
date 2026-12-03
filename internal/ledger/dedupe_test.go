package ledger_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

func TestPostingTheSameFillThreeTimesCreatesExactlyOneJournalEntry(t *testing.T) {
	store := &savedEntriesStore{Store: ledger.NewMemoryStore()}
	l := fundedLedgerOn(t, store)
	store.saved = 0
	fill := aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01")

	first, err := l.PostFill(fill)
	if err != nil {
		t.Fatalf("PostFill: %v", err)
	}
	if !first.Posted {
		t.Fatalf("the first post was skipped, want posted")
	}

	for range 2 {
		again, err := l.PostFill(fill)
		if err != nil {
			t.Fatalf("PostFill(duplicate) = %v, want a skip without error", err)
		}
		if again.Posted {
			t.Errorf("a duplicate was reported as posted, want skipped")
		}
		if len(again.Warnings) != 0 {
			t.Errorf("a duplicate returned Warnings %+v, want none", again.Warnings)
		}
	}

	if store.saved != 1 {
		t.Errorf("three posts saved %d Journal Entries, want 1", store.saved)
	}
	// The same balances as after the first post in the worked example.
	assertBalance(t, l, ledger.CustomerCash("jun"), "-3999.99")
	assertBalance(t, l, ledger.Street(ledger.USD), "98999.99")
	assertBalance(t, l, ledger.Street(AAPL), "10")
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertInvariantsClean(t, l)
}

func TestAFillWithAPostedIdentityButDifferentContentIsRefusedAsAConflictAndChangesNoBalance(t *testing.T) {
	// Each case changes one field and leaves the Fill Identity (order-1,
	// cumulative quantity 10) as it was.
	cases := map[string]func(fill *ledger.Fill){
		"different price":    func(fill *ledger.Fill) { fill.Price = decimal.RequireFromString("101.00") },
		"different quantity": func(fill *ledger.Fill) { fill.Quantity = decimal.RequireFromString("9") },
		"different fee":      func(fill *ledger.Fill) { fill.Fee = decimal.RequireFromString("0.02") },
		"fee removed":        func(fill *ledger.Fill) { fill.Fee = decimal.Zero },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			store := &savedEntriesStore{Store: ledger.NewMemoryStore()}
			l := fundedLedgerOn(t, store)
			store.saved = 0
			fill := aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01")
			if _, err := l.PostFill(fill); err != nil {
				t.Fatalf("PostFill: %v", err)
			}
			change(&fill)

			result, err := l.PostFill(fill)
			if !errors.Is(err, ledger.ErrFillConflict) {
				t.Fatalf("PostFill = %v, want ErrFillConflict", err)
			}
			if result.Posted {
				t.Errorf("a conflicting Fill was reported as posted")
			}

			if store.saved != 1 {
				t.Errorf("%d Journal Entries saved, want 1", store.saved)
			}
			assertBalance(t, l, ledger.CustomerCash("jun"), "-3999.99")
			assertBalance(t, l, ledger.Street(ledger.USD), "98999.99")
			assertBalance(t, l, ledger.Street(AAPL), "10")
			assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
		})
	}
}

func TestTwoFillsOfTheSameOrderWithDifferentCumulativeQuantitiesBothPost(t *testing.T) {
	store := &savedEntriesStore{Store: ledger.NewMemoryStore()}
	l := fundedLedgerOn(t, store)
	store.saved = 0

	// Two executions of 5 at the same price: everything matches except the
	// cumulative quantity, which alone makes them different Fills.
	first := aaplFill("order-1", ledger.Buy, "5", "100.00", "0")
	first.OrderQty = decimal.RequireFromString("10")
	second := aaplFill("order-1", ledger.Buy, "5", "100.00", "0")
	second.CumulativeQty = decimal.RequireFromString("10")
	second.OrderQty = decimal.RequireFromString("10")
	for _, fill := range []ledger.Fill{first, second} {
		result, err := l.PostFill(fill)
		if err != nil {
			t.Fatalf("PostFill(cumulative %s): %v", fill.CumulativeQty, err)
		}
		if !result.Posted {
			t.Errorf("the Fill with cumulative quantity %s was skipped, want posted", fill.CumulativeQty)
		}
	}

	if store.saved != 2 {
		t.Errorf("%d Journal Entries saved, want 2", store.saved)
	}
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	assertBalance(t, l, ledger.CustomerCash("jun"), "-4000")
	assertInvariantsClean(t, l)
}

func TestTwoFillsOfDifferentOrdersWithTheSameCumulativeQuantityBothPost(t *testing.T) {
	store := &savedEntriesStore{Store: ledger.NewMemoryStore()}
	l := fundedLedgerOn(t, store)
	store.saved = 0

	for _, orderID := range []string{"order-1", "order-2"} {
		result, err := l.PostFill(aaplFill(orderID, ledger.Buy, "10", "100.00", "0"))
		if err != nil {
			t.Fatalf("PostFill(%s): %v", orderID, err)
		}
		if !result.Posted {
			t.Errorf("the Fill of %s was skipped, want posted", orderID)
		}
	}

	if store.saved != 2 {
		t.Errorf("%d Journal Entries saved, want 2", store.saved)
	}
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-20")
	assertBalance(t, l, ledger.CustomerCash("jun"), "-3000")
	assertInvariantsClean(t, l)
}

func TestACumulativeQuantityWrittenWithTrailingZerosIsTheSameFill(t *testing.T) {
	store := &savedEntriesStore{Store: ledger.NewMemoryStore()}
	l := fundedLedgerOn(t, store)
	store.saved = 0

	// The stream and the REST backfill can write the same quantity
	// differently; both must give the same Fill Identity.
	fromStream := aaplFill("order-1", ledger.Buy, "10", "100.00", "0")
	fromBackfill := fromStream
	fromBackfill.CumulativeQty = decimal.RequireFromString("10.0")
	fromBackfill.Quantity = decimal.RequireFromString("10.000")
	fromBackfill.Price = decimal.RequireFromString("100")

	if _, err := l.PostFill(fromStream); err != nil {
		t.Fatalf("PostFill(stream): %v", err)
	}
	result, err := l.PostFill(fromBackfill)
	if err != nil {
		t.Fatalf("PostFill(backfill) = %v, want a skip without error", err)
	}
	if result.Posted {
		t.Errorf("the backfill copy was reported as posted, want skipped")
	}

	if store.saved != 1 {
		t.Errorf("%d Journal Entries saved, want 1", store.saved)
	}
	assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
}

func TestConcurrentPostsOfTheSameFillProduceExactlyOneJournalEntry(t *testing.T) {
	// One round can pass by luck when the calls happen not to overlap, so
	// the race is run many times.
	for range 200 {
		store := &savedEntriesStore{Store: ledger.NewMemoryStore()}
		l := fundedLedgerOn(t, store)
		store.saved = 0
		fill := aaplFill("order-1", ledger.Buy, "10", "100.00", "0.01")

		const posters = 8
		start := make(chan struct{})
		results := make([]ledger.PostResult, posters)
		errs := make([]error, posters)
		var wg sync.WaitGroup
		for i := range posters {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results[i], errs[i] = l.PostFill(fill)
			}()
		}
		close(start)
		wg.Wait()

		posted := 0
		for i, err := range errs {
			if err != nil {
				t.Fatalf("PostFill = %v, want every post to succeed or be skipped", err)
			}
			if results[i].Posted {
				posted++
			}
		}
		if posted != 1 {
			t.Fatalf("%d posts reported posted, want exactly 1", posted)
		}
		if store.saved != 1 {
			t.Fatalf("%d Journal Entries saved, want 1", store.saved)
		}
		assertBalance(t, l, ledger.CustomerCash("jun"), "-3999.99")
		assertBalance(t, l, ledger.CustomerPosition("jun", AAPL), "-10")
	}
}

// savedEntriesStore counts the Journal Entries that stay saved in the Store
// it wraps: an Append that was refused, or undone because its step failed,
// is not counted.
type savedEntriesStore struct {
	ledger.Store
	saved int
}

func (s *savedEntriesStore) Atomically(fn func(tx ledger.Tx) error) error {
	return s.Store.Atomically(func(tx ledger.Tx) error {
		appended := 0
		err := fn(savedEntriesTx{Tx: tx, appended: &appended})
		// Still inside the wrapped Store's step, so concurrent steps can't
		// update saved at the same time.
		if err == nil {
			s.saved += appended
		}
		return err
	})
}

type savedEntriesTx struct {
	ledger.Tx
	appended *int
}

func (tx savedEntriesTx) Append(entry ledger.JournalEntry) (ledger.EntryID, error) {
	id, err := tx.Tx.Append(entry)
	if err == nil {
		*tx.appended++
	}
	return id, err
}
