package platquality

import (
	"database/sql"
	"fmt"
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/extapi"
	ipqstore "github.com/Resinat/Resin/internal/ext/ipquality/store"
)

// Deps supplies the caller-owned dependencies for the platform quality service.
type Deps struct {
	DB                  *sql.DB
	QualitySnapshots    QualitySnapshotLoader
	Pool                PlatformPool
	Registry            *extapi.Registry
	SetOnQualityUpdated func(func(netip.Addr, ipqstore.Record))
}

// Start migrates the platform quality rules table, hydrates the in-memory cache,
// installs the pool egress filter hook (rebuilding existing platform views),
// attaches IP-quality update notifications, and registers REST endpoints.
func Start(d Deps) (*Service, error) {
	if err := Migrate(d.DB); err != nil {
		return nil, fmt.Errorf("migrate platform quality rules: %w", err)
	}
	store := NewStore(d.DB)
	svc, err := NewService(store, d.QualitySnapshots, d.Pool)
	if err != nil {
		return nil, fmt.Errorf("load platform quality rules: %w", err)
	}
	if d.SetOnQualityUpdated != nil {
		d.SetOnQualityUpdated(svc.OnQualityUpdated)
		svc.detachQuality = func() { d.SetOnQualityUpdated(nil) }
	}
	if d.Pool != nil {
		d.Pool.SetPlatformEgressFilter(svc.Allow)
	}
	if d.Registry != nil {
		Register(d.Registry, svc)
	}
	return svc, nil
}
