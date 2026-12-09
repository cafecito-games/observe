// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func openResymbolicateTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		RetentionDays: 14,
		FlushInterval: 10 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "uzir-client", PublicKeys: []string{"pk1"}},
		{ID: "2", Slug: "uzir-server", PublicKeys: []string{"pk2"}},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})
	return store
}

func TestStoreResymbolicateEventsAndGroupReconciliation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openResymbolicateTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	// Ingest events spanning repairable and non-repairable statuses:
	// - ev-missing-1: release 1.0.0, missing_symbols, group old-abandoned -> moves to group new-a (old-abandoned drops to 0)
	// - ev-partial-1: release 1.0.0, partial, group old-shared (2 events) -> moves to group new-b (old-shared drops to 1, NOT abandoned)
	// - ev-failed-1:  release 1.0.0, failed, group old-shared -> stays in old-shared, status becomes symbolicated
	// - ev-sym-1:     release 1.0.0, already symbolicated -> MUST NOT be touched
	// - ev-na-1:      release 1.0.0, not_applicable -> MUST NOT be touched
	// - ev-other-rel: release 2.0.0, missing_symbols -> excluded by release filter
	// - ev-other-prj: project 2, release 1.0.0, missing_symbols -> excluded by project filter
	rawPayload := json.RawMessage(`{"event_id":"raw-preserved","exception":{"values":[{"type":"SIGSEGV"}]}}`)
	events := []model.EventRecord{
		{
			EventID:             "ev-missing-1",
			GroupID:             "old-abandoned",
			Timestamp:           now.Add(-5 * time.Minute),
			ProjectID:           "1",
			Level:               "fatal",
			Release:             "1.0.0",
			Title:               "SIGSEGV",
			RawPayload:          rawPayload,
			SymbolicationStatus: model.SymbolicationStatusMissingSymbols,
		},
		{
			EventID:             "ev-partial-1",
			GroupID:             "old-shared",
			Timestamp:           now.Add(-4 * time.Minute),
			ProjectID:           "1",
			Level:               "error",
			Release:             "1.0.0",
			Title:               "EXC_BAD_ACCESS",
			RawPayload:          rawPayload,
			SymbolicationStatus: model.SymbolicationStatusPartial,
		},
		{
			EventID:             "ev-failed-1",
			GroupID:             "old-shared",
			Timestamp:           now.Add(-3 * time.Minute),
			ProjectID:           "1",
			Level:               "error",
			Release:             "1.0.0",
			Title:               "EXC_BAD_ACCESS",
			RawPayload:          rawPayload,
			SymbolicationStatus: model.SymbolicationStatusFailed,
		},
		{
			EventID:             "ev-sym-1",
			GroupID:             "already-good",
			Timestamp:           now.Add(-2 * time.Minute),
			ProjectID:           "1",
			Level:               "error",
			Release:             "1.0.0",
			Title:               "Already Symbolicated",
			RawPayload:          rawPayload,
			SymbolicationStatus: model.SymbolicationStatusSymbolicated,
		},
		{
			EventID:             "ev-na-1",
			GroupID:             "not-native",
			Timestamp:           now.Add(-1 * time.Minute),
			ProjectID:           "1",
			Level:               "error",
			Release:             "1.0.0",
			Title:               "JS Error",
			RawPayload:          rawPayload,
			SymbolicationStatus: model.SymbolicationStatusNotApplicable,
		},
		{
			EventID:             "ev-other-rel",
			GroupID:             "other-rel-group",
			Timestamp:           now,
			ProjectID:           "1",
			Level:               "fatal",
			Release:             "2.0.0",
			Title:               "Other Release",
			RawPayload:          rawPayload,
			SymbolicationStatus: model.SymbolicationStatusMissingSymbols,
		},
		{
			EventID:             "ev-other-prj",
			GroupID:             "other-prj-group",
			Timestamp:           now,
			ProjectID:           "2",
			Level:               "fatal",
			Release:             "1.0.0",
			Title:               "Other Project",
			RawPayload:          rawPayload,
			SymbolicationStatus: model.SymbolicationStatusMissingSymbols,
		},
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events:    events,
	}))
	require.NoError(t, store.Flush(ctx))

	touched := make(map[string]int)
	enrich := func(_ context.Context, ev *model.EventRecord) {
		touched[ev.EventID]++
		switch ev.EventID {
		case "ev-missing-1":
			ev.SymbolicationStatus = model.SymbolicationStatusSymbolicated
			ev.GroupID = "new-group-a"
			ev.ResolvedExceptions = []model.ExceptionInfo{{
				Type: "SIGSEGV",
				Frames: []model.StackFrame{{
					Function:   "Player::tick()",
					Filename:   "game/player.cpp",
					LineNumber: 42,
					Resolved:   true,
				}},
			}}
		case "ev-partial-1":
			ev.SymbolicationStatus = model.SymbolicationStatusSymbolicated
			ev.GroupID = "new-group-b"
			ev.ResolvedExceptions = []model.ExceptionInfo{{
				Type: "EXC_BAD_ACCESS",
				Frames: []model.StackFrame{{
					Function:   "Renderer::draw()",
					Filename:   "render/draw.cpp",
					LineNumber: 99,
					Resolved:   true,
				}},
			}}
		case "ev-failed-1":
			ev.SymbolicationStatus = model.SymbolicationStatusSymbolicated
			// Keeps GroupID == "old-shared"
			ev.ResolvedExceptions = []model.ExceptionInfo{{
				Type: "EXC_BAD_ACCESS",
				Frames: []model.StackFrame{{
					Function:   "Audio::mix()",
					Filename:   "audio/mix.cpp",
					LineNumber: 12,
					Resolved:   true,
				}},
			}}
		}
	}

	// Dry-run previews exact counts and abandoned groups without mutating storage.
	dryResult, err := store.ResymbolicateEvents(ctx, ResymbolicateFilter{
		ProjectID: "uzir-client",
		Release:   "1.0.0",
		DryRun:    true,
	}, enrich)
	require.NoError(t, err)
	assert.True(t, dryResult.DryRun)
	assert.Equal(t, 3, dryResult.EventsScanned)
	assert.Equal(t, 3, dryResult.EventsResymbolicated)
	assert.Equal(t, 2, dryResult.EventsMoved)
	assert.Equal(t, 0, dryResult.Unchanged)
	assert.Equal(t, []string{"old-abandoned"}, dryResult.AbandonedGroups)

	// Confirm dry-run did not mutate the stored event.
	evBefore, err := store.GetEvent(ctx, "ev-missing-1")
	require.NoError(t, err)
	assert.Equal(t, model.SymbolicationStatusMissingSymbols, evBefore.SymbolicationStatus)
	assert.Equal(t, "old-abandoned", evBefore.GroupID)

	// Real resymbolication pass.
	touched = make(map[string]int)
	result, err := store.ResymbolicateEvents(ctx, ResymbolicateFilter{
		ProjectID: "uzir-client",
		Release:   "1.0.0",
	}, enrich)
	require.NoError(t, err)
	assert.False(t, result.DryRun)
	assert.Equal(t, 3, result.EventsScanned)
	assert.Equal(t, 3, result.EventsResymbolicated)
	assert.Equal(t, 2, result.EventsMoved)
	assert.Equal(t, 0, result.Unchanged)
	assert.Equal(t, []string{"old-abandoned"}, result.AbandonedGroups)

	// Verify already-symbolicated, not_applicable, other release, and other project were never passed to enrich.
	assert.Equal(t, 1, touched["ev-missing-1"])
	assert.Equal(t, 1, touched["ev-partial-1"])
	assert.Equal(t, 1, touched["ev-failed-1"])
	assert.Zero(t, touched["ev-sym-1"])
	assert.Zero(t, touched["ev-na-1"])
	assert.Zero(t, touched["ev-other-rel"])
	assert.Zero(t, touched["ev-other-prj"])

	// Verify updated events and untouched raw payload.
	repaired, err := store.GetEvent(ctx, "ev-missing-1")
	require.NoError(t, err)
	assert.Equal(t, model.SymbolicationStatusSymbolicated, repaired.SymbolicationStatus)
	assert.Equal(t, "new-group-a", repaired.GroupID)
	require.Len(t, repaired.ResolvedExceptions, 1)
	assert.Equal(t, "Player::tick()", repaired.ResolvedExceptions[0].Frames[0].Function)
	assert.JSONEq(t, string(rawPayload), string(repaired.RawPayload))

	// Verify issue_groups reconciliation.
	abandonedDetail, err := store.GetIssue(ctx, "old-abandoned", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(0), abandonedDetail.Issue.EventCount)

	sharedDetail, err := store.GetIssue(ctx, "old-shared", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), sharedDetail.Issue.EventCount)

	newGroupADetail, err := store.GetIssue(ctx, "new-group-a", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), newGroupADetail.Issue.EventCount)
	assert.Equal(t, "ev-missing-1", newGroupADetail.Issue.LastEventID)

	newGroupBDetail, err := store.GetIssue(ctx, "new-group-b", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), newGroupBDetail.Issue.EventCount)

	// Second run is a 0-event, 0-move idempotent no-op.
	second, err := store.ResymbolicateEvents(ctx, ResymbolicateFilter{
		ProjectID: "uzir-client",
		Release:   "1.0.0",
	}, enrich)
	require.NoError(t, err)
	assert.Equal(t, 0, second.EventsScanned)
	assert.Equal(t, 0, second.EventsResymbolicated)
	assert.Equal(t, 0, second.EventsMoved)
	assert.Equal(t, 0, second.Unchanged)
	assert.Empty(t, second.AbandonedGroups)
}

