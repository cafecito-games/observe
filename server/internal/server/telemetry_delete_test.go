// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestTelemetryDeleteAuthAndDisabledState(t *testing.T) {
	t.Parallel()

	t.Run("requires admin token and rejects query, device, upload, and ingest tokens", func(t *testing.T) {
		t.Parallel()

		srv, store, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Projects[0].UploadKeys = []string{"dif-upload-token"}
		})
		fullDevice := enrollDeviceWithGrants(t, store, "full-device", model.DefaultDeviceGrants())

		routes := []string{
			"/v1/metrics?project=1&environment=f1-probe&dry_run=true",
			"/v1/logs?project=1&environment=f1-probe&dry_run=true",
			"/v1/events?project=1&environment=f1-probe&dry_run=true",
			"/v1/traces?project=1&environment=f1-probe&dry_run=true",
			"/v1/issues/nonexistent-group?dry_run=true",
		}

		for _, route := range routes {
			unauthRec := doJSONRequest(t, handler, http.MethodDelete, route, "", nil)
			assert.Equal(t, http.StatusUnauthorized, unauthRec.Code, "route=%s", route)
			assert.Equal(t, "Bearer", unauthRec.Header().Get("WWW-Authenticate"))

			for _, nonAdmin := range []struct {
				name  string
				token string
			}{
				{name: "query token", token: srv.cfg.Server.QueryToken},
				{name: "device token", token: fullDevice.Token},
				{name: "upload token", token: "dif-upload-token"},
				{name: "project ingestion key", token: srv.cfg.Projects[0].PublicKeys[0]},
			} {
				rec := doJSONRequest(t, handler, http.MethodDelete, route, nonAdmin.token, nil)
				assert.Equal(t, http.StatusForbidden, rec.Code, "route=%s caller=%s", route, nonAdmin.name)
			}
		}
	})

	t.Run("returns 501 when admin token is unset", func(t *testing.T) {
		t.Parallel()

		_, _, handler := newEnrollTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = ""
		})

		rec := doJSONRequest(t, handler, http.MethodDelete, "/v1/metrics?project=1&name=f1.probe.count", "secret-query-token", nil)
		assert.Equal(t, http.StatusNotImplemented, rec.Code)
	})
}

func TestTelemetryDeleteValidation(t *testing.T) {
	t.Parallel()

	srv, _, handler := newEnrollTestServer(t, nil)
	adminToken := srv.cfg.Server.AdminToken

	badPaths := []string{
		"/v1/metrics?environment=prod",
		"/v1/metrics?project=1",
		"/v1/metrics?project=1&env=prod&environment=production",
		"/v1/metrics?project=1&name=x&from=2026-12-09T12:00:00Z&to=2026-12-09T11:00:00Z",
		"/v1/metrics?project=1&name=x&dry_run=maybe",
		"/v1/logs?environment=prod",
		"/v1/logs?project=1",
		"/v1/logs?project=1&env=a&environment=b",
		"/v1/events?project=1",
		"/v1/traces?project=1",
		"/v1/issues/grp-1?dry_run=notabool",
	}

	for _, path := range badPaths {
		rec := doJSONRequest(t, handler, http.MethodDelete, path, adminToken, nil)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "path=%s body=%s", path, rec.Body.String())
	}
}

