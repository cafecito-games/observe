// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func generateTestTLSCertFiles(t *testing.T, dir string) (certFile, keyFile, expectedFingerprint string) {
	t.Helper()

	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	serialNumber, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	require.NoError(t, err)

	template := x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			CommonName: "observe-test",
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost"},
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	require.NoError(t, err)

	sum := sha256.Sum256(derBytes)
	expectedFingerprint = "sha256:" + hex.EncodeToString(sum[:])

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyDER, err := x509.MarshalECPrivateKey(privateKey)
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	certFile = filepath.Join(dir, "server-cert.pem")
	keyFile = filepath.Join(dir, "server-key.pem")
	require.NoError(t, os.WriteFile(certFile, certPEM, 0o600))
	require.NoError(t, os.WriteFile(keyFile, keyPEM, 0o600))
	return certFile, keyFile, expectedFingerprint
}

func newEnrollTestServer(t *testing.T, mutate func(*config.Config), opts ...Option) (*Server, *storage.Store, http.Handler) {
	t.Helper()
	return newEnrollTestServerWithStoreOpts(t, mutate, nil, opts...)
}

func newEnrollTestServerWithStoreOpts(
	t *testing.T,
	mutate func(*config.Config),
	storeOpts []storage.Option,
	opts ...Option,
) (*Server, *storage.Store, http.Handler) {
	t.Helper()
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	if mutate != nil {
		mutate(cfg)
	}
	store, err := storage.Open(cfg.Storage, cfg.Projects, storeOpts...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store, opts...)
	require.NoError(t, err)
	return srv, store, srv.queryHandler()
}

func TestEnrollCreateAuthAndInputValidation(t *testing.T) {
	t.Parallel()

	t.Run("requires admin token and rejects query token with 403", func(t *testing.T) {
		t.Parallel()
		_, _, handler := newEnrollTestServer(t, nil)

		// Unauthenticated -> 401
		rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "", `{}`)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

		// Query token -> 403
		rec = doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-query-token", `{}`)
		assert.Equal(t, http.StatusForbidden, rec.Code)
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
		var forbiddenProblem huma.ErrorModel
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &forbiddenProblem))
		assert.Equal(t, http.StatusForbidden, forbiddenProblem.Status)
		assert.Contains(t, forbiddenProblem.Detail, "admin token required")
	})

	t.Run("disabled when admin token is unset", func(t *testing.T) {
		t.Parallel()
		_, _, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = ""
		})

		rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-query-token", `{}`)
		assert.Equal(t, http.StatusNotImplemented, rec.Code)
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.Equal(t, http.StatusNotImplemented, problem.Status)
		assert.Contains(t, problem.Detail, "server.admin_token")
	})

	t.Run("accepts empty body, empty json object, and labeled payload", func(t *testing.T) {
		t.Parallel()
		_, _, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdvertiseURL = "https://observe.example.com:8443/"
		})

		cases := []struct {
			name          string
			body          any
			expectedLabel string
		}{
			{name: "empty body", body: nil, expectedLabel: ""},
			{name: "whitespace body", body: "   \n ", expectedLabel: ""},
			{name: "empty object", body: `{}`, expectedLabel: ""},
			{name: "labeled object", body: `{"label":"  prod-oncall  "}`, expectedLabel: "prod-oncall"},
		}

		for _, tc := range cases {
			rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", tc.body)
			require.Equal(t, http.StatusCreated, rec.Code, "case=%s body=%s", tc.name, rec.Body.String())
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

			var resp model.EnrollResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.GreaterOrEqual(t, len(resp.Code), 32)
			assert.Equal(t, tc.expectedLabel, resp.Label)
			assert.Equal(t, model.DefaultDeviceGrants(), resp.Grants)
			assert.Equal(t, 5*time.Minute, resp.ExpiresAt.Sub(resp.CreatedAt))
			assert.Equal(t, "https://observe.example.com:8443", resp.ServerURL)
			assert.Empty(t, resp.CertFingerprint)
		}
	})

	t.Run("rejects malformed json, unknown fields, trailing data, and oversized bodies", func(t *testing.T) {
		t.Parallel()
		_, _, handler := newEnrollTestServer(t, nil)

		badBodies := []string{
			`{`,
			`null`,
			`[]`,
			`{"grants":["admin"]}`,
			`{"label":"prod"}{"extra":1}`,
		}
		for _, body := range badBodies {
			rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", body)
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"), "body=%s", body)
			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
			assert.Equal(t, http.StatusBadRequest, problem.Status)
		}

		oversized := `{"label":"` + strings.Repeat("a", maxQueryPatchBodyBytes+32) + `"}`
		rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", oversized)
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	})
}

