package ctl

import (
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
	ipQualityPath = "/api/v1/ext/ip-quality"
	ipUsage       = "Usage: resin ctl ip list [--min-score N] [--max-score N] [--usage LIST] [--native|--non-native]\n" +
		"                         [--country CODE] [--asn N] [--status STATUS] [--sort FIELD] [--order ORDER]\n" +
		"                         [--limit N] [--offset N] [--json]\n" +
		"       resin ctl ip show <ip> [--json]\n" +
		"       resin ctl ip recheck <ip> [--json]\n" +
		"       resin ctl ip stats [--json]"
)

var ipListParams = map[string]string{
	"min-score": "min_score",
	"max-score": "max_score",
	"usage":     "usage",
	"country":   "country",
	"asn":       "asn",
	"status":    "status",
	"sort":      "sort_by",
	"order":     "sort_order",
	"limit":     "limit",
	"offset":    "offset",
}

func runIP(cmd commandContext) int {
	if len(cmd.args) == 0 {
		return usageError(cmd.stderr, ipUsage, nil)
	}
	subcommand := cmd.args[0]
	switch subcommand {
	case "help", "-h", "--help":
		if len(cmd.args) == 1 {
			fmt.Fprintln(cmd.stdout, ipUsage)
			return 0
		}
		return usageError(cmd.stderr, ipUsage, fmt.Errorf("help takes no arguments"))
	case "list", "show", "recheck", "stats":
	default:
		return usageError(cmd.stderr, ipUsage, fmt.Errorf("unknown ip command %q", subcommand))
	}

	flags := flag.NewFlagSet(subcommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "write raw JSON")
	if subcommand == "list" {
		for name := range ipListParams {
			flags.String(name, "", "")
		}
		flags.Bool("native", false, "filter for native IPs")
		flags.Bool("non-native", false, "filter for non-native IPs")
	}
	if err := parseInterspersed(flags, cmd.args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(cmd.stdout, ipUsage)
			return 0
		}
		return usageError(cmd.stderr, ipUsage, err)
	}

	var ip string
	path, method := ipQualityPath, http.MethodGet
	var query url.Values
	var writeOutput func(io.Writer, []byte) error
	switch subcommand {
	case "list", "stats":
		if flags.NArg() != 0 {
			return usageError(cmd.stderr, ipUsage, fmt.Errorf("ip %s takes no arguments", subcommand))
		}
		if subcommand == "list" {
			var err error
			query, err = ipListQuery(flags)
			if err != nil {
				return usageError(cmd.stderr, ipUsage, err)
			}
			writeOutput = writeIPList
		} else {
			path += "/stats"
			writeOutput = writeIPStats
		}
	case "show", "recheck":
		if flags.NArg() != 1 || flags.Arg(0) == "" {
			return usageError(cmd.stderr, ipUsage, fmt.Errorf("ip %s requires one IP argument", subcommand))
		}
		ip = flags.Arg(0)
		segment := url.PathEscape(ip)
		// Escape dot segments so the server's router passes them to IP validation.
		if segment == "." || segment == ".." {
			segment = strings.ReplaceAll(segment, ".", "%2E")
		}
		path += "/" + segment
		if subcommand == "show" {
			writeOutput = writeIPShow
		} else {
			method = http.MethodPost
			path += "/actions/recheck"
		}
	}

	status, _, body, err := cmd.client.Do(method, path, query, nil)
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	switch {
	case subcommand == "recheck":
		if status != http.StatusAccepted {
			return reportError(cmd.stderr, fmt.Errorf("unexpected HTTP status %d for recheck", status))
		}
		if !*asJSON {
			_, err = fmt.Fprintf(cmd.stdout, "recheck queued for %s\n", ip)
		}
	case *asJSON:
		err = writeRawJSON(cmd.stdout, body)
	default:
		err = writeOutput(cmd.stdout, body)
	}
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	return 0
}

func ipListQuery(flags *flag.FlagSet) (url.Values, error) {
	query := make(url.Values)
	var native, nonNative bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "native":
			native = true
			query.Set("native", f.Value.String())
		case "non-native":
			nonNative = true
			query.Set("native", strconv.FormatBool(!f.Value.(flag.Getter).Get().(bool)))
		default:
			if param, ok := ipListParams[f.Name]; ok {
				query.Set(param, f.Value.String())
			}
		}
	})
	if native && nonNative {
		return nil, fmt.Errorf("--native and --non-native cannot be used together")
	}
	return query, nil
}
