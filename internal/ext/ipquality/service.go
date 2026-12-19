package ipquality

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Resinat/Resin/internal/ext/ipquality/checkservice"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/node"
)

const (
	defaultWorkers             = 4
	defaultReconcileInterval   = time.Minute
	defaultFailedRetryInterval = 15 * time.Minute
)

// ErrUnknownEgressIP indicates that there is no current node for the requested IP.
var ErrUnknownEgressIP = errors.New("unknown IPv4 egress IP")

// Node is a current egress node and its eligibility for quality checks.
type Node struct {
	Hash    node.Hash
	Healthy bool
	Enabled bool
}

func (n Node) usable() bool { return n.Healthy && n.Enabled }

// NodeView exposes the current egress IPs and their nodes, including disabled
// and unhealthy nodes. Implementations must support concurrent calls.
type NodeView interface {
	NodesForEgressIP(netip.Addr) []Node
	RangeEgressIPs(func(netip.Addr) bool)
}

// RecordStore is the persistence used by the scheduler and checker.
type RecordStore interface {
	Has(ip string) (bool, error)
	MissingIPs(ips []string) ([]string, error)
	RetryIPs() ([]string, error)
	ReconcileRetryIPs(failedBeforeNS *int64) ([]string, error)
	Get(ip string) (*store.Record, error)
	Upsert(store.Record) error
	Stats() (map[string]int, error)
}

// Ticker drives reconciliation. Its channel remains open when stopped.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

// Clock provides record timestamps and the reconciliation ticker.
type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }
func (wallClock) NewTicker(interval time.Duration) Ticker {
	return wallTicker{time.NewTicker(interval)}
}

type wallTicker struct{ *time.Ticker }

func (t wallTicker) C() <-chan time.Time { return t.Ticker.C }

// Options contains the service dependencies and initial settings.
// Store and Nodes are required. Clock defaults to wall time.
type Options struct {
	Store               RecordStore
	Nodes               NodeView
	PinnedIPChecker     func(netip.Addr) bool
	Clock               Clock
	Workers             int
	ServiceURL          string
	ServiceTimeout      time.Duration
	FailedRetryInterval time.Duration
	HTTPClient          *http.Client
	RetrySleep          func(context.Context, time.Duration) error
	OnRecordUpdated     func(netip.Addr, store.Record)
}

// Service schedules IP quality checks and owns their workers.
type Service struct {
	opts Options

	mu                  sync.Mutex
	ready               *sync.Cond
	queue               workQueue
	workers             int
	completed           uint64
	run                 *serviceRun
	client              *checkservice.Client
	serviceStats        ServiceStats
	failedRetryInterval time.Duration
	onRecordUpdated     func(netip.Addr, store.Record)
}

type serviceRun struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	wg      sync.WaitGroup
	workers int // protected by Service.mu
}

// New constructs a service. Enqueue methods may be used before Start.
func New(opts Options) *Service {
	if opts.Clock == nil {
		opts.Clock = wallClock{}
	}
	if opts.Workers <= 0 {
		opts.Workers = defaultWorkers
	}
	if opts.FailedRetryInterval == 0 {
		opts.FailedRetryInterval = defaultFailedRetryInterval
	}
	s := &Service{
		opts:                opts,
		workers:             opts.Workers,
		queue:               workQueue{jobs: make(map[netip.Addr]*job)},
		failedRetryInterval: opts.FailedRetryInterval,
		onRecordUpdated:     opts.OnRecordUpdated,
	}
	s.ready = sync.NewCond(&s.mu)
	s.configureClient(opts.ServiceURL, opts.ServiceTimeout)
	return s
}

// Start launches the workers and periodic reconciliation. StartupScan can be
// called separately to seed missing and retryable IPv4 egress IPs.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != nil || ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	run := &serviceRun{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	ticker := s.opts.Clock.NewTicker(defaultReconcileInterval)
	s.run = run
	s.resizeWorkers()
	go s.reconcileLoop(run, ticker)
}

