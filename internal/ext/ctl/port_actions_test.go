package ctl

import (
	"net/http"
	"strings"
	"testing"
)

var testPortLookup = portExchange{
	method: http.MethodGet, path: testPortPath, query: "limit=100000", status: http.StatusOK,
	response: `{"items":[{"id":"other","port":4011},{"id":"binding-1","port":4012}]}`,
}

func TestCtlPortRecommend(t *testing.T) {
	const response = `{
  "items": [
    {"ip":"192.0.2.21","country":"us","healthy_nodes":2,"occupied":false,"same_country":true,"same_usage":true,
     "quality":{"score":87,"usage":"residential","native":false}},
    {"ip":"192.0.2.22","country":"ca","healthy_nodes":1,"occupied":true,"same_country":false,"same_usage":false,
     "quality":null}
  ]
}
`
	exchange := portExchange{
		method: http.MethodGet, path: testPortItem + "/recommendations", status: http.StatusOK, response: response,
	}
	checkPortOutputModes(t, []string{"recommend", "binding-1"}, exchange, []string{
		"IP COUNTRY SCORE USAGE NATIVE HEALTHY OCCUPIED SAME_COUNTRY SAME_USAGE",
		"192.0.2.21 us 87 residential false 2 false true true",
		"192.0.2.22 ca - - - 1 true false false",
	})
	t.Run("flags and numeric port", func(t *testing.T) {
		filtered := exchange
		filtered.query = "force_shared=true&limit=5"
		status, stdout, stderr := runPortTest(t, nil, []string{
			"recommend", "--force-shared", "4012", "--limit", "5", "--json",
		}, testPortLookup, filtered)
		requirePortResult(t, status, stdout, stderr, 0, response, "")
	})
	t.Run("empty", func(t *testing.T) {
		empty := exchange
		empty.response = `{"items":[]}`
		status, stdout, stderr := runPortTest(t, nil, []string{"recommend", "binding-1"}, empty)
		requirePortResult(t, status, stdout, stderr, 0, "no recommendations\n", "")
	})
}

func TestCtlPortSwitch(t *testing.T) {
	exchange := portExchange{
		method: http.MethodPost, path: testPortItem + "/actions/switch", status: http.StatusOK,
		body: `{"to_ip":"192.0.2.12"}`, response: testPortBody,
	}
	t.Run("table", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, []string{"switch", "binding-1", "--to", "192.0.2.12"}, exchange)
		if status != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", status, stderr)
		}
		detail := strings.Join(strings.Fields(stdout), " ")
		for _, field := range []string{"FIELD VALUE", "id binding-1", "port 4012", "ip 192.0.2.12", "switch_history FROM_IP TO_IP AT_NS"} {
			if !strings.Contains(detail, field) {
				t.Errorf("switch detail missing %q in %q", field, stdout)
			}
		}
		if !strings.HasSuffix(stdout, "\nPort number is unchanged.\n") {
			t.Errorf("switch detail missing port notice in %q", stdout)
		}
	})
	t.Run("json and numeric port", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, []string{
			"switch", "--to", "192.0.2.12", "4012", "--json",
		}, testPortLookup, exchange)
		requirePortResult(t, status, stdout, stderr, 0, testPortBody, "")
	})
	t.Run("missing target", func(t *testing.T) {
		status, stdout, stderr := runPortTest(t, nil, []string{"switch", "4012"})
		requirePortResult(t, status, stdout, stderr, 2, "",
			"error: --to is required\nUsage: resin ctl port switch <id|port> --to <ip> [--json]\n")
	})
}
