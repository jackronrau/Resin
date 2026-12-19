package platquality

import (
	"database/sql"
	"fmt"
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/extapi"
	ipqstore "github.com/Resinat/Resin/internal/ext/ipquality/store"
)

// Start migrates the platform quality rules table, hydrates the in-memory cache,
// installs the pool egress filter hook (rebuilding existing platform views),
// attaches IP-quality update notifications, and registers REST endpoints.
func Start(
	db *sql.DB,
	pool PlatformPool,
	registry *extapi.Registry,
	setOnQualityUpdated func(func(netip.Addr, ipqstore.Record)),
) (*Service, error) {
	if err := Migrate(db); err != nil {
		return nil, fmt.Errorf("migrate platform quality rules: %w", err)
	}
	store := NewStore(db)
	svc, err := NewService(store, pool)
	if err != nil {
		return nil, fmt.Errorf("load platform quality rules: %w", err)
	}
	if setOnQualityUpdated != nil {
		setOnQualityUpdated(svc.OnQualityUpdated)
		svc.detachQuality = func() { setOnQualityUpdated(nil) }
	}
	if pool != nil {
		pool.SetPlatformEgressFilter(svc.Allow)
	}
	if registry != nil {
		Register(registry, svc)
	}
	return svc, nil
}
