// Package store persists pinned port bindings in state.db.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/pinport/migrations"
)

var (
	ErrNotFound  = errors.New("pinned port not found")
	ErrPortTaken = errors.New("pinned port already taken")
)

const (
	columns = `id, port, ip, label, force_shared, enabled, preferred_node_hash,
		created_at_ns, updated_at_ns, last_switched_at_ns, switch_history_json`
	maxSwitchHistory = 20
)

// Migrate applies the pinned port migrations to the caller's state.db.
func Migrate(db *sql.DB) error {
	return extstate.Migrate(db, migrations.FS, ".", "ext_pinport_schema_migrations")
}

// Querier runs store operations on a database or an existing transaction.
type Querier interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var (
	_ Querier = (*sql.DB)(nil)
	_ Querier = (*sql.Tx)(nil)
)

// WithTx runs fn in a transaction, rolling it back on error or panic.
func WithTx(ctx context.Context, db *sql.DB, fn func(q Querier) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type Row struct {
	ID                string
	Port              int
	IP                netip.Addr
	Label             string
	ForceShared       bool
	Enabled           bool
	PreferredNodeHash string // Empty represents SQL NULL.
	CreatedAtNS       int64
	UpdatedAtNS       int64
	LastSwitchedAtNS  *int64
	SwitchHistory     []SwitchEvent
}

type SwitchEvent struct {
	FromIP string `json:"from_ip"`
	ToIP   string `json:"to_ip"`
	AtNS   int64  `json:"at_ns"`
}

func Insert(ctx context.Context, q Querier, row Row) error {
	if !row.IP.IsValid() {
		return errors.New("insert pinned port: invalid IP")
	}
	history := row.SwitchHistory
	if history == nil {
		history = []SwitchEvent{}
	}
	historyJSON, err := json.Marshal(history)
	if err != nil {
		return err
	}
	result, err := q.ExecContext(ctx, `INSERT INTO ext_pinned_ports (`+columns+`)
		VALUES (?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?)
		ON CONFLICT(port) DO NOTHING`, row.ID, row.Port, row.IP.String(), row.Label,
		row.ForceShared, row.Enabled, row.PreferredNodeHash, row.CreatedAtNS, row.UpdatedAtNS,
		row.LastSwitchedAtNS, string(historyJSON))
	inserted, err := affected(result, err)
	if err == nil && !inserted {
		return ErrPortTaken
	}
	return err
}

func Get(ctx context.Context, q Querier, id string) (Row, error) {
	return scanRow(q.QueryRowContext(ctx, `SELECT `+columns+` FROM ext_pinned_ports WHERE id = ?`, id))
}

func GetByPort(ctx context.Context, q Querier, port int) (Row, error) {
	return scanRow(q.QueryRowContext(ctx, `SELECT `+columns+` FROM ext_pinned_ports WHERE port = ?`, port))
}

func List(ctx context.Context, q Querier) ([]Row, error) {
	return collectRows(q.QueryContext(ctx, `SELECT `+columns+` FROM ext_pinned_ports ORDER BY port`))
}

func ListByIP(ctx context.Context, q Querier, ip netip.Addr) ([]Row, error) {
	return collectRows(q.QueryContext(ctx, `SELECT `+columns+` FROM ext_pinned_ports WHERE ip = ? ORDER BY port`, ip.String()))
}

// UsedPorts returns occupied ports in the inclusive range [start, end].
func UsedPorts(ctx context.Context, q Querier, start, end int) ([]int, error) {
	rows, err := q.QueryContext(ctx, `SELECT port FROM ext_pinned_ports WHERE port BETWEEN ? AND ? ORDER BY port`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ports []int
	for rows.Next() {
		var port int
		if err := rows.Scan(&port); err != nil {
			return nil, err
		}
		ports = append(ports, port)
	}
	return ports, rows.Err()
}

func SetEnabled(ctx context.Context, q Querier, id string, enabled bool) error {
	return requireRow(q.ExecContext(ctx, `UPDATE ext_pinned_ports SET enabled = ?, updated_at_ns = ? WHERE id = ?`,
		enabled, time.Now().UnixNano(), id))
}

func SetLabel(ctx context.Context, q Querier, id, label string) error {
	return requireRow(q.ExecContext(ctx, `UPDATE ext_pinned_ports SET label = ?, updated_at_ns = ? WHERE id = ?`,
		label, time.Now().UnixNano(), id))
}

func SetForceShared(ctx context.Context, q Querier, id string, forceShared bool) error {
	return requireRow(q.ExecContext(ctx, `UPDATE ext_pinned_ports SET force_shared = ?, updated_at_ns = ? WHERE id = ?`,
		forceShared, time.Now().UnixNano(), id))
}

// UpdatePreferred updates the hash only if the binding still has the given IP.
// An existing binding with a different IP returns false and a nil error.
func UpdatePreferred(ctx context.Context, q Querier, id string, ip netip.Addr, hash string) (bool, error) {
	updated, err := affected(q.ExecContext(ctx, `UPDATE ext_pinned_ports
		SET preferred_node_hash = NULLIF(?, ''), updated_at_ns = ? WHERE id = ? AND ip = ?`,
		hash, time.Now().UnixNano(), id, ip.String()))
	if err != nil || updated {
		return updated, err
	}
	var exists bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ext_pinned_ports WHERE id = ?)`, id).Scan(&exists); err != nil {
		return false, err
	}
	if !exists {
		return false, ErrNotFound
	}
	return false, nil
}

// Switch changes the binding's IP and records the event in a single update.
func Switch(ctx context.Context, q Querier, id string, toIP netip.Addr, event SwitchEvent) error {
	if !toIP.IsValid() {
		return errors.New("switch pinned port: invalid IP")
	}
	eventJSON, err := json.Marshal(event)
	if err != nil {
		return err
	}
	// Keep the last 19 entries before appending the new event at the end.
	return requireRow(q.ExecContext(ctx, `UPDATE ext_pinned_ports SET
		ip = ?, preferred_node_hash = NULL, last_switched_at_ns = ?, updated_at_ns = ?,
		switch_history_json = json_insert((
			SELECT json_group_array(json(value) ORDER BY key)
			FROM json_each(ext_pinned_ports.switch_history_json)
			WHERE key >= json_array_length(ext_pinned_ports.switch_history_json) - ?
		), '$[#]', json(?))
		WHERE id = ?`, toIP.String(), event.AtNS, event.AtNS, maxSwitchHistory-1, string(eventJSON), id))
}

func Delete(ctx context.Context, q Querier, id string) error {
	return requireRow(q.ExecContext(ctx, `DELETE FROM ext_pinned_ports WHERE id = ?`, id))
}

func affected(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

func requireRow(result sql.Result, err error) error {
	found, err := affected(result, err)
	if err == nil && !found {
		return ErrNotFound
	}
	return err
}

func scanRow(scanner interface{ Scan(...any) error }) (Row, error) {
	var row Row
	var ip, historyJSON string
	var preferred sql.NullString
	err := scanner.Scan(&row.ID, &row.Port, &ip, &row.Label, &row.ForceShared, &row.Enabled,
		&preferred, &row.CreatedAtNS, &row.UpdatedAtNS, &row.LastSwitchedAtNS, &historyJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return Row{}, ErrNotFound
	}
	if err != nil {
		return Row{}, err
	}
	row.IP, err = netip.ParseAddr(ip)
	if err != nil {
		return Row{}, fmt.Errorf("parse IP for pinned port %q: %w", row.ID, err)
	}
	row.PreferredNodeHash = preferred.String
	if err := json.Unmarshal([]byte(historyJSON), &row.SwitchHistory); err != nil {
		return Row{}, fmt.Errorf("decode switch history for pinned port %q: %w", row.ID, err)
	}
	return row, nil
}

func collectRows(rows *sql.Rows, err error) ([]Row, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Row
	for rows.Next() {
		row, err := scanRow(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return list, rows.Err()
}
