// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

func TestQueryLogsPaginationTiedTimestamps(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	tiedTS := time.Date(2026, 12, 7, 15, 30, 0, 123456789, time.UTC)

	records := []model.LogRecord{
		{Timestamp: tiedTS, ProjectID: "1", Level: "error", Severity: 17, Service: "api", Body: "tied-1", Attributes: map[string]any{"keep": "yes"}},
		{Timestamp: tiedTS, ProjectID: "1", Level: "error", Severity: 17, Service: "api", Body: "tied-2", Attributes: map[string]any{"keep": "no"}},
		{Timestamp: tiedTS, ProjectID: "1", Level: "error", Severity: 17, Service: "api", Body: "tied-3", Attributes: map[string]any{"keep": "yes"}},
		{Timestamp: tiedTS, ProjectID: "1", Level: "error", Severity: 17, Service: "api", Body: "tied-4", Attributes: map[string]any{"keep": "yes"}},
		{Timestamp: tiedTS.Add(-time.Nanosecond), ProjectID: "1", Level: "error", Severity: 17, Service: "api", Body: "older-1", Attributes: map[string]any{"keep": "yes"}},
	}
	ingestLogsAndFlush(t, store, "1", records)

	// Full unfiltered reference order (ts_ns DESC, id DESC).
	fullUnfiltered, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    tiedTS.Add(-time.Second),
		To:      tiedTS.Add(time.Second),
		Limit:   50,
	})
	require.NoError(t, err)
	require.Len(t, fullUnfiltered.Logs, 5)
	assert.False(t, fullUnfiltered.HasMore)
	assert.Empty(t, fullUnfiltered.NextCursor)

	var wantUnfiltered []string
	for _, rec := range fullUnfiltered.Logs {
		wantUnfiltered = append(wantUnfiltered, rec.Body)
	}
	assert.Equal(t, []string{"tied-4", "tied-3", "tied-2", "tied-1", "older-1"}, wantUnfiltered)

	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprintf("unfiltered limit=%d", limit), func(t *testing.T) {
			got := collectAllPagedLogs(t, store, model.LogQuery{
				Project: "1",
				From:    tiedTS.Add(-time.Second),
				To:      tiedTS.Add(time.Second),
				Limit:   limit,
			})
			assert.Equal(t, wantUnfiltered, got)
		})

		t.Run(fmt.Sprintf("filtered limit=%d", limit), func(t *testing.T) {
			got := collectAllPagedLogs(t, store, model.LogQuery{
				Project:    "1",
				From:       tiedTS.Add(-time.Second),
				To:         tiedTS.Add(time.Second),
				Search:     "tied",
				Service:    "api",
				Attributes: map[string]string{"keep": "yes"},
				Limit:      limit,
			})
			assert.Equal(t, []string{"tied-4", "tied-3", "tied-1"}, got)
		})
	}
}

func TestQueryLogsPaginationUTCDayTransitionsWithTies(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))

	day2Midnight := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	day1End := day2Midnight.Add(-time.Nanosecond) // 2026-12-07T23:59:59.999999999Z
	day1Earlier := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)

	// Ingest tied rows at exact UTC midnight (day 2) and at the last nanosecond of day 1.
	// Note that AUTOINCREMENT id resets independently in each daily partition.
	records := []model.LogRecord{
		{Timestamp: day1Earlier, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "d1-earlier"},
		{Timestamp: day1End, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "d1-end-1"},
		{Timestamp: day1End, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "d1-end-2"},
		{Timestamp: day1End, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "d1-end-3"},
		{Timestamp: day2Midnight, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "d2-mid-1"},
		{Timestamp: day2Midnight, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "d2-mid-2"},
		{Timestamp: day2Midnight, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "d2-mid-3"},
	}
	ingestLogsAndFlush(t, store, "1", records)

	want := []string{
		"d2-mid-3", "d2-mid-2", "d2-mid-1",
		"d1-end-3", "d1-end-2", "d1-end-1",
		"d1-earlier",
	}

	for _, limit := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("utc_boundary limit=%d", limit), func(t *testing.T) {
			got := collectAllPagedLogs(t, store, model.LogQuery{
				Project: "1",
				From:    day1Earlier,
				To:      day2Midnight,
				Limit:   limit,
			})
			assert.Equal(t, want, got)
		})
	}
}

