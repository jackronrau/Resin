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

const defaultTimeout = 60 * time.Second

// ErrNotOK indicates that the service returned JSON without a successful OK flag.
var ErrNotOK = errors.New("check service response did not report ok=true")

// Client queries the check service. Its methods are safe for concurrent use.
type Client struct {
	httpClient http.Client
	mu         sync.RWMutex
	baseURL    string
	timeout    time.Duration
	retrySleep func(context.Context, time.Duration) error
	jitter     func() float64
}

// New creates a client. A nil httpClient uses the default HTTP client settings.
func New(baseURL string, timeout time.Duration, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	client := &Client{httpClient: *httpClient, retrySleep: sleepWithContext, jitter: retryJitter}
	client.httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	client.SetConfig(baseURL, timeout)
	return client
}

// SetConfig updates the URL and timeout for subsequent requests. A nonpositive
// timeout uses the service default of 60 seconds.
func (c *Client) SetConfig(baseURL string, timeout time.Duration) {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	c.mu.Lock()
	c.baseURL, c.timeout = baseURL, timeout
	c.mu.Unlock()
}

// SetRetrySleep changes the wait between retries. A nil function restores the
// timer-based wait. An injected function should honor cancellation of its context.
func (c *Client) SetRetrySleep(sleep func(context.Context, time.Duration) error) {
	if sleep == nil {
		sleep = sleepWithContext
	}
	c.mu.Lock()
	c.retrySleep = sleep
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
	c.mu.RLock()
	baseURL, timeout, sleep, jitter := c.baseURL, c.timeout, c.retrySleep, c.jitter
	c.mu.RUnlock()
	query := url.Values{"ip": {ip.String()}}

	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return Response{}, nil, checkError(fmt.Errorf("GET /check: %w", err), max(1, attempt-1))
		}
		var resp Response
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		raw, retry, err := c.get(attemptCtx, baseURL, "check", query, &resp)
		cancel()
		if parentErr := ctx.Err(); parentErr != nil {
			return Response{}, nil, checkError(fmt.Errorf("GET /check: %w", parentErr), attempt)
		}
		if err == nil {
			if !resp.OK {
				return resp, raw, checkError(fmt.Errorf("GET /check: %w", ErrNotOK), attempt)
			}
			return resp, raw, nil
		}
		if !retry.allowed || attempt > len(retryBackoff) {
			return Response{}, nil, checkError(err, attempt)
		}

		delay := time.Duration(float64(retryBackoff[attempt-1]) * jitter())
		sleepErr := sleep(ctx, max(delay, retry.after))
		if parentErr := ctx.Err(); parentErr != nil {
			sleepErr = parentErr
		}
		if sleepErr != nil {
			return Response{}, nil, checkError(fmt.Errorf("GET /check: wait to retry: %w", sleepErr), attempt)
		}
	}
}

// Health queries the service's current health and returns an error if unhealthy.
func (c *Client) Health(ctx context.Context) (HealthResult, error) {
	c.mu.RLock()
	baseURL, timeout := c.baseURL, c.timeout
	c.mu.RUnlock()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var result HealthResult
	if _, _, err := c.get(ctx, baseURL, "health", nil, &result); err != nil {
		return HealthResult{}, err
	}
	if !result.OK {
		return result, fmt.Errorf("GET /health: %w", ErrNotOK)
	}
	return result, nil
}

func (c *Client) get(ctx context.Context, baseURL, endpoint string, query url.Values, dst any) (json.RawMessage, retryAdvice, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, retryAdvice{}, fmt.Errorf("parse check service URL: %w", err)
	}
	target := base.JoinPath(endpoint)
	target.RawQuery = query.Encode()
	target.ForceQuery = false
	target.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, retryAdvice{}, fmt.Errorf("build GET /%s: %w", endpoint, err)
	}
	check := endpoint == "check"
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if check {
			err = withAttemptDeadline(ctx, err)
		}
		return nil, retryAdvice{allowed: check}, fmt.Errorf("GET /%s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if check {
			return nil, checkStatusRetry(resp), checkStatusError(resp)
		}
		return nil, retryAdvice{}, fmt.Errorf("GET /%s: HTTP status %d", endpoint, resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	retry := retryAdvice{allowed: check && ctx.Err() == context.DeadlineExceeded}
	if retry.allowed {
		err = withAttemptDeadline(ctx, err)
	}
	if err != nil {
		return nil, retry, fmt.Errorf("read GET /%s response: %w", endpoint, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return nil, retryAdvice{}, fmt.Errorf("decode GET /%s response: %w", endpoint, err)
	}
	return raw, retryAdvice{}, nil
}
