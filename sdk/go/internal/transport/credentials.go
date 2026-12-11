// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package transport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// MaxBearerTokenBytes matches the server's wire length cap for Authorization
// Bearer ingest tokens (docs/ingest-auth.md).
const MaxBearerTokenBytes = 4096

// maxRedactedTokens bounds the recent-token ring kept for error redaction so
// both active and recently rotated or expired tokens are scrubbed without
// unbounded memory growth.
const maxRedactedTokens = 16

// errInvalidCredential marks a fail-closed validation failure on a credential
// returned by a CredentialProvider. Such failures are permanent and must not
// be retried or allowed to emit an HTTP request.
var errInvalidCredential = errors.New("observe: invalid ingest credential")

// Credential is a bearer token and optional expiration returned by a
// CredentialProvider.
type Credential struct {
	Token     string
	ExpiresAt time.Time
}

// CredentialProvider fetches a bearer credential for ingest authentication.
type CredentialProvider func(ctx context.Context) (Credential, error)

type cachedCredential struct {
	token           string
	expiresAt       time.Time
	effectiveLeeway time.Duration
}

type refreshFlight struct {
	done      chan struct{}
	cancel    context.CancelFunc
	waiters   int
	finished  bool
	abandoned bool
	cred      cachedCredential
	err       error
}

// credentialManager caches bearer credentials, coalesces concurrent refreshes
// with per-waiter cancellation isolation, validates provider outputs fail-closed,
// and retains a bounded ring of recent tokens for dynamic redaction.
type credentialManager struct {
	provider CredentialProvider
	leeway   time.Duration
	clock    func() time.Time

	mu           sync.Mutex
	cached       cachedCredential
	inFlight     *refreshFlight
	recentTokens []string
}

func newCredentialManager(provider CredentialProvider, leeway time.Duration, clock func() time.Time) *credentialManager {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	if leeway < 0 {
		leeway = 0
	}
	return &credentialManager{
		provider: provider,
		leeway:   leeway,
		clock:    clock,
	}
}

func (m *credentialManager) now() time.Time {
	return m.clock().UTC()
}

// get returns a fresh bearer token, refreshing proactively when the cached
// token is missing or within its effective refresh leeway.
func (m *credentialManager) get(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	m.mu.Lock()
	if isFreshCredential(m.cached, m.now()) {
		token := m.cached.token
		m.mu.Unlock()
		return token, nil
	}
	flight := m.joinOrStartFlightLocked()
	m.mu.Unlock()

	return m.awaitFlight(ctx, flight)
}

// refreshAfterUnauthorized invalidates the cached credential if it still
// matches rejectedToken, then returns either a newer already-cached fresh token
// or the result of a coalesced refresh.
func (m *credentialManager) refreshAfterUnauthorized(ctx context.Context, rejectedToken string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	m.mu.Lock()
	now := m.now()
	if m.cached.token != "" && m.cached.token != rejectedToken && isFreshCredential(m.cached, now) {
		token := m.cached.token
		m.mu.Unlock()
		return token, nil
	}
	if m.cached.token == rejectedToken {
		m.cached = cachedCredential{}
	}
	flight := m.joinOrStartFlightLocked()
	m.mu.Unlock()

	return m.awaitFlight(ctx, flight)
}

// invalidateIfMatches clears the cached credential only when it matches token,
// preserving any newer token refreshed concurrently.
func (m *credentialManager) invalidateIfMatches(token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	if m.cached.token == token {
		m.cached = cachedCredential{}
	}
	m.mu.Unlock()
}

// redactionSecrets returns a copy of the active and recent tokens that must be
// scrubbed from all returned errors.
func (m *credentialManager) redactionSecrets() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.recentTokens) == 0 && m.cached.token == "" {
		return nil
	}
	secrets := make([]string, len(m.recentTokens), len(m.recentTokens)+1)
	copy(secrets, m.recentTokens)
	if m.cached.token != "" && !slices.Contains(secrets, m.cached.token) {
		secrets = append(secrets, m.cached.token)
	}
	return secrets
}

func (m *credentialManager) joinOrStartFlightLocked() *refreshFlight {
	if m.inFlight != nil {
		m.inFlight.waiters++
		return m.inFlight
	}
	flightCtx, cancel := context.WithCancel(context.Background())
	flight := &refreshFlight{
		done:    make(chan struct{}),
		cancel:  cancel,
		waiters: 1,
	}
	m.inFlight = flight
	go m.runFlight(flight, flightCtx)
	return flight
}

