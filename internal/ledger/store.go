package ledger

// Store saves Journal Entries and hands their Postings back. It holds no
// business rules and no balances; the Ledger derives everything from
// Postings.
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
	// Copy the Postings so a caller changing its slice later can't change a
	// stored entry.
	postings := make([]Posting, len(entry.Postings))
	copy(postings, entry.Postings)
	s.entries = append(s.entries, JournalEntry{Postings: postings})
	return nil
}

func (s *MemoryStore) Postings() ([]Posting, error) {
	var all []Posting
	for _, entry := range s.entries {
		all = append(all, entry.Postings...)
	}
	return all, nil
}
