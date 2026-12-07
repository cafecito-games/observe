// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package transport owns the SDK's HTTP delivery attempts: request
// construction, retry classification, backoff, rate-limit delay parsing,
// bounded error-body reads, and redaction of the project key.
package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxErrorBodyBytes bounds how much of a failed response body is read into an
// error message.
const maxErrorBodyBytes = 64 << 10

// maxBackoff caps the SDK's own calculated backoff. A delay the server
// advertises is honored in full instead, so that a retry never lands back
// inside the same rate-limit window.
const maxBackoff = 30 * time.Second

// baseBackoff is the first retry delay before jitter.
const baseBackoff = 200 * time.Millisecond

// ErrPermanent marks a delivery failure that must not be retried.
var ErrPermanent = errors.New("permanent delivery failure")

// Config configures a Transport. Every field except Sleep and Random is
// required.
type Config struct {
	// URL is the absolute envelope endpoint to post to.
	URL string
	// AuthHeaderName and AuthHeaderValue carry the project's ingestion key.
	AuthHeaderName  string
	AuthHeaderValue string
	// ContentType is the media type of the request body.
	ContentType string
	// UserAgent identifies the SDK to the server.
	UserAgent string
	// HTTPClient performs the attempts. It must already be cloned from any
	// caller-owned client and must not follow redirects.
	HTTPClient *http.Client
	// RequestTimeout bounds one HTTP attempt.
	RequestTimeout time.Duration
	// MaxAttempts is the total number of attempts, including the first.
	MaxAttempts int
	// Secrets are redacted from every returned error.
	Secrets []string
	// OnRetry is called once per retried attempt, if set.
	OnRetry func()
	// Sleep waits for a backoff delay. It defaults to a context-aware timer and
	// exists so tests can retry without real time passing.
	Sleep func(ctx context.Context, delay time.Duration) error
	// Random supplies backoff jitter in [0,1). It defaults to math/rand/v2 and
	// is never used for identifiers.
	Random func() float64
}

// Transport delivers encoded envelope bodies with bounded retries.
type Transport struct {
	config Config
}

// New returns a Transport using config, filling in the optional hooks.
func New(config Config) *Transport {
	if config.Sleep == nil {
		config.Sleep = sleepContext
	}
	if config.Random == nil {
		config.Random = rand.Float64
	}
	if config.MaxAttempts < 1 {
		config.MaxAttempts = 1
	}
	return &Transport{config: config}
}

// Send posts body, retrying temporary failures until the attempt budget is
// exhausted. The same bytes are reused for every attempt. Categories names the
// rate-limit categories present in body so that a 429 response's per-category
// delay can be honored. A returned error is always redacted and wraps
// ErrPermanent when the failure is not retryable.
func (t *Transport) Send(ctx context.Context, body []byte, categories []string) error {
	var lastErr error

	for attempt := 1; attempt <= t.config.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return errors.Join(lastErr, err)
			}
			return err
		}

		retryable, delay, err := t.attempt(ctx, body, categories)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable {
			return fmt.Errorf("%w: %w", ErrPermanent, err)
		}
		if attempt == t.config.MaxAttempts {
			break
		}

		if t.config.OnRetry != nil {
			t.config.OnRetry()
		}
		if sleepErr := t.config.Sleep(ctx, t.backoff(attempt, delay)); sleepErr != nil {
			return errors.Join(lastErr, sleepErr)
		}
	}

	return fmt.Errorf("observe: delivery failed after %d attempts: %w", t.config.MaxAttempts, lastErr)
}

// attempt performs one HTTP attempt. It reports whether the failure is
// retryable and any server-advertised delay.
func (t *Transport) attempt(ctx context.Context, body []byte, categories []string) (retryable bool, delay time.Duration, err error) {
	attemptCtx := ctx
	if t.config.RequestTimeout > 0 {
		var cancel context.CancelFunc
		attemptCtx, cancel = context.WithTimeout(ctx, t.config.RequestTimeout)
		defer cancel()
	}

	request, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, t.config.URL, bytes.NewReader(body))
	if err != nil {
		return false, 0, t.redact(fmt.Errorf("build ingest request: %w", err))
	}
	request.ContentLength = int64(len(body))
	request.Header.Set("Content-Type", t.config.ContentType)
	request.Header.Set(t.config.AuthHeaderName, t.config.AuthHeaderValue)
	if t.config.UserAgent != "" {
		request.Header.Set("User-Agent", t.config.UserAgent)
	}

	response, err := t.config.HTTPClient.Do(request)
	if err != nil {
		// A caller-cancelled parent context is not a transport fault.
		if ctx.Err() != nil {
			return false, 0, t.redact(fmt.Errorf("send envelope: %w", ctx.Err()))
		}
		return isTemporaryNetworkError(err), 0, t.redact(fmt.Errorf("send envelope: %w", err))
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode >= 200 && response.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxErrorBodyBytes))
		return false, 0, nil
	}

	snippet, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	statusErr := t.redact(fmt.Errorf(
		"ingest returned HTTP %d: %s",
		response.StatusCode,
		strings.TrimSpace(string(snippet)),
	))

	if !isRetryableStatus(response.StatusCode) {
		return false, 0, statusErr
	}
	return true, serverDelay(response, categories), statusErr
}

