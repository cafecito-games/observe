// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package transport

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(initial time.Time) *fakeClock {
	return &fakeClock{now: initial.UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

func TestCredentialManagerCoalescesConcurrentRefreshOnInitialAndExpiry(t *testing.T) {
	t.Parallel()

	clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

	var calls atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 1)

	manager := newCredentialManager(func(ctx context.Context) (Credential, error) {
		call := calls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return Credential{}, ctx.Err()
		}
		return Credential{
			Token:     fmt.Sprintf("token-v%d", call),
			ExpiresAt: clock.Now().Add(5 * time.Minute),
		}, nil
	}, 30*time.Second, clock.Now)

	const goroutines = 12
	results := make([]string, goroutines)
	errs := make([]error, goroutines)

	var waiting sync.WaitGroup
	for index := range goroutines {
		waiting.Add(1)
		go func(slot int) {
			defer waiting.Done()
			results[slot], errs[slot] = manager.get(context.Background())
		}(index)
	}

	<-started
	// Wait until all callers are parked on the single flight.
	require.Eventually(t, func() bool {
		manager.mu.Lock()
		defer manager.mu.Unlock()
		return manager.inFlight != nil && manager.inFlight.waiters == goroutines
	}, 5*time.Second, time.Millisecond)

	close(gate)
	waiting.Wait()

	assert.Equal(t, int32(1), calls.Load(), "concurrent initial fetches must coalesce to one provider call")
	for index := range goroutines {
		require.NoError(t, errs[index])
		assert.Equal(t, "token-v1", results[index])
	}

	// Advance into the proactive refresh leeway and race again.
	clock.Advance(4*time.Minute + 30*time.Second)

	gate2 := make(chan struct{})
	started2 := make(chan struct{}, 1)
	manager.provider = func(ctx context.Context) (Credential, error) {
		call := calls.Add(1)
		select {
		case started2 <- struct{}{}:
		default:
		}
		select {
		case <-gate2:
		case <-ctx.Done():
			return Credential{}, ctx.Err()
		}
		return Credential{
			Token:     fmt.Sprintf("token-v%d", call),
			ExpiresAt: clock.Now().Add(5 * time.Minute),
		}, nil
	}

	for index := range goroutines {
		waiting.Add(1)
		go func(slot int) {
			defer waiting.Done()
			results[slot], errs[slot] = manager.get(context.Background())
		}(index)
	}

	<-started2
	require.Eventually(t, func() bool {
		manager.mu.Lock()
		defer manager.mu.Unlock()
		return manager.inFlight != nil && manager.inFlight.waiters == goroutines
	}, 5*time.Second, time.Millisecond)

	close(gate2)
	waiting.Wait()

	assert.Equal(t, int32(2), calls.Load(), "concurrent expiry refreshes must coalesce to one provider call")
	for index := range goroutines {
		require.NoError(t, errs[index])
		assert.Equal(t, "token-v2", results[index])
	}
}

