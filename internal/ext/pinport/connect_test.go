package pinport_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/pinporttest"
)

const target = "example.test:443"

var (
	firstNode  = pinport.Node{Hash: "first", EgressIP: boundIP, RoutingVersion: 7}
	secondNode = pinport.Node{Hash: "second", EgressIP: boundIP, RoutingVersion: 8}
	dialFailed = errors.New("dial failed")
)

func newConnector(binding pinport.Binding, nodes pinport.NodeSource, behaviors map[string]pinporttest.DialBehavior) (*pinport.Connector, *pinporttest.FakeDialer, *pinporttest.FakeFeedback) {
	snapshot := new(pinport.Snapshot)
	snapshot.Put(binding)
	dialer := pinporttest.NewFakeDialer(behaviors)
	feedback := new(pinporttest.FakeFeedback)
	return &pinport.Connector{Snapshot: snapshot, Nodes: nodes, Dialer: dialer, Feedback: feedback}, dialer, feedback
}

func TestConnectPrefersPreferredNode(t *testing.T) {
	binding := testBinding()
	binding.PreferredNodeHash = secondNode.Hash
	upstream := pinporttest.NewFakeUpstream(t, secondNode)
	nodes := pinporttest.NewFakeNodeSource(firstNode, secondNode)
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		secondNode.Hash: {Address: upstream.Address},
	})
	connector.OnPreferred = func(int, string, uint64, string) {
		t.Error("selected node was already preferred")
	}

	requireConnected(t, connect(t.Context(), connector, binding.Port), secondNode)
	requireAttempts(t, dialer, secondNode)
	requireReports(t, feedback, report(secondNode, nil))
}

func TestConnectFallsBackToSameIPNode(t *testing.T) {
	binding := testBinding()
	binding.PreferredNodeHash = secondNode.Hash
	third := pinport.Node{Hash: "third", EgressIP: boundIP}
	unbound := pinport.Node{Hash: "unbound", EgressIP: otherIP}
	upstream := pinporttest.NewFakeUpstream(t, third)
	nodes := pinporttest.NewFakeNodeSource(firstNode, unbound, third, secondNode)
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		secondNode.Hash: {Err: dialFailed},
		firstNode.Hash:  {Err: dialFailed},
		third.Hash:      {Address: upstream.Address},
	})

	requireConnected(t, connect(t.Context(), connector, binding.Port), third)
	requireAttempts(t, dialer, secondNode, firstNode, third)
	requireReports(t, feedback, report(secondNode, dialFailed), report(firstNode, dialFailed), report(third, nil))
}

func TestConnectSkipsNodeWhoseIPChangedBeforeDial(t *testing.T) {
	binding := testBinding()
	upstream := pinporttest.NewFakeUpstream(t, secondNode)
	nodes := pinporttest.NewFakeNodeSource(firstNode, secondNode)
	nodes.AfterCandidates = func() { nodes.SetEgressIP(firstNode.Hash, otherIP) }
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		secondNode.Hash: {Address: upstream.Address},
	})

	requireConnected(t, connect(t.Context(), connector, binding.Port), secondNode)
	if got := dialer.DialCount(firstNode.Hash); got != 0 {
		t.Fatalf("dialed moved node %d times", got)
	}
	requireAttempts(t, dialer, secondNode)
	requireReports(t, feedback, report(secondNode, nil))
}

func TestConnectDropsNodeWhoseIPChangedAfterDial(t *testing.T) {
	for _, changeAtHandoff := range []bool{false, true} {
		name := "during dial"
		if changeAtHandoff {
			name = "during handoff"
		}
		t.Run(name, func(t *testing.T) {
			binding := testBinding()
			firstUpstream := pinporttest.NewFakeUpstream(t, firstNode)
			secondUpstream := pinporttest.NewFakeUpstream(t, secondNode)
			nodes := pinporttest.NewFakeNodeSource(firstNode, secondNode)
			firstBehavior := pinporttest.DialBehavior{Address: firstUpstream.Address}
			if !changeAtHandoff {
				firstBehavior.OnStart = nodes.ChangeIPOnDial(otherIP)
			}
			connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
				firstNode.Hash:  firstBehavior,
				secondNode.Hash: {Address: secondUpstream.Address},
			})
			if changeAtHandoff {
				connector.Hooks.BeforeHandoff = func(int) { nodes.SetEgressIP(firstNode.Hash, otherIP) }
			}

			requireConnected(t, connect(t.Context(), connector, binding.Port), secondNode)
			await(t, firstUpstream.Closed)
			requireAttempts(t, dialer, firstNode, secondNode)
			requireReports(t, feedback, report(secondNode, nil))
		})
	}
}

func TestConnectNoNodesZeroDial(t *testing.T) {
	binding := testBinding()
	nodes := pinporttest.NewFakeNodeSource(pinport.Node{Hash: "unbound", EgressIP: otherIP})
	connector, dialer, feedback := newConnector(binding, nodes, nil)

	requireConnectError(t, connect(t.Context(), connector, binding.Port), pinport.ErrNoNodes)
	if got := dialer.TotalDials(); got != 0 {
		t.Fatalf("dialed %d times without candidates", got)
	}
	requireReports(t, feedback)
}

