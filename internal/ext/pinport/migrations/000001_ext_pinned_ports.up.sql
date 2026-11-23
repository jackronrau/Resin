CREATE TABLE ext_pinned_ports (
    id                    TEXT PRIMARY KEY,
    port                  INTEGER NOT NULL UNIQUE,
    ip                    TEXT NOT NULL,
    label                 TEXT NOT NULL DEFAULT '',
    force_shared          INTEGER NOT NULL DEFAULT 0,
    enabled               INTEGER NOT NULL DEFAULT 1,
    preferred_node_hash   TEXT NULL,
    created_at_ns         INTEGER NOT NULL,
    updated_at_ns         INTEGER NOT NULL,
    last_switched_at_ns   INTEGER NULL,
    switch_history_json   TEXT NOT NULL DEFAULT '[]'
);

CREATE INDEX ext_pinned_ports_ip ON ext_pinned_ports (ip);
