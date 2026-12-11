// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialConfigValidation(t *testing.T) {
	t.Parallel()

	validProvider := CredentialProviderFunc(func(context.Context) (IngestCredential, error) {
		return IngestCredential{Token: "signed-token"}, nil
	})
	var typedNilProvider CredentialProviderFunc

	invalidCases := map[string]Config{
		"neither project key nor provider": {
			Endpoint:  "https://observe.example.com",
			ProjectID: "1",
		},
		"whitespace project key without provider": {
			Endpoint:   "https://observe.example.com",
			ProjectID:  "1",
			ProjectKey: "   ",
		},
		"negative credential refresh leeway": {
			Endpoint:                "https://observe.example.com",
			ProjectID:               "1",
			CredentialProvider:      validProvider,
			CredentialRefreshLeeway: -time.Second,
		},
		"positive leeway without provider": {
			Endpoint:                "https://observe.example.com",
			ProjectID:               "1",
			ProjectKey:              testProjectKey,
			CredentialRefreshLeeway: 10 * time.Second,
		},
		"typed nil CredentialProviderFunc": {
			Endpoint:           "https://observe.example.com",
			ProjectID:          "1",
			CredentialProvider: typedNilProvider,
		},
		"control char project key with provider": {
			Endpoint:           "https://observe.example.com",
			ProjectID:          "1",
			ProjectKey:         "bad\nkey",
			CredentialProvider: validProvider,
		},
	}

	for name, cfg := range invalidCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := cfg.Validate()
			require.Error(t, err)
			require.ErrorIs(t, err, ErrInvalidConfig)

			client, newErr := New(cfg)
			require.Error(t, newErr)
			require.ErrorIs(t, newErr, ErrInvalidConfig)
			assert.Nil(t, client)
		})
	}

	t.Run("provider only applies default leeway", func(t *testing.T) {
		t.Parallel()
		cfg := Config{
			Endpoint:           "https://observe.example.com",
			ProjectID:          "1",
			CredentialProvider: validProvider,
		}
		require.NoError(t, cfg.Validate())
		resolved, err := resolveConfig(cfg)
		require.NoError(t, err)
		assert.Empty(t, resolved.projectKey)
		assert.Equal(t, DefaultCredentialRefreshLeeway, resolved.credentialRefreshLeeway)
	})

	t.Run("project key only keeps zero leeway", func(t *testing.T) {
		t.Parallel()
		cfg := Config{
			Endpoint:   "https://observe.example.com",
			ProjectID:  "1",
			ProjectKey: testProjectKey,
		}
		require.NoError(t, cfg.Validate())
		resolved, err := resolveConfig(cfg)
		require.NoError(t, err)
		assert.Equal(t, testProjectKey, resolved.projectKey)
		assert.Nil(t, resolved.credentialProvider)
		assert.Zero(t, resolved.credentialRefreshLeeway)
	})

	t.Run("dual auth with explicit leeway is valid", func(t *testing.T) {
		t.Parallel()
		cfg := Config{
			Endpoint:                "https://observe.example.com",
			ProjectID:               "1",
			ProjectKey:              testProjectKey,
			CredentialProvider:      validProvider,
			CredentialRefreshLeeway: 15 * time.Second,
		}
		require.NoError(t, cfg.Validate())
		resolved, err := resolveConfig(cfg)
		require.NoError(t, err)
		assert.Equal(t, testProjectKey, resolved.projectKey)
		assert.NotNil(t, resolved.credentialProvider)
		assert.Equal(t, 15*time.Second, resolved.credentialRefreshLeeway)
	})

	t.Run("calling nil CredentialProviderFunc returns error without panic", func(t *testing.T) {
		t.Parallel()
		_, err := typedNilProvider.Token(context.Background())
		require.Error(t, err)
	})
}

func TestClientAuthHeaderSelectionModes(t *testing.T) {
	t.Parallel()

	t.Run("credential provider only sends Bearer without X-Sentry-Auth", func(t *testing.T) {
		t.Parallel()

		rec := newRecorder(t)
		client := newTestClient(t, rec, func(config *Config) {
			config.ProjectKey = ""
			config.CredentialProvider = CredentialProviderFunc(func(context.Context) (IngestCredential, error) {
				return IngestCredential{Token: "signed-only-token"}, nil
			})
		})

		require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "signed"}))
		require.NoError(t, flush(t, client))

		header := rec.lastHeader()
		assert.Equal(t, "Bearer signed-only-token", header.Get("Authorization"))
		assert.Empty(t, header.Get("X-Sentry-Auth"))
		assert.Equal(t, uint64(1), client.Stats().Sent)
	})

	t.Run("project key only sends X-Sentry-Auth without Authorization", func(t *testing.T) {
		t.Parallel()

		rec := newRecorder(t)
		client := newTestClient(t, rec, nil)

		require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "legacy"}))
		require.NoError(t, flush(t, client))

		header := rec.lastHeader()
		assert.Empty(t, header.Get("Authorization"))
		assert.Contains(t, header.Get("X-Sentry-Auth"), "sentry_key="+testProjectKey)
	})

	t.Run("dual auth sends both X-Sentry-Auth and Authorization Bearer", func(t *testing.T) {
		t.Parallel()

		rec := newRecorder(t)
		client := newTestClient(t, rec, func(config *Config) {
			config.ProjectKey = testProjectKey
			config.CredentialProvider = CredentialProviderFunc(func(context.Context) (IngestCredential, error) {
				return IngestCredential{Token: "dual-migration-token"}, nil
			})
		})

		require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "migration"}))
		require.NoError(t, flush(t, client))

		header := rec.lastHeader()
		assert.Equal(t, "Bearer dual-migration-token", header.Get("Authorization"))
		assert.Contains(t, header.Get("X-Sentry-Auth"), "sentry_key="+testProjectKey)
	})
}

