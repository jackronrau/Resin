package main

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Resinat/Resin/internal/ext/ctl"
)

func TestCtlIntegrationPinnedPorts(t *testing.T) {
	envCfg, _, nodes := newPinportTestFixture(t)
	// Preload quality for both fixture egress IPs so startup skips egress traces.
	seedPinportAPIQuality(t, envCfg.StateDir, nodes[0].ip.String(), 87)
	seedPinportAPIQuality(t, envCfg.StateDir, nodes[2].ip.String(), 87)

	app := startExtTestApp(t, envCfg)
	serverErrors := app.startServers()
	waitForPinportAPIServer(t, formatListenAddress(envCfg.ListenAddress, envCfg.ResinPort), serverErrors)
	serverURL := formatListenURL(envCfg.ListenAddress, envCfg.ResinPort)

	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport}
	run := func(token string, wantExit int, args ...string) (string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), pinportTestTimeout)
		defer cancel()
		var stdin, stdout, stderr bytes.Buffer
		argv := append([]string{"--server", serverURL, "--token", token, "port"}, args...)
		exit := ctl.Run(ctx, argv, ctl.Env{
			Stdin: &stdin, Stdout: &stdout, Stderr: &stderr, HTTPClient: client,
		})
		if exit != wantExit {
			t.Fatalf("port %v exited %d, want %d (stdout %q, stderr %q)", args, exit, wantExit, stdout.String(), stderr.String())
		}
		return stdout.String(), stderr.String()
	}

	token := envCfg.AdminToken
	ip := nodes[0].ip.String()
	stdout, _ := run(token, 0, "create", "--ip", ip, "--json")
	created := decodePinportAPIResponse[struct {
		ID   string `json:"id"`
		Port int    `json:"port"`
		IP   string `json:"ip"`
	}](t, []byte(stdout))
	if created.ID == "" || created.IP != ip || created.Port < 4000 || created.Port > 4999 {
		t.Fatalf("port create returned %q, want a binding for %s with a port in 4000–4999", stdout, ip)
	}
	port := strconv.Itoa(created.Port)

	stdout, _ = run(token, 0, "list")
	_, rows, _ := strings.Cut(stdout, "\n")
	row, _, _ := strings.Cut(rows, "\n")
	columns := strings.Fields(row)
	if len(columns) < 4 || columns[0] != created.ID || columns[1] != port || columns[3] != ip {
		t.Fatalf("port list returned %q, want a row for binding %s on port %s with IP %s", stdout, created.ID, port, ip)
	}

	stdout, _ = run(token, 0, "show", port)
	if !strings.Contains(stdout, created.ID) || !slices.ContainsFunc(strings.Split(stdout, "\n"), func(row string) bool {
		return slices.Equal(strings.Fields(row), []string{"port", port})
	}) {
		t.Fatalf("port show %s returned %q, want details for binding %s", port, stdout, created.ID)
	}

	run(token, 0, "delete", port, "--yes")
	stdout, _ = run(token, 0, "list")
	_, rows, _ = strings.Cut(stdout, "\n")
	if strings.TrimSpace(rows) != "total: 0" {
		t.Fatalf("port list after delete returned %q, want an empty table with total 0", stdout)
	}

	stdout, stderr := run("wrong-admin-token", 1, "list")
	const tokenHint = "hint: set --token or RESIN_ADMIN_TOKEN to the Resin admin token"
	if stdout != "" || !strings.Contains(stderr, "UNAUTHORIZED") || !strings.Contains(stderr, tokenHint) {
		t.Fatalf("port list with a wrong token returned stdout %q and stderr %q, want UNAUTHORIZED and the token hint on stderr", stdout, stderr)
	}
}
