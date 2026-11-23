package checkservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var retryBackoff = [...]time.Duration{2 * time.Second, 5 * time.Second}

type retryAdvice struct {
	allowed bool
	after   time.Duration
}

func retryJitter() float64 {
	return 1 + 0.2*(2*rand.Float64()-1)
}

func sleepWithContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func checkError(err error, attempts int) error {
	if attempts == 1 {
		return fmt.Errorf("%w (after 1 attempt)", err)
	}
	return fmt.Errorf("%w (after %d attempts)", err, attempts)
}

func withAttemptDeadline(ctx context.Context, err error) error {
	if ctx.Err() == context.DeadlineExceeded && !errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return err
}

func checkStatusRetry(resp *http.Response) retryAdvice {
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return retryAdvice{allowed: true, after: retryAfter(resp.Header.Get("Retry-After"))}
	case http.StatusBadGateway, http.StatusGatewayTimeout:
		return retryAdvice{allowed: true}
	default:
		return retryAdvice{}
	}
}

func retryAfter(value string) time.Duration {
	const maxSeconds = 30
	value = strings.TrimSpace(value)
	if strings.Trim(value, "0123456789") != "" {
		return 0
	}
	seconds, err := strconv.ParseUint(value, 10, 64)
	if errors.Is(err, strconv.ErrRange) {
		return maxSeconds * time.Second
	}
	return time.Duration(min(seconds, maxSeconds)) * time.Second
}

func checkStatusError(resp *http.Response) error {
	if resp.StatusCode == http.StatusServiceUnavailable {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
		snippet := strings.TrimSpace(strings.Map(func(ch rune) rune {
			if unicode.IsControl(ch) {
				return ' '
			}
			return ch
		}, string(body)))
		if snippet != "" {
			return fmt.Errorf("GET /check: HTTP status %d: %s", resp.StatusCode, snippet)
		}
	}
	return fmt.Errorf("GET /check: HTTP status %d", resp.StatusCode)
}
