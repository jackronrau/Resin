package extconfig

import (
	"database/sql"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
)

// Manager persists configuration updates and publishes immutable snapshots.
type Manager struct {
	db      *sql.DB
	current atomic.Pointer[Config]
	patchMu sync.Mutex

	subsMu      sync.Mutex
	subscribers []*subscription
}

type subscription struct {
	notify func(old, new *Config)
}

// NewManager loads the configuration from a database migrated by extstate.
func NewManager(db *sql.DB) (*Manager, error) {
	cfg, err := load(db)
	if err != nil {
		return nil, fmt.Errorf("load extension configuration: %w", err)
	}
	if err := Validate(cfg); err != nil {
		return nil, fmt.Errorf("validate persisted extension configuration: %w", err)
	}
	m := &Manager{db: db}
	m.current.Store(cfg)
	return m, nil
}

// Snapshot returns a deep copy of the current configuration.
func (m *Manager) Snapshot() *Config {
	return m.current.Load().Clone()
}

// StateDB returns the shared extension database. Its owner is responsible for closing it.
func (m *Manager) StateDB() *sql.DB {
	return m.db
}

// Patch persists and publishes a configuration update.
func (m *Manager) Patch(raw []byte) (*Config, error) {
	m.patchMu.Lock()
	defer m.patchMu.Unlock()

	old := m.current.Load()
	next, err := ApplyPatch(old, raw)
	if err != nil {
		return nil, err
	}
	if err := Validate(next); err != nil {
		return nil, err
	}
	if err := save(m.db, next); err != nil {
		return nil, fmt.Errorf("persist extension configuration: %w", err)
	}
	m.current.Store(next)

	m.subsMu.Lock()
	subscribers := slices.Clone(m.subscribers)
	m.subsMu.Unlock()
	for _, sub := range subscribers {
		sub.notify(old.Clone(), next.Clone())
	}
	return next.Clone(), nil
}

// Subscribe registers a synchronous callback for successful patches. Callbacks
// may read snapshots and change subscriptions. They run under the patch lock.
// The cancel function removes the subscription from future notifications.
func (m *Manager) Subscribe(fn func(old, new *Config)) (cancel func()) {
	sub := &subscription{notify: fn}
	m.subsMu.Lock()
	m.subscribers = append(m.subscribers, sub)
	m.subsMu.Unlock()

	return func() {
		m.subsMu.Lock()
		defer m.subsMu.Unlock()
		m.subscribers = slices.DeleteFunc(m.subscribers, func(candidate *subscription) bool {
			return candidate == sub
		})
	}
}
