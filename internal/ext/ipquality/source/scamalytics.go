package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"golang.org/x/time/rate"
)

const scamalyticsUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var (
	scamalyticsMarkup = regexp.MustCompile(`(?is)<!--.*?-->|<script\b[^>]*>.*?</script\s*>|<style\b[^>]*>.*?</style\s*>|<[^>]*>`)
	scamalyticsScore  = regexp.MustCompile(`(?i)\bfraud\s+score\s*:\s*([0-9]+(?:\.[0-9]+)?)\b`)
	scamalyticsLevel  = regexp.MustCompile(`(?i)\b(very\s+high|high|medium|low)\s+risk\b`)
)

// ErrSourceDisabled indicates that a source reached its failure threshold.
var ErrSourceDisabled = errors.New("source disabled")

// Scamalytics is the risk source backed by the public IP fraud lookup page.
type Scamalytics struct {
	provider
	failures *FailureTracker
}

// NewScamalytics returns a source limited to one request per ten seconds.
// A single page parse failure disables this instance until Reset.
func NewScamalytics() *Scamalytics {
	return &Scamalytics{
		provider: provider{
			name: extconfig.SourceScamalytics, category: CategoryRisk,
			limiter: NewLimiter(rate.Every(10*time.Second), 1),
		},
		failures: NewFailureTracker(1),
	}
}

// Disabled reports whether this instance has been disabled by a parse failure.
func (s *Scamalytics) Disabled() bool { return s.failures.Disabled() }

// Reset clears the parse failure state and re-enables the source.
func (s *Scamalytics) Reset() { s.failures.Reset() }

// Query fetches the public fraud lookup page and parses its score and risk level.
func (s *Scamalytics) Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error) {
	if s.Disabled() {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), ErrSourceDisabled)
	}
	header := http.Header{"User-Agent": {scamalyticsUserAgent}}
	body, err := f.Get(ctx, "https://scamalytics.com/ip/"+ip.String(), header)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}
	result, err := s.parsePage(body)
	if err != nil {
		s.failures.RecordFailure()
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}
	s.failures.RecordSuccess()
	return result, nil
}

func (s *Scamalytics) parsePage(body []byte) (Result, error) {
	page := string(body)
	text := html.UnescapeString(scamalyticsMarkup.ReplaceAllString(page, " "))
	text = strings.Join(strings.Fields(text), " ")
	scoreMatch := scamalyticsScore.FindStringSubmatch(text)
	if scoreMatch == nil {
		return Result{}, errors.New("fraud score missing from page")
	}
	score, err := strconv.ParseFloat(scoreMatch[1], 64)
	if err != nil || score < 0 || score > 100 {
		return Result{}, fmt.Errorf("invalid fraud score %q", scoreMatch[1])
	}
	var level string
	if match := scamalyticsLevel.FindStringSubmatch(text); match != nil {
		level = strings.ToLower(match[1])
	}

	// Preserve the original HTML and provider risk label in JSON for diagnostics.
	raw, err := json.Marshal(struct {
		HTML string `json:"html"`
		Risk string `json:"risk,omitempty"`
	}{HTML: page, Risk: level})
	return Result{Source: s.Name(), RawRisk: &score, Raw: raw}, err
}