func TestCredentialManagerWaiterCancellationIsolationAndAllCancel(t *testing.T) {
	t.Parallel()

	clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

	t.Run("cancelling one waiter leaves live waiters intact", func(t *testing.T) {
		t.Parallel()

		providerStarted := make(chan struct{})
		releaseProvider := make(chan struct{})
		var providerCanceled atomic.Bool

		manager := newCredentialManager(func(ctx context.Context) (Credential, error) {
			close(providerStarted)
			select {
			case <-releaseProvider:
				return Credential{Token: "fresh-token", ExpiresAt: clock.Now().Add(5 * time.Minute)}, nil
			case <-ctx.Done():
				providerCanceled.Store(true)
				return Credential{}, ctx.Err()
			}
		}, 30*time.Second, clock.Now)

		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()

		err1Ch := make(chan error, 1)
		go func() {
			_, err := manager.get(ctx1)
			err1Ch <- err
		}()

		<-providerStarted

		tok2Ch := make(chan string, 1)
		err2Ch := make(chan error, 1)
		go func() {
			tok, err := manager.get(context.Background())
			tok2Ch <- tok
			err2Ch <- err
		}()

		require.Eventually(t, func() bool {
			manager.mu.Lock()
			defer manager.mu.Unlock()
			return manager.inFlight != nil && manager.inFlight.waiters == 2
		}, 5*time.Second, time.Millisecond)

		cancel1()
		require.ErrorIs(t, <-err1Ch, context.Canceled)
		assert.False(t, providerCanceled.Load(), "cancelling one waiter must not cancel provider while live waiters remain")

		close(releaseProvider)
		require.NoError(t, <-err2Ch)
		assert.Equal(t, "fresh-token", <-tok2Ch)
	})

	t.Run("cancelling all waiters cancels provider and allows fresh retry", func(t *testing.T) {
		t.Parallel()

		firstStarted := make(chan struct{})
		firstCanceled := make(chan struct{})
		var calls atomic.Int32

		manager := newCredentialManager(func(ctx context.Context) (Credential, error) {
			call := calls.Add(1)
			if call == 1 {
				close(firstStarted)
				<-ctx.Done()
				close(firstCanceled)
				return Credential{}, ctx.Err()
			}
			return Credential{Token: "recovered-token", ExpiresAt: clock.Now().Add(5 * time.Minute)}, nil
		}, 30*time.Second, clock.Now)

		ctx1, cancel1 := context.WithCancel(context.Background())
		ctx2, cancel2 := context.WithCancel(context.Background())

		err1Ch := make(chan error, 1)
		err2Ch := make(chan error, 1)
		go func() { _, err := manager.get(ctx1); err1Ch <- err }()
		<-firstStarted
		go func() { _, err := manager.get(ctx2); err2Ch <- err }()

		require.Eventually(t, func() bool {
			manager.mu.Lock()
			defer manager.mu.Unlock()
			return manager.inFlight != nil && manager.inFlight.waiters == 2
		}, 5*time.Second, time.Millisecond)

		cancel1()
		require.ErrorIs(t, <-err1Ch, context.Canceled)
		select {
		case <-firstCanceled:
			t.Fatal("provider was cancelled while second waiter was still active")
		default:
		}

		cancel2()
		require.ErrorIs(t, <-err2Ch, context.Canceled)

		select {
		case <-firstCanceled:
		case <-time.After(5 * time.Second):
			t.Fatal("provider context was not cancelled when all waiters left")
		}

		// A fresh caller must immediately start a new flight and succeed.
		token, err := manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "recovered-token", token)
		assert.Equal(t, int32(2), calls.Load())
	})

	t.Run("already cancelled context does not invoke provider", func(t *testing.T) {
		t.Parallel()

		var calls atomic.Int32
		manager := newCredentialManager(func(context.Context) (Credential, error) {
			calls.Add(1)
			return Credential{Token: "unused"}, nil
		}, 30*time.Second, clock.Now)

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := manager.get(ctx)
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, calls.Load())
	})
}

