-- Order Service schema (FR-1 through FR-5)
CREATE TABLE IF NOT EXISTS orders (
    id              TEXT PRIMARY KEY,
    broker_order_id TEXT,
    client_order_id TEXT NOT NULL UNIQUE,
    customer_id     TEXT NOT NULL,
    symbol          TEXT NOT NULL,
    side            TEXT NOT NULL CHECK (side IN ('buy', 'sell')),
    qty             NUMERIC(28, 10) NOT NULL CHECK (qty > 0),
    filled_qty      NUMERIC(28, 10) NOT NULL DEFAULT 0,
    accepted        BOOLEAN NOT NULL DEFAULT FALSE,
    ambiguous       BOOLEAN NOT NULL DEFAULT FALSE,
    terminal_reason TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,
    version         BIGINT NOT NULL DEFAULT 1,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_orders_customer ON orders (customer_id);
CREATE INDEX IF NOT EXISTS idx_orders_broker_id ON orders (broker_order_id) WHERE broker_order_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS idempotency_keys (
    customer_id  TEXT NOT NULL,
    key          TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    state        TEXT NOT NULL CHECK (state IN ('in_flight', 'completed')),
    status_code  INT NOT NULL DEFAULT 0,
    response     BYTEA,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (customer_id, key)
);

CREATE TABLE IF NOT EXISTS outbox (
    id           BIGSERIAL PRIMARY KEY,
    aggregate_id TEXT NOT NULL,
    customer_id  TEXT NOT NULL,
    event_type   TEXT NOT NULL,
    payload      JSONB NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_outbox_unpublished ON outbox (id) WHERE published_at IS NULL;
