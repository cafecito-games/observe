// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// firstPartyClientResponseLimit mirrors client.DefaultMaxResponseBytes in
// sdk/go. It is duplicated rather than imported because the release-order gate
// builds this module with GOWORK=off against the *released* sdk/go, where a
// symbol added in the same change does not yet exist. TestDefaultMaxResponseBytes
// in sdk/go/client asserts the other half of this pair, so changing either
// number fails a test that names the other.
const firstPartyClientResponseLimit int64 = 64 << 20

// TestDefaultQueryPointBudgetFitsClientResponseLimit pins the relationship
// between the two limits added for the query-budget finding. The server's point
// budget bounds the response body it will produce, and the first-party client
// refuses a body above its own read bound; if the former outgrows the latter,
// an extreme but entirely legal query fails in every first-party client with a
// size error instead of returning data. Raising one without the other is the
// mistake this test exists to catch.
func TestDefaultQueryPointBudgetFitsClientResponseLimit(t *testing.T) {
	t.Parallel()

	// Six aggregations is the widest a single query can request, so it is the
	// worst case for bytes per point.
	allAggregations := []string{"avg", "sum", "min", "max", "p95", "count"}
	values := make(map[string]float64, len(allAggregations))
	for _, name := range allAggregations {
		values[name] = 1234.5678
	}

	const sampleSize = 1000
	points := make([]model.MetricPoint, sampleSize)
	for index := range points {
		points[index] = model.MetricPoint{
			Timestamp: time.Now().UTC(),
			Values:    values,
			Count:     42,
		}
	}

	encoded, err := json.Marshal(model.MetricQueryResult{
		Name: "game.tick.duration_ms",
		From: time.Now().UTC(),
		To:   time.Now().UTC(),
		Step: 10 * time.Second,
		Series: []model.MetricSeriesResult{{
			Name:    "game.tick.duration_ms",
			Type:    model.MetricTypeDistribution,
			Unit:    "ms",
			Labels:  map[string]string{"server_id": "node-17", "service": "gameserver"},
			Points:  points,
			Summary: values,
		}},
	})
	require.NoError(t, err)

	bytesPerPoint := int64(len(encoded)) / sampleSize
	worstCaseResponse := bytesPerPoint * int64(config.DefaultMaxQueryPoints)

	assert.Lessf(t, worstCaseResponse, firstPartyClientResponseLimit,
		"a %d point response is ~%d MiB at %d bytes/point, above the client's %d MiB read limit; "+
			"lower config.DefaultMaxQueryPoints or raise client.DefaultMaxResponseBytes together",
		config.DefaultMaxQueryPoints, worstCaseResponse>>20, bytesPerPoint,
		firstPartyClientResponseLimit>>20)
}