// Stop cancels the current run and waits for its workers to exit. Queued and
// interrupted checks are retained if the service is started again.
func (s *Service) Stop() {
	s.mu.Lock()
	run := s.run
	if run != nil {
		run.cancel()
	}
	s.mu.Unlock()
	if run != nil {
		<-run.done
	}
}

func (s *Service) reconcileLoop(run *serviceRun, ticker Ticker) {
	s.probeHealth(run.ctx)
	for run.ctx.Err() == nil {
		select {
		case <-run.ctx.Done():
		case <-ticker.C():
			if err := s.Reconcile(); err != nil {
				log.Printf("[ipquality] reconcile: %v", err)
			}
			s.probeHealth(run.ctx)
		}
	}
	ticker.Stop()

	s.mu.Lock()
	s.ready.Broadcast()
	s.mu.Unlock()
	run.wg.Wait()

	s.mu.Lock()
	s.run = nil
	close(run.done)
	s.mu.Unlock()
}

// resizeWorkers starts workers with the service mutex held. Excess workers
// retire the next time they try to dequeue.
func (s *Service) resizeWorkers() {
	run := s.run
	if run == nil || run.ctx.Err() != nil {
		return
	}
	for run.workers < s.workers {
		run.workers++
		run.wg.Add(1)
		go s.work(run)
	}
}

func (s *Service) work(run *serviceRun) {
	defer run.wg.Done()
	s.mu.Lock()
	for run.ctx.Err() == nil && run.workers <= s.workers {
		item := s.queue.take()
		if item == nil {
			s.ready.Wait()
			continue
		}
		s.mu.Unlock()

		written, err := s.check(run.ctx, item.ip)
		if err != nil && run.ctx.Err() == nil {
			log.Printf("[ipquality] check %s: %v", item.ip, err)
		}

		s.mu.Lock()
		if written {
			s.completed++
		}
		s.queue.finish(item, !written && run.ctx.Err() != nil)
	}
	run.workers--
	s.mu.Unlock()
}

// OnEgressIPChanged schedules the new IPv4 egress IP if it has no stored row.
// The IP may be shared by several nodes, so priority uses the current view.
func (s *Service) OnEgressIPChanged(_ node.Hash, newIP netip.Addr) error {
	ip := newIP.Unmap()
	if !ip.Is4() {
		return nil
	}
	level := s.priorityFor(ip, s.hasHealthyNode(ip))

	s.mu.Lock()
	defer s.mu.Unlock()
	exists, err := s.opts.Store.Has(ip.String())
	if err == nil && !exists {
		s.queue.enqueue(ip, level)
		s.ready.Signal()
	}
	return err
}

// StartupScan schedules missing topology IPs and stored pending or failed IPs.
func (s *Service) StartupScan() error { return s.scan(s.opts.Store.RetryIPs) }

// Reconcile schedules missing and pending IPs and retries old failures when
// the latest health probe allows it.
func (s *Service) Reconcile() error {
	return s.scan(func() ([]string, error) {
		var failedBeforeNS *int64
		if healthy := s.serviceStats.Healthy; healthy == nil || *healthy {
			failedBeforeNS = new(s.opts.Clock.Now().Add(-s.failedRetryInterval).UnixNano())
		}
		return s.opts.Store.ReconcileRetryIPs(failedBeforeNS)
	})
}

