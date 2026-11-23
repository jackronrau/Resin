package export

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

func renderURI(entries []Entry, p Params) ([]byte, error) {
	var body strings.Builder
	for _, entry := range entries {
		user := entry.username()
		uri := url.URL{
			Scheme: "socks5",
			Host:   net.JoinHostPort(p.Host, strconv.Itoa(entry.Port)),
			User:   url.User(user),
		}
		if p.Token != "" {
			uri.User = url.UserPassword(user, p.Token)
		}
		body.WriteString(uri.String())
		body.WriteByte('\n')
	}
	return []byte(body.String()), nil
}

func renderHPUP(entries []Entry, p Params) ([]byte, error) {
	const reserved = ":\r\n"
	if len(entries) > 0 {
		if err := checkField(entries[0], "host", p.Host, reserved); err != nil {
			return nil, err
		}
	}
	var body strings.Builder
	for _, entry := range entries {
		user := entry.username()
		if err := checkCredentials(entry, user, p.Token, reserved); err != nil {
			return nil, err
		}
		body.WriteString(p.Host + ":" + strconv.Itoa(entry.Port) + ":" + user)
		if p.Token != "" {
			body.WriteByte(':')
			body.WriteString(p.Token)
		}
		body.WriteByte('\n')
	}
	return []byte(body.String()), nil
}

func renderUPAHP(entries []Entry, p Params) ([]byte, error) {
	var body strings.Builder
	for _, entry := range entries {
		user := entry.username()
		if err := checkCredentials(entry, user, p.Token, ":@\r\n"); err != nil {
			return nil, err
		}
		body.WriteString(user)
		if p.Token != "" {
			body.WriteByte(':')
			body.WriteString(p.Token)
		}
		body.WriteByte('@')
		body.WriteString(net.JoinHostPort(p.Host, strconv.Itoa(entry.Port)))
		body.WriteByte('\n')
	}
	return []byte(body.String()), nil
}

func checkCredentials(entry Entry, user, password, reserved string) *FieldError {
	if err := checkField(entry, "label", user, reserved); err != nil {
		return err
	}
	return checkField(entry, "password", password, reserved)
}

func checkField(entry Entry, field, value, reserved string) *FieldError {
	if i := strings.IndexAny(value, reserved); i >= 0 {
		return &FieldError{
			ID:     entry.ID,
			Port:   entry.Port,
			Field:  field,
			Reason: fmt.Sprintf("contains reserved character %q", value[i]),
		}
	}
	return nil
}

func renderCSV(entries []Entry, p Params) ([]byte, error) {
	var body bytes.Buffer
	w := csv.NewWriter(&body)
	if err := w.Write([]string{"label", "host", "port", "user", "pass", "ip", "country", "timezone"}); err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err := w.Write([]string{entry.Label, p.Host, strconv.Itoa(entry.Port), entry.username(), p.Token, entry.IP, entry.Country, ""}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return body.Bytes(), w.Error()
}

func renderJSON(entries []Entry, p Params) ([]byte, error) {
	type row struct {
		ID       string `json:"id"`
		Label    string `json:"label"`
		Host     string `json:"host"`
		Port     int    `json:"port"`
		User     string `json:"user"`
		Password string `json:"password,omitempty"`
		IP       string `json:"ip"`
		Country  string `json:"country"`
	}
	rows := make([]row, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, row{
			ID:       entry.ID,
			Label:    entry.Label,
			Host:     p.Host,
			Port:     entry.Port,
			User:     entry.username(),
			Password: p.Token,
			IP:       entry.IP,
			Country:  entry.Country,
		})
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(rows); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}
