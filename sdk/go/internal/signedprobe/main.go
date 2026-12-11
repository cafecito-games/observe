// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command signedprobe exercises the Go SDK's refreshable CredentialProvider
// end to end against a live Observe server configured with ingest_policy.mode:
// signed, built as a separate process from sdk/go with GOWORK=off.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
)

type probeConfig struct {
	IngestURL              string `json:"ingest_url"`
	TokenURL               string `json:"token_url"`
	ProjectID              string `json:"project_id"`
	Service                string `json:"service"`
	RefreshLeewayMillis    int64  `json:"refresh_leeway_ms"`
	WaitBeforeSecondMillis int64  `json:"wait_before_second_ms"`
	FirstLogBody           string `json:"first_log_body"`
	SecondLogBody          string `json:"second_log_body"`
	MetricName             string `json:"metric_name"`
}

type tokenResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type probeReport struct {
	Enqueued     uint64 `json:"enqueued"`
	Sent         uint64 `json:"sent"`
	Retried      uint64 `json:"retried"`
	Failed       uint64 `json:"failed"`
	TokenFetches int64  `json:"token_fetches"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "signedprobe:", err)
		os.Exit(1)
	}
}

func run() error {
	rawConfig := os.Getenv("OBSERVE_SIGNED_PROBE_CONFIG")
	if rawConfig == "" {
		return errors.New("OBSERVE_SIGNED_PROBE_CONFIG is required")
	}
	var cfg probeConfig
	if err := json.Unmarshal([]byte(rawConfig), &cfg); err != nil {
		return fmt.Errorf("decode probe config: %w", err)
	}

	httpClient := &http.Client{Timeout: 10 * time.Second}
	var tokenFetches atomic.Int64

	client, err := observe.New(observe.Config{
		Endpoint:                cfg.IngestURL,
		ProjectID:               cfg.ProjectID,
		Service:                 cfg.Service,
		BatchSize:               2,
		FlushInterval:           50 * time.Millisecond,
		CredentialRefreshLeeway: time.Duration(cfg.RefreshLeewayMillis) * time.Millisecond,
		OnError:                 func(err error) { fmt.Fprintln(os.Stderr, "signedprobe delivery failure:", err) },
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

			var decoded tokenResponse
			if unmarshalErr := json.Unmarshal(body, &decoded); unmarshalErr != nil {
				return observe.IngestCredential{}, unmarshalErr
			}
			return observe.IngestCredential{
				Token:     decoded.Token,
				ExpiresAt: decoded.ExpiresAt,
			}, nil
		}),
	})
	if err != nil {
		return fmt.Errorf("new observe client: %w", err)
	}

	ctx := context.Background()

	if err := client.Log(ctx, observe.LogRecord{
		Level:      observe.LogInfo,
		Body:       cfg.FirstLogBody,
		Attributes: observe.Attributes{"phase": "initial"},
	}); err != nil {
		return fmt.Errorf("enqueue first log: %w", err)
	}
	if err := client.RecordMetric(ctx, observe.Metric{
		Name:       cfg.MetricName,
		Type:       observe.MetricCounter,
		Value:      1,
		Attributes: observe.Attributes{"phase": "initial"},
	}); err != nil {
		return fmt.Errorf("enqueue first metric: %w", err)
	}

	flushCtx1, cancel1 := context.WithTimeout(ctx, 15*time.Second)
	defer cancel1()
	if err := client.Flush(flushCtx1); err != nil {
		return fmt.Errorf("first flush: %w", err)
	}

	if cfg.WaitBeforeSecondMillis > 0 {
		time.Sleep(time.Duration(cfg.WaitBeforeSecondMillis) * time.Millisecond)
	}

	if err := client.Log(ctx, observe.LogRecord{
		Level:      observe.LogInfo,
		Body:       cfg.SecondLogBody,
		Attributes: observe.Attributes{"phase": "renewed"},
	}); err != nil {
		return fmt.Errorf("enqueue second log: %w", err)
	}
	if err := client.RecordMetric(ctx, observe.Metric{
		Name:       cfg.MetricName,
		Type:       observe.MetricCounter,
		Value:      2,
		Attributes: observe.Attributes{"phase": "renewed"},
	}); err != nil {
		return fmt.Errorf("enqueue second metric: %w", err)
	}

	flushCtx2, cancel2 := context.WithTimeout(ctx, 15*time.Second)
	defer cancel2()
	if err := client.Flush(flushCtx2); err != nil {
		return fmt.Errorf("second flush: %w", err)
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(ctx, 15*time.Second)
	defer cancelShutdown()
	if err := client.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}

	stats := client.Stats()
	if stats.Failed != 0 || stats.Sent != stats.Enqueued {
		return fmt.Errorf("incomplete delivery: %+v", stats)
	}

	return json.NewEncoder(os.Stdout).Encode(probeReport{
		Enqueued:     stats.Enqueued,
		Sent:         stats.Sent,
		Retried:      stats.Retried,
		Failed:       stats.Failed,
		TokenFetches: tokenFetches.Load(),
	})
}