func (s *Service) scan(retryIPs func() ([]string, error)) error {
	var ips []string
	seen := make(map[netip.Addr]struct{})
	s.opts.Nodes.RangeEgressIPs(func(ip netip.Addr) bool {
		ip = ip.Unmap()
		if _, duplicate := seen[ip]; ip.Is4() && !duplicate {
			seen[ip] = struct{}{}
			ips = append(ips, ip.String())
		}
		return true
	})

	// Hold the queue lock through selection and enqueue so a worker cannot
	// release its queue entry between those steps.
	s.mu.Lock()
	defer s.mu.Unlock()
	missing, err := s.opts.Store.MissingIPs(ips)
	if err != nil {
		return err
	}
	retry, err := retryIPs()
	if err != nil {
		return err
	}
	for _, address := range append(missing, retry...) {
		ip, err := netip.ParseAddr(address)
		if err == nil && ip.Is4() {
			s.queue.enqueue(ip, s.priorityFor(ip, s.hasHealthyNode(ip)))
		}
	}
	s.ready.Broadcast()
	return nil
}

func (s *Service) probeHealth(ctx context.Context) {
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()

	_, err := client.Health(ctx)
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == client {
		s.serviceStats.Healthy = new(err == nil)
		s.serviceStats.LastHealthAtNS = s.opts.Clock.Now().UnixNano()
		s.serviceStats.LastHealthError = errorMessage(err)
	}
}

// Recheck gives a known egress IP top priority regardless of any stored row.
func (s *Service) Recheck(ip netip.Addr) error {
	ip = ip.Unmap()
	if !ip.Is4() || len(s.opts.Nodes.NodesForEgressIP(ip)) == 0 {
		return fmt.Errorf("%w: %s", ErrUnknownEgressIP, ip)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue.enqueue(ip, priorityHigh)
	s.ready.Signal()
	return nil
}

func (s *Service) hasHealthyNode(ip netip.Addr) bool {
	return slices.ContainsFunc(s.opts.Nodes.NodesForEgressIP(ip), Node.usable)
}

func (s *Service) priorityFor(ip netip.Addr, healthy bool) priority {
	if s.opts.PinnedIPChecker != nil && s.opts.PinnedIPChecker(ip) {
		return priorityHigh
	}
	if healthy {
		return priorityHealthy
	}
	return priorityOther
}

// QueueStats reports the number of waiting IPs in each priority level.
type QueueStats struct {
	High    int `json:"high"`
	Healthy int `json:"healthy"`
	Other   int `json:"other"`
}

// Stats combines current scheduler activity with stored statuses and check service
// health. Completed counts successful writes since construction.
type Stats struct {
	Queue        QueueStats     `json:"queue"`
	InFlight     int            `json:"in_flight"`
	Completed    uint64         `json:"completed"`
	StatusCounts map[string]int `json:"status_counts"`
	Service      ServiceStats   `json:"service"`
}

// ServiceStats reports the configured endpoint, latest health and check results.
type ServiceStats struct {
	URL                 string  `json:"url"`
	Healthy             *bool   `json:"healthy"`
	LastHealthAtNS      int64   `json:"last_health_at_ns"`
	LastHealthError     *string `json:"last_health_error"`
	ConsecutiveFailures int     `json:"consecutive_failures"`
	LastCheckAtNS       int64   `json:"last_check_at_ns"`
	LastCheckError      *string `json:"last_check_error"`
}

// Stats returns the current service statistics.
func (s *Service) Stats() (Stats, error) {
	s.mu.Lock()
	stats := Stats{
		Queue: QueueStats{
			High:    s.queue.levels[priorityHigh].Len(),
			Healthy: s.queue.levels[priorityHealthy].Len(),
			Other:   s.queue.levels[priorityOther].Len(),
		},
		InFlight:  s.queue.inFlight,
		Completed: s.completed,
		Service:   s.serviceStats,
	}
	s.mu.Unlock()

	var err error
	stats.StatusCounts, err = s.opts.Store.Stats()
	return stats, err
}

// SetOnRecordUpdated registers or clears a callback invoked after a quality
// record is persisted for an IP. Passing nil removes the callback.
func (s *Service) SetOnRecordUpdated(fn func(netip.Addr, store.Record)) {
	s.mu.Lock()
	s.onRecordUpdated = fn
	s.mu.Unlock()
}
