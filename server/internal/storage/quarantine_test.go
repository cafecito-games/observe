// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func openQuarantineTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"11111111111111111111111111111111"}},
		{ID: "2", Slug: "game-client", PublicKeys: []string{"22222222222222222222222222222222"}},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestQuarantineStorage_StoreListExpiryAndBudget(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openQuarantineTestStore(t)

	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	payload1 := json.RawMessage(`{"record_counts":{"trace_metric":1},"metrics":[{"name":"client.fps","value":999}]}`)
	payload2 := json.RawMessage(`{"record_counts":{"log":1},"logs":[{"body":"spike"}]}`)

	// Empty state returns non-nil empty slice and map.
	initial, err := store.ListQuarantineSamples(ctx, "", 50, t0)
	require.NoError(t, err)
	require.NotNil(t, initial)
	assert.Empty(t, initial)

	initialUsed, err := store.QuarantineUsedBytes(ctx, "", t0)
	require.NoError(t, err)
	require.NotNil(t, initialUsed)
	assert.Empty(t, initialUsed)

	// Store first sample for project 2 within budget.
	maxBudget := int64(len(payload1) + len(payload2) + 8)
	stored1, err := store.StoreQuarantineSample(ctx, model.QuarantineSample{
		ProjectID:     "2",
		DetectedAt:    t0,
		ExpiresAt:     t0.Add(time.Hour),
		RuleKind:      model.QuarantineRuleKindDistribution,
		RuleTarget:    "client.fps",
		Reason:        "fps spike",
		RecordCount:   1,
		EnvelopeBytes: 200,
		Payload:       payload1,
	}, maxBudget, t0)
	require.NoError(t, err)
	assert.Positive(t, stored1.ID)
	assert.Equal(t, int64(len(payload1)), stored1.SizeBytes)

	// Store second sample for project 2 (newer timestamp).
	stored2, err := store.StoreQuarantineSample(ctx, model.QuarantineSample{
		ProjectID:     "2",
		DetectedAt:    t0.Add(10 * time.Second),
		ExpiresAt:     t0.Add(2 * time.Hour),
		RuleKind:      model.QuarantineRuleKindRate,
		RuleTarget:    "log",
		Reason:        "log spike",
		RecordCount:   1,
		EnvelopeBytes: 150,
		Payload:       payload2,
	}, maxBudget, t0.Add(10*time.Second))
	require.NoError(t, err)
	assert.Greater(t, stored2.ID, stored1.ID)

	// Third sample exceeds remaining budget -> ErrQuarantineBudgetExhausted.
	_, err = store.StoreQuarantineSample(ctx, model.QuarantineSample{
		ProjectID:     "2",
		DetectedAt:    t0.Add(20 * time.Second),
		ExpiresAt:     t0.Add(2 * time.Hour),
		RuleKind:      model.QuarantineRuleKindRate,
		RuleTarget:    "log",
		Reason:        "overflow",
		RecordCount:   1,
		EnvelopeBytes: 150,
		Payload:       payload2,
	}, maxBudget, t0.Add(20*time.Second))
	require.ErrorIs(t, err, ErrQuarantineBudgetExhausted)

	// List returns newest-first and resolves project slug ("game-client" -> "2").
	listed, err := store.ListQuarantineSamples(ctx, "game-client", 50, t0.Add(30*time.Second))
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, stored2.ID, listed[0].ID)
	assert.Equal(t, stored1.ID, listed[1].ID)

	used, err := store.QuarantineUsedBytes(ctx, "game-client", t0.Add(30*time.Second))
	require.NoError(t, err)
	assert.Equal(t, int64(len(payload1)+len(payload2)), used["2"])

	// Normal partitions and metric_series remain completely empty.
	assert.Zero(t, store.SeriesCount())
	queryNow := time.Now().UTC().Truncate(time.Minute)
	metricsRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project: "2",
		Name:    "client.fps",
		From:    queryNow.Add(-time.Hour),
		To:      queryNow,
		Step:    time.Minute,
	})
	require.NoError(t, err)
	assert.Empty(t, metricsRes.Series)

	// Advance past sample 1 TTL (1h + 1s): sample 1 disappears from reads and
	// pre-insert expiry reclamation frees budget for a new sample!
	t1 := t0.Add(time.Hour + time.Second)
	listedAfterExpiry, err := store.ListQuarantineSamples(ctx, "2", 50, t1)
	require.NoError(t, err)
	require.Len(t, listedAfterExpiry, 1)
	assert.Equal(t, stored2.ID, listedAfterExpiry[0].ID)

	usedAfterExpiry, err := store.QuarantineUsedBytes(ctx, "2", t1)
	require.NoError(t, err)
	assert.Equal(t, int64(len(payload2)), usedAfterExpiry["2"])

	stored3, err := store.StoreQuarantineSample(ctx, model.QuarantineSample{
		ProjectID:     "2",
		DetectedAt:    t1,
		ExpiresAt:     t1.Add(time.Hour),
		RuleKind:      model.QuarantineRuleKindDistribution,
		RuleTarget:    "client.fps",
		Reason:        "post-expiry spike",
		RecordCount:   1,
		EnvelopeBytes: 180,
		Payload:       payload1,
	}, maxBudget, t1)
	require.NoError(t, err)
	assert.Greater(t, stored3.ID, stored2.ID)

	// Advance past all remaining TTLs and verify RunMaintenance prunes & reports metric.
	t2 := t1.Add(2 * time.Hour)
	require.NoError(t, store.RunMaintenance(ctx, t2, nil))

	prunedSamples := store.RetentionPrunedSamples()
	var prunedQuarantine float64
	for _, sample := range prunedSamples {
		if sample.Attributes["kind"] == "quarantine_samples" {
			prunedQuarantine = sample.Value
		}
	}
	assert.InDelta(t, 2.0, prunedQuarantine, 1e-9)

	remaining, err := store.ListQuarantineSamples(ctx, "", 50, t0)
	require.NoError(t, err)
	assert.Empty(t, remaining, "maintenance must physically delete expired rows")
}

func TestQuarantineStorage_ConcurrentInsertsRespectBudgetAtomically(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openQuarantineTestStore(t)

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	payload := json.RawMessage(`{"record_counts":{"trace_metric":1},"marker":"concurrent-test-payload"}`)
	const maxAllowed = 4
	budget := int64(len(payload) * maxAllowed)

	var (
		wg        sync.WaitGroup
		succeeded atomic.Int64
		exhausted atomic.Int64
	)
	for worker := range 12 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_, err := store.StoreQuarantineSample(ctx, model.QuarantineSample{
				ProjectID:     "2",
				DetectedAt:    now,
				ExpiresAt:     now.Add(time.Hour),
				RuleKind:      model.QuarantineRuleKindRate,
				RuleTarget:    "trace_metric",
				Reason:        fmt.Sprintf("worker-%d", id),
				RecordCount:   1,
				EnvelopeBytes: 128,
				Payload:       payload,
			}, budget, now)
			switch err {
			case nil:
				succeeded.Add(1)
			case ErrQuarantineBudgetExhausted:
				exhausted.Add(1)
			default:
				assert.NoError(t, err)
			}
		}(worker)
	}
	wg.Wait()

	assert.Equal(t, int64(maxAllowed), succeeded.Load())
	assert.Equal(t, int64(8), exhausted.Load())

	used, err := store.QuarantineUsedBytes(ctx, "2", now)
	require.NoError(t, err)
	assert.Equal(t, budget, used["2"])
}
