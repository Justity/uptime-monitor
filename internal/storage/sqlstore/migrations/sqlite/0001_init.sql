CREATE TABLE IF NOT EXISTS monitors (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    type TEXT NOT NULL,
    target TEXT NOT NULL,
    paused BOOLEAN NOT NULL DEFAULT FALSE,
    archived BOOLEAN NOT NULL DEFAULT FALSE,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS check_results (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    monitor_id TEXT NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    checked_at BIGINT NOT NULL,
    status TEXT NOT NULL,
    latency_ms BIGINT NOT NULL,
    status_code INTEGER NOT NULL DEFAULT 0,
    message TEXT NOT NULL DEFAULT '',
    cert_expires_at BIGINT NULL
);

CREATE INDEX IF NOT EXISTS idx_check_results_monitor_time
    ON check_results (monitor_id, checked_at DESC);

CREATE INDEX IF NOT EXISTS idx_check_results_checked_at
    ON check_results (checked_at);

CREATE TABLE IF NOT EXISTS incidents (
    id TEXT PRIMARY KEY,
    monitor_id TEXT NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
    started_at BIGINT NOT NULL,
    resolved_at BIGINT NULL,
    cause TEXT NOT NULL,
    acknowledged_at BIGINT NULL,
    acknowledged_by TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_incidents_monitor_started
    ON incidents (monitor_id, started_at DESC);

CREATE INDEX IF NOT EXISTS idx_incidents_resolved_at
    ON incidents (resolved_at);
