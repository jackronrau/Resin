package ctl

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
)

const portExportUsage = `Usage: resin ctl port export [--format F] [--ids a,b] [--output FILE] [--show-countries]
       --format defaults to bitbrowser.
       --ids accepts comma-separated pinned port IDs only.`

func runPortExport(cmd commandContext) int {
	flags := newPortFlags(cmd)
	format := flags.String("format", "bitbrowser", "export format")
	flags.String("ids", "", "comma-separated pinned port IDs")
	output := flags.String("output", "", "write export to a file")
	showCountries := flags.Bool("show-countries", false, "show export countries on stderr")
	if code, done := parsePortActionFlags(cmd, flags, 0, portExportUsage); done {
		return code
	}

	query := url.Values{"format": {*format}}
	var outputSet bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "ids":
			query.Set("ids", f.Value.String())
		case "output":
			outputSet = true
		}
	})
	if outputSet && *output == "" {
		return usageError(cmd.stderr, portExportUsage, errors.New("--output requires a file path"))
	}
	_, headers, body, err := cmd.client.Do(http.MethodGet, portPath+"/export", query, nil)
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	if outputSet {
		err = writePortExportFile(*output, body)
	} else {
		_, err = cmd.stdout.Write(body)
	}
	if err != nil {
		return reportError(cmd.stderr, err)
	}
	if *showCountries {
		if _, err := fmt.Fprintf(cmd.stderr, "countries: %s\n", headers.Get("X-Resin-Export-Countries")); err != nil {
			return reportError(cmd.stderr, err)
		}
	}
	return 0
}

func writePortExportFile(path string, body []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = file.Chmod(0o600)
	if err == nil {
		_, err = file.Write(body)
	}
	return errors.Join(err, file.Close())
}