func TestConnectRechecksBindingBeforeEachDial(t *testing.T) {
	binding := testBinding()
	for _, tc := range []struct {
		name   string
		change func(b *pinport.Binding)
	}{
		{"disabled", func(b *pinport.Binding) { b.Enabled = false }},
		{"switched", func(b *pinport.Binding) { b.IP = otherIP }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes := pinporttest.NewFakeNodeSource(firstNode, secondNode)
			connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
				firstNode.Hash: {Err: dialFailed},
			})
			connector.Feedback = failureHook{FakeFeedback: feedback, afterFailure: func() {
				changed := binding
				tc.change(&changed)
				connector.Snapshot.Put(changed)
			}}

			requireConnectError(t, connect(t.Context(), connector, binding.Port), pinport.ErrBindingUnavailable)
			requireAttempts(t, dialer, firstNode)
			requireReports(t, feedback, report(firstNode, dialFailed))
		})
	}
}

func TestConnectCanceledNotReportedAsFailure(t *testing.T) {
	binding := testBinding()
	nodes := pinporttest.NewFakeNodeSource(firstNode, secondNode)
	behavior, started, _ := gatedDial(pinporttest.DialBehavior{Err: dialFailed})
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		firstNode.Hash: behavior,
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	result := connectAsync(ctx, connector, binding.Port)
	await(t, started)
	cancel()
	requireConnectError(t, await(t, result), context.Canceled)
	requireAttempts(t, dialer, firstNode)
	requireReports(t, feedback)
}

func TestConnectPreferredUpdateCarriesVersion(t *testing.T) {
	binding := testBinding()
	upstream := pinporttest.NewFakeUpstream(t, firstNode)
	nodes := pinporttest.NewFakeNodeSource(firstNode)
	connector, _, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		firstNode.Hash: {Address: upstream.Address},
	})
	binding = requireBinding(t, connector.Snapshot, binding.Port)
	type preferredUpdate struct {
		port    int
		id      string
		version uint64
		hash    string
	}
	var updates []preferredUpdate
	connector.OnPreferred = func(port int, id string, version uint64, hash string) {
		updates = append(updates, preferredUpdate{port, id, version, hash})
	}

	requireConnected(t, connect(t.Context(), connector, binding.Port), firstNode)
	requireReports(t, feedback, report(firstNode, nil))
	want := []preferredUpdate{{binding.Port, binding.ID, binding.Version, firstNode.Hash}}
	if !slices.Equal(updates, want) {
		t.Fatalf("preference updates = %v, want %v", updates, want)
	}

	binding.IP = otherIP
	connector.Snapshot.Put(binding)
	update := updates[0]
	if connector.Snapshot.SetPreferred(update.port, update.id, update.version, update.hash) {
		t.Fatal("preference update was accepted across a switch")
	}
}

func TestConnectFinalBindingCheckBeforeHandoff(t *testing.T) {
	binding := testBinding()
	upstream := pinporttest.NewFakeUpstream(t, firstNode)
	nodes := pinporttest.NewFakeNodeSource(firstNode)
	behavior, started, release := gatedDial(pinporttest.DialBehavior{Address: upstream.Address})
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		firstNode.Hash: behavior,
	})

	result := connectAsync(t.Context(), connector, binding.Port)
	await(t, started)
	binding.Enabled = false
	connector.Snapshot.Replace([]pinport.Binding{binding})
	release()
	requireConnectError(t, await(t, result), pinport.ErrBindingUnavailable)
	await(t, upstream.Closed)
	requireAttempts(t, dialer, firstNode)
	requireReports(t, feedback)
}

func TestConnectFeedbackKeepsAttemptRoutingVersion(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"success", nil},
		{"failure", dialFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding := testBinding()
			nodes := pinporttest.NewFakeNodeSource(firstNode)
			behavior := pinporttest.DialBehavior{Err: tc.err}
			if tc.err == nil {
				behavior.Address = pinporttest.NewFakeUpstream(t, firstNode).Address
			}
			behavior, started, release := gatedDial(behavior)
			connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
				firstNode.Hash: behavior,
			})

			result := connectAsync(t.Context(), connector, binding.Port)
			await(t, started)
			replacement := firstNode
			replacement.RoutingVersion++
			nodes.SetNode(replacement)
			release()
			got := await(t, result)
			if tc.err == nil {
				requireConnected(t, got, firstNode)
			} else {
				requireConnectError(t, got, pinport.ErrNoNodes)
			}
			requireAttempts(t, dialer, firstNode)
			requireReports(t, feedback, report(firstNode, tc.err))
		})
	}
}

