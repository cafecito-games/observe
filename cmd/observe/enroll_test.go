// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/qr"
	"github.com/cafecito-games/observe/internal/server"
	"github.com/cafecito-games/observe/internal/storage"
	"github.com/cafecito-games/observe/pkg/client"
)

func resetEnrollTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv(envObserveURL, "")
	t.Setenv(envObserveToken, "")
	t.Setenv(envObserveAdminToken, "")
	t.Setenv(envObserveProfile, "")
	t.Setenv(envObserveConfigFile, filepath.Join(t.TempDir(), "nonexistent.yaml"))
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("LC_ALL", "C.UTF-8")
	t.Setenv("LC_CTYPE", "")
	t.Setenv("LANG", "C.UTF-8")
}

func execCLIWithApp(t *testing.T, configure func(*cliApp), args ...string) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	app := newCLIApp(strings.NewReader(""), &outBuf, &errBuf)
	if configure != nil {
		configure(app)
	}
	code := app.execute(context.Background(), args)
	return code, outBuf.String(), errBuf.String()
}

func TestEnrollQRProfileLabelAndPayload(t *testing.T) {
	resetEnrollTestEnv(t)

	const (
		adminToken      = "enroll-admin-secret"
		mintedCode      = "minted-qr-code-value-123456"
		certFingerprint = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		advertisedURL   = "https://observe.example.com:8443"
	)

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	var (
		mu             sync.Mutex
		enrollRequests []model.EnrollRequest
		devicesPolls   int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+adminToken, r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/enroll":
			var req model.EnrollRequest
			if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			enrollRequests = append(enrollRequests, req)
			mu.Unlock()

			w.WriteHeader(http.StatusCreated)
			writeJSONResp(w, model.EnrollResponse{
				Code:            mintedCode,
				Label:           req.Label,
				Grants:          model.DefaultDeviceGrants(),
				CreatedAt:       now,
				ExpiresAt:       now.Add(5 * time.Minute),
				ServerURL:       advertisedURL,
				CertFingerprint: certFingerprint,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
			mu.Lock()
			devicesPolls++
			mu.Unlock()
			writeJSONResp(w, map[string]any{"devices": []model.Device{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(envObserveConfigFile, configPath)
	require.NoError(t, writeConnectionConfig(configPath, connectionConfig{
		DefaultProfile: "staging",
		Profiles: map[string]connectionProfile{
			"prod":    {URL: srv.URL, Token: "query-token"},
			"staging": {URL: srv.URL, Token: "staging-query-token"},
		},
	}))

	code, stdout, stderr := execCLI(t,
		"enroll",
		"--profile", "prod",
		"--admin-token", adminToken,
		"--qr",
		"--no-wait",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.NotContains(t, stdout, "\x1b", "piped buffer output must not emit ANSI escapes")
	assert.NotContains(t, stdout, mintedCode, "QR text summary should not expose raw code")
	assert.Contains(t, stdout, advertisedURL)
	assert.Contains(t, stdout, certFingerprint)
	assert.Contains(t, stdout, "Label:        prod")

	expectedPayload := buildEnrollPayload(advertisedURL, mintedCode, certFingerprint)
	parsedPayload, err := url.Parse(expectedPayload)
	require.NoError(t, err)
	assert.Equal(t, "observe", parsedPayload.Scheme)
	assert.Equal(t, "enroll", parsedPayload.Host)
	assert.Equal(t, advertisedURL, parsedPayload.Query().Get("url"))
	assert.Equal(t, mintedCode, parsedPayload.Query().Get("code"))
	assert.Equal(t, certFingerprint, parsedPayload.Query().Get("fp"))

	expectedQR, err := qr.EncodeString(expectedPayload, qr.LevelM)
	require.NoError(t, err)
	expectedRendered := qr.Render(expectedQR, qr.RenderOptions{
		QuietZone: qr.DefaultQuietZone,
		ASCII:     false,
		NoColor:   true,
	})
	assert.Contains(t, stdout, expectedRendered)

	// Verify explicit --label override and default profile label fallback.
	code, _, stderr = execCLI(t,
		"enroll",
		"--profile", "prod",
		"--admin-token", adminToken,
		"--label", "oncall-iphone",
		"--qr",
		"--no-wait",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)

	code, _, stderr = execCLI(t,
		"enroll",
		"--admin-token", adminToken,
		"--qr",
		"--no-wait",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)

	mu.Lock()
	require.Len(t, enrollRequests, 3)
	assert.Equal(t, "prod", enrollRequests[0].Label)
	assert.Equal(t, "oncall-iphone", enrollRequests[1].Label)
	assert.Equal(t, "staging", enrollRequests[2].Label)
	assert.Equal(t, 0, devicesPolls, "--no-wait must not poll /v1/devices")
	mu.Unlock()

	// Verify `observe describe --json` exposes the enroll command and its flags.
	code, descOut, descErr := execCLI(t, "describe", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", descErr)
	var schema describeSchema
	require.NoError(t, json.Unmarshal([]byte(descOut), &schema))
	var enrollSchema *commandSchema
	for i := range schema.Commands {
		if schema.Commands[i].Path == "enroll" {
			enrollSchema = &schema.Commands[i]
			break
		}
	}
	require.NotNil(t, enrollSchema)
	flagNames := make([]string, 0, len(enrollSchema.Flags))
	for _, flag := range enrollSchema.Flags {
		flagNames = append(flagNames, flag.Name)
	}
	assert.Contains(t, flagNames, "qr")
	assert.Contains(t, flagNames, "advertise-url")
	assert.Contains(t, flagNames, "no-wait")
	assert.Contains(t, flagNames, "label")
}

func TestEnrollJSONOutputAndNoCodeLogging(t *testing.T) {
	resetEnrollTestEnv(t)

	const (
		adminToken      = "json-admin-secret"
		mintedCode      = "super-secret-one-time-enroll-code-xyz"
		certFingerprint = "sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	)
	now := time.Date(2026, 12, 8, 12, 30, 0, 0, time.UTC)
	expires := now.Add(5 * time.Minute)
	devicesCalled := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/enroll":
			w.WriteHeader(http.StatusCreated)
			writeJSONResp(w, model.EnrollResponse{
				Code:            mintedCode,
				Label:           "ops",
				Grants:          model.DefaultDeviceGrants(),
				CreatedAt:       now,
				ExpiresAt:       expires,
				ServerURL:       "https://observe.example.com:8443",
				CertFingerprint: certFingerprint,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
			devicesCalled = true
			writeJSONResp(w, map[string]any{"devices": []model.Device{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	code, stdout, stderr := execCLI(t,
		"--url", srv.URL,
		"--admin-token", adminToken,
		"--json",
		"--log-level", "debug",
		"--log-format", "json",
		"enroll",
		"--qr",
		"--label", "ops",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.False(t, devicesCalled, "--json must not poll /v1/devices")
	assert.NotContains(t, stderr, mintedCode, "enrollment code must never be logged at debug verbosity")
	assert.NotContains(t, stdout, "█", "--json must emit only JSON without QR rendering")

	var out enrollJSONOutput
	require.NoError(t, json.Unmarshal([]byte(stdout), &out))
	assert.Equal(t, mintedCode, out.Code)
	assert.Equal(t, "https://observe.example.com:8443", out.AdvertisedURL)
	assert.Equal(t, certFingerprint, out.CertFingerprint)
	assert.Equal(t, "ops", out.Label)
	assert.Equal(t, model.DefaultDeviceGrants(), out.Grants)
	assert.True(t, expires.Equal(out.ExpiresAt))
}

func TestEnrollReachabilityChecksAndAdvertiseURLOverride(t *testing.T) {
	resetEnrollTestEnv(t)

	const (
		adminToken = "reachability-admin-secret"
		mintedCode = "never-leaked-code-999"
	)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	var (
		mu             sync.Mutex
		nextServerURL  string
		enrollCallHits int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/enroll" {
			mu.Lock()
			serverURL := nextServerURL
			enrollCallHits++
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			writeJSONResp(w, model.EnrollResponse{
				Code:      mintedCode,
				Grants:    model.DefaultDeviceGrants(),
				CreatedAt: now,
				ExpiresAt: now.Add(5 * time.Minute),
				ServerURL: serverURL,
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	unreachableCandidates := []string{
		"http://127.0.0.1:8081",
		"http://127.0.1.5:8081",
		"http://localhost:8081",
		"http://app.localhost:8081",
		"http://[::1]:8081",
		"http://0.0.0.0:8081",
		"http://0.1.2.3:8081",
		"http://[::]:8081",
		"http://mybox.local:8081",
		"http://mybox.local.:8081",
		"http://api.internal:8081",
		"http://169.254.169.254:8081",
		"http://[fe80::1]:8081",
		"http://[::ffff:127.0.0.1]:8081",
		"http://192.0.0.1:8081",
		"http://192.0.2.10:8081",
		"http://192.88.99.1:8081",
		"http://198.18.0.5:8081",
		"http://198.19.255.1:8081",
		"http://198.51.100.42:8081",
		"http://203.0.113.9:8081",
		"http://240.0.0.1:8081",
		"http://255.255.255.255:8081",
		"http://[::ffff:192.0.2.10]:8081",
		"http://[::ffff:198.18.0.5]:8081",
		"http://[::ffff:240.0.0.1]:8081",
		"http://[100::1]:8081",
		"http://[64:ff9b:1::1]:8081",
		"http://[2001:2::1]:8081",
		"http://[2001:db8::1]:8081",
		"http://[2001:db8::1%25eth0]:8081",
	}

	for _, candidate := range unreachableCandidates {
		t.Run("rejects unreachable server_url "+candidate, func(t *testing.T) {
			mu.Lock()
			nextServerURL = candidate
			mu.Unlock()

			code, stdout, stderr := execCLI(t,
				"--url", srv.URL,
				"--admin-token", adminToken,
				"--log-level", "debug",
				"enroll", "--qr", "--no-wait",
			)
			assert.Equal(t, exitCodeUsage, code)
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, "--advertise-url")
			assert.NotContains(t, stderr, mintedCode)
		})
	}

	t.Run("rejects loopback profile URL when server_url is empty", func(t *testing.T) {
		mu.Lock()
		nextServerURL = ""
		mu.Unlock()

		// srv.URL itself listens on 127.0.0.1, simulating a local tunnel profile without server.advertise_url.
		code, stdout, stderr := execCLI(t,
			"--url", srv.URL,
			"--admin-token", adminToken,
			"enroll", "--qr", "--no-wait",
		)
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--advertise-url")
		assert.Contains(t, stderr, "127.0.0.1")
		assert.NotContains(t, stderr, mintedCode)
	})

	reachableCandidates := []string{
		"https://observe.example.com:8443",
		"http://100.64.0.9:8081",
		"http://192.168.1.50:8081",
		"http://172.16.0.10:8081",
		"http://10.0.0.5:8081",
		"https://93.184.216.34:8443",
		"http://[fd7a:115c:a1e0::1]:8081",
		"http://[fc00::1]:8081",
		"https://[2606:4700:4700::1111]:8443",
		"http://[::ffff:192.168.1.50]:8081",
	}

	for _, candidate := range reachableCandidates {
		t.Run("accepts reachable server_url "+candidate, func(t *testing.T) {
			mu.Lock()
			nextServerURL = candidate
			mu.Unlock()

			code, stdout, stderr := execCLI(t,
				"--url", srv.URL,
				"--admin-token", adminToken,
				"enroll", "--qr", "--no-wait",
			)
			require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
			assert.Empty(t, stderr)
			assert.Contains(t, stdout, candidate)
		})
	}

	t.Run("advertise-url overrides unreachable URL and strips trailing slash", func(t *testing.T) {
		mu.Lock()
		nextServerURL = ""
		mu.Unlock()

		code, stdout, stderr := execCLI(t,
			"--url", srv.URL,
			"--admin-token", adminToken,
			"enroll", "--advertise-url", "https://phone.example.com:8443/", "--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)

		var out enrollJSONOutput
		require.NoError(t, json.Unmarshal([]byte(stdout), &out))
		assert.Equal(t, "https://phone.example.com:8443", out.AdvertisedURL)

		// Explicit --advertise-url also overrides loopback and reserved-range checks if intentionally supplied.
		for _, forcedURL := range []string{"http://127.0.0.1:8081", "http://192.0.2.10:8081", "http://[2001:db8::1]:8081"} {
			code, stdout, stderr = execCLI(t,
				"--url", srv.URL,
				"--admin-token", adminToken,
				"enroll", "--advertise-url", forcedURL, "--json",
			)
			require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
			assert.Empty(t, stderr)
			require.NoError(t, json.Unmarshal([]byte(stdout), &out))
			assert.Equal(t, forcedURL, out.AdvertisedURL)
		}
	})

	t.Run("invalid advertise-url fails before any HTTP call", func(t *testing.T) {
		mu.Lock()
		before := enrollCallHits
		mu.Unlock()

		for _, bad := range []string{"", "ftp://example.com", "not-a-url", "https://user:pass@example.com", "https://example.com?q=1"} {
			code, stdout, stderr := execCLI(t,
				"--url", srv.URL,
				"--admin-token", adminToken,
				"enroll", "--advertise-url", bad, "--no-wait",
			)
			assert.Equal(t, exitCodeUsage, code, "bad=%q", bad)
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, "--advertise-url")
		}

		mu.Lock()
		after := enrollCallHits
		mu.Unlock()
		assert.Equal(t, before, after)
	})
}

func TestEnrollTerminalRenderingColorAndASCIIFallback(t *testing.T) {
	resetEnrollTestEnv(t)

	const (
		adminToken = "render-admin-secret"
		mintedCode = "render-code-abc"
	)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/enroll" {
			w.WriteHeader(http.StatusCreated)
			writeJSONResp(w, model.EnrollResponse{
				Code:      mintedCode,
				Grants:    model.DefaultDeviceGrants(),
				CreatedAt: now,
				ExpiresAt: now.Add(5 * time.Minute),
				ServerURL: "https://observe.example.com:8443",
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	t.Run("color TTY emits ANSI escapes unless NO_COLOR is set", func(t *testing.T) {
		resetEnrollTestEnv(t)

		code, stdout, stderr := execCLIWithApp(t, func(app *cliApp) {
			app.isColorTTY = func(io.Writer) bool { return true }
		}, "--url", srv.URL, "--admin-token", adminToken, "enroll", "--qr", "--no-wait")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stdout, "\x1b[30;107m")
		assert.Contains(t, stdout, "\x1b[0m")
		assert.Contains(t, stdout, "▀")

		t.Setenv("NO_COLOR", "1")
		code, stdout, stderr = execCLIWithApp(t, func(app *cliApp) {
			app.isColorTTY = func(io.Writer) bool { return true }
		}, "--url", srv.URL, "--admin-token", adminToken, "enroll", "--qr", "--no-wait")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.NotContains(t, stdout, "\x1b")
		assert.Contains(t, stdout, "▀")
	})

	for _, envCase := range []struct {
		name  string
		term  string
		lcAll string
		lang  string
	}{
		{name: "TERM=dumb", term: "dumb", lcAll: "en_US.UTF-8", lang: "en_US.UTF-8"},
		{name: "LC_ALL=C", term: "xterm-256color", lcAll: "C", lang: "en_US.UTF-8"},
		{name: "LANG=en_US.ISO-8859-1", term: "xterm-256color", lcAll: "", lang: "en_US.ISO-8859-1"},
	} {
		t.Run("ASCII fallback for "+envCase.name, func(t *testing.T) {
			resetEnrollTestEnv(t)
			t.Setenv("TERM", envCase.term)
			t.Setenv("LC_ALL", envCase.lcAll)
			t.Setenv("LANG", envCase.lang)

			code, stdout, stderr := execCLIWithApp(t, func(app *cliApp) {
				app.isColorTTY = func(io.Writer) bool { return true }
			}, "--url", srv.URL, "--admin-token", adminToken, "enroll", "--qr", "--no-wait")
			require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
			assert.NotContains(t, stdout, "▀")
			assert.NotContains(t, stdout, "▄")
			assert.NotContains(t, stdout, "█")
			assert.Contains(t, stdout, "##############")

			if envCase.term == "dumb" {
				assert.NotContains(t, stdout, "\x1b")
			}
		})
	}
}

func TestEnrollWaitForClaimLifecycle(t *testing.T) {
	resetEnrollTestEnv(t)

	const adminToken = "wait-admin-secret"

	t.Run("polls /v1/devices and prints claimed device and revoke command", func(t *testing.T) {
		resetEnrollTestEnv(t)
		enrollCreated := time.Now().UTC().Truncate(time.Millisecond)
		pollCount := 0

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer "+adminToken, r.Header.Get("Authorization"))
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/enroll":
				w.WriteHeader(http.StatusCreated)
				writeJSONResp(w, model.EnrollResponse{
					Code:      "wait-code-1",
					Grants:    model.DefaultDeviceGrants(),
					CreatedAt: enrollCreated,
					ExpiresAt: enrollCreated.Add(5 * time.Second),
					ServerURL: "https://observe.example.com:8443",
				})
			case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
				pollCount++
				revokedAt := enrollCreated.Add(time.Millisecond)
				devices := []model.Device{
					{
						ID:          "dev_older",
						DisplayName: "Old iPad",
						CreatedAt:   enrollCreated.Add(-10 * time.Minute),
					},
					{
						ID:          "dev_revoked",
						DisplayName: "Revoked Phone",
						CreatedAt:   enrollCreated.Add(time.Millisecond),
						RevokedAt:   &revokedAt,
					},
				}
				if pollCount >= 2 {
					devices = append(devices, model.Device{
						ID:          "dev_8f3b",
						DisplayName: "On-Call iPhone",
						CreatedAt:   enrollCreated.Add(2 * time.Millisecond),
						Grants:      model.DefaultDeviceGrants(),
					})
				}
				writeJSONResp(w, map[string]any{"devices": devices})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		code, stdout, stderr := execCLIWithApp(t, func(app *cliApp) {
			app.enrollPollInterval = 5 * time.Millisecond
		}, "--url", srv.URL, "--admin-token", adminToken, "enroll", "--qr")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.GreaterOrEqual(t, pollCount, 2)
		assert.Contains(t, stdout, "On-Call iPhone")
		assert.Contains(t, stdout, "dev_8f3b")
		assert.Contains(t, stdout, "observe devices revoke dev_8f3b")
		assert.NotContains(t, stdout, "Old iPad")
		assert.NotContains(t, stdout, "Revoked Phone")
	})

	for _, statusCode := range []int{http.StatusNotFound, http.StatusNotImplemented} {
		t.Run("handles missing /v1/devices gracefully on "+http.StatusText(statusCode), func(t *testing.T) {
			resetEnrollTestEnv(t)
			now := time.Now().UTC()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/v1/enroll":
					w.WriteHeader(http.StatusCreated)
					writeJSONResp(w, model.EnrollResponse{
						Code:      "wait-code-compat",
						Grants:    model.DefaultDeviceGrants(),
						CreatedAt: now,
						ExpiresAt: now.Add(5 * time.Minute),
						ServerURL: "https://observe.example.com:8443",
					})
				case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
					w.WriteHeader(statusCode)
					_, _ = w.Write([]byte(`{"error":"not available"}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()

			code, stdout, stderr := execCLIWithApp(t, func(app *cliApp) {
				app.enrollPollInterval = 5 * time.Millisecond
			}, "--url", srv.URL, "--admin-token", adminToken, "enroll", "--qr")
			require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
			assert.Empty(t, stderr)
			assert.Contains(t, stdout, "https://observe.example.com:8443")
			assert.Contains(t, stdout, "/v1/devices")
		})
	}

	t.Run("expires cleanly when no device claims before expires_at", func(t *testing.T) {
		resetEnrollTestEnv(t)
		now := time.Now().UTC()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/enroll":
				w.WriteHeader(http.StatusCreated)
				writeJSONResp(w, model.EnrollResponse{
					Code:      "wait-code-expire",
					Grants:    model.DefaultDeviceGrants(),
					CreatedAt: now,
					ExpiresAt: now.Add(35 * time.Millisecond),
					ServerURL: "https://observe.example.com:8443",
				})
			case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
				writeJSONResp(w, []model.Device{})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		code, stdout, stderr := execCLIWithApp(t, func(app *cliApp) {
			app.enrollPollInterval = 10 * time.Millisecond
		}, "--url", srv.URL, "--admin-token", adminToken, "enroll", "--qr")
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stdout, "Waiting for a device")
		assert.Contains(t, stderr, "expired")
	})

	t.Run("returns failure immediately on 401/403 from /v1/devices", func(t *testing.T) {
		resetEnrollTestEnv(t)
		now := time.Now().UTC()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/enroll":
				w.WriteHeader(http.StatusCreated)
				writeJSONResp(w, model.EnrollResponse{
					Code:      "wait-code-auth",
					Grants:    model.DefaultDeviceGrants(),
					CreatedAt: now,
					ExpiresAt: now.Add(5 * time.Minute),
					ServerURL: "https://observe.example.com:8443",
				})
			case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		code, _, stderr := execCLIWithApp(t, func(app *cliApp) {
			app.enrollPollInterval = 5 * time.Millisecond
		}, "--url", srv.URL, "--admin-token", adminToken, "enroll", "--qr")
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "forbidden")
	})
}

func TestEnrollPreFlightFailures(t *testing.T) {
	resetEnrollTestEnv(t)

	requestCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestCount++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	t.Run("missing admin token refuses before any HTTP request", func(t *testing.T) {
		before := requestCount
		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", "query-only-token", "enroll", "--qr")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--admin-token")
		assert.Contains(t, stderr, envObserveAdminToken)
		assert.Equal(t, before, requestCount)
	})

	t.Run("offline --db mode is rejected", func(t *testing.T) {
		before := requestCount
		code, stdout, stderr := execCLI(t, "--db", "/tmp/some.db", "--admin-token", "secret", "enroll", "--qr")
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "not supported in offline --db mode")
		assert.Equal(t, before, requestCount)
	})

	t.Run("missing profile refuses before any HTTP request", func(t *testing.T) {
		before := requestCount
		code, stdout, stderr := execCLI(t, "--profile", "missing", "--admin-token", "secret", "enroll", "--qr")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, `profile "missing" is not configured`)
		assert.Equal(t, before, requestCount)
	})
}

func TestEnrollPlainOutputEnvProfileAndBareArrayDevices(t *testing.T) {
	resetEnrollTestEnv(t)

	const adminToken = "plain-admin-secret"
	now := time.Now().UTC().Truncate(time.Millisecond)
	var seenLabel string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/enroll":
			var req model.EnrollRequest
			if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			seenLabel = req.Label
			w.WriteHeader(http.StatusCreated)
			writeJSONResp(w, model.EnrollResponse{
				Code:      "plain-code-777",
				Label:     req.Label,
				Grants:    model.DefaultDeviceGrants(),
				CreatedAt: now,
				ExpiresAt: now.Add(5 * time.Minute),
				ServerURL: "https://observe.example.com:8443",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
			writeJSONResp(w, []model.Device{
				{
					ID:          "dev_array_1",
					DisplayName: "Field iPad",
					CreatedAt:   now.Add(time.Millisecond),
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(envObserveConfigFile, cfgPath)
	t.Setenv(envObserveProfile, "prod")
	require.NoError(t, writeConnectionConfig(cfgPath, connectionConfig{
		Profiles: map[string]connectionProfile{
			"prod": {URL: srv.URL, Token: "query-token"},
		},
	}))

	code, stdout, stderr := execCLIWithApp(t, func(app *cliApp) {
		app.enrollPollInterval = 5 * time.Millisecond
	}, "--admin-token", adminToken, "enroll")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Equal(t, "prod", seenLabel)
	assert.Contains(t, stdout, "Code:         plain-code-777")
	assert.Contains(t, stdout, "Tip: pass --qr")
	assert.Contains(t, stdout, "Field iPad")
	assert.Contains(t, stdout, "observe devices revoke dev_array_1")
}

func TestEnrollEndToEndAgainstLiveServer(t *testing.T) {
	resetEnrollTestEnv(t)

	const (
		adminToken      = "live-server-admin-secret"
		certFingerprint = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		advertisedURL   = "https://observe.prod.example:8443"
	)

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         "live-query-token",
			AdminToken:         adminToken,
			AdvertiseURL:       advertisedURL,
			TLSCertFingerprint: certFingerprint,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       7,
			MaxSeriesPerProject: 1000,
			FlushInterval:       25 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{
			{ID: "1", Slug: "game", PublicKeys: []string{"pub1"}},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	queryURL := "http://" + srv.QueryAddr()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(envObserveConfigFile, cfgPath)
	require.NoError(t, writeConnectionConfig(cfgPath, connectionConfig{
		Profiles: map[string]connectionProfile{
			"prod": {URL: queryURL, Token: cfg.Server.QueryToken},
		},
	}))

	// 1. Mint via `observe enroll --profile prod --json` and redeem against the real server.
	code, stdout, stderr := execCLI(t, "enroll", "--profile", "prod", "--admin-token", adminToken, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)

	var out enrollJSONOutput
	require.NoError(t, json.Unmarshal([]byte(stdout), &out))
	assert.NotEmpty(t, out.Code)
	assert.Equal(t, advertisedURL, out.AdvertisedURL)
	assert.Equal(t, certFingerprint, out.CertFingerprint)
	assert.Equal(t, "prod", out.Label)

	claimed, err := client.New(queryURL, "").ClaimEnrollCode(context.Background(), out.Code, "Live On-Call iPhone")
	require.NoError(t, err)
	assert.Equal(t, "Live On-Call iPhone", claimed.Device.DisplayName)
	assert.NotEmpty(t, claimed.Device.ID)
	assert.NotEmpty(t, claimed.Token)

	// 2. Run `observe enroll --profile prod --qr --no-wait` to verify QR output without polling.
	code, stdout, stderr = execCLI(t, "enroll", "--profile", "prod", "--admin-token", adminToken, "--qr", "--no-wait")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, advertisedURL)
	assert.Contains(t, stdout, certFingerprint)
	assert.Contains(t, stdout, "▀")

	// 3. Run `observe enroll --profile prod` against the live server and claim the code while polling GET /v1/devices.
	pipeReader, pipeWriter := io.Pipe()
	var pollOut, pollErr bytes.Buffer
	mintedCodeCh := make(chan string, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		scanner := bufio.NewScanner(pipeReader)
		sent := false
		for scanner.Scan() {
			line := scanner.Text()
			if !sent && strings.HasPrefix(line, "Code:") {
				mintedCodeCh <- strings.TrimSpace(strings.TrimPrefix(line, "Code:"))
				sent = true
			}
		}
	}()

	execDone := make(chan int, 1)
	go func() {
		app := newCLIApp(strings.NewReader(""), io.MultiWriter(&pollOut, pipeWriter), &pollErr)
		app.enrollPollInterval = 10 * time.Millisecond
		execDone <- app.execute(context.Background(), []string{"enroll", "--profile", "prod", "--admin-token", adminToken})
	}()

	var secondClaim model.ClaimedDevice
	select {
	case mintedCode := <-mintedCodeCh:
		secondClaim, err = client.New(queryURL, "").ClaimEnrollCode(context.Background(), mintedCode, "Live Polled iPhone")
		require.NoError(t, err)
	case earlyCode := <-execDone:
		_ = pipeWriter.Close()
		<-readerDone
		t.Fatalf("enroll exited unexpectedly (%d): stdout=%q stderr=%q", earlyCode, pollOut.String(), pollErr.String())
	case <-time.After(5 * time.Second):
		_ = pipeWriter.Close()
		<-readerDone
		t.Fatal("timed out waiting for minted enrollment code")
	}

	select {
	case code = <-execDone:
	case <-time.After(5 * time.Second):
		_ = pipeWriter.Close()
		<-readerDone
		t.Fatal("timed out waiting for live enroll polling to observe claim")
	}
	_ = pipeWriter.Close()
	<-readerDone

	require.Equal(t, exitCodeOK, code, "stderr=%s", pollErr.String())
	assert.Empty(t, pollErr.String())
	assert.Contains(t, pollOut.String(), `Enrolled "Live Polled iPhone" (device `+secondClaim.Device.ID+`)`)
	assert.Contains(t, pollOut.String(), "observe devices revoke "+secondClaim.Device.ID)
}