func TestClientProactiveRefreshAndShortTTLWithFakeClock(t *testing.T) {
	t.Parallel()

	var clockMu sync.Mutex
	currentTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	now := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentTime
	}
	advance := func(delta time.Duration) {
		clockMu.Lock()
		defer clockMu.Unlock()
		currentTime = currentTime.Add(delta)
	}

	rec := newRecorder(t)
	var issued atomic.Int32
	client := newTestClient(t, rec, func(config *Config) {
		config.ProjectKey = ""
		config.BatchSize = 1
		config.FlushInterval = time.Hour
		config.CredentialRefreshLeeway = 30 * time.Second
		config.clock = now
		config.CredentialProvider = CredentialProviderFunc(func(context.Context) (IngestCredential, error) {
			call := issued.Add(1)
			if call == 1 {
				// Normal TTL: 2 minutes.
				return IngestCredential{Token: "normal-tok-1", ExpiresAt: now().Add(2 * time.Minute)}, nil
			}
			// Short TTL (10s <= 30s leeway): must be used without looping and
			// refreshed after half its remaining lifetime (5s).
			return IngestCredential{Token: fmt.Sprintf("short-tok-%d", call), ExpiresAt: now().Add(10 * time.Second)}, nil
		})
	})

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "one"}))
	require.NoError(t, flush(t, client))
	assert.Equal(t, "Bearer normal-tok-1", rec.lastHeader().Get("Authorization"))
	assert.Equal(t, int32(1), issued.Load())

	// Still outside leeway: reuses normal-tok-1.
	advance(80 * time.Second)
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "two"}))
	require.NoError(t, flush(t, client))
	assert.Equal(t, "Bearer normal-tok-1", rec.lastHeader().Get("Authorization"))
	assert.Equal(t, int32(1), issued.Load())

	// Enter leeway window (remaining = 30s <= 30s): refreshes to short-tok-2.
	advance(10 * time.Second)
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "three"}))
	require.NoError(t, flush(t, client))
	assert.Equal(t, "Bearer short-tok-2", rec.lastHeader().Get("Authorization"))
	assert.Equal(t, int32(2), issued.Load())

	// Before half of 10s TTL: stays cached without looping.
	advance(4 * time.Second)
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "four"}))
	require.NoError(t, flush(t, client))
	assert.Equal(t, "Bearer short-tok-2", rec.lastHeader().Get("Authorization"))
	assert.Equal(t, int32(2), issued.Load())

	// At half of 10s TTL (5s elapsed): refreshes to short-tok-3.
	advance(1 * time.Second)
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "five"}))
	require.NoError(t, flush(t, client))
	assert.Equal(t, "Bearer short-tok-3", rec.lastHeader().Get("Authorization"))
	assert.Equal(t, int32(3), issued.Load())
}

