// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, sender.Send(context.Background(), []byte("payload"), []string{"log_item"}), "Send")

	assert.Equal(t, "payload", string(body), "the request body")
	assert.Equal(t, "application/x-sentry-envelope", seen.Header.Get("Content-Type"), "Content-Type")
	assert.Contains(t, seen.Header.Get("X-Sentry-Auth"), testKey, "the auth header must carry the key")
	assert.Empty(t, sleeper.recorded(), "a successful send must not sleep")
	assert.Zero(t, *retries, "a successful send must not retry")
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
			require.Error(t, err, "retry exhaustion must fail")
			assert.NotErrorIsf(t, err, ErrPermanent, "status %d was classified as permanent", status)
			assert.Equalf(t, 3, attempts, "status %d attempts", status)
			assert.Equalf(t, 2, *retries, "status %d retries", status)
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
			assert.ErrorIsf(t, err, ErrPermanent, "status %d must be permanent", status)
			assert.Equalf(t, 1, attempts, "status %d attempts", status)
			assert.Zerof(t, *retries, "status %d retries", status)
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
	require.NoError(t, sender.Send(context.Background(), []byte("x"), nil), "Send")
	assert.Equal(t, 3, attempts, "attempts")
	assert.Equal(t, 2, *retries, "retries")
	assert.Len(t, sleeper.recorded(), 2, "one backoff per retry")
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
	require.ErrorIs(t, err, ErrPermanent, "a blocked redirect must be permanent")
	require.ErrorIs(t, err, ErrRedirectBlocked)
	assert.Zero(t, *retries, "a blocked redirect must not be retried")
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

	require.NotEmpty(t, sleeper.recorded(), "the retryable status should have produced a backoff")
	for _, delay := range sleeper.recorded() {
		assert.Equal(t, 2*time.Second, delay, "the advertised Retry-After must be used")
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

	require.NotEmpty(t, sleeper.recorded(), "the retryable status should have produced a backoff")
	for _, delay := range sleeper.recorded() {
		assert.Positive(t, delay, "the HTTP-date Retry-After must produce a positive delay")
		assert.LessOrEqual(t, delay, 4*time.Second, "the delay should be close to the advertised 3s")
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
	require.Error(t, err, "malformed delay headers must not be treated as success")

	delays := sleeper.recorded()
	require.Len(t, delays, 2)
	// Random is pinned to 0, so jitter halves the exponential schedule.
	assert.Equal(t, baseBackoff/2, delays[0], "first backoff")
	assert.Equal(t, baseBackoff, delays[1], "second backoff")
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
			assert.Equalf(t, testCase.want, parseSentryRateLimits(testCase.header, testCase.categories),
				"parseSentryRateLimits(%q)", testCase.header)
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
	require.NotEmpty(t, sleeper.recorded(), "a 429 should have produced a backoff")
	for _, delay := range sleeper.recorded() {
		assert.Equal(t, 11*time.Second, delay, "the advertised per-category delay must be used")
	}
}

func TestCalculatedBackoffIsCappedButAdvertisedDelayIsHonored(t *testing.T) {
	t.Parallel()

	sender, _, _ := newTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return statusResponse(http.StatusOK, "{}", nil), nil
	}), func(config *Config) { config.Random = func() float64 { return 1 } })

	assert.Equal(t, maxBackoff, sender.backoff(30, 0), "calculated backoff must be capped")
	// Capping the server's own delay would retry inside the rate-limit window
	// it advertised, spending the whole attempt budget on certain rejections.
	assert.Equal(t, 10*time.Minute, sender.backoff(1, 10*time.Minute),
		"an advertised delay must be honored in full")
}

func TestLongAdvertisedDelayIsNotTruncated(t *testing.T) {
	t.Parallel()

	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return statusResponse(http.StatusTooManyRequests, "slow down", http.Header{
			"Retry-After": []string{"120"},
		}), nil
	})

	sender, sleeper, _ := newTransport(t, tripper, nil)
	_ = sender.Send(context.Background(), []byte("x"), []string{"log_item"})

	require.NotEmpty(t, sleeper.recorded(), "a 429 should have produced a backoff")
	for _, delay := range sleeper.recorded() {
		assert.Equal(t, 120*time.Second, delay,
			"the advertised two-minute window must not be shortened to the backoff cap")
	}
}

