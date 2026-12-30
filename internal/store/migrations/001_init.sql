CREATE TABLE apps (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    public_key TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    schema_revision INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE schema_revisions (
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    schema_json TEXT NOT NULL,
    preview_json TEXT NOT NULL,
    breaking INTEGER NOT NULL DEFAULT 0,
    events_kept INTEGER NOT NULL DEFAULT 0,
    events_purged INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    PRIMARY KEY (app_id, revision)
);

CREATE TABLE events (
    id TEXT PRIMARY KEY,
    app_id TEXT NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    device_id TEXT NOT NULL,
    occurred_at TEXT NOT NULL,
    received_at TEXT NOT NULL,
    schema_revision INTEGER NOT NULL,
    idempotency_key TEXT,
    payload_json TEXT NOT NULL
);

CREATE UNIQUE INDEX idx_events_app_idempotency
    ON events (app_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX idx_events_app_type_time
    ON events (app_id, type, occurred_at);

CREATE INDEX idx_events_app_device_time
    ON events (app_id, device_id, occurred_at);

CREATE TABLE dashboards (
    app_id TEXT PRIMARY KEY REFERENCES apps(id) ON DELETE CASCADE,
    id TEXT NOT NULL UNIQUE,
    html TEXT NOT NULL,
    version INTEGER NOT NULL,
    read_token_hash TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
