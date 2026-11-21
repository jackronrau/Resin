CREATE TABLE IF NOT EXISTS ext_config (
    key TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    updated_at_ns INTEGER NOT NULL
);
