// Package checkservice queries the IP quality service and maps its results.
package checkservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

const defaultTimeout = 30 * time.Second

// ErrNotOK indicates that the service returned JSON without a successful OK flag.
var ErrNotOK = errors.New("check service response did not report ok=true")

// Client queries the check service. Its methods are safe for concurrent use.
type Client struct {
	httpClient http.Client
	mu         sync.RWMutex
	baseURL    string
	timeout    time.Duration
}

// New creates a client. A nil httpClient uses the default HTTP client settings.
func New(baseURL string, timeout time.Duration, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	client := &Client{httpClient: *httpClient}
	client.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	client.SetConfig(baseURL, timeout)
	return client
}

// SetConfig updates the URL and timeout for subsequent requests. A nonpositive
// timeout uses the service default of 30 seconds.
func (c *Client) SetConfig(baseURL string, timeout time.Duration) {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	c.mu.Lock()
	c.baseURL, c.timeout = baseURL, timeout
	c.mu.Unlock()
}

// Response is the schema v2 check result.
type Response struct {
	Schema    string            `json:"schema"`
	OK        bool              `json:"ok"`
	Complete  bool              `json:"complete"`
	IP        string            `json:"ip"`
	Requested []string          `json:"requested"`
	Summary   Summary           `json:"summary"`
	Sources   map[string]Source `json:"sources"`
}

// Summary contains the service's consolidated assessment of the IP.
type Summary struct {
	Risk        *float64 `json:"risk"`
	RiskLevel   *string  `json:"risk_level"`
	RiskSource  *string  `json:"risk_source"`
	Trust       *float64 `json:"trust"`
	NetworkType string   `json:"network_type"`
	ASN         *int     `json:"asn"`
	ASOrg       *string  `json:"asn_org"`
	CountryCode string   `json:"country_code"`
	Verdict     *string  `json:"verdict"`
	Flags       Flags    `json:"flags"`
}

// Flags holds the service's nullable IP characteristics.
type Flags struct {
	Proxy       *bool `json:"proxy"`
	VPN         *bool `json:"vpn"`
	Tor         *bool `json:"tor"`
	Datacenter  *bool `json:"datacenter"`
	Residential *bool `json:"residential"`
	Native      *bool `json:"native"`
	Abuser      *bool `json:"abuser"`
	Mobile      *bool `json:"mobile"`
	Bogon       *bool `json:"bogon"`
	Crawler     *bool `json:"crawler"`
	Warp        *bool `json:"warp"`
}

// Source holds one provider response and its original data.
type Source struct {
	OK     bool            `json:"ok"`
	Status int             `json:"status"`
	MS     int             `json:"ms"`
	Via    string          `json:"via"`
	Error  string          `json:"error"`
	Data   json.RawMessage `json:"data"`
}

// HealthResult is the schema v2 health response.
type HealthResult struct {
	Schema    string   `json:"schema"`
	OK        bool     `json:"ok"`
	Proxy     bool     `json:"proxy"`
	Colo      string   `json:"colo"`
	Endpoints []string `json:"endpoints"`
}

// Check queries the given IP and returns the decoded and original response.
// A decoded service rejection is returned with ErrNotOK.
func (c *Client) Check(ctx context.Context, ip netip.Addr) (Response, json.RawMessage, error) {
	var resp Response
	raw, err := c.get(ctx, "check", url.Values{"ip": {ip.String()}}, &resp)
	if err != nil {
		return Response{}, nil, err
	}
	if !resp.OK {
		return resp, raw, fmt.Errorf("GET /check: %w", ErrNotOK)
	}
	return resp, raw, nil
}

// Health queries the service's current health and returns an error if unhealthy.
func (c *Client) Health(ctx context.Context) (HealthResult, error) {
	var result HealthResult
	if _, err := c.get(ctx, "health", nil, &result); err != nil {
		return HealthResult{}, err
	}
	if !result.OK {
		return result, fmt.Errorf("GET /health: %w", ErrNotOK)
	}
	return result, nil
}

func (c *Client) get(ctx context.Context, endpoint string, query url.Values, dst any) (json.RawMessage, error) {
	c.mu.RLock()
	baseURL, timeout := c.baseURL, c.timeout
	c.mu.RUnlock()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse check service URL: %w", err)
	}
	target := base.JoinPath(endpoint)
	target.RawQuery = query.Encode()
	target.ForceQuery = false
	target.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build GET /%s: %w", endpoint, err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET /%s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET /%s: HTTP status %d", endpoint, resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read GET /%s response: %w", endpoint, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return nil, fmt.Errorf("decode GET /%s response: %w", endpoint, err)
	}
	return raw, nil
}
