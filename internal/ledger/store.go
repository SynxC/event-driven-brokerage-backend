package ledger

import (
	"fmt"
	"strconv"
	"sync"
)

// Store saves Journal Entries and hands their Postings back. Entries are
// written only inside Atomically, through a Tx. It holds no business rules
// and no balances; the Ledger decides what to post and derives everything
// from Postings.
type Store interface {
	Postings() ([]Posting, error)

	// EntryByID returns the stored entry with this ID, with a copy of its
	// Postings in the order they were appended. The bool is false when none.
	EntryByID(id EntryID) (JournalEntry, bool, error)

	// Atomically runs fn as one uninterrupted step: no other Atomically call
	// or Postings read runs until fn returns. If fn returns an error, nothing
	// it appended is saved and that error is returned (ADR 0006).
	Atomically(fn func(tx Tx) error) error
}

// Tx is the Store as seen from inside one Atomically step. It enforces the
// integrity constraints: Append refuses an entry that fails ZeroSumCheck or
// whose key is already used. A refused Append saves nothing and leaves the
// step usable, so fn can go on to read and decide what to return; a SQL
// store must not let the refusal abort its transaction. Postings, Entry and
// EntryByID include entries appended earlier in the same step. A Tx must not
// be used after fn returns.
type Tx interface {
	Append(entry JournalEntry) (EntryID, error)
	Postings() ([]Posting, error)
	// Entry returns the stored entry with this key, with its Postings in
	// the order they were appended. The bool is false when there is none.
	Entry(key EntryKey) (JournalEntry, bool, error)
	// EntryByID returns the stored entry with this ID, with its Postings in
	// the order they were appended. The bool is false when there is none.
	EntryByID(id EntryID) (JournalEntry, bool, error)
}

// MemoryStore uses only the exported types above, so it behaves as a
// separate-package store would (ADR 0005).
type MemoryStore struct {
	mu      sync.Mutex
	nextID  int64
	entries []JournalEntry
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

func (s *MemoryStore) Atomically(fn func(tx Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Entries are only ever added at the end, so restoring the old slice
	// and counter drops exactly what fn appended.
	before := s.entries
	beforeID := s.nextID
	err := fn(memoryTx{store: s})
	if err != nil {
		s.entries = before
		s.nextID = beforeID
	}
	return err
}

func (s *MemoryStore) Postings() ([]Posting, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return memoryTx{store: s}.Postings()
}

func (s *MemoryStore) EntryByID(id EntryID) (JournalEntry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return memoryTx{store: s}.EntryByID(id)
}

// memoryTx reads and writes the store's entries without locking. It is only
// used while the store's lock is held.
type memoryTx struct {
	store *MemoryStore
}

func (tx memoryTx) Append(entry JournalEntry) (EntryID, error) {
	if err := ZeroSumCheck(entry); err != nil {
		return "", err
	}

	// An entry with no key is never a duplicate.
	if entry.Key != (EntryKey{}) {
		for _, e := range tx.store.entries {
			if e.Key == entry.Key {
				return "", &DuplicateEntryKeyError{Key: entry.Key}
			}
		}
	}

	tx.store.nextID++
	id := EntryID(strconv.FormatInt(tx.store.nextID, 10))

	// Copy the Postings so a caller changing its slice later can't change a
	// stored entry.
	postings := make([]Posting, len(entry.Postings))
	copy(postings, entry.Postings)
	tx.store.entries = append(tx.store.entries, JournalEntry{
		ID:       id,
		Key:      entry.Key,
		Reverses: entry.Reverses,
		Postings: postings,
	})
	return id, nil
}

func (tx memoryTx) Postings() ([]Posting, error) {
	var all []Posting
	for _, entry := range tx.store.entries {
		all = append(all, entry.Postings...)
	}
	return all, nil
}

func (tx memoryTx) Entry(key EntryKey) (JournalEntry, bool, error) {
	for _, e := range tx.store.entries {
		if e.Key == key {
			return cloneEntry(e), true, nil
		}
	}
	return JournalEntry{}, false, nil
}

func (tx memoryTx) EntryByID(id EntryID) (JournalEntry, bool, error) {
	for _, e := range tx.store.entries {
		if e.ID == id {
			return cloneEntry(e), true, nil
		}
	}
	return JournalEntry{}, false, nil
}

func cloneEntry(e JournalEntry) JournalEntry {
	postings := make([]Posting, len(e.Postings))
	copy(postings, e.Postings)
	e.Postings = postings
	return e
}

// DuplicateEntryKeyError is returned when an entry's key is already used by
// a stored Journal Entry.
type DuplicateEntryKeyError struct {
	Key EntryKey
}

func (e *DuplicateEntryKeyError) Error() string {
	return fmt.Sprintf("ledger: duplicate entry key: %q", e.Key)
}
