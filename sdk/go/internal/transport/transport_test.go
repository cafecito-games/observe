// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "0123456789abcdef"

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

// recordedSleep captures the backoff delays a Send would have waited for.
type recordedSleep struct {
	mu      sync.Mutex
	delays  []time.Duration
	failAt  int
	failErr error
}

func (s *recordedSleep) record(_ context.Context, delay time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delays = append(s.delays, delay)
	if s.failAt > 0 && len(s.delays) == s.failAt {
		return s.failErr
	}
	return nil
}

func (s *recordedSleep) recorded() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := make([]time.Duration, len(s.delays))
	copy(copied, s.delays)
	return copied
}

func newTransport(t *testing.T, tripper http.RoundTripper, mutate func(*Config)) (*Transport, *recordedSleep, *int) {
	t.Helper()
	sleeper := &recordedSleep{}
	retries := 0
	config := Config{
		URL:             "http://ingest.invalid/api/1/envelope/",
		AuthHeaderName:  "X-Sentry-Auth",
		AuthHeaderValue: "Sentry sentry_version=7, sentry_key=" + testKey,
		ContentType:     "application/x-sentry-envelope",
		UserAgent:       "observe-go/test",
		HTTPClient:      &http.Client{Transport: tripper, CheckRedirect: BlockRedirects},
		RequestTimeout:  time.Second,
		MaxAttempts:     3,
		Secrets:         []string{testKey},
		OnRetry:         func() { retries++ },
		Sleep:           sleeper.record,
		Random:          func() float64 { return 0 },
	}
	if mutate != nil {
		mutate(&config)
	}
	return New(config), sleeper, &retries
}

func statusResponse(status int, body string, header http.Header) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode: status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSendSucceedsOnFirstAttempt(t *testing.T) {
	t.Parallel()

	var seen *http.Request
	var body []byte
	tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		seen = request
		body, _ = io.ReadAll(request.Body)
		return statusResponse(http.StatusOK, "{}", nil), nil
	})

	sender, sleeper, retries := newTransport(t, tripper, nil)
	if err := sender.Send(context.Background(), []byte("payload"), []string{"log_item"}); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if string(body) != "payload" {
		t.Errorf("body = %q", body)
	}
	if got := seen.Header.Get("Content-Type"); got != "application/x-sentry-envelope" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := seen.Header.Get("X-Sentry-Auth"); !strings.Contains(got, testKey) {
		t.Errorf("auth header = %q", got)
	}
	if len(sleeper.recorded()) != 0 || *retries != 0 {
		t.Errorf("a successful send slept or retried")
	}
}

func TestRetryableStatusesAreRetriedAndPermanentOnesAreNot(t *testing.T) {
	t.Parallel()

	retryable := []int{
		http.StatusRequestTimeout,
		http.StatusTooEarly,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	}
	permanent := []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusTemporaryRedirect,
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType,
	}

	for _, status := range retryable {
		t.Run(fmt.Sprintf("retry-%d", status), func(t *testing.T) {
			t.Parallel()
			attempts := 0
			tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
				attempts++
				return statusResponse(status, "nope", nil), nil
			})
			sender, _, retries := newTransport(t, tripper, nil)
			err := sender.Send(context.Background(), []byte("x"), nil)
			if err == nil {
				t.Fatalf("expected exhaustion to fail")
			}
			if errors.Is(err, ErrPermanent) {
				t.Errorf("status %d was classified as permanent", status)
			}
			if attempts != 3 {
				t.Errorf("attempts = %d, want 3", attempts)
			}
			if *retries != 2 {
				t.Errorf("retries = %d, want 2", *retries)
			}
		})
	}

	for _, status := range permanent {
		t.Run(fmt.Sprintf("permanent-%d", status), func(t *testing.T) {
			t.Parallel()
			attempts := 0
			tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
				attempts++
				return statusResponse(status, "nope", nil), nil
			})
			sender, _, retries := newTransport(t, tripper, nil)
			err := sender.Send(context.Background(), []byte("x"), nil)
			if !errors.Is(err, ErrPermanent) {
				t.Errorf("status %d error = %v, want an ErrPermanent wrapper", status, err)
			}
			if attempts != 1 {
				t.Errorf("status %d attempts = %d, want 1", status, attempts)
			}
			if *retries != 0 {
				t.Errorf("status %d retries = %d, want 0", status, *retries)
			}
		})
	}
}

