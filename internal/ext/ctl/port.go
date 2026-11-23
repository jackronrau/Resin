package ctl

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	portPath  = "/api/v1/ext/pinned-ports"
	portUsage = `Usage: resin ctl port list [--status STATUS] [--country COUNTRY] [--label TEXT] [--limit N] [--offset N] [--json]
       resin ctl port create --ip IP [--port N] [--label TEXT] [--force-shared] [--json]
       resin ctl port batch --count N [--country COUNTRY] [--usage USAGE] [--min-score N] [--native] [--label-prefix TEXT] [--json]
       resin ctl port <show|enable|disable> <id|port> [--json]
       resin ctl port delete <id|port> [--yes]
       resin ctl port label <id|port> <text> [--json]
       resin ctl port <recommend|switch|export>`
)

func runPort(cmd commandContext) int {
	if len(cmd.args) == 0 {
		return usageError(cmd.stderr, portUsage, nil)
	}
	switch cmd.args[0] {
	case "list":
		return runPortList(cmd)
	case "create":
		return runPortCreate(cmd)
	case "batch":
		return runPortBatch(cmd)
	case "show", "enable", "disable", "label":
		return runPortBinding(cmd)
	case "delete":
		return runPortDelete(cmd)
	case "recommend":
		return runPortRecommend(cmd)
	case "switch":
		return runPortSwitch(cmd)
	case "export":
		return runPortExport(cmd)
	case "help", "-h", "--help":
		if len(cmd.args) == 1 {
			fmt.Fprintln(cmd.stdout, portUsage)
			return 0
		}
		return usageError(cmd.stderr, portUsage, fmt.Errorf("help takes no arguments"))
	default:
		return usageError(cmd.stderr, portUsage, fmt.Errorf("unknown port command %q", cmd.args[0]))
	}
}

func newPortFlags(cmd commandContext) *flag.FlagSet {
	flags := flag.NewFlagSet(cmd.args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

func parsePortFlags(cmd commandContext, flags *flag.FlagSet, positionalCount int) (exitCode int, done bool) {
	if err := parseInterspersed(flags, cmd.args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(cmd.stdout, portUsage)
			return 0, true
		}
		return usageError(cmd.stderr, portUsage, err), true
	}
	if flags.NArg() != positionalCount {
		err := fmt.Errorf("port %s requires %d positional argument(s)", flags.Name(), positionalCount)
		return usageError(cmd.stderr, portUsage, err), true
	}
	if positionalCount > 0 && flags.Arg(0) == "" {
		return usageError(cmd.stderr, portUsage, fmt.Errorf("id or port is required")), true
	}
	return 0, false
}

func runPortList(cmd commandContext) int {
	flags := newPortFlags(cmd)
	flags.String("status", "", "filter by status")
	flags.String("country", "", "filter by country")
	flags.String("label", "", "filter by label")
	flags.Int("limit", 0, "maximum number of items")
	flags.Int("offset", 0, "number of items to skip")
	asJSON := flags.Bool("json", false, "write raw JSON")
	if code, done := parsePortFlags(cmd, flags, 0); done {
		return code
	}
	query := make(url.Values)
	flags.Visit(func(f *flag.Flag) {
		if f.Name != "json" {
			query.Set(f.Name, f.Value.String())
		}
	})
	return requestPortOutput(cmd, http.MethodGet, portPath, query, nil, *asJSON, writePortPage)
}

func runPortCreate(cmd commandContext) int {
	flags := newPortFlags(cmd)
	ip := flags.String("ip", "", "exit IP to bind")
	port := flags.Int("port", 0, "requested port number")
	label := flags.String("label", "", "binding label")
	forceShared := flags.Bool("force-shared", false, "allow sharing an already pinned IP")
	asJSON := flags.Bool("json", false, "write raw JSON")
	if code, done := parsePortFlags(cmd, flags, 0); done {
		return code
	}
	if *ip == "" {
		return usageError(cmd.stderr, portUsage, fmt.Errorf("--ip is required"))
	}
	body := map[string]any{"ip": *ip, "label": *label, "force_shared": *forceShared}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "port" {
			body["port"] = *port
		}
	})
	return requestPortOutput(cmd, http.MethodPost, portPath, nil, body, *asJSON, writePortItem)
}

