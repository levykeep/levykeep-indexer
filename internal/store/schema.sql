CREATE TABLE IF NOT EXISTS events (
    id          TEXT PRIMARY KEY,
    ledger      BIGINT NOT NULL,
    closed_at   TIMESTAMPTZ NOT NULL,
    tx_hash     TEXT NOT NULL,
    contract_id TEXT NOT NULL,
    name        TEXT NOT NULL,
    estate_id   BIGINT NOT NULL,
    work_id     BIGINT,
    unit_id     BIGINT,
    data        JSONB NOT NULL
);
CREATE INDEX IF NOT EXISTS events_by_estate ON events (estate_id, id DESC);
CREATE INDEX IF NOT EXISTS events_by_work ON events (work_id, id) WHERE work_id IS NOT NULL;

-- One row: how far ingestion has got.
CREATE TABLE IF NOT EXISTS progress (
    only_row   BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (only_row),
    cursor     TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