func TestClientSecretRedactionAcrossFlushShutdownAndOnError(t *testing.T) {
	t.Parallel()

	var clockMu sync.Mutex
	currentTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	now := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentTime
	}
	advance := func(delta time.Duration) {
		clockMu.Lock()
		defer clockMu.Unlock()
		currentTime = currentTime.Add(delta)
	}

	const (
		expiredToken  = "client-expired-secret-aaa"
		activeToken   = "client-active-secret-bbb"
		providerToken = "client-provider-secret-ccc"
	)

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, r *http.Request, attempt int) {
		if attempt == 1 {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Error(w, fmt.Sprintf("forbidden active=%s expired=%s key=%s", activeToken, expiredToken, testProjectKey), http.StatusForbidden)
	}

	var providerCalls atomic.Int32
	failures := make(chan error, 8)
	client := newTestClient(t, rec, func(config *Config) {
		config.ProjectKey = testProjectKey
		config.BatchSize = 1
		config.FlushInterval = time.Hour
		config.MaxAttempts = 1
		config.clock = now
		config.OnError = func(err error) { failures <- err }
		config.CredentialProvider = CredentialProviderFunc(func(context.Context) (IngestCredential, error) {
			switch providerCalls.Add(1) {
			case 1:
				return IngestCredential{Token: expiredToken, ExpiresAt: now().Add(2 * time.Minute)}, nil
			case 2:
				return IngestCredential{Token: activeToken, ExpiresAt: now().Add(2 * time.Minute)}, nil
			default:
				return IngestCredential{Token: providerToken}, fmt.Errorf(
					"refresh failed for %s / %s / Bearer %s",
					activeToken, expiredToken, providerToken,
				)
			}
		})
	})

	// Deliver batch 1 with expiredToken.
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "ok"}))
	require.NoError(t, flush(t, client))

	// Advance past expiry -> rotates to activeToken, server returns 403 echoing secrets.
	advance(3 * time.Minute)
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogError, Body: "forbidden"}))
	flushErr := flush(t, client)
	require.Error(t, flushErr)
	assertNoSecrets(t, flushErr.Error(), activeToken, expiredToken, providerToken, testProjectKey)
	assert.Contains(t, flushErr.Error(), "[redacted]")

	callbackErr := awaitError(t, failures)
	assertNoSecrets(t, callbackErr.Error(), activeToken, expiredToken, providerToken, testProjectKey)
	assert.Contains(t, callbackErr.Error(), "[redacted]")

	// Advance past expiry -> provider fails with embedded tokens; verify Shutdown reports redacted errors too.
	advance(3 * time.Minute)
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogError, Body: "provider-fail"}))

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shutdownErr := client.Shutdown(shutdownCtx)
	require.Error(t, shutdownErr)
	assertNoSecrets(t, shutdownErr.Error(), activeToken, expiredToken, providerToken, testProjectKey)
	assert.Contains(t, shutdownErr.Error(), "[redacted]")

	callbackErr2 := awaitError(t, failures)
	assertNoSecrets(t, callbackErr2.Error(), activeToken, expiredToken, providerToken, testProjectKey)

	statsString := fmt.Sprintf("%+v", client.Stats())
	assertNoSecrets(t, statsString, activeToken, expiredToken, providerToken, testProjectKey)
}

func TestClientBearerTokenNeverForwardedAcrossRedirect(t *testing.T) {
	t.Parallel()

	const bearerSecret = "redirect-protected-bearer-token"
	redirected := make(chan string, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected <- r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, r *http.Request, _ int) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}

	failures := make(chan error, 4)
	client := newTestClient(t, rec, func(config *Config) {
		config.ProjectKey = ""
		config.MaxAttempts = 3
		config.OnError = func(err error) { failures <- err }
		config.CredentialProvider = CredentialProviderFunc(func(context.Context) (IngestCredential, error) {
			return IngestCredential{Token: bearerSecret}, nil
		})
	})

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "redirect-check"}))
	err := flush(t, client)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), bearerSecret)

	select {
	case leaked := <-redirected:
		require.Failf(t, "redirect was followed", "target received Authorization=%q", leaked)
	default:
	}
	assert.Equal(t, 1, rec.count(), "blocked redirect must not be retried")
	reported := awaitError(t, failures)
	assert.NotContains(t, reported.Error(), bearerSecret)
}

func TestClient401RefreshRecoversAndDeliversBatch(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.Header.Get("Authorization") == "Bearer expired-signed-token" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "invalid or missing ingest credential", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") == "Bearer renewed-signed-token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}\n"))
			return
		}
		http.Error(w, "unexpected token", http.StatusUnauthorized)
	}

	var calls atomic.Int32
	client := newTestClient(t, rec, func(config *Config) {
		config.ProjectKey = ""
		config.MaxAttempts = 3
		config.CredentialProvider = CredentialProviderFunc(func(context.Context) (IngestCredential, error) {
			if calls.Add(1) == 1 {
				return IngestCredential{Token: "expired-signed-token", ExpiresAt: time.Now().Add(time.Minute)}, nil
			}
			return IngestCredential{Token: "renewed-signed-token", ExpiresAt: time.Now().Add(5 * time.Minute)}, nil
		})
	})

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "recovered"}))
	require.NoError(t, flush(t, client))

	assert.Equal(t, 2, rec.count())
	assert.Equal(t, int32(2), calls.Load())
	stats := client.Stats()
	assert.Equal(t, uint64(1), stats.Sent)
	assert.Equal(t, uint64(1), stats.Retried)
	assert.Zero(t, stats.Failed)
}

func TestClientHangingProviderRespectsRequestTimeout(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.ProjectKey = ""
		config.MaxAttempts = 1
		config.RequestTimeout = 40 * time.Millisecond
		config.CredentialProvider = CredentialProviderFunc(func(ctx context.Context) (IngestCredential, error) {
			<-ctx.Done()
			return IngestCredential{}, ctx.Err()
		})
	})

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "timeout-check"}))

	flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := client.Flush(flushCtx)
	require.Error(t, err)
	assert.Zero(t, rec.count(), "hanging provider must send zero HTTP requests")
	assert.Equal(t, uint64(1), client.Stats().Failed)
}

func assertNoSecrets(t *testing.T, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if strings.TrimSpace(secret) == "" {
			continue
		}
		assert.NotContainsf(t, text, secret, "secret leaked into %q", text)
	}
}
