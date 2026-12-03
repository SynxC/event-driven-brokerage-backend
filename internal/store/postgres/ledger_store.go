package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"brokerage/internal/ledger"
)

// firmCapitalLockKey is a fixed Postgres transaction-scoped advisory lock key
// acquired inside Atomically so concurrent Customer Fundings and Reversals
// serialize on the Firm Capital check without needing serializable retries
// (ADR 0006).
const firmCapitalLockKey int64 = 0x6669726d636170 // "firmcap"

// LedgerStore implements ledger.Store backed by PostgreSQL via database/sql.
// It uses SAVEPOINT around Append so a unique entry_key violation leaves the
// surrounding transaction usable (matching ledger.Tx's contract).
type LedgerStore struct {
	db *sql.DB
}

func NewLedgerStore(db *sql.DB) *LedgerStore {
	return &LedgerStore{db: db}
}

func (s *LedgerStore) Atomically(fn func(tx ledger.Tx) error) error {
	sqlTx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = sqlTx.Rollback() }()

	// Serialize writers in the same transaction as the read and append (ADR 0006).
	if _, err := sqlTx.Exec(`SELECT pg_advisory_xact_lock($1)`, firmCapitalLockKey); err != nil {
		return err
	}

	if err := fn(&pgLedgerTx{tx: sqlTx}); err != nil {
		return err
	}
	return sqlTx.Commit()
}

func (s *LedgerStore) Postings() ([]ledger.Posting, error) {
	return queryPostings(s.db)
}

func (s *LedgerStore) EntryByID(id ledger.EntryID) (ledger.JournalEntry, bool, error) {
	return queryEntryByID(s.db, id)
}

type pgLedgerTx struct {
	tx *sql.Tx
}

func (t *pgLedgerTx) Append(entry ledger.JournalEntry) (ledger.EntryID, error) {
	if err := ledger.ZeroSumCheck(entry); err != nil {
		return "", err
	}

	if _, err := t.tx.Exec(`SAVEPOINT sp_append`); err != nil {
		return "", err
	}

	var keyArg any
	if entry.Key != (ledger.EntryKey{}) {
		keyArg = entry.Key.String()
	}
	var revArg any
	if entry.Reverses != "" {
		revID, err := strconv.ParseInt(string(entry.Reverses), 10, 64)
		if err != nil {
			_, _ = t.tx.Exec(`ROLLBACK TO SAVEPOINT sp_append`)
			return "", err
		}
		revArg = revID
	}

	var id int64
	err := t.tx.QueryRow(
		`INSERT INTO journal_entries (entry_key, reverses) VALUES ($1, $2) RETURNING id`,
		keyArg, revArg,
	).Scan(&id)
	if err != nil {
		_, _ = t.tx.Exec(`ROLLBACK TO SAVEPOINT sp_append`)
		if isUniqueViolation(err) {
			return "", &ledger.DuplicateEntryKeyError{Key: entry.Key}
		}
		return "", err
	}

	for _, p := range entry.Postings {
		acctID, err := ensureAccount(t.tx, p.Account)
		if err != nil {
			_, _ = t.tx.Exec(`ROLLBACK TO SAVEPOINT sp_append`)
			return "", err
		}
		if _, err := t.tx.Exec(
			`INSERT INTO postings (entry_id, ledger_account_id, unit, amount) VALUES ($1, $2, $3, $4)`,
			id, acctID, string(p.Unit()), p.Amount.String(),
		); err != nil {
			_, _ = t.tx.Exec(`ROLLBACK TO SAVEPOINT sp_append`)
			return "", err
		}
	}

	if _, err := t.tx.Exec(`RELEASE SAVEPOINT sp_append`); err != nil {
		return "", err
	}
	return ledger.EntryID(strconv.FormatInt(id, 10)), nil
}

func (t *pgLedgerTx) Postings() ([]ledger.Posting, error) {
	return queryPostings(t.tx)
}

