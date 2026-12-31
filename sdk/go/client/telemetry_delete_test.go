// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientTelemetryDeleteMethods(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

	var seenAuth, seenMethod, seenPath string
	var seenQuery map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenMethod = r.Method
		seenPath = r.URL.Path
		seenQuery = make(map[string]string)
		for key, values := range r.URL.Query() {
			if len(values) > 0 {
				seenQuery[key] = values[0]
			}
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/metrics":
			_ = json.NewEncoder(w).Encode(MetricDeleteResult{
				DryRun:                              true,
				ProjectID:                           "1",
				SeriesMatched:                       2,
				SeriesPruned:                        1,
				Buckets10sDeleted:                   10,
				CoarseBucketsDeleted:                map[string]int64{"1h": 3},
				CoarseBucketsRebuilt:                map[string]int64{"1h": 1, "1d": 1},
				CoarseBucketsDestroyedUnrebuildable: map[string]int64{"1d": 2},
				RollupPeriodsAffected:               2,
			})
		case "/v1/logs":
			_ = json.NewEncoder(w).Encode(LogDeleteResult{ProjectID: "1", LogsDeleted: 5, PartitionsAffected: 1})
		case "/v1/events":
			_ = json.NewEncoder(w).Encode(EventDeleteResult{ProjectID: "1", EventsDeleted: 3, AttachmentsDeleted: 1, IssueGroupsDeleted: 1})
		case "/v1/traces":
			_ = json.NewEncoder(w).Encode(TraceDeleteResult{ProjectID: "1", TransactionsDeleted: 4, PartitionsAffected: 1})
		case "/v1/issues/grp-42":
			_ = json.NewEncoder(w).Encode(IssueDeleteResult{GroupID: "grp-42", ProjectID: "1", Deleted: true, EventsDeleted: 2})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Without admin token, all methods fail fast with ErrAdminTokenRequired.
	noAdminClient := New(srv.URL, "query-tok")
	_, err := noAdminClient.DeleteMetrics(context.Background(), MetricDeleteFilter{Project: "1", Name: "x"})
	assert.ErrorIs(t, err, ErrAdminTokenRequired)
	_, err = noAdminClient.DeleteLogs(context.Background(), LogDeleteFilter{Project: "1", Environment: "prod"})
	assert.ErrorIs(t, err, ErrAdminTokenRequired)
	_, err = noAdminClient.DeleteEvents(context.Background(), EventDeleteFilter{Project: "1", Environment: "prod"})
	assert.ErrorIs(t, err, ErrAdminTokenRequired)
	_, err = noAdminClient.DeleteTraces(context.Background(), TraceDeleteFilter{Project: "1", Environment: "prod"})
	assert.ErrorIs(t, err, ErrAdminTokenRequired)
	_, err = noAdminClient.DeleteIssue(context.Background(), "grp-42", IssueDeleteOptions{})
	assert.ErrorIs(t, err, ErrAdminTokenRequired)

	adminClient := New(srv.URL, "query-tok", WithAdminToken("admin-tok"))

	metricRes, err := adminClient.DeleteMetrics(context.Background(), MetricDeleteFilter{
		Project:     "game-server",
		Name:        "f1.probe.count",
		Environment: "f1-probe",
		From:        from,
		To:          to,
		DryRun:      true,
	})
	require.NoError(t, err)
	assert.Equal(t, "Bearer admin-tok", seenAuth)
	assert.Equal(t, http.MethodDelete, seenMethod)
	assert.Equal(t, "/v1/metrics", seenPath)
	assert.Equal(t, "game-server", seenQuery["project"])
	assert.Equal(t, "f1.probe.count", seenQuery["name"])
	assert.Equal(t, "f1-probe", seenQuery["environment"])
	assert.Equal(t, "true", seenQuery["dry_run"])
	assert.Equal(t, 1, metricRes.SeriesPruned)
	assert.Equal(t, map[string]int64{"1h": 3}, metricRes.CoarseBucketsDeleted)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, metricRes.CoarseBucketsRebuilt)
	assert.Equal(t, map[string]int64{"1d": 2}, metricRes.CoarseBucketsDestroyedUnrebuildable)
	assert.Equal(t, 2, metricRes.RollupPeriodsAffected)

	logRes, err := adminClient.DeleteLogs(context.Background(), LogDeleteFilter{Project: "1", Environment: "f1-probe"})
	require.NoError(t, err)
	assert.Equal(t, "/v1/logs", seenPath)
	assert.Equal(t, int64(5), logRes.LogsDeleted)

	eventRes, err := adminClient.DeleteEvents(context.Background(), EventDeleteFilter{Project: "1", Environment: "f1-probe"})
	require.NoError(t, err)
	assert.Equal(t, "/v1/events", seenPath)
	assert.Equal(t, int64(3), eventRes.EventsDeleted)

	traceRes, err := adminClient.DeleteTraces(context.Background(), TraceDeleteFilter{Project: "1", Environment: "f1-probe"})
	require.NoError(t, err)
	assert.Equal(t, "/v1/traces", seenPath)
	assert.Equal(t, int64(4), traceRes.TransactionsDeleted)

	issueRes, err := adminClient.DeleteIssue(context.Background(), "grp-42", IssueDeleteOptions{Project: "1"})
	require.NoError(t, err)
	assert.Equal(t, "/v1/issues/grp-42", seenPath)
	assert.Equal(t, "1", seenQuery["project"])
	assert.True(t, issueRes.Deleted)
}