func TestCredentialManagerProactiveRefreshAndShortTTLNonLooping(t *testing.T) {
	t.Parallel()

	t.Run("proactive refresh at ExpiresAt minus leeway", func(t *testing.T) {
		t.Parallel()

		clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
		var calls atomic.Int32
		manager := newCredentialManager(func(context.Context) (Credential, error) {
			call := calls.Add(1)
			return Credential{
				Token:     fmt.Sprintf("tok-%d", call),
				ExpiresAt: clock.Now().Add(2 * time.Minute),
			}, nil
		}, 30*time.Second, clock.Now)

		tok, err := manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "tok-1", tok)

		// Just before the leeway window: still fresh.
		clock.Advance(89 * time.Second)
		tok, err = manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "tok-1", tok)
		assert.Equal(t, int32(1), calls.Load())

		// Exactly at ExpiresAt - leeway: proactively refreshes.
		clock.Advance(1 * time.Second)
		tok, err = manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "tok-2", tok)
		assert.Equal(t, int32(2), calls.Load())
	})

	t.Run("short TTL within leeway does not loop and uses half remaining leeway", func(t *testing.T) {
		t.Parallel()

		clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
		var calls atomic.Int32
		manager := newCredentialManager(func(context.Context) (Credential, error) {
			call := calls.Add(1)
			return Credential{
				Token:     fmt.Sprintf("short-%d", call),
				ExpiresAt: clock.Now().Add(10 * time.Second),
			}, nil
		}, 30*time.Second, clock.Now)

		// Initial fetch returns short-1 (remaining=10s <= leeway=30s -> effectiveLeeway=5s).
		tok, err := manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "short-1", tok)
		assert.Equal(t, int32(1), calls.Load())

		// Immediate reuse and reuse before half-life must stay cached (no refresh loop).
		tok, err = manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "short-1", tok)
		assert.Equal(t, int32(1), calls.Load())

		clock.Advance(4 * time.Second)
		tok, err = manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "short-1", tok)
		assert.Equal(t, int32(1), calls.Load())

		// At 5s elapsed (remaining == effectiveLeeway == 5s), refreshes once.
		clock.Advance(1 * time.Second)
		tok, err = manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "short-2", tok)
		assert.Equal(t, int32(2), calls.Load())
	})

	t.Run("zero ExpiresAt stays cached until invalidated", func(t *testing.T) {
		t.Parallel()

		clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
		var calls atomic.Int32
		manager := newCredentialManager(func(context.Context) (Credential, error) {
			call := calls.Add(1)
			return Credential{Token: fmt.Sprintf("private-key-%d", call)}, nil
		}, 30*time.Second, clock.Now)

		tok, err := manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "private-key-1", tok)

		clock.Advance(48 * time.Hour)
		tok, err = manager.get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "private-key-1", tok)
		assert.Equal(t, int32(1), calls.Load())

		tok, err = manager.refreshAfterUnauthorized(context.Background(), "private-key-1")
		require.NoError(t, err)
		assert.Equal(t, "private-key-2", tok)
		assert.Equal(t, int32(2), calls.Load())
	})
}

func TestCredentialManager401InvalidationDoesNotClobberNewerToken(t *testing.T) {
	t.Parallel()

	clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	var calls atomic.Int32
	manager := newCredentialManager(func(context.Context) (Credential, error) {
		call := calls.Add(1)
		return Credential{
			Token:     fmt.Sprintf("tok-%d", call),
			ExpiresAt: clock.Now().Add(5 * time.Minute),
		}, nil
	}, 30*time.Second, clock.Now)

	tok1, err := manager.get(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "tok-1", tok1)

	// First caller invalidates tok-1 and obtains tok-2.
	tok2, err := manager.refreshAfterUnauthorized(context.Background(), "tok-1")
	require.NoError(t, err)
	assert.Equal(t, "tok-2", tok2)
	assert.Equal(t, int32(2), calls.Load())

	// Second concurrent caller reporting a stale 401 on tok-1 gets tok-2 without
	// invalidating tok-2 or invoking the provider again.
	tokAgain, err := manager.refreshAfterUnauthorized(context.Background(), "tok-1")
	require.NoError(t, err)
	assert.Equal(t, "tok-2", tokAgain)
	assert.Equal(t, int32(2), calls.Load())
}

