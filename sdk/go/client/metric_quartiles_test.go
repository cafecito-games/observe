// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBoxPlotClientFixtures(t *testing.T) {
	t.Parallel()
	read := func(name string, status int) (*MetricDistributionResult, error) {
		t.Helper()
		data, err := os.ReadFile("testdata/box_plot/" + name + ".json")
		require.NoError(t, err)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write(data)
		}))
		defer srv.Close()
		return New(srv.URL, "token").GetMetricDistribution(t.Context(), MetricDistributionQuery{Name: "api.latency"})
	}
	got, err := read("success", http.StatusOK)
	require.NoError(t, err)
	require.Len(t, got.Series, 3)
	for _, estimate := range []*float64{got.Series[1].P25, got.Series[1].P50, got.Series[1].P75} {
		require.NotNil(t, estimate)
		assert.Zero(t, *estimate)
	}
	assert.Equal(t, "v1", got.Series[0].Labels["release"])
	assert.Len(t, got.Series[0].Buckets, 5)
	require.NotNil(t, got.Series[0].P50)
	assert.InDelta(t, 3, *got.Series[0].P50, 0.03)

	var legacy MetricDistributionSeries
	require.NoError(t, json.Unmarshal([]byte(`{"count":1,"min":0,"max":0,"buckets":[{"lower":0,"upper":0,"count":1}]}`), &legacy))
	assert.Nil(t, legacy.P25)
	assert.Nil(t, legacy.P50)
	assert.Nil(t, legacy.P75)
	assert.Len(t, legacy.Buckets, 1)

	empty, err := read("empty", http.StatusOK)
	require.NoError(t, err)
	assert.Empty(t, empty.Series)
	_, err = read("error", http.StatusBadRequest)
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.ErrorContains(t, err, "top")
}