func TestTemporaryNetworkErrorIsRetried(t *testing.T) {
	t.Parallel()

	attempts := 0
	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		attempts++
		if attempts < 3 {
			return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
		}
		return statusResponse(http.StatusOK, "{}", nil), nil
	})

	sender, sleeper, retries := newTransport(t, tripper, nil)
	if err := sender.Send(context.Background(), []byte("x"), nil); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if attempts != 3 || *retries != 2 {
		t.Errorf("attempts = %d, retries = %d, want 3 and 2", attempts, *retries)
	}
	if len(sleeper.recorded()) != 2 {
		t.Errorf("slept %d times, want 2", len(sleeper.recorded()))
	}
}

func TestBlockedRedirectIsPermanent(t *testing.T) {
	t.Parallel()

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	sender, _, retries := newTransport(t, http.DefaultTransport, func(config *Config) {
		config.URL = origin.URL
	})
	err := sender.Send(context.Background(), []byte("x"), nil)
	if !errors.Is(err, ErrPermanent) {
		t.Fatalf("error = %v, want an ErrPermanent wrapper", err)
	}
	if !errors.Is(err, ErrRedirectBlocked) {
		t.Fatalf("error = %v, want it to wrap ErrRedirectBlocked", err)
	}
	if *retries != 0 {
		t.Errorf("a blocked redirect was retried %d times", *retries)
	}
}

func TestRetryAfterHeaderIsHonored(t *testing.T) {
	t.Parallel()

	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		header := http.Header{}
		header.Set("Retry-After", "2")
		return statusResponse(http.StatusServiceUnavailable, "later", header), nil
	})

	sender, sleeper, _ := newTransport(t, tripper, nil)
	_ = sender.Send(context.Background(), []byte("x"), nil)

	for _, delay := range sleeper.recorded() {
		if delay != 2*time.Second {
			t.Errorf("delay = %v, want the advertised 2s", delay)
		}
	}
}

func TestRetryAfterHTTPDateIsHonored(t *testing.T) {
	t.Parallel()

	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		header := http.Header{}
		header.Set("Retry-After", time.Now().Add(3*time.Second).UTC().Format(http.TimeFormat))
		return statusResponse(http.StatusServiceUnavailable, "later", header), nil
	})

	sender, sleeper, _ := newTransport(t, tripper, nil)
	_ = sender.Send(context.Background(), []byte("x"), nil)

	for _, delay := range sleeper.recorded() {
		if delay <= 0 || delay > 4*time.Second {
			t.Errorf("delay = %v, want roughly 3s", delay)
		}
	}
}

func TestMalformedDelayHeadersFallBackToExponentialBackoff(t *testing.T) {
	t.Parallel()

	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		header := http.Header{}
		header.Set("Retry-After", "soon-ish")
		header.Set("X-Sentry-Rate-Limits", "nonsense::project")
		return statusResponse(http.StatusTooManyRequests, "slow down", header), nil
	})

	sender, sleeper, _ := newTransport(t, tripper, nil)
	err := sender.Send(context.Background(), []byte("x"), []string{"log_item"})
	if err == nil {
		t.Fatal("malformed delay headers must not be treated as success")
	}

	delays := sleeper.recorded()
	if len(delays) != 2 {
		t.Fatalf("slept %d times, want 2", len(delays))
	}
	// Random is pinned to 0, so jitter halves the exponential schedule.
	if delays[0] != baseBackoff/2 {
		t.Errorf("first delay = %v, want %v", delays[0], baseBackoff/2)
	}
	if delays[1] != baseBackoff {
		t.Errorf("second delay = %v, want %v", delays[1], baseBackoff)
	}
}

func TestSentryRateLimitsPicksTheLongestApplicableDelay(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		header     string
		categories []string
		want       time.Duration
	}{
		{"matching category", "7:log_item:project", []string{"log_item"}, 7 * time.Second},
		{"other category only", "7:error:project", []string{"log_item"}, 0},
		{"empty category applies to all", "4::project", []string{"log_item"}, 4 * time.Second},
		{"longest of several", "4:log_item:project,9:log_item:organization", []string{"log_item"}, 9 * time.Second},
		{"multiple categories in one entry", "6:error;log_item:project", []string{"log_item"}, 6 * time.Second},
		{"malformed entry ignored", "abc:log_item:project,3:log_item:project", []string{"log_item"}, 3 * time.Second},
		{"negative ignored", "-5:log_item:project", []string{"log_item"}, 0},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := parseSentryRateLimits(testCase.header, testCase.categories); got != testCase.want {
				t.Errorf("parseSentryRateLimits(%q) = %v, want %v", testCase.header, got, testCase.want)
			}
		})
	}
}