func TestTransportFailClosedProviderOutputsSendZeroHTTPRequests(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	invalidCases := map[string]Credential{
		"empty token":        {Token: ""},
		"whitespace only":    {Token: "   \t  "},
		"leading space":      {Token: " tok-secret"},
		"embedded space":     {Token: "tok secret"},
		"newline":            {Token: "tok\nsecret"},
		"carriage return":    {Token: "tok\rsecret"},
		"control char":       {Token: "tok\x00secret"},
		"delete char":        {Token: "tok\x7fsecret"},
		"oversized 4097B":    {Token: strings.Repeat("a", MaxBearerTokenBytes+1)},
		"expired equal now":  {Token: "expired-equal-token", ExpiresAt: now},
		"expired before now": {Token: "expired-past-token", ExpiresAt: now.Add(-time.Second)},
	}

	for name, badCred := range invalidCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var httpCalls atomic.Int32
			var providerCalls atomic.Int32
			tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
				httpCalls.Add(1)
				return statusResponse(http.StatusOK, "{}", nil), nil
			})

			sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
				config.AuthHeaderName = ""
				config.AuthHeaderValue = ""
				config.Secrets = nil
				config.Clock = func() time.Time { return now }
				config.CredentialProvider = func(context.Context) (Credential, error) {
					providerCalls.Add(1)
					return badCred, nil
				}
			})

			err := sender.Send(context.Background(), []byte("payload"), nil)
			require.Error(t, err)
			require.ErrorIs(t, err, ErrPermanent)
			assert.Zero(t, httpCalls.Load(), "must send zero HTTP requests on invalid credential")
			assert.Equal(t, int32(1), providerCalls.Load(), "invalid credential output must fail closed without retrying")
			assert.Zero(t, *retries)
			assert.Empty(t, sleeper.recorded())
			if strings.TrimSpace(badCred.Token) != "" {
				assert.NotContains(t, err.Error(), badCred.Token, "raw token must not appear in error")
			}
		})
	}

	t.Run("exact 4096 byte token is accepted", func(t *testing.T) {
		t.Parallel()

		exactToken := strings.Repeat("b", MaxBearerTokenBytes)
		var gotAuth string
		tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			gotAuth = request.Header.Get("Authorization")
			return statusResponse(http.StatusOK, "{}", nil), nil
		})

		sender, _, _ := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				return Credential{Token: exactToken, ExpiresAt: now.Add(time.Minute)}, nil
			}
		})

		require.NoError(t, sender.Send(context.Background(), []byte("payload"), nil))
		assert.Equal(t, "Bearer "+exactToken, gotAuth)
	})

	t.Run("provider error retries within MaxAttempts and sends zero HTTP requests", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		var providerCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusOK, "{}", nil), nil
		})

		sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 3
			config.CredentialProvider = func(context.Context) (Credential, error) {
				providerCalls.Add(1)
				return Credential{}, errors.New("auth backend unavailable for Bearer never-seen-secret-token")
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrPermanent)
		assert.Zero(t, httpCalls.Load())
		assert.Equal(t, int32(3), providerCalls.Load())
		assert.Equal(t, 2, *retries)
		assert.Len(t, sleeper.recorded(), 2)
		assert.NotContains(t, err.Error(), "never-seen-secret-token")
		assert.Contains(t, err.Error(), "[redacted]")
	})

	t.Run("provider panic fails closed without HTTP request", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusOK, "{}", nil), nil
		})

		sender, _, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.CredentialProvider = func(context.Context) (Credential, error) {
				panic("provider exploded")
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.Zero(t, httpCalls.Load())
		assert.Zero(t, *retries)
	})
}

