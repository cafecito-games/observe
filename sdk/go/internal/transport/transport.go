// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package transport owns the SDK's HTTP delivery attempts: request
// construction, refreshable bearer credential management, retry
// classification, backoff, rate-limit delay parsing, bounded error-body reads,
// and redaction of project keys and bearer tokens.
package transport

import (
	"bytes"
	"cmp"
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
	"unicode"
	"unicode/utf8"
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

// Config configures a Transport. URL, ContentType, HTTPClient, and at least one
// of AuthHeaderName/AuthHeaderValue or CredentialProvider are required.
type Config struct {
	// URL is the absolute envelope endpoint to post to.
	URL string
	// AuthHeaderName and AuthHeaderValue carry the project's static ingestion
	// key when configured. Both may be empty when CredentialProvider is set.
	AuthHeaderName  string
	AuthHeaderValue string
	// CredentialProvider, when set, supplies bearer credentials sent via
	// Authorization: Bearer <token>.
	CredentialProvider CredentialProvider
	// CredentialRefreshLeeway is how far before ExpiresAt a cached credential
	// is proactively refreshed.
	CredentialRefreshLeeway time.Duration
	// ContentType is the media type of the request body.
	ContentType string
	// UserAgent identifies the SDK to the server.
	UserAgent string
	// HTTPClient performs the attempts. It must already be cloned from any
	// caller-owned client and must not follow redirects.
	HTTPClient *http.Client
	// RequestTimeout bounds one HTTP attempt or credential refresh call.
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
	// Clock returns the current time. It defaults to time.Now().UTC() and
	// exists so tests can exercise expiry and leeway deterministically.
	Clock func() time.Time
}

// Transport delivers encoded envelope bodies with bounded retries.
type Transport struct {
	config      Config
	credentials *credentialManager
}

// New returns a Transport using config, filling in the optional hooks.
func New(config Config) *Transport {
	if config.Sleep == nil {
		config.Sleep = sleepContext
	}
	if config.Random == nil {
		config.Random = rand.Float64
	}
	if config.Clock == nil {
		config.Clock = func() time.Time { return time.Now().UTC() }
	}
	if config.MaxAttempts < 1 {
		config.MaxAttempts = 1
	}

	var credentials *credentialManager
	if config.CredentialProvider != nil {
		credentials = newCredentialManager(
			config.CredentialProvider,
			config.CredentialRefreshLeeway,
			config.Clock,
		)
	}
	return &Transport{
		config:      config,
		credentials: credentials,
	}
}

type attemptResult struct {
	retryable    bool
	unauthorized bool
	usedToken    string
	delay        time.Duration
	err          error
}

// Send posts body, retrying temporary failures until the attempt budget is
// exhausted. The same bytes are reused for every attempt. Categories names the
// rate-limit categories present in body so that a 429 response's per-category
// delay can be honored. A returned error is always redacted and wraps
// ErrPermanent when the failure is not retryable.
func (t *Transport) Send(ctx context.Context, body []byte, categories []string) error {
	var (
		lastErr       error
		authRefreshed bool
		forcedToken   string
	)

	for attempt := 1; attempt <= t.config.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return t.redact(errors.Join(lastErr, err))
			}
			return t.redact(err)
		}

		result := t.attempt(ctx, body, categories, forcedToken)
		forcedToken = ""
		if result.err == nil {
			return nil
		}
		lastErr = result.err

		if result.unauthorized && t.credentials != nil {
			if authRefreshed || attempt == t.config.MaxAttempts {
				t.credentials.invalidateIfMatches(result.usedToken)
				return t.redact(fmt.Errorf("%w: %w", ErrPermanent, lastErr))
			}
			authRefreshed = true
			nextToken, refreshErr := t.refreshAfterUnauthorized(ctx, result.usedToken)
			if refreshErr != nil {
				if ctx.Err() != nil {
					return t.redact(errors.Join(lastErr, ctx.Err()))
				}
				return t.redact(fmt.Errorf("%w: %w", ErrPermanent, fmt.Errorf("%w: refresh ingest credential: %w", lastErr, refreshErr)))
			}
			if nextToken == result.usedToken {
				t.credentials.invalidateIfMatches(result.usedToken)
				return t.redact(fmt.Errorf("%w: %w: credential provider returned unchanged token after 401", ErrPermanent, lastErr))
			}
			forcedToken = nextToken
			if t.config.OnRetry != nil {
				t.config.OnRetry()
			}
			continue
		}

		if !result.retryable {
			return t.redact(fmt.Errorf("%w: %w", ErrPermanent, lastErr))
		}
		if attempt == t.config.MaxAttempts {
			break
		}

		if t.config.OnRetry != nil {
			t.config.OnRetry()
		}
		if sleepErr := t.config.Sleep(ctx, t.backoff(attempt, result.delay)); sleepErr != nil {
			return t.redact(errors.Join(lastErr, sleepErr))
		}
	}

	return t.redact(fmt.Errorf("observe: delivery failed after %d attempts: %w", t.config.MaxAttempts, lastErr))
}

