package ctl

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

const (
	portRecommendUsage = "Usage: resin ctl port recommend <id|port> [--force-shared] [--limit N] [--json]"
	portSwitchUsage    = "Usage: resin ctl port switch <id|port> --to <ip> [--json]"
)

func runPortRecommend(cmd commandContext) int {
	flags := newPortFlags(cmd)
	forceShared := flags.Bool("force-shared", false, "include shared IPs")
	flags.Int("limit", 0, "maximum number of recommendations")
	asJSON := flags.Bool("json", false, "write raw JSON")
	if code, done := parsePortActionFlags(cmd, flags, 1, portRecommendUsage); done {
		return code
	}

	query := make(url.Values)
	if *forceShared {
		query.Set("force_shared", "true")
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "limit" {
			query.Set("limit", f.Value.String())
		}
	})
	port, err := cmd.client.resolvePort(flags.Arg(0))
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	path := portItemPath(port.ID) + "/recommendations"
	return requestPortOutput(cmd, http.MethodGet, path, query, nil, *asJSON, writePortRecommendations)
}

func runPortSwitch(cmd commandContext) int {
	flags := newPortFlags(cmd)
	to := flags.String("to", "", "target IP")
	asJSON := flags.Bool("json", false, "write raw JSON")
	if code, done := parsePortActionFlags(cmd, flags, 1, portSwitchUsage); done {
		return code
	}
	if *to == "" {
		return usageError(cmd.stderr, portSwitchUsage, errors.New("--to is required"))
	}

	port, err := cmd.client.resolvePort(flags.Arg(0))
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	path := portItemPath(port.ID) + "/actions/switch"
	payload := map[string]string{"to_ip": *to}
	return requestPortOutput(cmd, http.MethodPost, path, nil, payload, *asJSON, writePortSwitch)
}

func parsePortActionFlags(cmd commandContext, flags *flag.FlagSet, positionalCount int, usage string) (int, bool) {
	if err := parseInterspersed(flags, cmd.args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(cmd.stdout, usage)
			return 0, true
		}
		return usageError(cmd.stderr, usage, err), true
	}
	if flags.NArg() != positionalCount {
		err := fmt.Errorf("port %s requires %d positional argument(s)", flags.Name(), positionalCount)
		return usageError(cmd.stderr, usage, err), true
	}
	if positionalCount > 0 && flags.Arg(0) == "" {
		return usageError(cmd.stderr, usage, errors.New("id or port is required")), true
	}
	return 0, false
}

type portRecommendation struct {
	IP           string       `json:"ip"`
	Country      string       `json:"country"`
	HealthyNodes int          `json:"healthy_nodes"`
	Occupied     bool         `json:"occupied"`
	SameCountry  bool         `json:"same_country"`
	SameUsage    bool         `json:"same_usage"`
	Quality      *portQuality `json:"quality"`
}

func writePortRecommendations(w io.Writer, body []byte) error {
	var response struct {
		Items []portRecommendation `json:"items"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return fmt.Errorf("decode port recommendations: %w", err)
	}
	if len(response.Items) == 0 {
		_, err := fmt.Fprintln(w, "no recommendations")
		return err
	}

	rows := make([][]string, 0, len(response.Items)+1)
	rows = append(rows, []string{"IP", "COUNTRY", "SCORE", "USAGE", "NATIVE", "HEALTHY", "OCCUPIED", "SAME_COUNTRY", "SAME_USAGE"})
	for _, item := range response.Items {
		score, usage, native := item.Quality.values()
		rows = append(rows, []string{
			item.IP, item.Country, score, usage, native, formatValue(item.HealthyNodes),
			formatValue(item.Occupied), formatValue(item.SameCountry), formatValue(item.SameUsage),
		})
	}
	return writeTable(w, rows)
}

func writePortSwitch(w io.Writer, body []byte) error {
	if err := writePortDetail(w, body); err != nil {
		return err
	}
	_, err := fmt.Fprintln(w, "Port number is unchanged.")
	return err
}