func TestTransportServerRefusals401And403And429(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("401 triggers single refresh and succeeds", func(t *testing.T) {
		t.Parallel()

		var seenTokens []string
		tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			auth := request.Header.Get("Authorization")
			seenTokens = append(seenTokens, auth)
			assert.Empty(t, request.Header.Get("X-Sentry-Auth"))
			if auth == "Bearer token-stale" {
				return statusResponse(http.StatusUnauthorized, "invalid or missing ingest credential", http.Header{
					"Www-Authenticate": []string{"Bearer"},
				}), nil
			}
			return statusResponse(http.StatusOK, "{}", nil), nil
		})

		var providerCalls atomic.Int32
		sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				if providerCalls.Add(1) == 1 {
					return Credential{Token: "token-stale", ExpiresAt: now.Add(5 * time.Minute)}, nil
				}
				return Credential{Token: "token-fresh", ExpiresAt: now.Add(5 * time.Minute)}, nil
			}
		})

		require.NoError(t, sender.Send(context.Background(), []byte("payload"), nil))
		assert.Equal(t, []string{"Bearer token-stale", "Bearer token-fresh"}, seenTokens)
		assert.Equal(t, int32(2), providerCalls.Load())
		assert.Equal(t, 1, *retries)
		assert.Empty(t, sleeper.recorded(), "401 refresh retry should not wait exponential backoff")
	})

	t.Run("401 identical token fails fast permanently", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusUnauthorized, "unauthorized", nil), nil
		})

		var providerCalls atomic.Int32
		sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 5
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				providerCalls.Add(1)
				return Credential{Token: "unchanged-secret", ExpiresAt: now.Add(5 * time.Minute)}, nil
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.Equal(t, int32(1), httpCalls.Load(), "must not resend identical rejected token")
		assert.Equal(t, int32(2), providerCalls.Load())
		assert.Zero(t, *retries)
		assert.Empty(t, sleeper.recorded())
		assert.NotContains(t, err.Error(), "unchanged-secret")
	})

	t.Run("401 persistent failure stops after one forced refresh", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusUnauthorized, "still unauthorized", nil), nil
		})

		var providerCalls atomic.Int32
		sender, _, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 5
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				call := providerCalls.Add(1)
				return Credential{Token: fmt.Sprintf("tok-%d", call), ExpiresAt: now.Add(5 * time.Minute)}, nil
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.Equal(t, int32(2), httpCalls.Load(), "at most 1 forced 401 refresh per delivery")
		assert.Equal(t, int32(2), providerCalls.Load())
		assert.Equal(t, 1, *retries)
	})

	t.Run("401 respects MaxAttempts ceiling of 1", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusUnauthorized, "unauthorized", nil), nil
		})

		var providerCalls atomic.Int32
		sender, _, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 1
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				call := providerCalls.Add(1)
				return Credential{Token: fmt.Sprintf("tok-%d", call), ExpiresAt: now.Add(5 * time.Minute)}, nil
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.Equal(t, int32(1), httpCalls.Load())
		assert.Equal(t, int32(1), providerCalls.Load(), "must not refresh when MaxAttempts is already exhausted")
		assert.Zero(t, *retries)
	})

	t.Run("401 after prior 503 respects MaxAttempts ceiling", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			if httpCalls.Add(1) == 1 {
				return statusResponse(http.StatusServiceUnavailable, "try later", nil), nil
			}
			return statusResponse(http.StatusUnauthorized, "unauthorized", nil), nil
		})

		var providerCalls atomic.Int32
		sender, _, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 2
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				call := providerCalls.Add(1)
				return Credential{Token: fmt.Sprintf("tok-%d", call), ExpiresAt: now.Add(5 * time.Minute)}, nil
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.Equal(t, int32(2), httpCalls.Load())
		assert.Equal(t, int32(1), providerCalls.Load())
		assert.Equal(t, 1, *retries)
	})

	t.Run("403 never retries or refreshes", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusForbidden, "ingest credential is not authorized for this project", nil), nil
		})

		var providerCalls atomic.Int32
		sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 4
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				providerCalls.Add(1)
				return Credential{Token: "valid-but-forbidden", ExpiresAt: now.Add(5 * time.Minute)}, nil
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.Equal(t, int32(1), httpCalls.Load())
		assert.Equal(t, int32(1), providerCalls.Load())
		assert.Zero(t, *retries)
		assert.Empty(t, sleeper.recorded())
	})

	t.Run("429 preserves Retry-After and X-Sentry-Rate-Limits with CredentialProvider", func(t *testing.T) {
		t.Parallel()

		clock := newFakeClock(now)
		var seenAuths []string
		tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			seenAuths = append(seenAuths, request.Header.Get("Authorization"))
			if len(seenAuths) == 1 {
				header := http.Header{}
				header.Set("Retry-After", "15")
				header.Set("X-Sentry-Rate-Limits", "45:log_item:project")
				return statusResponse(http.StatusTooManyRequests, "rate limited", header), nil
			}
			return statusResponse(http.StatusOK, "{}", nil), nil
		})

		var providerCalls atomic.Int32
		var delays []time.Duration
		sender, _, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.Clock = clock.Now
			config.CredentialRefreshLeeway = 30 * time.Second
			config.Sleep = func(_ context.Context, delay time.Duration) error {
				delays = append(delays, delay)
				clock.Advance(delay)
				return nil
			}
			config.CredentialProvider = func(context.Context) (Credential, error) {
				call := providerCalls.Add(1)
				return Credential{
					Token:     fmt.Sprintf("rate-tok-%d", call),
					ExpiresAt: clock.Now().Add(60 * time.Second),
				}, nil
			}
		})

		require.NoError(t, sender.Send(context.Background(), []byte("payload"), []string{"log_item"}))
		require.Equal(t, []time.Duration{45 * time.Second}, delays)
		assert.Equal(t, []string{"Bearer rate-tok-1", "Bearer rate-tok-2"}, seenAuths,
			"token that entered leeway during 429 wait should proactively refresh before retry")
		assert.Equal(t, 1, *retries)
	})
}