func (m *credentialManager) runFlight(flight *refreshFlight, flightCtx context.Context) {
	var (
		rawCred Credential
		callErr error
	)
	defer func() {
		flight.cancel()
		if recovered := recover(); recovered != nil {
			callErr = fmt.Errorf("%w: credential provider panicked", errInvalidCredential)
		}

		// Record any non-empty token returned by the provider—even when
		// malformed, oversized, expired, or paired with an error—so it can
		// never leak into returned errors or callbacks.
		m.recordSecret(rawCred.Token)

		now := m.now()
		var (
			validated cachedCredential
			resultErr error
		)
		if callErr != nil {
			resultErr = scrubRawTokenFromError(callErr, rawCred.Token)
		} else {
			validated, resultErr = m.validateCredential(rawCred, now)
		}

		m.mu.Lock()
		flight.cred = validated
		flight.err = resultErr
		flight.finished = true
		if m.inFlight == flight {
			m.inFlight = nil
		}
		if !flight.abandoned && resultErr == nil {
			m.cached = validated
		}
		close(flight.done)
		m.mu.Unlock()
	}()

	rawCred, callErr = m.provider(flightCtx)
}

func (m *credentialManager) awaitFlight(ctx context.Context, flight *refreshFlight) (string, error) {
	select {
	case <-flight.done:
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if flight.err != nil {
			return "", flight.err
		}
		return flight.cred.token, nil
	case <-ctx.Done():
		m.leaveFlight(flight)
		return "", ctx.Err()
	}
}

func (m *credentialManager) leaveFlight(flight *refreshFlight) {
	var cancel context.CancelFunc
	m.mu.Lock()
	if !flight.finished {
		flight.waiters--
		if flight.waiters == 0 {
			flight.abandoned = true
			if m.inFlight == flight {
				m.inFlight = nil
			}
			cancel = flight.cancel
		}
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *credentialManager) validateCredential(cred Credential, now time.Time) (cachedCredential, error) {
	if strings.TrimSpace(cred.Token) == "" {
		return cachedCredential{}, fmt.Errorf("%w: token must not be empty", errInvalidCredential)
	}
	if hasInvalidTokenChars(cred.Token) {
		return cachedCredential{}, fmt.Errorf("%w: token must not contain whitespace or control characters", errInvalidCredential)
	}
	if len(cred.Token) > MaxBearerTokenBytes {
		return cachedCredential{}, fmt.Errorf("%w: token exceeds maximum length of %d bytes", errInvalidCredential, MaxBearerTokenBytes)
	}
	if !cred.ExpiresAt.IsZero() && !cred.ExpiresAt.After(now) {
		return cachedCredential{}, fmt.Errorf("%w: token is already expired", errInvalidCredential)
	}

	effectiveLeeway := m.leeway
	if cred.ExpiresAt.IsZero() {
		effectiveLeeway = 0
	} else {
		remaining := cred.ExpiresAt.Sub(now)
		if effectiveLeeway > 0 && remaining <= effectiveLeeway {
			// Short-TTL credentials whose remaining lifetime is within the
			// configured leeway are still used for the current attempt instead
			// of looping, and refreshed halfway through their remaining life.
			effectiveLeeway = min(effectiveLeeway, remaining/2)
		}
	}

	return cachedCredential{
		token:           cred.Token,
		expiresAt:       cred.ExpiresAt.UTC(),
		effectiveLeeway: effectiveLeeway,
	}, nil
}

func (m *credentialManager) recordSecret(token string) {
	if !hasVisibleSecretContent(token) || len(token) > maxErrorBodyBytes {
		return
	}
	m.recordSecretEntry(token)
	if trimmed := strings.TrimSpace(token); trimmed != token && hasVisibleSecretContent(trimmed) {
		m.recordSecretEntry(trimmed)
	}
}

func (m *credentialManager) recordSecretEntry(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existingIndex := slices.Index(m.recentTokens, token); existingIndex >= 0 {
		if existingIndex < len(m.recentTokens)-1 {
			m.recentTokens = append(m.recentTokens[:existingIndex], m.recentTokens[existingIndex+1:]...)
			m.recentTokens = append(m.recentTokens, token)
		}
		return
	}
	if len(m.recentTokens) >= maxRedactedTokens {
		copy(m.recentTokens, m.recentTokens[1:])
		m.recentTokens[len(m.recentTokens)-1] = token
		return
	}
	m.recentTokens = append(m.recentTokens, token)
}

func scrubRawTokenFromError(err error, token string) error {
	if err == nil || !hasVisibleSecretContent(token) {
		return err
	}
	original := err.Error()
	message := strings.ReplaceAll(original, token, "[redacted]")
	if trimmed := strings.TrimSpace(token); trimmed != token && hasVisibleSecretContent(trimmed) {
		message = strings.ReplaceAll(message, trimmed, "[redacted]")
	}
	if message == original {
		return err
	}
	return newRedactedError(message, err)
}

func hasVisibleSecretContent(value string) bool {
	return strings.ContainsFunc(value, func(character rune) bool {
		return !unicode.IsSpace(character) && !unicode.IsControl(character)
	})
}

func isFreshCredential(cred cachedCredential, now time.Time) bool {
	if cred.token == "" {
		return false
	}
	if cred.expiresAt.IsZero() {
		return true
	}
	return now.Add(cred.effectiveLeeway).Before(cred.expiresAt)
}

func hasInvalidTokenChars(value string) bool {
	return strings.ContainsFunc(value, func(character rune) bool {
		return unicode.IsSpace(character) || unicode.IsControl(character)
	})
}