func runPortBatch(cmd commandContext) int {
	flags := newPortFlags(cmd)
	flags.Int("count", 0, "number of bindings to create")
	flags.String("country", "", "filter by country")
	flags.String("usage", "", "filter by usage")
	flags.Int("min-score", 0, "minimum quality score")
	flags.Bool("native", false, "filter for native IPs")
	flags.String("label-prefix", "", "prefix for generated labels")
	asJSON := flags.Bool("json", false, "write raw JSON")
	if code, done := parsePortFlags(cmd, flags, 0); done {
		return code
	}
	body := make(map[string]any)
	flags.Visit(func(f *flag.Flag) {
		if f.Name != "json" {
			body[strings.ReplaceAll(f.Name, "-", "_")] = f.Value.(flag.Getter).Get()
		}
	})
	if _, ok := body["count"]; !ok {
		return usageError(cmd.stderr, portUsage, fmt.Errorf("--count is required"))
	}
	return requestPortOutput(cmd, http.MethodPost, portPath+"/batch", nil, body, *asJSON, writePortPage)
}

func runPortBinding(cmd commandContext) int {
	flags := newPortFlags(cmd)
	asJSON := flags.Bool("json", false, "write raw JSON")
	positionalCount := 1
	if flags.Name() == "label" {
		positionalCount = 2
	}
	if code, done := parsePortFlags(cmd, flags, positionalCount); done {
		return code
	}
	port, err := cmd.client.resolvePort(flags.Arg(0))
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	method, render := http.MethodPatch, writePortItem
	var body any
	switch flags.Name() {
	case "show":
		method, render = http.MethodGet, writePortDetail
	case "enable", "disable":
		body = map[string]any{"enabled": flags.Name() == "enable"}
	case "label":
		body = map[string]any{"label": flags.Arg(1)}
	}
	return requestPortOutput(cmd, method, portItemPath(port.ID), nil, body, *asJSON, render)
}

func runPortDelete(cmd commandContext) int {
	flags := newPortFlags(cmd)
	yes := flags.Bool("yes", false, "skip confirmation")
	if code, done := parsePortFlags(cmd, flags, 1); done {
		return code
	}
	port, err := cmd.client.resolvePort(flags.Arg(0))
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	path := portItemPath(port.ID)
	if !*yes {
		if port.Port == 0 {
			_, _, body, err := cmd.client.Do(http.MethodGet, path, nil, nil)
			if err != nil {
				return reportError(cmd.stderr, err)
			}
			if err := json.Unmarshal(body, &port); err != nil {
				return reportError(cmd.stderr, fmt.Errorf("decode pinned port: %w", err))
			}
		}
		if _, err := fmt.Fprintf(cmd.stderr, "Delete pinned port %d (%s)? [y/N]\n", port.Port, port.ID); err != nil {
			return reportError(cmd.stderr, err)
		}
		if cmd.stdin == nil {
			return 1
		}
		answer, err := bufio.NewReader(cmd.stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return reportError(cmd.stderr, err)
		}
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "y", "yes":
		default:
			return 1
		}
	}
	status, _, _, err := cmd.client.Do(http.MethodDelete, path, nil, nil)
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	if status != http.StatusNoContent {
		return reportError(cmd.stderr, fmt.Errorf("unexpected delete response status: %d", status))
	}
	if _, err := fmt.Fprintf(cmd.stdout, "deleted %s\n", port.ID); err != nil {
		return reportError(cmd.stderr, err)
	}
	return 0
}

type portReference struct {
	ID   string `json:"id"`
	Port int    `json:"port"`
}

func (c *Client) resolvePort(arg string) (portReference, error) {
	if arg == "" || strings.Trim(arg, "0123456789") != "" {
		return portReference{ID: arg}, nil
	}
	_, _, body, err := c.Do(http.MethodGet, portPath, url.Values{"limit": {"100000"}}, nil)
	if err != nil {
		return portReference{}, err
	}
	var page struct {
		Items []portReference `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return portReference{}, fmt.Errorf("decode pinned ports: %w", err)
	}
	if number, err := strconv.Atoi(arg); err == nil {
		for _, port := range page.Items {
			if port.Port == number {
				return port, nil
			}
		}
	}
	return portReference{}, &APIError{
		Status: http.StatusNotFound, Code: "NOT_FOUND", Message: fmt.Sprintf("no pinned port %s", arg),
	}
}

func portItemPath(id string) string {
	if id == "." || id == ".." {
		return portPath + "/" + strings.ReplaceAll(id, ".", "%2E")
	}
	return portPath + "/" + url.PathEscape(id)
}

func requestPortOutput(cmd commandContext, method, path string, query url.Values, payload any,
	asJSON bool, render func(io.Writer, []byte) error,
) int {
	_, _, body, err := cmd.client.Do(method, path, query, payload)
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	if asJSON {
		err = writeRawJSON(cmd.stdout, body)
	} else {
		err = render(cmd.stdout, body)
	}
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	return 0
}
