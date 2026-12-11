// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
)

const signedIntegrationConfigEnv = "OBSERVE_SIGNED_INTEGRATION_CONFIG"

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

type signedIntegrationTokenResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type signedIntegrationReport struct {
	Enqueued     uint64 `json:"enqueued"`
	Sent         uint64 `json:"sent"`
	Retried      uint64 `json:"retried"`
	Failed       uint64 `json:"failed"`
	TokenFetches int64  `json:"token_fetches"`
}

// TestSignedCredentialProviderLiveRoundTrip exercises the public SDK's
// CredentialProvider against a live Observe server configured with
// ingest_policy.mode: signed. It is skipped during normal unit test runs and
// invoked by server/internal/sdkintegration via `task sdk:integration`.
func TestSignedCredentialProviderLiveRoundTrip(t *testing.T) {
	rawConfig := os.Getenv(signedIntegrationConfigEnv)
	if rawConfig == "" {
		t.Skipf("set %s (or run `task sdk:integration`) to run the live signed credential test", signedIntegrationConfigEnv)
	}

	var cfg signedIntegrationConfig
	require.NoError(t, json.Unmarshal([]byte(rawConfig), &cfg))
	require.NotEmpty(t, cfg.ReportPath)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	var tokenFetches atomic.Int64

	client, err := observe.New(observe.Config{
		Endpoint:                cfg.IngestURL,
		ProjectID:               cfg.ProjectID,
		Service:                 cfg.Service,
		BatchSize:               2,
		FlushInterval:           50 * time.Millisecond,
		CredentialRefreshLeeway: time.Duration(cfg.RefreshLeewayMillis) * time.Millisecond,
		OnError:                 func(deliveryErr error) { t.Logf("signed delivery failure: %v", deliveryErr) },
		CredentialProvider: observe.CredentialProviderFunc(func(ctx context.Context) (observe.IngestCredential, error) {
			tokenFetches.Add(1)
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, cfg.TokenURL, nil)
			if reqErr != nil {
				return observe.IngestCredential{}, reqErr
			}
			resp, doErr := httpClient.Do(req)
			if doErr != nil {
				return observe.IngestCredential{}, doErr
			}
			defer func() { _ = resp.Body.Close() }()

			body, readErr := io.ReadAll(resp.Body)
			if readErr != nil {
				return observe.IngestCredential{}, readErr
			}
			if resp.StatusCode != http.StatusOK {
				return observe.IngestCredential{}, fmt.Errorf("token issuer returned HTTP %d: %s", resp.StatusCode, string(body))
			}

			var decoded signedIntegrationTokenResponse
			if unmarshalErr := json.Unmarshal(body, &decoded); unmarshalErr != nil {
				return observe.IngestCredential{}, unmarshalErr
			}
			return observe.IngestCredential{
				Token:     decoded.Token,
				ExpiresAt: decoded.ExpiresAt,
			}, nil
		}),
	})
	require.NoError(t, err)

	ctx := context.Background()

	require.NoError(t, client.Log(ctx, observe.LogRecord{
		Level:      observe.LogInfo,
		Body:       cfg.FirstLogBody,
		Attributes: observe.Attributes{"phase": "initial"},
	}))
	require.NoError(t, client.RecordMetric(ctx, observe.Metric{
		Name:       cfg.MetricName,
		Type:       observe.MetricCounter,
		Value:      1,
		Attributes: observe.Attributes{"phase": "initial"},
	}))

	flushCtx1, cancel1 := context.WithTimeout(ctx, 15*time.Second)
	defer cancel1()
	require.NoError(t, client.Flush(flushCtx1))

	if cfg.WaitBeforeSecondMillis > 0 {
		time.Sleep(time.Duration(cfg.WaitBeforeSecondMillis) * time.Millisecond)
	}

	require.NoError(t, client.Log(ctx, observe.LogRecord{
		Level:      observe.LogInfo,
		Body:       cfg.SecondLogBody,
		Attributes: observe.Attributes{"phase": "renewed"},
	}))
	require.NoError(t, client.RecordMetric(ctx, observe.Metric{
		Name:       cfg.MetricName,
		Type:       observe.MetricCounter,
		Value:      2,
		Attributes: observe.Attributes{"phase": "renewed"},
	}))

	flushCtx2, cancel2 := context.WithTimeout(ctx, 15*time.Second)
	defer cancel2()
	require.NoError(t, client.Flush(flushCtx2))

	shutdownCtx, cancelShutdown := context.WithTimeout(ctx, 15*time.Second)
	defer cancelShutdown()
	require.NoError(t, client.Shutdown(shutdownCtx))

	stats := client.Stats()
	require.Zero(t, stats.Failed)
	require.Equal(t, stats.Enqueued, stats.Sent)

	encodedReport, err := json.Marshal(signedIntegrationReport{
		Enqueued:     stats.Enqueued,
		Sent:         stats.Sent,
		Retried:      stats.Retried,
		Failed:       stats.Failed,
		TokenFetches: tokenFetches.Load(),
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cfg.ReportPath, encodedReport, 0o600))
}