func TestEnrollAdvertisedURLIgnoresHostHeaderAndCertFingerprintModes(t *testing.T) {
	t.Parallel()

	t.Run("unconfigured advertise_url never leaks Host or X-Forwarded-Host", func(t *testing.T) {
		t.Parallel()
		_, _, handler := newEnrollTestServer(t, nil)

		req := httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(`{}`))
		req.Host = "evil.attacker.example:8081"
		req.Header.Set("X-Forwarded-Host", "forwarded.attacker.example")
		req.Header.Set("Authorization", "Bearer secret-admin-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusCreated, rec.Code)
		assert.NotContains(t, rec.Body.String(), "evil.attacker.example")
		assert.NotContains(t, rec.Body.String(), "forwarded.attacker.example")

		var resp model.EnrollResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Empty(t, resp.ServerURL)
	})

	t.Run("configured advertise_url always overrides Host header", func(t *testing.T) {
		t.Parallel()
		_, _, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdvertiseURL = "https://observe.tailnet.ts.net:8443"
		})

		req := httptest.NewRequest(http.MethodPost, "/v1/enroll", strings.NewReader(`{}`))
		req.Host = "evil.attacker.example:8081"
		req.Header.Set("X-Forwarded-Host", "forwarded.attacker.example")
		req.Header.Set("Authorization", "Bearer secret-admin-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusCreated, rec.Code)
		assert.NotContains(t, rec.Body.String(), "evil.attacker.example")
		assert.NotContains(t, rec.Body.String(), "forwarded.attacker.example")

		var resp model.EnrollResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, "https://observe.tailnet.ts.net:8443", resp.ServerURL)
	})

	t.Run("server tls certificate fingerprint computed at startup over live HTTPS and client round trip", func(t *testing.T) {
		t.Parallel()

		certDir := t.TempDir()
		certFile, keyFile, expectedFingerprint := generateTestTLSCertFiles(t, certDir)

		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "secret-admin-token"
		cfg.Server.AdvertiseURL = "https://observe.prod.example:8443"
		cfg.Server.TLSCertFile = certFile
		cfg.Server.TLSKeyFile = keyFile

		srv, store := startTestServer(t, cfg)

		certPool := x509.NewCertPool()
		certPEM, err := os.ReadFile(certFile)
		require.NoError(t, err)
		require.True(t, certPool.AppendCertsFromPEM(certPEM))

		tlsHTTPClient := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					RootCAs:    certPool,
					MinVersion: tls.VersionTLS12,
				},
			},
		}

		ctx := context.Background()
		queryBase := "https://" + srv.QueryAddr()
		adminClient := client.New(queryBase, cfg.Server.QueryToken,
			client.WithAdminToken(cfg.Server.AdminToken),
			client.WithHTTPClient(tlsHTTPClient),
		)

		enrolled, err := adminClient.CreateEnrollCode(ctx, "prod-tls")
		require.NoError(t, err)
		assert.Equal(t, "https://observe.prod.example:8443", enrolled.ServerURL)
		assert.Equal(t, expectedFingerprint, enrolled.CertFingerprint)
		assert.Equal(t, model.DefaultDeviceGrants(), enrolled.Grants)

		anonClient := client.New(queryBase, "", client.WithHTTPClient(tlsHTTPClient))
		claimed, err := anonClient.ClaimEnrollCode(ctx, enrolled.Code, "Christian's iPhone")
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(claimed.Device.ID, "dev_"))
		assert.Equal(t, "Christian's iPhone", claimed.Device.DisplayName)
		assert.Equal(t, model.DefaultDeviceGrants(), claimed.Device.Grants)
		assert.True(t, strings.HasPrefix(claimed.Token, "obs_dev_"))

		lookedUp, err := store.LookupDeviceByToken(ctx, claimed.Token)
		require.NoError(t, err)
		assert.Equal(t, claimed.Device.ID, lookedUp.ID)
	})

	t.Run("explicit tls_cert_fingerprint overrides computed server TLS cert fingerprint", func(t *testing.T) {
		t.Parallel()

		certDir := t.TempDir()
		certFile, keyFile, computedFingerprint := generateTestTLSCertFiles(t, certDir)
		upstreamFingerprint := "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
		require.NotEqual(t, computedFingerprint, upstreamFingerprint)

		_, _, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Server.TLSCertFile = certFile
			cfg.Server.TLSKeyFile = keyFile
			cfg.Server.TLSCertFingerprint = "SHA256:FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF"
		})

		rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", `{}`)
		require.Equal(t, http.StatusCreated, rec.Code)

		var resp model.EnrollResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, upstreamFingerprint, resp.CertFingerprint)
	})

	t.Run("WithQueryTLSConfig computes leaf certificate fingerprint", func(t *testing.T) {
		t.Parallel()

		certDir := t.TempDir()
		certFile, keyFile, expectedFingerprint := generateTestTLSCertFiles(t, certDir)
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		require.NoError(t, err)

		_, _, handler := newEnrollTestServer(t, nil, WithQueryTLSConfig(&tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		}))

		rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", `{}`)
		require.Equal(t, http.StatusCreated, rec.Code)

		var resp model.EnrollResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, expectedFingerprint, resp.CertFingerprint)
	})

	t.Run("server constructor fails closed on invalid tls files or unpaired config", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		store, err := storage.Open(cfg.Storage, cfg.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		badCfg := *cfg
		badCfg.Server.TLSCertFile = "/nonexistent/cert.pem"
		_, err = New(&badCfg, store)
		require.Error(t, err)

		missingFilesCfg := *cfg
		missingFilesCfg.Server.TLSCertFile = "/nonexistent/cert.pem"
		missingFilesCfg.Server.TLSKeyFile = "/nonexistent/key.pem"
		_, err = New(&missingFilesCfg, store)
		require.Error(t, err)

		badURLCfg := *cfg
		badURLCfg.Server.AdvertiseURL = "not-a-url"
		_, err = New(&badURLCfg, store)
		require.Error(t, err)

		badFingerprintCfg := *cfg
		badFingerprintCfg.Server.TLSCertFingerprint = "sha256:bad"
		_, err = New(&badFingerprintCfg, store)
		require.Error(t, err)
	})
}

