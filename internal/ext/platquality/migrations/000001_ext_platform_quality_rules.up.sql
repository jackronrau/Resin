CREATE TABLE IF NOT EXISTS ext_platform_quality_rules (
    platform_id         TEXT PRIMARY KEY,
    min_score           INTEGER NULL,
    allowed_usages_json TEXT NOT NULL DEFAULT '[]',
    max_blacklist_hits  INTEGER NULL,
    require_native      INTEGER NOT NULL DEFAULT 0,
    allow_unchecked     INTEGER NOT NULL DEFAULT 1,
    updated_at_ns       INTEGER NOT NULL
);
