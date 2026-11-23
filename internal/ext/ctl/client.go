package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client sends requests to the Resin management API.
type Client struct {
	ctx    context.Context
	server string
	token  string
	http   *http.Client
}

// APIError describes a non-successful HTTP response from the Resin API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func newClient(ctx context.Context, server, token string, timeout time.Duration, override *http.Client) *Client {
	client := http.Client{}
	if override != nil {
		client = *override
	}
	client.Timeout = timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{ctx: ctx, server: strings.TrimRight(server, "/"), token: token, http: &client}
}

// Do sends a request to path, which starts with a slash. It returns the status,
// headers and unchanged response body, including on a non-2xx response.
func (c *Client) Do(method, path string, query url.Values, body any) (int, http.Header, []byte, error) {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("encode request body: %w", err)
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(c.ctx, method, c.server+path, payload)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("request to %s: %w", c.server, err)
	}
	if query != nil {
		req.URL.RawQuery = query.Encode()
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("request to %s: %w", c.server, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, resp.Header, data, fmt.Errorf("read response from %s: %w", c.server, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, resp.Header, data, decodeAPIError(resp.StatusCode, data)
	}
	return resp.StatusCode, resp.Header, data, nil
}

func decodeAPIError(status int, data []byte) *APIError {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &envelope); err == nil && envelope.Error.Code != "" && envelope.Error.Message != "" {
		return &APIError{Status: status, Code: envelope.Error.Code, Message: envelope.Error.Message}
	}

	message := strings.TrimSpace(string(data))
	if message == "" {
		message = http.StatusText(status)
	}
	return &APIError{Status: status, Code: fmt.Sprintf("HTTP %d", status), Message: message}
}