func TestQueryLogsLegacyNumericAndMalformedCursors(t *testing.T) {
	t.Parallel()

	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)))
	ctx := context.Background()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	ingestLogsAndFlush(t, store, "1", []model.LogRecord{
		{Timestamp: base, ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "oldest"},
		{Timestamp: base.Add(time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "middle"},
		{Timestamp: base.Add(2 * time.Second), ProjectID: "1", Level: "info", Severity: 9, Service: "svc", Body: "newest"},
	})

	// Legacy cursor=0 behaves as no cursor (first page).
	zeroPage, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    base,
		To:      base.Add(3 * time.Second),
		Limit:   2,
		Cursor:  "0",
	})
	require.NoError(t, err)
	require.Len(t, zeroPage.Logs, 2)
	assert.Equal(t, "newest", zeroPage.Logs[0].Body)
	assert.Equal(t, "middle", zeroPage.Logs[1].Body)
	assert.True(t, zeroPage.HasMore)
	assert.NotEmpty(t, zeroPage.NextCursor)

	// Legacy numeric nanosecond timestamp filters strictly l.ts_ns < cursor.
	legacyPage, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    base,
		To:      base.Add(3 * time.Second),
		Limit:   5,
		Cursor:  strconv.FormatInt(base.Add(2*time.Second).UnixNano(), 10),
	})
	require.NoError(t, err)
	require.Len(t, legacyPage.Logs, 2)
	assert.Equal(t, "middle", legacyPage.Logs[0].Body)
	assert.Equal(t, "oldest", legacyPage.Logs[1].Body)
	assert.False(t, legacyPage.HasMore)
	assert.Empty(t, legacyPage.NextCursor)

	// Cursor older than query.From returns empty page cleanly.
	beforeFromCursor, err := model.EncodeLogCursor(model.LogCursor{
		Version:     model.LogCursorVersionCurrent,
		TimestampNS: base.Add(-time.Second).UnixNano(),
		ID:          1,
	})
	require.NoError(t, err)
	emptyPage, err := store.QueryLogs(ctx, model.LogQuery{
		Project: "1",
		From:    base,
		To:      base.Add(3 * time.Second),
		Limit:   5,
		Cursor:  beforeFromCursor,
	})
	require.NoError(t, err)
	assert.Empty(t, emptyPage.Logs)
	assert.False(t, emptyPage.HasMore)
	assert.Empty(t, emptyPage.NextCursor)

	// Malformed tokens fail closed with model.ErrInvalidQuery.
	for _, bad := range []string{"   ", "-1", "not-a-cursor", "eyJ2IjoyLCJ0IjoxMDAsImlkIjoxfQ"} {
		_, queryErr := store.QueryLogs(ctx, model.LogQuery{
			Project: "1",
			From:    base,
			To:      base.Add(3 * time.Second),
			Cursor:  bad,
		})
		require.ErrorIs(t, queryErr, model.ErrInvalidQuery, "cursor=%q", bad)
	}
}

func collectAllPagedLogs(t *testing.T, store *Store, baseQuery model.LogQuery) []string {
	t.Helper()
	ctx := context.Background()

	var (
		bodies      []string
		seenCursors = make(map[string]struct{})
		seenKeys    = make(map[string]struct{})
	)
	query := baseQuery
	for pageNum := range 32 {
		page, err := store.QueryLogs(ctx, query)
		require.NoError(t, err, "page=%d", pageNum)

		for _, rec := range page.Logs {
			rowKey := fmt.Sprintf("%d:%d", rec.Timestamp.UTC().UnixNano(), rec.ID)
			_, duplicate := seenKeys[rowKey]
			require.False(t, duplicate, "duplicate log row %s (%q) on page %d", rowKey, rec.Body, pageNum)
			seenKeys[rowKey] = struct{}{}
			bodies = append(bodies, rec.Body)
		}

		if !page.HasMore {
			assert.Empty(t, page.NextCursor)
			return bodies
		}
		require.NotEmpty(t, page.NextCursor, "page %d had HasMore=true with empty NextCursor", pageNum)
		_, repeated := seenCursors[page.NextCursor]
		require.False(t, repeated, "server repeated cursor %q on page %d", page.NextCursor, pageNum)
		seenCursors[page.NextCursor] = struct{}{}
		query.Cursor = page.NextCursor
	}
	t.Fatalf("pagination did not terminate within 32 pages (collected %v)", bodies)
	return nil
}