func (t *Transport) refreshAfterUnauthorized(ctx context.Context, rejectedToken string) (string, error) {
	refreshCtx := ctx
	if t.config.RequestTimeout > 0 {
		var cancel context.CancelFunc
		refreshCtx, cancel = context.WithTimeout(ctx, t.config.RequestTimeout)
		defer cancel()
	}
	return t.credentials.refreshAfterUnauthorized(refreshCtx, rejectedToken)
}

// attempt performs one HTTP attempt. It reports whether the failure is
// retryable, whether the server refused the credential with 401, and any
// server-advertised delay.
func (t *Transport) attempt(ctx context.Context, body []byte, categories []string, forcedToken string) attemptResult {
	attemptCtx := ctx
	if t.config.RequestTimeout > 0 {
		var cancel context.CancelFunc
		attemptCtx, cancel = context.WithTimeout(ctx, t.config.RequestTimeout)
		defer cancel()
	}

	bearerToken := forcedToken
	if bearerToken == "" && t.credentials != nil {
		token, err := t.credentials.get(attemptCtx)
		if err != nil {
			if ctx.Err() != nil {
				return attemptResult{err: t.redact(fmt.Errorf("fetch ingest credential: %w", ctx.Err()))}
			}
			if errors.Is(err, errInvalidCredential) {
				return attemptResult{err: t.redact(err)}
			}
			return attemptResult{retryable: true, err: t.redact(fmt.Errorf("fetch ingest credential: %w", err))}
		}
		bearerToken = token
	}

	request, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, t.config.URL, bytes.NewReader(body))
	if err != nil {
		return attemptResult{usedToken: bearerToken, err: t.redact(fmt.Errorf("build ingest request: %w", err))}
	}
	request.ContentLength = int64(len(body))
	request.Header.Set("Content-Type", t.config.ContentType)
	if t.config.AuthHeaderName != "" && t.config.AuthHeaderValue != "" {
		request.Header.Set(t.config.AuthHeaderName, t.config.AuthHeaderValue)
	}
	if bearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	if t.config.UserAgent != "" {
		request.Header.Set("User-Agent", t.config.UserAgent)
	}

	response, err := t.config.HTTPClient.Do(request)
	if err != nil {
		// A caller-cancelled parent context is not a transport fault.
		if ctx.Err() != nil {
			return attemptResult{usedToken: bearerToken, err: t.redact(fmt.Errorf("send envelope: %w", ctx.Err()))}
		}
		return attemptResult{
			retryable: isTemporaryNetworkError(err),
			usedToken: bearerToken,
			err:       t.redact(fmt.Errorf("send envelope: %w", err)),
		}
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode >= 200 && response.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxErrorBodyBytes))
		return attemptResult{}
	}

	snippet, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBodyBytes))
	statusErr := t.redact(fmt.Errorf(
		"ingest returned HTTP %d: %s",
		response.StatusCode,
		strings.TrimSpace(string(snippet)),
	))

	if response.StatusCode == http.StatusUnauthorized {
		return attemptResult{
			unauthorized: true,
			usedToken:    bearerToken,
			err:          statusErr,
		}
	}
	if !isRetryableStatus(response.StatusCode) {
		return attemptResult{usedToken: bearerToken, err: statusErr}
	}
	return attemptResult{
		retryable: true,
		usedToken: bearerToken,
		delay:     t.serverDelay(response, categories),
		err:       statusErr,
	}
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
	original := err.Error()
	message := original

	var dynamicSecrets []string
	if t.credentials != nil {
		dynamicSecrets = t.credentials.redactionSecrets()
	}
	secrets := make([]string, 0, len(t.config.Secrets)+len(dynamicSecrets))
	for _, secret := range t.config.Secrets {
		if secret != "" {
			secrets = append(secrets, secret)
		}
	}
	for _, secret := range dynamicSecrets {
		if secret != "" {
			secrets = append(secrets, secret)
		}
	}
	slices.SortFunc(secrets, func(left, right string) int {
		return cmp.Compare(len(right), len(left))
	})
	for _, secret := range secrets {
		message = strings.ReplaceAll(message, secret, "[redacted]")
	}
	message = redactBearerTokens(message)
	if message == original {
		return err
	}
	return newRedactedError(message, err)
}

