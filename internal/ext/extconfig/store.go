package extconfig

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"
)

func load(db *sql.DB) (*Config, error) {
	rows, err := db.Query("SELECT key, value_json FROM ext_config")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cfg := Default()
	fields := cfg.fields()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		if dst, ok := fields[key]; ok {
			if err := decodeField(key, raw, dst); err != nil {
				return nil, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func save(db *sql.DB, cfg *Config) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	updatedAt := time.Now().UnixNano()
	fields := cfg.fields()
	keys := slices.Sorted(maps.Keys(fields))
	for _, key := range keys {
		raw, err := json.Marshal(fields[key])
		if err != nil {
			return fmt.Errorf("encode %s: %w", key, err)
		}
		if _, err := tx.Exec(`
			INSERT INTO ext_config (key, value_json, updated_at_ns) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET
				value_json = excluded.value_json,
				updated_at_ns = excluded.updated_at_ns
		`, key, string(raw), updatedAt); err != nil {
			return fmt.Errorf("upsert %s: %w", key, err)
		}
	}
	keyJSON, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM ext_config WHERE key NOT IN (SELECT value FROM json_each(?))", string(keyJSON)); err != nil {
		return fmt.Errorf("remove obsolete settings: %w", err)
	}
	return tx.Commit()
}
