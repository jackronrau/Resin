package extconfig

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Resinat/Resin/internal/config"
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
	// Older versions allowed rates above the Scamalytics cap. Keep those
	// configurations loadable while enforcing the cap as soon as they load.
	scamalytics := cfg.IPQualitySources[SourceScamalytics]
	if interval := scamalytics.MinInterval.Std(); interval >= 0 && interval < scamalyticsMinInterval {
		scamalytics.MinInterval = config.Duration(scamalyticsMinInterval)
		cfg.IPQualitySources[SourceScamalytics] = scamalytics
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
	for _, key := range slices.Sorted(maps.Keys(fields)) {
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
	return tx.Commit()
}
