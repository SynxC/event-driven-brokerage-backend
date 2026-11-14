package ledger_test

import (
	"errors"
	"testing"

	"brokerage/internal/ledger"
)

func TestAppendRefusesAnEntryWithOnePostingAndSavesNothing(t *testing.T) {
	store := ledger.NewMemoryStore()

	err := store.Append(ledger.JournalEntry{Postings: []ledger.Posting{
		posting(ledger.Street(ledger.USD), "100"),
	}})
	if !errors.Is(err, ledger.ErrTooFewPostings) {
		t.Fatalf("Append = %v, want ErrTooFewPostings", err)
	}

	assertNoPostings(t, store)
}

func TestAppendRefusesAnUnbalancedEntryNamesTheUnitAndSavesNothing(t *testing.T) {
	store := ledger.NewMemoryStore()

	err := store.Append(ledger.JournalEntry{Postings: []ledger.Posting{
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
	entry := ledger.JournalEntry{Postings: []ledger.Posting{
		posting(ledger.Street(ledger.USD), "100"),
		posting(ledger.FirmCapital(), "-100"),
	}}

	if err := store.Append(entry); err != nil {
		t.Fatalf("first Append: %v", err)
	}
	if err := store.Append(entry); err != nil {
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