func TestEnrollClaimValidationNoOracleAndStoragePersistence(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	testLogger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	srv, store, handler := newEnrollTestServer(t, nil, WithLogger(testLogger))
	ctx := context.Background()

	// Mint a valid code first.
	mintRec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", `{"label":"ios"}`)
	require.Equal(t, http.StatusCreated, mintRec.Code)
	var minted model.EnrollResponse
	require.NoError(t, json.Unmarshal(mintRec.Body.Bytes(), &minted))

	// Bad JSON / missing fields return 400 and do not consume the valid code.
	badClaimPayloads := []string{
		``,
		`null`,
		`{`,
		`{"code":"` + minted.Code + `","display_name":"iPhone","extra":true}`,
		`{"code":"` + minted.Code + `","display_name":"iPhone"}{}`,
		`{"code":"` + minted.Code + `"}`,
		`{"code":"` + minted.Code + `","display_name":"   \t\n  "}`,
		`{"display_name":"iPhone"}`,
		`{"code":"   ","display_name":"iPhone"}`,
	}
	for _, payload := range badClaimPayloads {
		rec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll/claim", "", payload)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "payload=%s body=%s", payload, rec.Body.String())
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"), "payload=%s", payload)
		var problem huma.ErrorModel
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.Equal(t, http.StatusBadRequest, problem.Status)
	}

	// Oversized claim body -> 413.
	oversized := `{"code":"abc","display_name":"` + strings.Repeat("x", maxQueryPatchBodyBytes+32) + `"}`
	oversizedRec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll/claim", "", oversized)
	assert.Equal(t, http.StatusRequestEntityTooLarge, oversizedRec.Code)
	assert.Equal(t, "application/problem+json", oversizedRec.Header().Get("Content-Type"))

	// Mint a short-lived code that expires immediately so we can test expired vs unknown vs claimed.
	shortLived, err := store.CreateCode(ctx, "short", model.DefaultDeviceGrants(), 5*time.Millisecond)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return time.Now().UTC().After(shortLived.ExpiresAt)
	}, time.Second, 2*time.Millisecond)

	// Use distinct remote IPs so rate limiting does not interfere with oracle assertions.
	doClaimFromIP := func(ip, code, displayName string) *httptest.ResponseRecorder {
		body, marshalErr := json.Marshal(model.EnrollClaimRequest{
			Code:        code,
			DisplayName: displayName,
		})
		require.NoError(t, marshalErr)
		req := httptest.NewRequest(http.MethodPost, "/v1/enroll/claim", bytes.NewReader(body))
		req.RemoteAddr = ip
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Unknown code -> 401
	unknownRec := doClaimFromIP("198.51.100.1:1001", "totally-unknown-code-value", "Phone A")
	assert.Equal(t, http.StatusUnauthorized, unknownRec.Code)
	assert.Empty(t, unknownRec.Header().Get("WWW-Authenticate"))
	assert.Equal(t, "application/problem+json", unknownRec.Header().Get("Content-Type"))
	var unknownProblem huma.ErrorModel
	require.NoError(t, json.Unmarshal(unknownRec.Body.Bytes(), &unknownProblem))
	assert.Equal(t, http.StatusUnauthorized, unknownProblem.Status)
	assert.Equal(t, "invalid or expired enrollment code", unknownProblem.Detail)

	// 2. Expired code -> identical 401 and body
	expiredRec := doClaimFromIP("198.51.100.2:1002", shortLived.Code, "Phone B")
	assert.Equal(t, unknownRec.Code, expiredRec.Code)
	assert.Equal(t, unknownRec.Body.Bytes(), expiredRec.Body.Bytes())
	assert.Equal(t, unknownRec.Header(), expiredRec.Header())

	// 3. Valid claim succeeds (unauthenticated, no Bearer header) and returns flat device response.
	claimRec := doClaimFromIP("198.51.100.3:1003", minted.Code, "  On-Call iPhone  ")
	require.Equal(t, http.StatusOK, claimRec.Code, claimRec.Body.String())
	assert.Equal(t, "no-store", claimRec.Header().Get("Cache-Control"))

	var claimWire map[string]any
	require.NoError(t, json.Unmarshal(claimRec.Body.Bytes(), &claimWire))
	assert.Contains(t, claimWire, "device_id")
	assert.Contains(t, claimWire, "display_name")
	assert.Contains(t, claimWire, "token")
	assert.Contains(t, claimWire, "grants")
	assert.Contains(t, claimWire, "created_at")

	var claimedResp model.EnrollClaimResponse
	require.NoError(t, json.Unmarshal(claimRec.Body.Bytes(), &claimedResp))
	assert.True(t, strings.HasPrefix(claimedResp.DeviceID, "dev_"))
	assert.Equal(t, "On-Call iPhone", claimedResp.DisplayName)
	assert.True(t, strings.HasPrefix(claimedResp.Token, "obs_dev_"))
	assert.Equal(t, model.DefaultDeviceGrants(), claimedResp.Grants)
	assert.False(t, claimedResp.CreatedAt.IsZero())

	// Verify device is persisted in storage and looked up by token.
	devices, err := store.ListDevices(ctx)
	require.NoError(t, err)
	require.Len(t, devices, 1)
	assert.Equal(t, claimedResp.DeviceID, devices[0].ID)
	assert.Equal(t, "On-Call iPhone", devices[0].DisplayName)
	assert.Equal(t, model.DefaultDeviceGrants(), devices[0].Grants)

	lookedUp, err := store.LookupDeviceByToken(ctx, claimedResp.Token)
	require.NoError(t, err)
	assert.Equal(t, claimedResp.DeviceID, lookedUp.ID)

	// 4. Re-claiming already-claimed code -> identical 401 and body to unknown and expired.
	reclaimedRec := doClaimFromIP("198.51.100.4:1004", minted.Code, "Second Phone")
	assert.Equal(t, unknownRec.Code, reclaimedRec.Code)
	assert.Equal(t, unknownRec.Body.Bytes(), reclaimedRec.Body.Bytes())
	assert.Equal(t, unknownRec.Header(), reclaimedRec.Header())

	// Neither code nor device token is ever logged.
	assert.NotContains(t, logBuf.String(), minted.Code)
	assert.NotContains(t, logBuf.String(), claimedResp.Token)
	_ = srv
}