func TestStoreResymbolicateRejectsNonRepairableStatuses(t *testing.T) {
	t.Parallel()

	store := openResymbolicateTestStore(t)
	noop := func(_ context.Context, _ *model.EventRecord) {}

	for _, status := range []model.SymbolicationStatus{
		model.SymbolicationStatusSymbolicated,
		model.SymbolicationStatusNotApplicable,
		model.SymbolicationStatus("invalid"),
	} {
		_, err := store.ResymbolicateEvents(context.Background(), ResymbolicateFilter{
			Statuses: []model.SymbolicationStatus{status},
		}, noop)
		require.Error(t, err, "expected rejection for status %q", status)
	}
}

func TestStoreResymbolicateConcurrentRunsDoNotDoubleApplyGroupMoves(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openResymbolicateTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)

	rawPayload := json.RawMessage(`{"event_id":"concurrent","exception":{"values":[{"type":"SIGSEGV"}]}}`)
	// Seed two events in old-group:
	// - ev-move (missing_symbols) will move to new-group
	// - ev-stay (symbolicated) stays in old-group, so old-group must end with event_count == 1 and never be abandoned.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{
			{
				EventID:             "ev-move",
				GroupID:             "old-group",
				Timestamp:           now.Add(-time.Minute),
				ProjectID:           "1",
				Level:               "fatal",
				Release:             "1.0.0",
				Title:               "SIGSEGV",
				RawPayload:          rawPayload,
				SymbolicationStatus: model.SymbolicationStatusMissingSymbols,
			},
			{
				EventID:             "ev-stay",
				GroupID:             "old-group",
				Timestamp:           now,
				ProjectID:           "1",
				Level:               "fatal",
				Release:             "1.0.0",
				Title:               "SIGSEGV",
				RawPayload:          rawPayload,
				SymbolicationStatus: model.SymbolicationStatusSymbolicated,
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	const workers = 4
	startGate := make(chan struct{})
	results := make([]model.ResymbolicateEventsResult, workers)
	errs := make([]error, workers)

	var wg sync.WaitGroup
	for index := range workers {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-startGate
			results[slot], errs[slot] = store.ResymbolicateEvents(ctx, ResymbolicateFilter{
				ProjectID: "1",
				Release:   "1.0.0",
			}, func(_ context.Context, ev *model.EventRecord) {
				time.Sleep(15 * time.Millisecond)
				ev.SymbolicationStatus = model.SymbolicationStatusSymbolicated
				ev.GroupID = "new-group"
				ev.ResolvedExceptions = []model.ExceptionInfo{{
					Type: "SIGSEGV",
					Frames: []model.StackFrame{{
						Function:   "World::step()",
						Filename:   "game/world.cpp",
						LineNumber: 17,
						Resolved:   true,
					}},
				}}
			})
		}(index)
	}
	close(startGate)
	wg.Wait()

	totalScanned := 0
	totalResymbolicated := 0
	totalMoved := 0
	for index := range workers {
		require.NoError(t, errs[index])
		totalScanned += results[index].EventsScanned
		totalResymbolicated += results[index].EventsResymbolicated
		totalMoved += results[index].EventsMoved
		assert.Empty(t, results[index].AbandonedGroups, "non-empty old-group must never be reported abandoned")
	}

	assert.Equal(t, 1, totalScanned, "only one concurrent run should scan ev-move")
	assert.Equal(t, 1, totalResymbolicated, "only one concurrent run should resymbolicate ev-move")
	assert.Equal(t, 1, totalMoved, "ev-move must move exactly once across concurrent runs")

	oldIssue, err := store.GetIssue(ctx, "old-group", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), oldIssue.Issue.EventCount)

	newIssue, err := store.GetIssue(ctx, "new-group", 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), newIssue.Issue.EventCount)
}