func TestTelemetryDeleteEndToEndHTTP(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	srv, store, handler := newEnrollTestServerWithStoreOpts(t, nil, []storage.Option{storage.WithClock(func() time.Time { return base.Add(time.Hour) })})
	adminToken := srv.cfg.Server.AdminToken
	ctx := context.Background()

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    base,
		Metrics: []model.MetricSample{
			{Timestamp: base, ProjectID: "1", Name: "f1.probe.count", Type: model.MetricTypeCounter, Value: 1, Environment: "f1-probe"},
		},
		Logs: []model.LogRecord{
			{Timestamp: base, ProjectID: "1", Level: "info", Severity: 9, Service: "api", Environment: "f1-probe", Body: "probe log"},
		},
		Events: []model.EventRecord{
			{EventID: "ev-1", GroupID: "grp-1", Timestamp: base, ProjectID: "1", Level: "error", Environment: "f1-probe", Title: "Probe err"},
			{EventID: "ev-2", GroupID: "grp-2", Timestamp: base, ProjectID: "1", Level: "error", Environment: "production", Title: "Prod err"},
		},
		Transactions: []model.TransactionRecord{
			{EventID: "tx-1", TraceID: "tr-1", SpanID: "sp-1", Timestamp: base, ProjectID: "1", Name: "GET /probe", Op: "http.server", DurationMs: 4, Environment: "f1-probe"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Delete metric by name.
	rec := doJSONRequest(t, handler, http.MethodDelete, "/v1/metrics?project=1&name=f1.probe.count", adminToken, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var metricRes model.MetricDeleteResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &metricRes))
	assert.Equal(t, 1, metricRes.SeriesPruned)

	// Delete logs by environment.
	rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/logs?project=1&environment=f1-probe", adminToken, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var logRes model.LogDeleteResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &logRes))
	assert.Equal(t, int64(1), logRes.LogsDeleted)

	// Delete events by environment.
	rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/events?project=1&environment=f1-probe", adminToken, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var eventRes model.EventDeleteResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &eventRes))
	assert.Equal(t, int64(1), eventRes.EventsDeleted)
	assert.Equal(t, 1, eventRes.IssueGroupsDeleted)

	// Delete traces by environment.
	rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/traces?project=1&environment=f1-probe", adminToken, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var traceRes model.TraceDeleteResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &traceRes))
	assert.Equal(t, int64(1), traceRes.TransactionsDeleted)

	// Delete remaining issue group explicitly.
	rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/issues/grp-2", adminToken, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var issueRes model.IssueDeleteResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &issueRes))
	assert.True(t, issueRes.Deleted)
	assert.Equal(t, int64(1), issueRes.EventsDeleted)

	// Deleting again returns 404.
	rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/issues/grp-2", adminToken, nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestTelemetryDeleteMetricsHTTPReportsCoarseRollupCounts(t *testing.T) {
	t.Parallel()

	day1 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	srv, store, handler := newEnrollTestServerWithStoreOpts(t, nil, []storage.Option{storage.WithClock(func() time.Time { return day2 })})
	adminToken := srv.cfg.Server.AdminToken
	ctx := context.Background()

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    day1,
		Metrics: []model.MetricSample{
			{Timestamp: day1, ProjectID: "1", Name: "http.coarse.metric", Type: model.MetricTypeCounter, Value: 10, Environment: "prod"},
			{Timestamp: day1.Add(30 * time.Second), ProjectID: "1", Name: "http.coarse.metric", Type: model.MetricTypeCounter, Value: 90, Environment: "prod"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.RunMaintenance(ctx, day2, nil))

	path := "/v1/metrics?project=1&name=http.coarse.metric&from=2026-12-08T12:00:20Z&to=2026-12-08T12:00:50Z"
	dryRec := doJSONRequest(t, handler, http.MethodDelete, path+"&dry_run=true", adminToken, nil)
	require.Equal(t, http.StatusOK, dryRec.Code, dryRec.Body.String())
	var dryRes model.MetricDeleteResult
	require.NoError(t, json.Unmarshal(dryRec.Body.Bytes(), &dryRes))
	assert.True(t, dryRes.DryRun)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, dryRes.CoarseBucketsRebuilt)
	assert.Equal(t, 2, dryRes.RollupPeriodsAffected)

	liveRec := doJSONRequest(t, handler, http.MethodDelete, path, adminToken, nil)
	require.Equal(t, http.StatusOK, liveRec.Code, liveRec.Body.String())
	var liveRes model.MetricDeleteResult
	require.NoError(t, json.Unmarshal(liveRec.Body.Bytes(), &liveRes))
	assert.False(t, liveRes.DryRun)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, liveRes.CoarseBucketsRebuilt)
	assert.Equal(t, 2, liveRes.RollupPeriodsAffected)
}