// backoff returns the delay before the next attempt: the server's advertised
// delay when it supplied a usable one, otherwise exponential backoff with
// jitter.
//
// An advertised delay is honored exactly as given. Truncating it would retry
// while the server's own rate-limit window is still open, spending the
// remaining attempts on responses the server has already told us it will
// reject. Only calculated backoff is capped. Every wait is context-aware, so a
// long advertised delay still cannot outlast a caller's Flush or Shutdown
// deadline.
func (t *Transport) backoff(attempt int, advertised time.Duration) time.Duration {
	if advertised > 0 {
		return advertised
	}
	exponential := float64(baseBackoff) * math.Pow(2, float64(attempt-1))
	jittered := exponential * (0.5 + 0.5*t.config.Random())
	if jittered > float64(maxBackoff) {
		return maxBackoff
	}
	return time.Duration(jittered)
}

func (t *Transport) redact(err error) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	for _, secret := range t.config.Secrets {
		if secret == "" {
			continue
		}
		message = strings.ReplaceAll(message, secret, "[redacted]")
	}
	if message == err.Error() {
		return err
	}
	return errors.New(message)
}

// isRetryableStatus reports whether an HTTP status warrants another attempt.
// Everything else, including every 3xx, is permanent.
func isRetryableStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	}
	return status >= 500 && status <= 599
}

// isTemporaryNetworkError reports whether a transport-level failure is worth
// another attempt.
//
// net/http wraps almost everything it returns in a *url.Error, which itself
// satisfies net.Error, so the interface alone says nothing about whether a
// failure is transient. Each case below is therefore classified explicitly,
// most specific first, and anything unrecognized is treated as permanent so
// that a misconfiguration fails fast instead of consuming the attempt budget.
func isTemporaryNetworkError(err error) bool {
	if err == nil {
		return false
	}
	// A redirect refused by the client's CheckRedirect is a permanent protocol
	// failure, not a transient network fault.
	if errors.Is(err, ErrRedirectBlocked) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		// A per-attempt timeout is retryable; a cancelled parent context is
		// handled by the caller before this point.
		return true
	}
	// A certificate the SDK cannot verify is a configuration fault that will
	// not resolve itself, so it is never retried.
	var certificateErr *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var invalidCertificate x509.CertificateInvalidError
	if errors.As(err, &certificateErr) ||
		errors.As(err, &unknownAuthority) ||
		errors.As(err, &hostnameErr) ||
		errors.As(err, &invalidCertificate) {
		return false
	}
	// A dial failure wraps its DNS error, so resolution is classified before
	// the surrounding operation: a name that does not exist will not begin to.
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.IsTimeout || dnsErr.IsTemporary
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	// A refused, reset, or unreachable connection is the ordinary transient
	// case while the ingest server restarts or a route flaps.
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	// The server closed the connection mid-response.
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// ErrRedirectBlocked is returned by the SDK's redirect policy so the project
// key is never forwarded to another origin.
var ErrRedirectBlocked = errors.New("observe: refusing to follow ingest redirect")

// BlockRedirects is the CheckRedirect policy every SDK HTTP client uses.
func BlockRedirects(*http.Request, []*http.Request) error {
	return ErrRedirectBlocked
}

// serverDelay returns the longest delay the response advertises for the given
// categories. Malformed values are ignored so that the caller falls back to
// exponential backoff.
func serverDelay(response *http.Response, categories []string) time.Duration {
	delay := parseRetryAfter(response.Header.Get("Retry-After"), time.Now())
	if response.StatusCode == http.StatusTooManyRequests {
		for _, raw := range response.Header.Values("X-Sentry-Rate-Limits") {
			delay = max(delay, parseSentryRateLimits(raw, categories))
		}
	}
	return delay
}

// parseRetryAfter accepts delay-seconds and HTTP-date forms, returning zero for
// anything malformed or non-positive.
func parseRetryAfter(raw string, now time.Time) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	if seconds, err := strconv.ParseFloat(trimmed, 64); err == nil {
		if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
			return 0
		}
		return time.Duration(seconds * float64(time.Second))
	}
	if deadline, err := http.ParseTime(trimmed); err == nil {
		if until := deadline.Sub(now); until > 0 {
			return until
		}
	}
	return 0
}

// parseSentryRateLimits parses the `retry_after:categories:scope` list, keeping
// the longest delay whose category list is empty or intersects categories.
func parseSentryRateLimits(raw string, categories []string) time.Duration {
	var longest time.Duration
	for entry := range strings.SplitSeq(raw, ",") {
		fields := strings.Split(strings.TrimSpace(entry), ":")
		if len(fields) == 0 || strings.TrimSpace(fields[0]) == "" {
			continue
		}
		seconds, err := strconv.ParseFloat(strings.TrimSpace(fields[0]), 64)
		if err != nil || seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
			continue
		}
		if len(fields) > 1 && !categoriesApply(fields[1], categories) {
			continue
		}
		longest = max(longest, time.Duration(seconds*float64(time.Second)))
	}
	return longest
}

func categoriesApply(rawCategories string, categories []string) bool {
	trimmed := strings.TrimSpace(rawCategories)
	if trimmed == "" {
		return true
	}
	for candidate := range strings.SplitSeq(trimmed, ";") {
		cleaned := strings.ToLower(strings.TrimSpace(candidate))
		if cleaned == "" {
			continue
		}
		if slices.Contains(categories, cleaned) {
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
