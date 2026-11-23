package pinport

import (
	"database/sql"
	"log"
	"net/netip"
	"time"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/pinport/socks5"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
)

// Options supplies the service's dependencies and listener settings.
type Options struct {
	DB     *sql.DB
	Config interface {
		Snapshot() *extconfig.Config
		Subscribe(func(old, new *extconfig.Config)) func()
	}
	Token      string
	ListenHost string // Defaults to 0.0.0.0.
	Nodes      NodeSource
	Dialer     Dialer
	Feedback   Feedback
	Limiter    *socks5.AuthLimiter // Nil uses the shared SOCKS5 limiter.
	Logger     *log.Logger
	Now        func() time.Time
	TestHooks  TestHooks // Test-only synchronization and observation.

	// OnSwitched is optional. Switch calls it after committing and publishing
	// the new binding and releasing the service mutex. It must be nonblocking.
	OnSwitched func(port int, fromIP, toIP netip.Addr)
}

// TestHooks are for tests only. Leave them unset in production.
type TestHooks struct {
	// BeforePreferredLock runs in the writer immediately before it takes the service mutex.
	BeforePreferredLock func()
	// BeforeHandoff is passed to ConnectorHooks.BeforeHandoff.
	BeforeHandoff func(port int)
	// AfterPreferredWrite reports the outcome after the writer releases the service mutex.
	AfterPreferredWrite func(port int, id string, hash string, applied bool, err error)
	// PreferredDiscarded identifies a queued write discarded after its binding changed or detached.
	PreferredDiscarded func(port int, id string, version int64)

	// AfterSwitchCommit is reserved for Switch to call inside Snapshot.Publish
	// after the database commit and before publishing the new binding.
	AfterSwitchCommit func(port int)
}

type CreateRequest struct {
	IP          netip.Addr
	Port        int // Zero allocates the lowest free port in the configured range.
	Label       string
	ForceShared bool
	Enabled     *bool // Nil defaults to true.
}

type PatchRequest struct {
	Label       *string
	Enabled     *bool
	ForceShared *bool
}

// PortInfo combines the persisted row with live listener and node information.
type PortInfo struct {
	store.Row
	Status       string
	HealthyNodes int
	socks5.Stats
	ListenError string
}
