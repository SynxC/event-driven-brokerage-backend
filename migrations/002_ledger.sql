-- Ledger schema (FR-8, FR-9, FR-10, FR-21, ADR 0002, ADR 0003, ADR 0006)
CREATE TABLE IF NOT EXISTS ledger_accounts (
    id    BIGSERIAL PRIMARY KEY,
    owner TEXT NOT NULL,
    kind  TEXT NOT NULL CHECK (kind IN ('street', 'firm_capital', 'customer_cash', 'customer_position')),
    unit  TEXT NOT NULL,
    UNIQUE (owner, kind, unit)
);

CREATE TABLE IF NOT EXISTS journal_entries (
    id         BIGSERIAL PRIMARY KEY,
    entry_key  TEXT UNIQUE,
    reverses   BIGINT REFERENCES journal_entries(id),
    posted_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS postings (
    id                BIGSERIAL PRIMARY KEY,
    entry_id          BIGINT NOT NULL REFERENCES journal_entries(id),
    ledger_account_id BIGINT NOT NULL REFERENCES ledger_accounts(id),
    unit              TEXT NOT NULL,
    amount            NUMERIC(28, 10) NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_postings_entry ON postings (entry_id);
CREATE INDEX IF NOT EXISTS idx_postings_account ON postings (ledger_account_id);

-- Immutability guard: stored Journal Entries and Postings never change (FR-9).
CREATE OR REPLACE FUNCTION forbid_ledger_mutation() RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'ledger rows are immutable; post a Reversing Entry instead';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_journal_entries_immutable ON journal_entries;
CREATE TRIGGER trg_journal_entries_immutable
    BEFORE UPDATE OR DELETE ON journal_entries
    FOR EACH ROW EXECUTE FUNCTION forbid_ledger_mutation();

DROP TRIGGER IF EXISTS trg_postings_immutable ON postings;
CREATE TRIGGER trg_postings_immutable
    BEFORE UPDATE OR DELETE ON postings
    FOR EACH ROW EXECUTE FUNCTION forbid_ledger_mutation();
