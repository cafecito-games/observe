// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDistributionSlicesFixtures(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"success", "empty", "error"} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile("testdata/distribution_slices/" + fixture + ".json")
			require.NoError(t, err)
			step := 10 * time.Second
			if fixture == "error" {
				step = 15 * time.Second
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, step.String(), r.URL.Query().Get("step"))
				if fixture == "error" {
					w.WriteHeader(http.StatusBadRequest)
				}
				_, _ = w.Write(data)
			}))
			defer srv.Close()
			got, err := New(srv.URL, "token").GetMetricDistribution(t.Context(), MetricDistributionQuery{Name: "latency", Step: step})
			if fixture == "error" {
				require.ErrorContains(t, err, "step")
				return
			}
			require.NoError(t, err)
			require.Equal(t, int64(10), got.StepSeconds)
			if fixture == "empty" {
				require.Empty(t, got.Series)
				return
			}
			require.Len(t, got.Boundaries, 33)
			require.Len(t, got.Series, 1)
			cols := got.Series[0].Slices
			require.Len(t, cols, 2)
			require.Equal(t, got.From, cols[0].Start)
			require.Len(t, cols[0].Counts, 32)
			require.Equal(t, int64(2), cols[0].Count)
			require.Nil(t, cols[1].Counts)
		})
	}
}
