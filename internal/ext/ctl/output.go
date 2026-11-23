package ctl

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"
)

func writeTable(w io.Writer, rows [][]string) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		if _, err := fmt.Fprintln(table, strings.Join(row, "\t")); err != nil {
			return err
		}
	}
	return table.Flush()
}

func formatValue(value any) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprint(value)
}

func formatTimestamp(ns int64) string {
	return time.Unix(0, ns).UTC().Format(time.RFC3339)
}

func writeRawJSON(w io.Writer, body []byte) error {
	_, err := w.Write(body)
	return err
}

func reportError(w io.Writer, err error) int {
	fmt.Fprintf(w, "error: %v\n", err)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		fmt.Fprintln(w, "hint: set --token or RESIN_ADMIN_TOKEN to the Resin admin token")
	}
	return 1
}

func usageError(w io.Writer, usage string, err error) int {
	if err != nil {
		fmt.Fprintf(w, "error: %v\n", err)
	}
	fmt.Fprintln(w, usage)
	return 2
}