func TestEnrollClaimConcurrentRaceOverHTTP(t *testing.T) {
	t.Parallel()

	_, store, handler := newEnrollTestServer(t, nil)
	ctx := context.Background()

	mintRec := doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", `{}`)
	require.Equal(t, http.StatusCreated, mintRec.Code)
	var minted model.EnrollResponse
	require.NoError(t, json.Unmarshal(mintRec.Body.Bytes(), &minted))

	const callers = 24
	start := make(chan struct{})
	type outcome struct {
		status int
		body   []byte
	}
	outcomes := make([]outcome, callers)
	var waitGroup sync.WaitGroup

	for index := range callers {
		waitGroup.Add(1)
		go func(callerIndex int) {
			defer waitGroup.Done()
			payload, err := json.Marshal(model.EnrollClaimRequest{
				Code:        minted.Code,
				DisplayName: fmt.Sprintf("Device-%02d", callerIndex),
			})
			if err != nil {
				outcomes[callerIndex] = outcome{status: http.StatusInternalServerError}
				return
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/enroll/claim", bytes.NewReader(payload))
			req.RemoteAddr = fmt.Sprintf("203.0.113.%d:4000", callerIndex+1)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			<-start
			handler.ServeHTTP(rec, req)
			outcomes[callerIndex] = outcome{status: rec.Code, body: rec.Body.Bytes()}
		}(index)
	}

	close(start)
	waitGroup.Wait()

	var (
		winners []model.EnrollClaimResponse
		denied  int
	)
	for _, out := range outcomes {
		switch out.status {
		case http.StatusOK:
			var claimed model.EnrollClaimResponse
			require.NoError(t, json.Unmarshal(out.body, &claimed))
			winners = append(winners, claimed)
		case http.StatusUnauthorized:
			denied++
		default:
			t.Fatalf("unexpected status %d body=%s", out.status, string(out.body))
		}
	}

	require.Len(t, winners, 1)
	assert.Equal(t, callers-1, denied)

	devices, err := store.ListDevices(ctx)
	require.NoError(t, err)
	require.Len(t, devices, 1)
	assert.Equal(t, winners[0].DeviceID, devices[0].ID)

	lookedUp, err := store.LookupDeviceByToken(ctx, winners[0].Token)
	require.NoError(t, err)
	assert.Equal(t, winners[0].DeviceID, lookedUp.ID)
}

func TestEnrollClaimRateLimiting(t *testing.T) {
	t.Parallel()

	t.Run("enforces per-IP limit, ignores spoofed forwarded headers, and refills with clock", func(t *testing.T) {
		t.Parallel()

		now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
		srv, _, handler := newEnrollTestServer(t, nil)
		srv.claimLimiter = newIPRateLimiter(1.0/10.0, 3, 100, 15*time.Minute, func() time.Time { return now })

		sendClaim := func(remoteAddr, forwardedFor string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/v1/enroll/claim", strings.NewReader(`{"code":"unknown-code","display_name":"Phone"}`))
			req.RemoteAddr = remoteAddr
			if forwardedFor != "" {
				req.Header.Set("X-Forwarded-For", forwardedFor)
			}
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec
		}

		// Three requests from same IP across varying ports and spoofed X-Forwarded-For consume the burst of 3.
		for attempt := range 3 {
			rec := sendClaim(fmt.Sprintf("198.51.100.50:%d", 5000+attempt), fmt.Sprintf("10.0.0.%d", attempt+1))
			assert.Equal(t, http.StatusUnauthorized, rec.Code, "attempt=%d", attempt)
		}

		// Fourth request from same IP (even with a different port and X-Forwarded-For) is rejected with 429 + Retry-After.
		blocked := sendClaim("198.51.100.50:9999", "10.0.0.200")
		assert.Equal(t, http.StatusTooManyRequests, blocked.Code)
		assert.Equal(t, "10", blocked.Header().Get("Retry-After"))
		assert.Equal(t, "application/problem+json", blocked.Header().Get("Content-Type"))
		var limitProblem huma.ErrorModel
		require.NoError(t, json.Unmarshal(blocked.Body.Bytes(), &limitProblem))
		assert.Equal(t, http.StatusTooManyRequests, limitProblem.Status)
		assert.Equal(t, "rate limit exceeded", limitProblem.Detail)

		// Different client IP still has its own independent bucket.
		otherIP := sendClaim("198.51.100.51:5000", "")
		assert.Equal(t, http.StatusUnauthorized, otherIP.Code)

		// Advancing clock by 10 seconds refills 1 token for 198.51.100.50.
		now = now.Add(10 * time.Second)
		refilled := sendClaim("198.51.100.50:6000", "")
		assert.Equal(t, http.StatusUnauthorized, refilled.Code)
	})

	t.Run("live server default claim limiter returns 429 after burst and pkg/client propagates APIError", func(t *testing.T) {
		t.Parallel()

		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "secret-admin-token"
		srv, _ := startTestServer(t, cfg)

		ctx := context.Background()
		baseURL := "http://" + srv.QueryAddr()
		anonClient := client.New(baseURL, "")

		for range int(defaultClaimBurst) {
			_, err := anonClient.ClaimEnrollCode(ctx, "unknown-code", "iPhone")
			var apiErr *client.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
		}

		_, err := anonClient.ClaimEnrollCode(ctx, "unknown-code", "iPhone")
		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
		assert.Equal(t, "rate limit exceeded", apiErr.Message)
	})

	t.Run("ip rate limiter bounds tracked entries", func(t *testing.T) {
		t.Parallel()

		now := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
		limiter := newIPRateLimiter(1, 2, 3, time.Minute, func() time.Time { return now })

		for index := range 10 {
			allowed, _ := limiter.allow(fmt.Sprintf("192.0.2.%d", index))
			assert.True(t, allowed)
			now = now.Add(time.Second)
		}
		assert.LessOrEqual(t, len(limiter.entries), 3)
	})
}
