package platquality

import (
	"errors"
	"net/netip"
	"slices"
	"sync"
	"time"

	ipqstore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/platform"
)

var (
	// ErrPlatformNotFound indicates the target platform ID does not exist in the pool.
	ErrPlatformNotFound = errors.New("platform not found")
	// ErrRuleNotFound indicates no quality rule is configured for the platform ID.
	ErrRuleNotFound = errors.New("platform quality rule not found")
)

// PlatformPool is the minimal subset of topology.GlobalNodePool needed by platquality.
type PlatformPool interface {
	GetPlatform(id string) (*platform.Platform, bool)
	RebuildPlatform(plat *platform.Platform)
	SetPlatformEgressFilter(fn platform.EgressFilterFunc)
	NotifyEgressIPDirty(ip netip.Addr)
}

// QualitySnapshotLoader hydrates initial IP quality snapshots from the canonical ipquality store.
type QualitySnapshotLoader interface {
	LoadQualitySnapshots() (map[netip.Addr]ipqstore.QualitySnapshot, error)
}

// RuleView enriches a Rule with live platform metadata for API responses.
type RuleView struct {
	Rule
	PlatformName      string `json:"platform_name,omitempty"`
	RoutableNodeCount int    `json:"routable_node_count"`
}

// Service manages platform IP-quality rules and evaluates them on an in-memory cache.
type Service struct {
	store         *Store
	pool          PlatformPool
	detachQuality func()

	// writeMu serializes rule persistence + in-memory map updates so SQLite and
	// RAM never diverge under concurrent PUT/DELETE requests. Allow never takes writeMu.
	writeMu sync.Mutex

	mu        sync.RWMutex
	rules     map[string]Rule
	quality   map[netip.Addr]QualitySnapshot
	closed    bool
	closeOnce sync.Once
}

// NewService constructs a Service hydrated from persisted rules and optional initial IP quality snapshots.
func NewService(store *Store, qualityLoader QualitySnapshotLoader, pool PlatformPool) (*Service, error) {
	rulesList, err := store.List()
	if err != nil {
		return nil, err
	}
	quality := make(map[netip.Addr]QualitySnapshot)
	if qualityLoader != nil {
		quality, err = qualityLoader.LoadQualitySnapshots()
		if err != nil {
			return nil, err
		}
	}
	rules := make(map[string]Rule, len(rulesList))
	for _, r := range rulesList {
		rules[r.PlatformID] = r
	}
	return &Service{
		store:   store,
		pool:    pool,
		rules:   rules,
		quality: quality,
	}, nil
}

// Allow is the hot-path platform.EgressFilterFunc callback (zero SQLite I/O).
func (s *Service) Allow(platformID string, ip netip.Addr) bool {
	s.mu.RLock()
	rule, hasRule := s.rules[platformID]
	if !hasRule {
		s.mu.RUnlock()
		return true
	}
	q, found := s.quality[ip.Unmap()]
	s.mu.RUnlock()
	return rule.Match(q, found)
}

// ListRules returns all configured rules sorted by platform_id with live platform counts.
func (s *Service) ListRules() []RuleView {
	s.mu.RLock()
	list := make([]Rule, 0, len(s.rules))
	for _, r := range s.rules {
		list = append(list, cloneRule(r))
	}
	s.mu.RUnlock()

	slices.SortFunc(list, func(a, b Rule) int {
		if a.PlatformID < b.PlatformID {
			return -1
		}
		if a.PlatformID > b.PlatformID {
			return 1
		}
		return 0
	})

	views := make([]RuleView, 0, len(list))
	for _, r := range list {
		views = append(views, s.toView(r))
	}
	return views
}

// GetRule returns the configured rule for platformID.
func (s *Service) GetRule(platformID string) (RuleView, error) {
	s.mu.RLock()
	r, ok := s.rules[platformID]
	s.mu.RUnlock()
	if !ok {
		return RuleView{}, ErrRuleNotFound
	}
	return s.toView(cloneRule(r)), nil
}

// UpsertRule validates, persists, and applies a quality rule for platformID,
// immediately rebuilding the target platform's routable view.
func (s *Service) UpsertRule(platformID string, rule Rule) (RuleView, error) {
	rule.PlatformID = platformID
	if err := rule.Validate(); err != nil {
		return RuleView{}, err
	}

	s.writeMu.Lock()
	plat, ok := s.pool.GetPlatform(platformID)
	if !ok || plat == nil {
		s.writeMu.Unlock()
		return RuleView{}, ErrPlatformNotFound
	}
	rule.UpdatedAtNS = time.Now().UnixNano()

	if err := s.store.Upsert(rule); err != nil {
		s.writeMu.Unlock()
		return RuleView{}, err
	}

	s.mu.Lock()
	s.rules[platformID] = cloneRule(rule)
	s.mu.Unlock()
	s.writeMu.Unlock()

	s.pool.RebuildPlatform(plat)
	return s.toView(rule), nil
}

// DeleteRule removes the quality rule for platformID and rebuilds the platform if still registered.
func (s *Service) DeleteRule(platformID string) error {
	s.writeMu.Lock()
	existed, err := s.store.Delete(platformID)
	if err != nil {
		s.writeMu.Unlock()
		return err
	}
	if !existed {
		s.writeMu.Unlock()
		return ErrRuleNotFound
	}

	s.mu.Lock()
	delete(s.rules, platformID)
	s.mu.Unlock()
	s.writeMu.Unlock()

	if plat, ok := s.pool.GetPlatform(platformID); ok && plat != nil {
		s.pool.RebuildPlatform(plat)
	}
	return nil
}

// OnQualityUpdated refreshes the in-memory quality snapshot for ip and notifies
// platforms to re-evaluate affected nodes whenever at least one rule is active.
func (s *Service) OnQualityUpdated(ip netip.Addr, rec ipqstore.Record) {
	addr := ip.Unmap()
	if !addr.IsValid() {
		return
	}
	snap := SnapshotFromRecord(rec)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.quality[addr] = snap
	hasRules := len(s.rules) > 0
	s.mu.Unlock()

	if hasRules && s.pool != nil {
		s.pool.NotifyEgressIPDirty(addr)
	}
}

// Close detaches callbacks and clears the pool's egress filter hook.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		detach := s.detachQuality
		s.detachQuality = nil
		s.mu.Unlock()
		if detach != nil {
			detach()
		}
		if s.pool != nil {
			s.pool.SetPlatformEgressFilter(nil)
		}
	})
}

func (s *Service) toView(r Rule) RuleView {
	v := RuleView{Rule: r}
	if s.pool != nil {
		if plat, ok := s.pool.GetPlatform(r.PlatformID); ok && plat != nil {
			v.PlatformName = plat.Name
			v.RoutableNodeCount = plat.View().Size()
		}
	}
	return v
}

func cloneRule(r Rule) Rule {
	cp := r
	if r.MinScore != nil {
		v := *r.MinScore
		cp.MinScore = &v
	}
	if r.MaxBlacklistHits != nil {
		v := *r.MaxBlacklistHits
		cp.MaxBlacklistHits = &v
	}
	cp.AllowedUsages = slices.Clone(r.AllowedUsages)
	return cp
}
