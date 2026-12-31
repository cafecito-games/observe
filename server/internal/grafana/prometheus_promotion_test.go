// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package grafana

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestPromQueryRangePromotesStepWithWarningsAndValidMatrix(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Now().UTC().Truncate(24 * time.Hour)
	oneYearAgo := now.AddDate(-1, 0, 0)

	// Configure 14d raw, 90d 1h, and 1095d 1d so a 1-year range is served by 1d.
	cfg := config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 5000,
		FlushInterval:       50 * time.Millisecond,
		MetricRollups: config.MetricRollupsConfig{
			Enabled: new(true),
			Tiers: []config.MetricRollupTier{
				{Resolution: time.Hour, RetentionDays: 90},
				{Resolution: 24 * time.Hour, RetentionDays: 1095},
			},
		},
	}
	projects := []config.ProjectConfig{{ID: "1", Slug: "game-server"}}

	// Ingest a metric sample 200 days ago (only retained in 1d after 90d 1h prune)
	// and a sample 30 days ago (retained in 1h and 1d, pruned from 14d raw).
	sampleDay := now.AddDate(0, 0, -200).Add(12 * time.Hour)
	sample30d := now.AddDate(0, 0, -30).Add(12 * time.Hour)
	clockNow := sampleDay
	store, err := storage.Open(cfg, projects, storage.WithClock(func() time.Time { return clockNow }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	for _, ts := range []time.Time{sampleDay, sample30d} {
		clockNow = ts
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    ts,
			Metrics: []model.MetricSample{
				{
					Timestamp: ts,
					ProjectID: "1",
					Name:      "game.tick.duration_ms",
					Type:      model.MetricTypeDistribution,
					Unit:      "ms",
					Value:     22.5,
					Service:   "gameserver",
				},
			},
		}))
		require.NoError(t, store.Flush(ctx))
	}
	clockNow = now
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	srv := httptest.NewServer(NewHandler(store, nil, nil))
	defer srv.Close()

	// Query 1 year with step=15s -> must promote to 1d and return HTTP 200 with warnings.
	params := url.Values{}
	params.Set("query", "game_tick_duration_ms")
	params.Set("start", fmt.Sprintf("%d", oneYearAgo.Unix()))
	params.Set("end", fmt.Sprintf("%d", now.Unix()))
	params.Set("step", "15s")

	resp, err := http.Get(srv.URL + "/prom/api/v1/query_range?" + params.Encode())
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var decoded struct {
		Status   string   `json:"status"`
		Warnings []string `json:"warnings"`
		Data     struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Values [][2]any          `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&decoded))
	assert.Equal(t, "success", decoded.Status)
	assert.Equal(t, "matrix", decoded.Data.ResultType)
	require.Len(t, decoded.Warnings, 1)
	assert.Contains(t, decoded.Warnings[0], "step promoted from 15s to 1d: only 1d resolution is retained before ")
	require.Len(t, decoded.Data.Result, 1)
	require.Len(t, decoded.Data.Result[0].Values, 2)
	assert.Equal(t, "22.5", decoded.Data.Result[0].Values[0][1])

	// A 30-day range with step=15s promotes to 1h (finest covering tier).
	params30d := url.Values{}
	params30d.Set("query", "game_tick_duration_ms")
	params30d.Set("start", fmt.Sprintf("%d", now.AddDate(0, 0, -30).Unix()))
	params30d.Set("end", fmt.Sprintf("%d", now.Unix()))
	params30d.Set("step", "15s")

	resp30d, err := http.Get(srv.URL + "/prom/api/v1/query_range?" + params30d.Encode())
	require.NoError(t, err)
	defer func() { _ = resp30d.Body.Close() }()
	require.Equal(t, http.StatusOK, resp30d.StatusCode)

	var decoded30d struct {
		Status   string   `json:"status"`
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.NewDecoder(resp30d.Body).Decode(&decoded30d))
	assert.Equal(t, "success", decoded30d.Status)
	require.Len(t, decoded30d.Warnings, 1)
	assert.Contains(t, decoded30d.Warnings[0], "step promoted from 15s to 1h: only 1h resolution is retained before ")

	// Recent 1h query does not promote and omits "warnings" completely.
	paramsRecent := url.Values{}
	paramsRecent.Set("query", "game_tick_duration_ms")
	paramsRecent.Set("start", fmt.Sprintf("%d", now.Add(-time.Hour).Unix()))
	paramsRecent.Set("end", fmt.Sprintf("%d", now.Unix()))
	paramsRecent.Set("step", "1m")

	respRecent, err := http.Get(srv.URL + "/prom/api/v1/query_range?" + paramsRecent.Encode())
	require.NoError(t, err)
	defer func() { _ = respRecent.Body.Close() }()
	require.Equal(t, http.StatusOK, respRecent.StatusCode)

	var rawRecent map[string]any
	require.NoError(t, json.NewDecoder(respRecent.Body).Decode(&rawRecent))
	assert.Equal(t, "success", rawRecent["status"])
	assert.NotContains(t, rawRecent, "warnings")

	// Untileable 15s step inside raw retention promotes to 20s with a warning naming 10s.
	params15sRaw := url.Values{}
	params15sRaw.Set("query", "game_tick_duration_ms")
	params15sRaw.Set("start", fmt.Sprintf("%d", now.Add(-time.Hour).Unix()))
	params15sRaw.Set("end", fmt.Sprintf("%d", now.Unix()))
	params15sRaw.Set("step", "15s")

	resp15sRaw, err := http.Get(srv.URL + "/prom/api/v1/query_range?" + params15sRaw.Encode())
	require.NoError(t, err)
	defer func() { _ = resp15sRaw.Body.Close() }()
	require.Equal(t, http.StatusOK, resp15sRaw.StatusCode)

	var decoded15sRaw struct {
		Status   string   `json:"status"`
		Warnings []string `json:"warnings"`
	}
	require.NoError(t, json.NewDecoder(resp15sRaw.Body).Decode(&decoded15sRaw))
	assert.Equal(t, "success", decoded15sRaw.Status)
	require.Len(t, decoded15sRaw.Warnings, 1)
	assert.Contains(t, decoded15sRaw.Warnings[0], "step promoted from 15s to 20s: only 10s resolution is retained before ")
}
