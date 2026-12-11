// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sdkintegration

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type signedIntegrationConfig struct {
	IngestURL              string `json:"ingest_url"`
	TokenURL               string `json:"token_url"`
	ProjectID              string `json:"project_id"`
	Service                string `json:"service"`
	RefreshLeewayMillis    int64  `json:"refresh_leeway_ms"`
	WaitBeforeSecondMillis int64  `json:"wait_before_second_ms"`
	FirstLogBody           string `json:"first_log_body"`
	SecondLogBody          string `json:"second_log_body"`
	MetricName             string `json:"metric_name"`
	ReportPath             string `json:"report_path"`
}

type signedIntegrationReport struct {
	Enqueued     uint64 `json:"enqueued"`
	Sent         uint64 `json:"sent"`
	Retried      uint64 `json:"retried"`
	Failed       uint64 `json:"failed"`
	TokenFetches int64  `json:"token_fetches"`
}

func TestGoSDKSignedCredentialProviderEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the signed credential SDK round trip", integrationEnvVar)
	}

	const (
		projectID   = "1"
		projectSlug = "sdk-signed-project"
		queryToken  = "sdk-signed-query-token"
		issuerID    = "auth.integration.test"
		audience    = "observe-ingest"
	)

	pub1, priv1, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	pub2, priv2, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	_, revokedPriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	zeroSkew := time.Duration(0)
	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:   projectID,
			Slug: projectSlug,
			IngestPolicy: config.IngestPolicyConfig{
				Mode:        config.IngestPolicyModeSigned,
				Audience:    audience,
				MaxTokenTTL: 5 * time.Minute,
				ClockSkew:   &zeroSkew,
				Issuers: []config.IngestIssuerConfig{{
					ID: issuerID,
					Keys: []config.IngestKeyConfig{
						{
							KeyID:     "key-v1",
							PublicKey: base64.RawURLEncoding.EncodeToString(pub1),
						},
						{
							KeyID:     "key-v2",
							PublicKey: base64.RawURLEncoding.EncodeToString(pub2),
						},
					},
				}},
			},
		}},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	apiClient := client.New("http://"+srv.QueryAddr(), queryToken)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	t.Run("proactive expiry renewal across batches", func(t *testing.T) {
		started := time.Now().UTC().Add(-time.Minute)
		var issuedCount atomic.Int64

		issuerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			call := issuedCount.Add(1)
			nowUnix := time.Now().UTC().Unix()

			var (
				keyID      string
				signingKey ed25519.PrivateKey
				expUnix    int64
			)
			if call == 1 {
				// Remaining lifetime is (3s, 4s]; with 2.5s refresh leeway, the
				// initial batch uses this token and a 1.6s wait guarantees the
				// second batch proactively renews before sending.
				keyID = "key-v1"
				signingKey = priv1
				expUnix = nowUnix + 4
			} else {
				keyID = "key-v2"
				signingKey = priv2
				expUnix = nowUnix + 120
			}

			token, mintErr := mintSignedIngestToken(signingKey, keyID, issuerID, audience, projectID, "player-proactive", nowUnix, expUnix)
			if mintErr != nil {
				http.Error(w, mintErr.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      token,
				"expires_at": time.Unix(expUnix, 0).UTC(),
			})
		}))
		t.Cleanup(issuerSrv.Close)

		testCfg := signedIntegrationConfig{
			IngestURL:              "http://" + srv.IngestAddr(),
			TokenURL:               issuerSrv.URL,
			ProjectID:              projectID,
			Service:                "signed-proactive-test",
			RefreshLeewayMillis:    2500,
			WaitBeforeSecondMillis: 1600,
			FirstLogBody:           "signed batch 1 initial token",
			SecondLogBody:          "signed batch 2 renewed token",
			MetricName:             "signed.proactive.deliveries",
		}

		report := runSignedSDKTest(t, testCfg)
		require.Zero(t, report.Failed)
		require.Equal(t, uint64(4), report.Enqueued)
		require.Equal(t, uint64(4), report.Sent)
		require.Zero(t, report.Retried, "proactive renewal should succeed without reactive 401 retries")
		require.Equal(t, int64(2), report.TokenFetches, "expected initial fetch plus one proactive renewal")
		require.Equal(t, int64(2), issuedCount.Load())

		verifySignedTelemetryStored(t, ctx, apiClient, projectSlug, started, testCfg, 3)
	})

	t.Run("401 forced refresh recovery on revoked signing key", func(t *testing.T) {
		started := time.Now().UTC().Add(-time.Minute)
		var issuedCount atomic.Int64

		issuerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			call := issuedCount.Add(1)
			nowUnix := time.Now().UTC().Unix()
			expUnix := nowUnix + 120

			keyID := "key-v2"
			signingKey := priv2
			if call == 1 {
				// Unknown kid causes live observe-server to return 401 Unauthorized,
				// exercising the SDK's single forced refresh-and-retry path.
				keyID = "key-revoked"
				signingKey = revokedPriv
			}

			token, mintErr := mintSignedIngestToken(signingKey, keyID, issuerID, audience, projectID, "player-recovery", nowUnix, expUnix)
			if mintErr != nil {
				http.Error(w, mintErr.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      token,
				"expires_at": time.Unix(expUnix, 0).UTC(),
			})
		}))
		t.Cleanup(issuerSrv.Close)

		testCfg := signedIntegrationConfig{
			IngestURL:              "http://" + srv.IngestAddr(),
			TokenURL:               issuerSrv.URL,
			ProjectID:              projectID,
			Service:                "signed-recovery-test",
			RefreshLeewayMillis:    30_000,
			WaitBeforeSecondMillis: 0,
			FirstLogBody:           "signed 401 recovery batch 1",
			SecondLogBody:          "signed 401 recovery batch 2",
			MetricName:             "signed.recovery.deliveries",
		}

		report := runSignedSDKTest(t, testCfg)
		require.Zero(t, report.Failed)
		require.Equal(t, uint64(4), report.Enqueued)
		require.Equal(t, uint64(4), report.Sent)
		require.Equal(t, uint64(1), report.Retried, "expected exactly one 401 refresh retry")
		require.Equal(t, int64(2), report.TokenFetches, "expected revoked token fetch plus one forced refresh")
		require.Equal(t, int64(2), issuedCount.Load())

		verifySignedTelemetryStored(t, ctx, apiClient, projectSlug, started, testCfg, 3)
	})
}