func TestNetworkErrorClassification(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		err  error
		want bool
	}{
		"connection refused": {
			err:  &url.Error{Op: "Post", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}},
			want: true,
		},
		"connection reset mid-read": {
			err:  &url.Error{Op: "Post", Err: &net.OpError{Op: "read", Err: errors.New("connection reset by peer")}},
			want: true,
		},
		"dial timeout": {
			err:  &url.Error{Op: "Post", Err: &net.OpError{Op: "dial", Err: timeoutError{}}},
			want: true,
		},
		"dns timeout": {
			err:  &url.Error{Op: "Post", Err: &net.DNSError{Err: "timeout", IsTimeout: true}},
			want: true,
		},
		"dns temporary failure": {
			err:  &url.Error{Op: "Post", Err: &net.DNSError{Err: "server misbehaving", IsTemporary: true}},
			want: true,
		},
		"unterminated response": {
			err:  &url.Error{Op: "Post", Err: io.ErrUnexpectedEOF},
			want: true,
		},
		// A host that does not resolve, a certificate the SDK cannot verify,
		// and an unknown scheme are all configuration faults. net/http wraps
		// each in a *url.Error, which satisfies net.Error, so classifying by
		// that interface alone would retry every one of them.
		"dns name not found": {
			err:  &url.Error{Op: "Post", Err: &net.DNSError{Err: "no such host", IsNotFound: true}},
			want: false,
		},
		"unknown certificate authority": {
			err:  &url.Error{Op: "Post", Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}},
			want: false,
		},
		"certificate hostname mismatch": {
			err:  &url.Error{Op: "Post", Err: x509.HostnameError{Host: "ingest.invalid"}},
			want: false,
		},
		"expired certificate": {
			err:  &url.Error{Op: "Post", Err: x509.CertificateInvalidError{Reason: x509.Expired}},
			want: false,
		},
		"blocked redirect": {
			err:  &url.Error{Op: "Post", Err: ErrRedirectBlocked},
			want: false,
		},
		"unsupported protocol": {
			err:  &url.Error{Op: "Post", Err: errors.New("unsupported protocol scheme")},
			want: false,
		},
		"nil": {err: nil, want: false},
	}

	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equalf(t, testCase.want, isTemporaryNetworkError(testCase.err),
				"isTemporaryNetworkError(%v)", testCase.err)
		})
	}
}

func TestPermanentNetworkErrorIsNotRetried(t *testing.T) {
	t.Parallel()

	attempts := 0
	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		attempts++
		return nil, &url.Error{
			Op:  "Post",
			Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}},
		}
	})

	sender, sleeper, retries := newTransport(t, tripper, nil)
	require.Error(t, sender.Send(context.Background(), []byte("x"), nil))
	assert.Equal(t, 1, attempts, "a certificate failure must not be retried")
	assert.Zero(t, *retries, "retries")
	assert.Empty(t, sleeper.recorded(), "a permanent failure must not sleep")
}

func TestErrorBodyIsBoundedAndKeyIsRedacted(t *testing.T) {
	t.Parallel()

	oversized := strings.Repeat("A", maxErrorBodyBytes+4096) + "TAIL"
	tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return statusResponse(http.StatusBadRequest, "key="+testKey+" "+oversized, nil), nil
	})

	sender, _, _ := newTransport(t, tripper, nil)
	err := sender.Send(context.Background(), []byte("x"), nil)
	require.Error(t, err)
	message := err.Error()
	assert.NotContains(t, message, testKey, "the project key was not redacted from the error")
	assert.Contains(t, message, "[redacted]", "the redaction placeholder is missing")
	assert.NotContains(t, message, "TAIL", "the response body was not bounded")
	assert.LessOrEqual(t, len(message), maxErrorBodyBytes+1024, "the error message is not bounded")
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
	require.ErrorIs(t, sender.Send(ctx, []byte("x"), nil), context.Canceled)
	assert.Equal(t, 1, attempts, "a cancelled context must stop after the current attempt")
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

	require.ErrorIs(t, sender.Send(context.Background(), []byte("x"), nil), context.DeadlineExceeded)
	assert.Equal(t, 1, attempts, "a failing backoff must stop the retry sequence")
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

	require.Len(t, seen, 3)
	for _, body := range seen {
		assert.True(t, bytes.Equal(body, []byte("identical-envelope")),
			"every attempt must send byte-identical content, got %q", body)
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
		assert.Equalf(t, testCase.want, parseRetryAfter(testCase.raw, now), "parseRetryAfter(%q)", testCase.raw)
	}
}

// timeoutError is a net.Error whose failure is a timeout.
type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }
