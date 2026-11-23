package ctl

import (
	"net/http"
	"strings"
	"testing"
)

func TestCtlHelpListing(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		t.Run(arg, func(t *testing.T) {
			help := requireCtlHelp(t, arg)
			for _, command := range []string{
				"ip list", "ip show", "ip recheck", "ip stats",
				"port list", "port create", "port batch", "port show", "port delete", "port enable",
				"port disable", "port label", "port recommend", "port switch", "port export",
				"config get", "config set",
			} {
				if !strings.Contains(help, "\n  "+command+" ") {
					t.Errorf("help missing command %q\n%s", command, help)
				}
			}
		})
	}
}

func TestCtlHelpGroups(t *testing.T) {
	for _, tc := range []struct {
		group    string
		commands []string
		flags    []string
	}{
		{"ip", []string{"list", "show", "recheck", "stats"}, []string{
			"--min-score", "--max-score", "--usage", "--native", "--non-native", "--country", "--asn",
			"--status", "--sort", "--order", "--limit", "--offset", "--json",
		}},
		{"port", []string{"list", "create", "batch", "show", "delete", "enable", "disable", "label", "recommend", "switch", "export"}, []string{
			"--status", "--country", "--label", "--limit", "--offset", "--json", "--ip", "--port", "--force-shared",
			"--count", "--usage", "--min-score", "--native", "--label-prefix", "--yes", "--to", "--format",
			"--ids", "--output", "--show-countries",
		}},
		{"config", []string{"get", "set"}, []string{"--json"}},
	} {
		t.Run(tc.group, func(t *testing.T) {
			help := requireCtlHelp(t, tc.group, "--help")
			for _, subcommand := range tc.commands {
				command := "resin ctl " + tc.group + " " + subcommand
				if !strings.Contains(help, command+" ") {
					t.Errorf("help missing command %q\n%s", command, help)
				}
			}
			for _, flag := range tc.flags {
				if !strings.Contains(help, flag) {
					t.Errorf("help missing flag %q\n%s", flag, help)
				}
			}
		})
	}
}

func TestCtlNoArgsExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"unknown group", []string{"unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exit, stdout, stderr := runCommand(ctlHelpEnv(t), tc.args...)
			if exit != 2 || stdout != "" || !strings.Contains(stderr, "Usage: resin ctl") {
				t.Errorf("exit = %d, stdout = %q, stderr = %q, want exit 2 and usage on stderr", exit, stdout, stderr)
			}
		})
	}
}

func requireCtlHelp(t *testing.T, args ...string) string {
	t.Helper()
	exit, stdout, stderr := runCommand(ctlHelpEnv(t), args...)
	if exit != 0 || !strings.HasPrefix(stdout, "Usage: resin ctl") || stderr != "" {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q, want exit 0 and help on stdout", exit, stdout, stderr)
	}
	return stdout
}

func ctlHelpEnv(t *testing.T) Env {
	t.Helper()
	return Env{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		return nil, nil
	})}}
}