func TestTransportRedactsActiveExpiredAndProviderEmbeddedTokens(t *testing.T) {
	t.Parallel()

	clock := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	const (
		expiredToken  = "secret-expired-jwt-alpha"
		activeToken   = "secret-active-jwt-beta"
		embeddedToken = "secret-provider-embedded-gamma"
	)

	var step atomic.Int32
	tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch step.Load() {
		case 1:
			return statusResponse(http.StatusOK, "{}", nil), nil
		case 2:
			return statusResponse(http.StatusForbidden,
				fmt.Sprintf("denied active=%s old=%s header=Bearer %s", activeToken, expiredToken, activeToken),
				nil,
			), nil
		default:
			return statusResponse(http.StatusOK, "{}", nil), nil
		}
	})

	sender, _, _ := newTransport(t, tripper, func(config *Config) {
		config.Clock = clock.Now
		config.CredentialRefreshLeeway = 30 * time.Second
		config.MaxAttempts = 1
		config.CredentialProvider = func(context.Context) (Credential, error) {
			switch step.Add(1) {
			case 1:
				return Credential{Token: expiredToken, ExpiresAt: clock.Now().Add(2 * time.Minute)}, nil
			case 2:
				return Credential{Token: activeToken, ExpiresAt: clock.Now().Add(2 * time.Minute)}, nil
			default:
				return Credential{Token: embeddedToken}, fmt.Errorf(
					"token service failed for active=%s expired=%s new=%s bearer=Bearer %s",
					activeToken, expiredToken, embeddedToken, "never-cached-delta",
				)
			}
		}
	})

	// Step 1: acquire expiredToken and succeed.
	require.NoError(t, sender.Send(context.Background(), []byte("one"), nil))

	// Advance past expiry so Step 2 rotates to activeToken, then 403 echoes both tokens.
	clock.Advance(3 * time.Minute)
	err := sender.Send(context.Background(), []byte("two"), nil)
	require.ErrorIs(t, err, ErrPermanent)
	assert.NotContains(t, err.Error(), activeToken)
	assert.NotContains(t, err.Error(), expiredToken)
	assert.NotContains(t, err.Error(), testKey)
	assert.Contains(t, err.Error(), "[redacted]")
	assert.Nil(t, errors.Unwrap(err), "redacted error must not expose unredacted cause via Unwrap")

	// Advance past expiry so Step 3 invokes failing provider embedding tokens.
	clock.Advance(3 * time.Minute)
	err = sender.Send(context.Background(), []byte("three"), nil)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), activeToken)
	assert.NotContains(t, err.Error(), expiredToken)
	assert.NotContains(t, err.Error(), embeddedToken)
	assert.NotContains(t, err.Error(), "never-cached-delta")
	assert.Contains(t, err.Error(), "[redacted]")
}

func TestRedactBearerTokensHandlesDoubleRedactionAndWordBoundaries(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "Authorization: Bearer [redacted]", redactBearerTokens("Authorization: Bearer [redacted]"))
	assert.Equal(t, "Authorization: bearer [redacted], next", redactBearerTokens("Authorization: bearer secret.jwt.sig, next"))
	assert.Equal(t, "ringbearer frodo", redactBearerTokens("ringbearer frodo"))
	// Unicode characters whose lowercasing changes byte length must never panic.
	assert.Equal(t, "\u212a\u212a Bearer [redacted],", redactBearerTokens("\u212a\u212a Bearer x,"))
	assert.Equal(t, "\u0130\u0130 bearer [redacted],", redactBearerTokens("\u0130\u0130 bearer secret.token,"))
}