func TestConnectSwitchBeforeHandoffClosesConn(t *testing.T) {
	binding := testBinding()
	upstream := pinporttest.NewFakeUpstream(t, firstNode)
	nodes := pinporttest.NewFakeNodeSource(firstNode)
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		firstNode.Hash: {Address: upstream.Address},
	})
	connector.OnPreferred = func(int, string, uint64, string) {
		t.Error("preference update ran for a rejected handoff")
	}
	connector.Hooks.BeforeHandoff = func(port int) {
		if port != binding.Port {
			t.Errorf("handoff port = %d, want %d", port, binding.Port)
		}
		binding.IP = otherIP
		if err := connector.Snapshot.Publish(func(pub pinport.Publisher) error {
			pub.Put(binding)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	requireConnectError(t, connect(t.Context(), connector, binding.Port), pinport.ErrBindingUnavailable)
	await(t, upstream.Closed)
	requireAttempts(t, dialer, firstNode)
	requireReports(t, feedback)
}

func TestConnectFailedDialAcrossSwitchNotReported(t *testing.T) {
	binding := testBinding()
	nodes := pinporttest.NewFakeNodeSource(firstNode, secondNode)
	behavior, started, release := gatedDial(pinporttest.DialBehavior{Err: dialFailed})
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		firstNode.Hash: behavior,
	})

	result := connectAsync(t.Context(), connector, binding.Port)
	await(t, started)
	binding.IP = otherIP
	connector.Snapshot.Put(binding)
	release()
	requireConnectError(t, await(t, result), pinport.ErrBindingUnavailable)
	requireAttempts(t, dialer, firstNode)
	requireReports(t, feedback)
}

func TestConnectFailedDialAcrossIPChangeNotReported(t *testing.T) {
	binding := testBinding()
	upstream := pinporttest.NewFakeUpstream(t, secondNode)
	nodes := pinporttest.NewFakeNodeSource(firstNode, secondNode)
	behavior, started, release := gatedDial(pinporttest.DialBehavior{Err: dialFailed})
	connector, dialer, feedback := newConnector(binding, nodes, map[string]pinporttest.DialBehavior{
		firstNode.Hash:  behavior,
		secondNode.Hash: {Address: upstream.Address},
	})

	result := connectAsync(t.Context(), connector, binding.Port)
	await(t, started)
	nodes.SetEgressIP(firstNode.Hash, otherIP)
	release()
	requireConnected(t, await(t, result), secondNode)
	requireAttempts(t, dialer, firstNode, secondNode)
	requireReports(t, feedback, report(secondNode, nil))
}

type failureHook struct {
	*pinporttest.FakeFeedback
	afterFailure func()
}

func (f failureHook) ReportFailure(node pinport.Node, target string, err error) {
	f.FakeFeedback.ReportFailure(node, target, err)
	f.afterFailure()
}

func gatedDial(behavior pinporttest.DialBehavior) (pinporttest.DialBehavior, <-chan pinport.Node, func()) {
	started := make(chan pinport.Node)
	gate := make(chan struct{})
	behavior.Started = started
	behavior.Gate = gate
	return behavior, started, func() { close(gate) }
}

type connectResult struct {
	conn net.Conn
	node pinport.Node
	err  error
}

func connect(ctx context.Context, connector *pinport.Connector, port int) connectResult {
	conn, node, err := connector.Connect(ctx, port, "tcp", target)
	return connectResult{conn, node, err}
}

func connectAsync(ctx context.Context, connector *pinport.Connector, port int) <-chan connectResult {
	result := make(chan connectResult, 1)
	go func() { result <- connect(ctx, connector, port) }()
	return result
}

func requireConnected(t *testing.T, result connectResult, want pinport.Node) {
	t.Helper()
	if result.conn != nil {
		defer result.conn.Close()
	}
	if result.err != nil || result.conn == nil {
		t.Fatalf("Connect returned conn=%v, err=%v", result.conn, result.err)
	}
	if result.node != want {
		t.Fatalf("connected node = %+v, want %+v", result.node, want)
	}
	if err := result.conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(result.conn).ReadString('\n')
	if expected := want.Hash + " " + want.EgressIP.String() + "\n"; err != nil || line != expected {
		t.Fatalf("upstream wrote %q, err=%v, want %q", line, err, expected)
	}
}

func requireConnectError(t *testing.T, result connectResult, want error) {
	t.Helper()
	if result.conn != nil {
		defer result.conn.Close()
	}
	if result.conn != nil || !errors.Is(result.err, want) {
		t.Fatalf("Connect returned conn=%v, err=%v, want %v", result.conn, result.err, want)
	}
}

func requireAttempts(t *testing.T, dialer *pinporttest.FakeDialer, want ...pinport.Node) {
	t.Helper()
	if got := dialer.Attempts(); !slices.Equal(got, want) {
		t.Fatalf("dial attempts = %+v, want %+v", got, want)
	}
}

func report(node pinport.Node, err error) pinporttest.Report {
	return pinporttest.Report{Node: node, Target: target, Err: err}
}

func requireReports(t *testing.T, feedback *pinporttest.FakeFeedback, want ...pinporttest.Report) {
	t.Helper()
	if got := feedback.Reports(); !slices.Equal(got, want) {
		t.Fatalf("feedback = %+v, want %+v", got, want)
	}
}