type redactedError struct {
	message   string
	sentinels []error
}

func newRedactedError(message string, original error) error {
	knownSentinels := []error{
		ErrPermanent,
		ErrRedirectBlocked,
		context.Canceled,
		context.DeadlineExceeded,
	}
	var matched []error
	for _, sentinel := range knownSentinels {
		if errors.Is(original, sentinel) {
			matched = append(matched, sentinel)
		}
	}
	return &redactedError{
		message:   message,
		sentinels: matched,
	}
}

func (e *redactedError) Error() string {
	return e.message
}

func (e *redactedError) Is(target error) bool {
	for _, sentinel := range e.sentinels {
		if errors.Is(sentinel, target) {
			return true
		}
	}
	return false
}

// redactBearerTokens replaces any raw credential following a "Bearer " scheme
// token (ASCII case-insensitive) with "[redacted]" so tokens embedded in
// upstream errors or server responses never leak even before they enter the
// cache ring. Scanning operates strictly on original-string byte offsets so
// Unicode case-folding length changes can never cause out-of-bounds slicing.
func redactBearerTokens(message string) string {
	const schemeLen = len("bearer ")
	var builder strings.Builder
	copied := 0

	for index := 0; index < len(message); {
		if hasASCIIBearerPrefix(message[index:]) && (index == 0 || !isBearerWordChar(message[index-1])) {
			tokenStart := index + schemeLen
			for tokenStart < len(message) && message[tokenStart] == ' ' {
				tokenStart++
			}
			if strings.HasPrefix(message[tokenStart:], "[redacted]") {
				index = tokenStart + len("[redacted]")
				continue
			}

			tokenEnd := tokenStart
			for tokenEnd < len(message) {
				character, size := utf8.DecodeRuneInString(message[tokenEnd:])
				if isBearerTokenDelimiter(character) {
					break
				}
				tokenEnd += size
			}
			if tokenEnd > tokenStart {
				if copied == 0 {
					builder.Grow(len(message))
				}
				builder.WriteString(message[copied:tokenStart])
				builder.WriteString("[redacted]")
				copied = tokenEnd
				index = tokenEnd
				continue
			}
			index = tokenEnd
			continue
		}
		_, size := utf8.DecodeRuneInString(message[index:])
		index += size
	}

	if copied == 0 {
		return message
	}
	builder.WriteString(message[copied:])
	return builder.String()
}

func hasASCIIBearerPrefix(value string) bool {
	if len(value) < 7 || value[6] != ' ' {
		return false
	}
	return (value[0] == 'b' || value[0] == 'B') &&
		(value[1] == 'e' || value[1] == 'E') &&
		(value[2] == 'a' || value[2] == 'A') &&
		(value[3] == 'r' || value[3] == 'R') &&
		(value[4] == 'e' || value[4] == 'E') &&
		(value[5] == 'r' || value[5] == 'R')
}

func isBearerWordChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_'
}

func isBearerTokenDelimiter(character rune) bool {
	if unicode.IsSpace(character) || unicode.IsControl(character) {
		return true
	}
	switch character {
	case '"', '\'', ',', ';', ')', ']', '}', '>', '\\':
		return true
	default:
		return false
	}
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
func (t *Transport) serverDelay(response *http.Response, categories []string) time.Duration {
	delay := parseRetryAfter(response.Header.Get("Retry-After"), t.config.Clock().UTC())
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