func TestTransportTerminal401InvalidatesCachedNonExpiringCredential(t *testing.T) {
	t.Parallel()

	t.Run("MaxAttempts=1 invalidates rejected non-expiring token for next delivery", func(t *testing.T) {
		t.Parallel()

		tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Header.Get("Authorization") == "Bearer rotated-key-b" {
				return statusResponse(http.StatusOK, "{}", nil), nil
			}
			return statusResponse(http.StatusUnauthorized, "unauthorized", nil), nil
		})

		var providerCalls atomic.Int32
		sender, _, _ := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 1
			config.CredentialProvider = func(context.Context) (Credential, error) {
				if providerCalls.Add(1) == 1 {
					return Credential{Token: "rotated-key-a"}, nil
				}
				return Credential{Token: "rotated-key-b"}, nil
			}
		})

		require.ErrorIs(t, sender.Send(context.Background(), []byte("batch-1"), nil), ErrPermanent)
		require.NoError(t, sender.Send(context.Background(), []byte("batch-2"), nil))
		assert.Equal(t, int32(2), providerCalls.Load())
	})

	t.Run("second 401 after forced refresh invalidates replacement non-expiring token", func(t *testing.T) {
		t.Parallel()

		tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Header.Get("Authorization") == "Bearer key-c" {
				return statusResponse(http.StatusOK, "{}", nil), nil
			}
			return statusResponse(http.StatusUnauthorized, "unauthorized", nil), nil
		})

		var providerCalls atomic.Int32
		sender, _, _ := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 5
			config.CredentialProvider = func(context.Context) (Credential, error) {
				switch providerCalls.Add(1) {
				case 1:
					return Credential{Token: "key-a"}, nil
				case 2:
					return Credential{Token: "key-b"}, nil
				default:
					return Credential{Token: "key-c"}, nil
				}
			}
		})

		require.ErrorIs(t, sender.Send(context.Background(), []byte("batch-1"), nil), ErrPermanent)
		require.NoError(t, sender.Send(context.Background(), []byte("batch-2"), nil))
		assert.Equal(t, int32(3), providerCalls.Load())
	})
}

func TestTransportRedactsUnicodeErrorBodiesAndMalformedProviderErrorTokens(t *testing.T) {
	t.Parallel()

	t.Run("unicode error body containing Bearer does not panic and is redacted", func(t *testing.T) {
		t.Parallel()

		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			return statusResponse(http.StatusBadRequest, "\u212a\u212a Bearer leaked-unicode-secret,", nil), nil
		})

		sender, _, _ := newTransport(t, tripper, nil)
		err := sender.Send(context.Background(), []byte("x"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.NotContains(t, err.Error(), "leaked-unicode-secret")
		assert.Contains(t, err.Error(), "[redacted]")
	})

	t.Run("malformed and oversized tokens returned alongside provider errors are redacted", func(t *testing.T) {
		t.Parallel()

		oversized := strings.Repeat("k", maxErrorBodyBytes+512)
		cases := []struct {
			name   string
			token  string
			errMsg string
			needle string
		}{
			{
				name:   "token with space",
				token:  "private-key-abc def",
				errMsg: "issuer rejected private-key-abc def",
				needle: "private-key-abc def",
			},
			{
				name:   "token with surrounding whitespace and newline",
				token:  "  secret-with-newline\n",
				errMsg: "issuer rejected secret-with-newline",
				needle: "secret-with-newline",
			},
			{
				name:   "oversized token above error body cap",
				token:  oversized,
				errMsg: "issuer rejected " + oversized,
				needle: oversized,
			},
		}

		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()

				var httpCalls atomic.Int32
				tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
					httpCalls.Add(1)
					return statusResponse(http.StatusOK, "{}", nil), nil
				})

				sender, _, _ := newTransport(t, tripper, func(config *Config) {
					config.AuthHeaderName = ""
					config.AuthHeaderValue = ""
					config.Secrets = nil
					config.MaxAttempts = 1
					config.CredentialProvider = func(context.Context) (Credential, error) {
						return Credential{Token: testCase.token}, errors.New(testCase.errMsg)
					}
				})

				err := sender.Send(context.Background(), []byte("x"), nil)
				require.Error(t, err)
				assert.Zero(t, httpCalls.Load())
				assert.NotContains(t, err.Error(), testCase.needle)
				assert.Contains(t, err.Error(), "[redacted]")
				for unwrapped := err; unwrapped != nil; unwrapped = errors.Unwrap(unwrapped) {
					assert.NotContains(t, unwrapped.Error(), testCase.needle)
				}
			})
		}
	})
}

