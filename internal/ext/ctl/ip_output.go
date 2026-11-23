package ctl

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

type ipSummary struct {
	IP            string  `json:"ip"`
	Status        string  `json:"status"`
	Score         *int    `json:"score"`
	Usage         *string `json:"usage"`
	UsageDisputed bool    `json:"usage_disputed"`
	IsNative      *bool   `json:"is_native"`
	Country       *string `json:"country"`
	ASN           *int    `json:"asn"`
	ASOrg         *string `json:"as_org"`
	BlacklistHits *int    `json:"blacklist_hits"`
	SourceCount   int     `json:"source_count"`
	CheckedAtNS   int64   `json:"checked_at_ns"`
	UpdatedAtNS   int64   `json:"updated_at_ns"`
}

var ipListColumns = []string{
	"ip", "status", "score", "usage", "is_native", "country", "asn", "as_org",
	"blacklist_hits", "source_count", "checked_at_ns",
}

func (s ipSummary) listRow(markDisputed bool) []string {
	usage := formatIPValue(s.Usage)
	if markDisputed && s.UsageDisputed {
		usage += "*"
	}
	return []string{
		s.IP, s.Status, formatIPValue(s.Score), usage, formatIPValue(s.IsNative),
		formatIPValue(s.Country), formatIPValue(s.ASN), formatIPValue(s.ASOrg),
		formatIPValue(s.BlacklistHits), formatValue(s.SourceCount), formatValue(s.CheckedAtNS),
	}
}

func formatIPValue[T any](value *T) string {
	if value == nil {
		return formatValue(nil)
	}
	return formatValue(*value)
}

func writeIPList(w io.Writer, body []byte) error {
	var page struct {
		Items []ipSummary `json:"items"`
		Total int         `json:"total"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return fmt.Errorf("decode IP list: %w", err)
	}
	rows := [][]string{ipListColumns}
	for _, summary := range page.Items {
		rows = append(rows, summary.listRow(true))
	}
	if err := writeTable(w, rows); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "total: %d\n", page.Total)
	return err
}

func writeIPShow(w io.Writer, body []byte) error {
	var detail struct {
		ipSummary
		RiskScores []store.RiskScore `json:"risk_scores"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		return fmt.Errorf("decode IP details: %w", err)
	}
	rows := [][]string{{"field", "value"}}
	for i, value := range detail.listRow(false) {
		rows = append(rows, []string{ipListColumns[i], value})
	}
	rows = append(rows,
		[]string{"usage_disputed", formatValue(detail.UsageDisputed)},
		[]string{"updated_at_ns", formatValue(detail.UpdatedAtNS)},
		[]string{"risk_scores"},
		[]string{"source", "value"},
	)
	for _, risk := range detail.RiskScores {
		rows = append(rows, []string{risk.Source, formatValue(risk.Value)})
	}
	return writeTable(w, rows)
}

func writeIPStats(w io.Writer, body []byte) error {
	var stats struct {
		ipquality.Stats
		QueueLength int `json:"queue_length"`
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		return fmt.Errorf("decode IP statistics: %w", err)
	}
	rows := [][]string{
		{"field", "value"},
		{"queue.high", formatValue(stats.Queue.High)},
		{"queue.healthy", formatValue(stats.Queue.Healthy)},
		{"queue.other", formatValue(stats.Queue.Other)},
		{"queue_length", formatValue(stats.QueueLength)},
		{"in_flight", formatValue(stats.InFlight)},
		{"completed", formatValue(stats.Completed)},
		{"status_counts"},
		{"status", "count"},
	}
	for _, status := range slices.Sorted(maps.Keys(stats.StatusCounts)) {
		rows = append(rows, []string{status, formatValue(stats.StatusCounts[status])})
	}
	rows = append(rows, []string{"source", "enabled", "consecutive_failures"})
	for _, name := range slices.Sorted(maps.Keys(stats.Sources)) {
		source := stats.Sources[name]
		rows = append(rows, []string{name, formatValue(source.Enabled), formatValue(source.ConsecutiveFailures)})
	}
	return writeTable(w, rows)
}