func (t *pgLedgerTx) Entry(key ledger.EntryKey) (ledger.JournalEntry, bool, error) {
	var id int64
	var reverses sql.NullInt64
	err := t.tx.QueryRow(
		`SELECT id, reverses FROM journal_entries WHERE entry_key = $1`,
		key.String(),
	).Scan(&id, &reverses)
	if errors.Is(err, sql.ErrNoRows) {
		return ledger.JournalEntry{}, false, nil
	}
	if err != nil {
		return ledger.JournalEntry{}, false, err
	}
	postings, err := queryEntryPostings(t.tx, id)
	if err != nil {
		return ledger.JournalEntry{}, false, err
	}
	var revID ledger.EntryID
	if reverses.Valid {
		revID = ledger.EntryID(strconv.FormatInt(reverses.Int64, 10))
	}
	return ledger.JournalEntry{
		ID:       ledger.EntryID(strconv.FormatInt(id, 10)),
		Key:      key,
		Reverses: revID,
		Postings: postings,
	}, true, nil
}

func (t *pgLedgerTx) EntryByID(id ledger.EntryID) (ledger.JournalEntry, bool, error) {
	return queryEntryByID(t.tx, id)
}

type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func ensureAccount(tx *sql.Tx, a ledger.Account) (int64, error) {
	var id int64
	err := tx.QueryRow(
		`INSERT INTO ledger_accounts (owner, kind, unit) VALUES ($1, $2, $3)
		 ON CONFLICT (owner, kind, unit) DO UPDATE SET owner = EXCLUDED.owner
		 RETURNING id`,
		a.Owner, string(a.Kind), string(a.Unit),
	).Scan(&id)
	return id, err
}

func queryPostings(q queryer) ([]ledger.Posting, error) {
	rows, err := q.Query(`
		SELECT a.owner, a.kind, a.unit, p.amount::text
		FROM postings p
		JOIN ledger_accounts a ON a.id = p.ledger_account_id
		ORDER BY p.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPostings(rows)
}

func queryEntryByID(q queryer, id ledger.EntryID) (ledger.JournalEntry, bool, error) {
	numID, err := strconv.ParseInt(string(id), 10, 64)
	if err != nil {
		return ledger.JournalEntry{}, false, nil
	}
	var reverses sql.NullInt64
	err = q.QueryRow(`SELECT reverses FROM journal_entries WHERE id = $1`, numID).Scan(&reverses)
	if errors.Is(err, sql.ErrNoRows) {
		return ledger.JournalEntry{}, false, nil
	}
	if err != nil {
		return ledger.JournalEntry{}, false, err
	}
	postings, err := queryEntryPostings(q, numID)
	if err != nil {
		return ledger.JournalEntry{}, false, err
	}
	var revID ledger.EntryID
	if reverses.Valid {
		revID = ledger.EntryID(strconv.FormatInt(reverses.Int64, 10))
	}
	return ledger.JournalEntry{
		ID:       id,
		Reverses: revID,
		Postings: postings,
	}, true, nil
}

func queryEntryPostings(q queryer, entryID int64) ([]ledger.Posting, error) {
	rows, err := q.Query(`
		SELECT a.owner, a.kind, a.unit, p.amount::text
		FROM postings p
		JOIN ledger_accounts a ON a.id = p.ledger_account_id
		WHERE p.entry_id = $1
		ORDER BY p.id ASC`, entryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPostings(rows)
}

func scanPostings(rows *sql.Rows) ([]ledger.Posting, error) {
	var out []ledger.Posting
	for rows.Next() {
		var owner, kind, unit, amtStr string
		if err := rows.Scan(&owner, &kind, &unit, &amtStr); err != nil {
			return nil, err
		}
		amt, err := decimal.NewFromString(amtStr)
		if err != nil {
			return nil, fmt.Errorf("postgres: parse amount %q: %w", amtStr, err)
		}
		out = append(out, ledger.Posting{
			Account: ledger.Account{
				Owner: owner,
				Kind:  ledger.Kind(kind),
				Unit:  ledger.Unit(unit),
			},
			Amount: amt,
		})
	}
	return out, rows.Err()
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "23505") || strings.Contains(strings.ToLower(msg), "unique constraint")
}
