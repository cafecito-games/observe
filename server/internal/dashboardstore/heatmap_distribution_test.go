// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardstore

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDistributionHeatmapPublish(t *testing.T) {
	t.Parallel()
	if os.Getenv("GOWORK") == "off" {
		t.Skip("distribution heatmaps require the workspace dashboard SDK")
	}
	const raw = `{"version":1,"dashboard":"latency","title":"Latency","sections":[{"id":"overview","title":"Overview","rows":[{"height":"tall","widgets":[{"type":"heatmap","heatmap_mode":"distribution","metric":"latency","step":"10s"}]}]}]}`
	store := NewStore(newTestMetaDB(t))
	for _, dry := range []bool{true, false} {
		res, err := store.PutRaw(t.Context(), "latency", []byte(raw), PutOptions{DryRun: dry})
		require.NoError(t, err)
		require.Equal(t, int64(1), res.Revision)
	}
	original, err := store.Get(t.Context(), "latency")
	require.NoError(t, err)
	for _, dry := range []bool{true, false} {
		for _, replace := range []string{`"step":"11s"`, `"step":"10s","agg":"sum"`, `"step":"10s","extra":true`} {
			_, err := store.PutRaw(t.Context(), "latency", []byte(strings.Replace(raw, `"step":"10s"`, replace, 1)), PutOptions{DryRun: dry, ExpectedRevision: new(int64(1))})
			require.Error(t, err)
		}
	}
	got, err := store.Get(t.Context(), "latency")
	require.NoError(t, err)
	require.Equal(t, original, got)
}
