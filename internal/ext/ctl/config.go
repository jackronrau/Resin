package ctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

const (
	configPath  = "/api/v1/ext/config"
	configUsage = "Usage: resin ctl config get [key] [--json]\n       resin ctl config set key=value [key=value ...] [--json]"
)

func runConfig(cmd commandContext) int {
	if len(cmd.args) == 0 {
		return usageError(cmd.stderr, configUsage, nil)
	}
	subcommand := cmd.args[0]
	switch subcommand {
	case "help", "-h", "--help":
		if len(cmd.args) == 1 {
			fmt.Fprintln(cmd.stdout, configUsage)
			return 0
		}
		return usageError(cmd.stderr, configUsage, fmt.Errorf("help takes no arguments"))
	case "get", "set":
	default:
		return usageError(cmd.stderr, configUsage, fmt.Errorf("unknown config command %q", subcommand))
	}

	flags := flag.NewFlagSet(subcommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	asJSON := flags.Bool("json", false, "write raw JSON")
	if err := parseInterspersed(flags, cmd.args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(cmd.stdout, configUsage)
			return 0
		}
		return usageError(cmd.stderr, configUsage, err)
	}

	method := http.MethodGet
	var patch any
	if subcommand == "set" {
		var err error
		patch, err = configPatch(flags.Args())
		if err != nil {
			return usageError(cmd.stderr, configUsage, err)
		}
		method = http.MethodPatch
	} else if flags.NArg() > 1 {
		return usageError(cmd.stderr, configUsage, fmt.Errorf("config get accepts at most one key"))
	}

	_, _, body, err := cmd.client.Do(method, configPath, nil, patch)
	if err != nil {
		return reportError(cmd.stderr, err)
	}

	if method == http.MethodGet && flags.NArg() == 1 {
		err = writeConfigKey(cmd.stdout, body, flags.Arg(0), *asJSON)
	} else if *asJSON {
		err = writeRawJSON(cmd.stdout, body)
	} else {
		err = writeConfigTable(cmd.stdout, body)
	}
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	return 0
}

func configPatch(pairs []string) (map[string]any, error) {
	if len(pairs) == 0 {
		return nil, fmt.Errorf("config set requires at least one key=value pair")
	}
	patch := make(map[string]any)
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			return nil, fmt.Errorf("expected key=value, got %q", pair)
		}
		path := strings.Split(key, ".")
		if slices.Contains(path, "") {
			return nil, fmt.Errorf("invalid config key %q", key)
		}
		object := patch
		for _, segment := range path[:len(path)-1] {
			if _, exists := object[segment]; !exists {
				object[segment] = make(map[string]any)
			}
			child, ok := object[segment].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("config key %q conflicts with a non-object value", key)
			}
			object = child
		}
		object[path[len(path)-1]] = parseConfigValue(value)
	}
	return patch, nil
}

func parseConfigValue(s string) any {
	if json.Valid([]byte(s)) {
		decoder := json.NewDecoder(strings.NewReader(s))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err == nil {
			return value
		}
	}
	return s
}

func writeConfigKey(w io.Writer, body []byte, key string, asJSON bool) error {
	object, err := decodeConfig(body)
	if err != nil {
		return err
	}
	path := strings.Split(key, ".")
	for _, segment := range path[:len(path)-1] {
		object, err = decodeConfig(object[segment])
		if err != nil {
			return fmt.Errorf("unknown config key %q", key)
		}
	}
	value, ok := object[path[len(path)-1]]
	if !ok {
		return fmt.Errorf("unknown config key %q", key)
	}
	if asJSON {
		return writeRawJSON(w, value)
	}
	_, err = fmt.Fprintln(w, formatConfigValue(value))
	return err
}

func writeConfigTable(w io.Writer, body []byte) error {
	object, err := decodeConfig(body)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	rows := make([][]string, 0, len(keys)+1)
	rows = append(rows, []string{"KEY", "VALUE"})
	for _, key := range keys {
		rows = append(rows, []string{key, formatConfigValue(object[key])})
	}
	return writeTable(w, rows)
}

func decodeConfig(body []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}
	if object == nil {
		return nil, fmt.Errorf("expected a config object")
	}
	return object, nil
}

func formatConfigValue(value json.RawMessage) string {
	switch value[0] {
	case 'n':
		return formatValue(nil)
	case '"':
		var s string
		if err := json.Unmarshal(value, &s); err == nil && !strings.ContainsAny(s, "\t\n\v\f\r") {
			return s
		}
	case '{', '[':
		var compact bytes.Buffer
		if err := json.Compact(&compact, value); err == nil {
			return compact.String()
		}
	}
	return string(value)
}