func TestSentryRateLimitsOnlyAppliesTo429(t *testing.T) {
	t.Parallel()

	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		header := http.Header{}
		header.Set("X-Sentry-Rate-Limits", "11:log_item:project")
		return statusResponse(http.StatusTooManyRequests, "slow down", header), nil
	})
	sender, sleeper, _ := newTransport(t, tripper, nil)
	_ = sender.Send(context.Background(), []byte("x"), []string{"log_item"})
	for _, delay := range sleeper.recorded() {
		if delay != 11*time.Second {
			t.Errorf("delay = %v, want 11s", delay)
		}
	}
}

func TestBackoffIsCappedAtThirtySeconds(t *testing.T) {
	t.Parallel()

	sender, _, _ := newTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return statusResponse(http.StatusOK, "{}", nil), nil
	}), func(config *Config) { config.Random = func() float64 { return 1 } })

	if got := sender.backoff(1, 10*time.Minute); got != maxBackoff {
		t.Errorf("advertised delay was not capped: %v", got)
	}
	if got := sender.backoff(30, 0); got != maxBackoff {
		t.Errorf("exponential backoff was not capped: %v", got)
	}
}

func TestErrorBodyIsBoundedAndKeyIsRedacted(t *testing.T) {
	t.Parallel()

	oversized := strings.Repeat("A", maxErrorBodyBytes+4096) + "TAIL"
	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return statusResponse(http.StatusBadRequest, "key="+testKey+" "+oversized, nil), nil
	})

	sender, _, _ := newTransport(t, tripper, nil)
	err := sender.Send(context.Background(), []byte("x"), nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	message := err.Error()
	if strings.Contains(message, testKey) {
		t.Error("the project key was not redacted from the error")
	}
	if !strings.Contains(message, "[redacted]") {
		t.Error("the redaction placeholder is missing")
	}
	if strings.Contains(message, "TAIL") {
		t.Error("the response body was not bounded")
	}
	if len(message) > maxErrorBodyBytes+1024 {
		t.Errorf("error message is %d bytes, want it bounded near %d", len(message), maxErrorBodyBytes)
	}
}

func TestSendStopsWhenTheContextIsCancelled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0
	tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		cancel()
		return nil, &net.OpError{Op: "read", Err: request.Context().Err()}
	})

	sender, _, _ := newTransport(t, tripper, nil)
	err := sender.Send(ctx, []byte("x"), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
}

func TestSleepFailureStopsRetrying(t *testing.T) {
	t.Parallel()

	attempts := 0
	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		attempts++
		return statusResponse(http.StatusServiceUnavailable, "later", nil), nil
	})

	sender, sleeper, _ := newTransport(t, tripper, nil)
	sleeper.failAt = 1
	sleeper.failErr = context.DeadlineExceeded

	err := sender.Send(context.Background(), []byte("x"), nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
}

func TestEveryAttemptSendsIdenticalBytes(t *testing.T) {
	t.Parallel()

	var seen [][]byte
	tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(request.Body)
		seen = append(seen, body)
		return statusResponse(http.StatusServiceUnavailable, "later", nil), nil
	})

	sender, _, _ := newTransport(t, tripper, nil)
	_ = sender.Send(context.Background(), []byte("identical-envelope"), nil)

	if len(seen) != 3 {
		t.Fatalf("got %d attempts, want 3", len(seen))
	}
	for _, body := range seen {
		if !bytes.Equal(body, []byte("identical-envelope")) {
			t.Fatalf("attempt body = %q, want the original bytes", body)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		raw  string
		want time.Duration
	}{
		{"", 0},
		{"0", 0},
		{"-1", 0},
		{"1.5", 1500 * time.Millisecond},
		{"120", 2 * time.Minute},
		{"not-a-delay", 0},
		{now.Add(-time.Hour).Format(http.TimeFormat), 0},
		{now.Add(time.Minute).Format(http.TimeFormat), time.Minute},
	}

	for _, testCase := range cases {
		if got := parseRetryAfter(testCase.raw, now); got != testCase.want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", testCase.raw, got, testCase.want)
		}
	}
}