func verifySignedTelemetryStored(
	t *testing.T,
	ctx context.Context,
	apiClient *client.Client,
	projectSlug string,
	started time.Time,
	testCfg signedIntegrationConfig,
	expectedMetricSum float64,
) {
	t.Helper()
	window := func() (time.Time, time.Time) { return started, time.Now().UTC().Add(time.Minute) }

	requireEventually(t, ctx, "signed logs for "+testCfg.Service, func() error {
		from, to := window()
		page, queryErr := apiClient.QueryLogs(ctx, client.LogQuery{
			Project: projectSlug,
			Service: testCfg.Service,
			From:    from,
			To:      to,
			Limit:   50,
		})
		if queryErr != nil {
			return queryErr
		}
		var sawFirst, sawSecond bool
		for _, record := range page.Logs {
			switch record.Body {
			case testCfg.FirstLogBody:
				sawFirst = true
			case testCfg.SecondLogBody:
				sawSecond = true
			}
		}
		if !sawFirst || !sawSecond {
			return fmt.Errorf("missing expected signed logs (first=%v second=%v, total=%d)", sawFirst, sawSecond, len(page.Logs))
		}
		return nil
	})

	requireEventually(t, ctx, "signed metric "+testCfg.MetricName, func() error {
		from, to := window()
		result, queryErr := apiClient.QueryMetrics(ctx, client.MetricQuery{
			Project:      projectSlug,
			Name:         testCfg.MetricName,
			From:         from,
			To:           to,
			Step:         10 * time.Second,
			Aggregations: []string{"sum"},
			Where:        map[string]string{"service": testCfg.Service},
		})
		if queryErr != nil {
			return queryErr
		}
		if len(result.Series) == 0 {
			return errors.New("no signed metric series stored yet")
		}
		if got := result.Series[0].Summary["sum"]; got < expectedMetricSum-0.001 {
			return fmt.Errorf("signed metric sum=%v, want %v", got, expectedMetricSum)
		}
		return nil
	})
}

func runSignedSDKTest(t *testing.T, cfg signedIntegrationConfig) signedIntegrationReport {
	t.Helper()

	cfg.ReportPath = filepath.Join(t.TempDir(), "signed-report.json")
	encodedCfg, err := json.Marshal(cfg)
	require.NoError(t, err)

	sdkDir := filepath.Join(repositoryRoot(t), "sdk", "go")
	require.DirExists(t, sdkDir)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "go", "test", "-count=1", "-run", "^TestSignedCredentialProviderLiveRoundTrip$", ".")
	command.Dir = sdkDir
	command.Env = append(os.Environ(),
		"GOWORK=off",
		"CGO_ENABLED=0",
		"OBSERVE_SIGNED_INTEGRATION_CONFIG="+string(encodedCfg),
	)

	output, err := command.CombinedOutput()
	require.NoError(t, err, "sdk signed integration test failed:\n%s", output)

	rawReport, err := os.ReadFile(cfg.ReportPath)
	require.NoError(t, err, "read signed integration report (test output:\n%s)", output)

	var report signedIntegrationReport
	require.NoError(t, json.Unmarshal(rawReport, &report), "decode signed integration report: %s", rawReport)
	return report
}

func mintSignedIngestToken(
	signingKey ed25519.PrivateKey,
	keyID string,
	issuer string,
	audience string,
	projectID string,
	subject string,
	issuedAt int64,
	expiresAt int64,
) (string, error) {
	headerBytes, err := json.Marshal(map[string]string{
		"alg": "EdDSA",
		"typ": "observe-ingest+jwt",
		"kid": keyID,
	})
	if err != nil {
		return "", err
	}
	payloadBytes, err := json.Marshal(map[string]any{
		"iss":        issuer,
		"aud":        audience,
		"sub":        subject,
		"project_id": projectID,
		"iat":        issuedAt,
		"exp":        expiresAt,
	})
	if err != nil {
		return "", err
	}

	headerPart := base64.RawURLEncoding.EncodeToString(headerBytes)
	payloadPart := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signingInput := headerPart + "." + payloadPart
	signature := ed25519.Sign(signingKey, []byte(signingInput))
	signaturePart := base64.RawURLEncoding.EncodeToString(signature)
	return signingInput + "." + signaturePart, nil
}
