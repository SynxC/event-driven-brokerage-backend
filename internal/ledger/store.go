package ledger

import "fmt"

// Store saves Journal Entries and hands their Postings back. It enforces the
// integrity constraints: Append refuses an entry that fails ZeroSumCheck or
// whose key is already used, and saves nothing when it refuses. It holds no
// business rules and no balances; the Ledger decides what to post and derives
// everything from Postings.
type Store interface {
	Append(entry JournalEntry) error
	Postings() ([]Posting, error)
}

// MemoryStore uses only the exported types above, so it behaves as a
// separate-package store would (ADR 0005).
type MemoryStore struct {
	entries []JournalEntry
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

func (s *MemoryStore) Append(entry JournalEntry) error {
	if err := ZeroSumCheck(entry); err != nil {
		return err
	}

	// An entry with no key is never a duplicate.
	if entry.Key != (EntryKey{}) {
		for _, e := range s.entries {
			if e.Key == entry.Key {
				return &DuplicateEntryKeyError{Key: entry.Key}
			}
		}
	}

	// Copy the Postings so a caller changing its slice later can't change a
	// stored entry.
	postings := make([]Posting, len(entry.Postings))
	copy(postings, entry.Postings)
	s.entries = append(s.entries, JournalEntry{Key: entry.Key, Postings: postings})
	return nil
}

func (s *MemoryStore) Postings() ([]Posting, error) {
	var all []Posting
	for _, entry := range s.entries {
		all = append(all, entry.Postings...)
	}
	return all, nil
}

// DuplicateEntryKeyError is returned when an entry's key is already used by
// a stored Journal Entry.
type DuplicateEntryKeyError struct {
	Key EntryKey
}

func (e *DuplicateEntryKeyError) Error() string {
	return fmt.Sprintf("ledger: duplicate entry key: %q", e.Key)
}
