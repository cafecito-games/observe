// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func TestStatsCommandEmptyBreakdownAndFallback(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "0", formatSDKDiscardedValue(0, nil))
	assert.Equal(t, "42", formatSDKDiscardedValue(42, nil))
	assert.Empty(t, formatIngestRejectionsValue(nil))
	assert.Empty(t, formatIngestRejectionsValue(map[string]int64{"rate_limited": 0}))
	assert.Equal(t, "alpha=1, beta=2", formatIngestRejectionsValue(map[string]int64{
		"beta":  2,
		"alpha": 1,
		"zero":  0,
	}))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/v1/stats", r.URL.Path)
		writeJSONResp(w, client.ServerStats{
			UptimeSeconds:      10,
			EnvelopesAccepted:  5,
			SDKDiscardedEvents: 0,
		})
	}))
	defer srv.Close()

	code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", "tok", "stats")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "SDK discarded")
	assert.NotContains(t, stdout, "sampled")
	assert.NotContains(t, stdout, "PROJECT")
	assert.NotContains(t, stdout, "Ingest rejections")
}
