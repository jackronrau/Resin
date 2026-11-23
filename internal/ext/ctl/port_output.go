package ctl

import (
	"encoding/json"
	"fmt"
	"io"
)

type portView struct {
	portReference
	IP                string            `json:"ip"`
	Label             string            `json:"label"`
	ForceShared       bool              `json:"force_shared"`
	Enabled           bool              `json:"enabled"`
	PreferredNodeHash string            `json:"preferred_node_hash"`
	CreatedAtNS       int64             `json:"created_at_ns"`
	UpdatedAtNS       int64             `json:"updated_at_ns"`
	LastSwitchedAtNS  *int64            `json:"last_switched_at_ns"`
	SwitchHistory     []portSwitchEvent `json:"switch_history"`
	Status            string            `json:"status"`
	HealthyNodes      int               `json:"healthy_nodes"`
	ActiveConnections int64             `json:"active_connections"`
	BytesUp           uint64            `json:"bytes_up"`
	BytesDown         uint64            `json:"bytes_down"`
	ListenError       string            `json:"listen_error"`
	Country           string            `json:"country"`
	Quality           *portQuality      `json:"quality"`
}

type portQuality struct {
	Score  *int    `json:"score"`
	Usage  *string `json:"usage"`
	Native *bool   `json:"native"`
}

type portSwitchEvent struct {
	FromIP string `json:"from_ip"`
	ToIP   string `json:"to_ip"`
	AtNS   int64  `json:"at_ns"`
}

func formatPortOptional[T any](value *T) string {
	if value == nil {
		return formatValue(nil)
	}
	return formatValue(*value)
}

func (q *portQuality) values() (score, usage, native string) {
	if q == nil {
		return "-", "-", "-"
	}
	return formatPortOptional(q.Score), formatPortOptional(q.Usage), formatPortOptional(q.Native)
}

func writePortPage(w io.Writer, body []byte) error {
	var page struct {
		Items []portView `json:"items"`
		Total *int       `json:"total"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return fmt.Errorf("decode pinned ports: %w", err)
	}
	if err := writePortTable(w, page.Items); err != nil {
		return err
	}
	if page.Total != nil {
		_, err := fmt.Fprintf(w, "total: %d\n", *page.Total)
		return err
	}
	return nil
}

func writePortItem(w io.Writer, body []byte) error {
	var item portView
	if err := json.Unmarshal(body, &item); err != nil {
		return fmt.Errorf("decode pinned port: %w", err)
	}
	return writePortTable(w, []portView{item})
}

func writePortTable(w io.Writer, items []portView) error {
	showListenError := false
	for _, item := range items {
		if item.ListenError != "" {
			showListenError = true
			break
		}
	}
	header := []string{"ID", "PORT", "STATUS", "IP", "COUNTRY", "SCORE", "USAGE", "NATIVE", "HEALTHY", "CONNS", "UP", "DOWN", "LABEL"}
	if showListenError {
		header = append(header, "LISTEN_ERROR")
	}
	rows := make([][]string, 0, len(items)+1)
	rows = append(rows, header)
	for _, item := range items {
		score, usage, native := item.Quality.values()
		row := []string{
			item.ID, formatValue(item.Port), item.Status, item.IP, item.Country, score, usage, native,
			formatValue(item.HealthyNodes), formatValue(item.ActiveConnections),
			formatValue(item.BytesUp), formatValue(item.BytesDown), item.Label,
		}
		if showListenError {
			row = append(row, item.ListenError)
		}
		rows = append(rows, row)
	}
	return writeTable(w, rows)
}

func writePortDetail(w io.Writer, body []byte) error {
	var item portView
	if err := json.Unmarshal(body, &item); err != nil {
		return fmt.Errorf("decode pinned port: %w", err)
	}
	score, usage, native := item.Quality.values()
	rows := [][]string{
		{"FIELD", "VALUE"},
		{"id", item.ID},
		{"port", formatValue(item.Port)},
		{"ip", item.IP},
		{"label", item.Label},
		{"force_shared", formatValue(item.ForceShared)},
		{"enabled", formatValue(item.Enabled)},
		{"preferred_node_hash", item.PreferredNodeHash},
		{"created_at_ns", formatValue(item.CreatedAtNS)},
		{"updated_at_ns", formatValue(item.UpdatedAtNS)},
		{"last_switched_at_ns", formatPortOptional(item.LastSwitchedAtNS)},
		{"status", item.Status},
		{"healthy_nodes", formatValue(item.HealthyNodes)},
		{"active_connections", formatValue(item.ActiveConnections)},
		{"bytes_up", formatValue(item.BytesUp)},
		{"bytes_down", formatValue(item.BytesDown)},
		{"listen_error", item.ListenError},
		{"country", item.Country},
		{"quality.score", score},
		{"quality.usage", usage},
		{"quality.native", native},
	}
	if len(item.SwitchHistory) == 0 {
		return writeTable(w, append(rows, []string{"switch_history", "-"}))
	}
	if err := writeTable(w, rows); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w, "\nswitch_history"); err != nil {
		return err
	}
	history := make([][]string, 0, len(item.SwitchHistory)+1)
	history = append(history, []string{"FROM_IP", "TO_IP", "AT_NS"})
	for _, event := range item.SwitchHistory {
		history = append(history, []string{event.FromIP, event.ToIP, formatValue(event.AtNS)})
	}
	return writeTable(w, history)
}