func TestTransportProviderTransientRecoveryAndCancellationAnd401RefreshFailure(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("transient provider error recovers on retry", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(request *http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			assert.Equal(t, "Bearer recovered-tok", request.Header.Get("Authorization"))
			return statusResponse(http.StatusOK, "{}", nil), nil
		})

		var providerCalls atomic.Int32
		sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				if providerCalls.Add(1) == 1 {
					return Credential{}, errors.New("temporary auth outage")
				}
				return Credential{Token: "recovered-tok", ExpiresAt: now.Add(5 * time.Minute)}, nil
			}
		})

		require.NoError(t, sender.Send(context.Background(), []byte("payload"), nil))
		assert.Equal(t, int32(1), httpCalls.Load())
		assert.Equal(t, int32(2), providerCalls.Load())
		assert.Equal(t, 1, *retries)
		assert.Len(t, sleeper.recorded(), 1)
	})

	t.Run("caller context cancellation during provider fetch stops immediately", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		var httpCalls atomic.Int32
		var providerCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusOK, "{}", nil), nil
		})

		sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.CredentialProvider = func(providerCtx context.Context) (Credential, error) {
				providerCalls.Add(1)
				cancel()
				<-providerCtx.Done()
				return Credential{}, providerCtx.Err()
			}
		})

		err := sender.Send(ctx, []byte("payload"), nil)
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, httpCalls.Load())
		assert.Equal(t, int32(1), providerCalls.Load())
		assert.Zero(t, *retries)
		assert.Empty(t, sleeper.recorded())
	})

	t.Run("401 forced refresh failure fails permanently without extra HTTP attempt", func(t *testing.T) {
		t.Parallel()

		var httpCalls atomic.Int32
		tripper := roundTripFunc(func(*http.Request) (*http.Response, error) {
			httpCalls.Add(1)
			return statusResponse(http.StatusUnauthorized, "unauthorized", nil), nil
		})

		var providerCalls atomic.Int32
		sender, sleeper, retries := newTransport(t, tripper, func(config *Config) {
			config.AuthHeaderName = ""
			config.AuthHeaderValue = ""
			config.Secrets = nil
			config.MaxAttempts = 4
			config.Clock = func() time.Time { return now }
			config.CredentialProvider = func(context.Context) (Credential, error) {
				if providerCalls.Add(1) == 1 {
					return Credential{Token: "first-secret-tok", ExpiresAt: now.Add(5 * time.Minute)}, nil
				}
				return Credential{}, errors.New("issuer down for first-secret-tok")
			}
		})

		err := sender.Send(context.Background(), []byte("payload"), nil)
		require.ErrorIs(t, err, ErrPermanent)
		assert.Equal(t, int32(1), httpCalls.Load())
		assert.Equal(t, int32(2), providerCalls.Load())
		assert.Zero(t, *retries)
		assert.Empty(t, sleeper.recorded())
		assert.NotContains(t, err.Error(), "first-secret-tok")
	})

	t.Run("recent token redaction ring stays bounded at maxRedactedTokens", func(t *testing.T) {
		t.Parallel()

		clock := newFakeClock(now)
		manager := newCredentialManager(func(context.Context) (Credential, error) {
			return Credential{Token: "unused"}, nil
		}, 30*time.Second, clock.Now)

		for index := range maxRedactedTokens + 5 {
			manager.recordSecret(fmt.Sprintf("ring-tok-%02d", index))
		}
		secrets := manager.redactionSecrets()
		assert.Len(t, secrets, maxRedactedTokens)
		assert.NotContains(t, secrets, "ring-tok-00")
		assert.Contains(t, secrets, fmt.Sprintf("ring-tok-%02d", maxRedactedTokens+4))
	})
}
