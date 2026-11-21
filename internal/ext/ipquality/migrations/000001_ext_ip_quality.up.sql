CREATE TABLE ext_ip_quality (
    ip TEXT PRIMARY KEY,
    status TEXT NOT NULL CHECK (status IN ('pending', 'ok', 'insufficient_sources', 'failed')),
    score INTEGER NULL,
    usage TEXT NULL,
    usage_disputed INTEGER NOT NULL DEFAULT 0,
    is_native INTEGER NULL,
    country TEXT NULL,
    asn INTEGER NULL,
    as_org TEXT NULL,
    blacklist_hits INTEGER NULL,
    source_count INTEGER NOT NULL DEFAULT 0,
    risk_scores_json TEXT NOT NULL DEFAULT '[]',
    raw_json TEXT NOT NULL DEFAULT '{}',
    checked_at_ns INTEGER NOT NULL,
    updated_at_ns INTEGER NOT NULL
);

CREATE INDEX ext_ip_quality_score ON ext_ip_quality (score);
CREATE INDEX ext_ip_quality_status ON ext_ip_quality (status);
CREATE INDEX ext_ip_quality_country ON ext_ip_quality (country);
CREATE INDEX ext_ip_quality_asn ON ext_ip_quality (asn);
CREATE INDEX ext_ip_quality_checked_at_ns ON ext_ip_quality (checked_at_ns);
