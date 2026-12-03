package ledger_test

import (
	"errors"
	"testing"

	"brokerage/internal/ledger"
)

func TestAppendRefusesAnEntryWithOnePostingAndSavesNothing(t *testing.T) {
	store := ledger.NewMemoryStore()

	err := appendEntry(store, ledger.JournalEntry{Postings: []ledger.Posting{
		posting(ledger.Street(ledger.USD), "100"),
	}})
	if !errors.Is(err, ledger.ErrTooFewPostings) {
		t.Fatalf("Append = %v, want ErrTooFewPostings", err)
	}

	assertNoPostings(t, store)
}

func TestAppendRefusesAnUnbalancedEntryNamesTheUnitAndSavesNothing(t *testing.T) {
	store := ledger.NewMemoryStore()

	err := appendEntry(store, ledger.JournalEntry{Postings: []ledger.Posting{
		posting(ledger.Street(ledger.USD), "100"),
		posting(ledger.FirmCapital(), "-90"),
	}})
	var notZero *ledger.UnitSumNotZeroError
	if !errors.As(err, &notZero) {
		t.Fatalf("Append = %v, want UnitSumNotZeroError", err)
	}
	if notZero.Unit != ledger.USD {
		t.Errorf("error names Unit %s, want USD", notZero.Unit)
	}

	assertNoPostings(t, store)
}

func TestAppendAcceptsTwoEntriesWithoutAKey(t *testing.T) {
	store := ledger.NewMemoryStore()
	entry := balancedEntry()

	if err := appendEntry(store, entry); err != nil {
		t.Fatalf("first Append: %v", err)
	}
	if err := appendEntry(store, entry); err != nil {
		t.Fatalf("second Append: %v", err)
	}

	postings, err := store.Postings()
	if err != nil {
		t.Fatalf("Postings: %v", err)
	}
	if len(postings) != 4 {
		t.Errorf("store holds %d Postings, want 4", len(postings))
	}
}

func TestAtomicallySavesNothingWhenTheFunctionReturnsAnError(t *testing.T) {
	store := ledger.NewMemoryStore()
	refusal := errors.New("refused")

	err := store.Atomically(func(tx ledger.Tx) error {
		if _, err := tx.Append(balancedEntry()); err != nil {
			t.Fatalf("Append: %v", err)
		}
		return refusal
	})
	if !errors.Is(err, refusal) {
		t.Fatalf("Atomically = %v, want the function's error", err)
	}

	assertNoPostings(t, store)
}

func TestATxSeesEntriesAppendedEarlierInTheSameStep(t *testing.T) {
	store := ledger.NewMemoryStore()

	err := store.Atomically(func(tx ledger.Tx) error {
		if _, err := tx.Append(balancedEntry()); err != nil {
			return err
		}
		postings, err := tx.Postings()
		if err != nil {
			return err
		}
		if len(postings) != 2 {
			t.Errorf("Tx sees %d Postings, want 2", len(postings))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Atomically: %v", err)
	}
}

// appendEntry appends one entry in its own Atomically step.
func appendEntry(store ledger.Store, entry ledger.JournalEntry) error {
	return store.Atomically(func(tx ledger.Tx) error {
		_, err := tx.Append(entry)
		return err
	})
}

func balancedEntry() ledger.JournalEntry {
	return ledger.JournalEntry{Postings: []ledger.Posting{
		posting(ledger.Street(ledger.USD), "100"),
		posting(ledger.FirmCapital(), "-100"),
	}}
}

func assertNoPostings(t *testing.T, store ledger.Store) {
	t.Helper()
	postings, err := store.Postings()
	if err != nil {
		t.Fatalf("Postings: %v", err)
	}
	if len(postings) != 0 {
		t.Errorf("store holds %d Postings, want none", len(postings))
	}
}
