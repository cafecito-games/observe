// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestQueryIssueHourlyCountsAndFeedbackByEventIDs(t *testing.T) {
	t.Parallel()

	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "uzir"},
	}, fixedClock(time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	defer func() { require.NoError(t, store.Close()) }()

	ctx := context.Background()
	hourOne := time.Date(2026, 7, 1, 10, 15, 0, 0, time.UTC)
	hourTwo := time.Date(2026, 7, 1, 11, 45, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    hourTwo,
		Events: []model.EventRecord{
			{
				EventID:    "evt-a",
				GroupID:    "grp-1",
				Timestamp:  hourOne,
				ProjectID:  "1",
				Level:      "error",
				Title:      "boom",
				RawPayload: json.RawMessage(`{"event_id":"evt-a"}`),
			},
			{
				EventID:    "evt-b",
				GroupID:    "grp-1",
				Timestamp:  hourOne.Add(10 * time.Minute),
				ProjectID:  "1",
				Level:      "error",
				Title:      "boom",
				RawPayload: json.RawMessage(`{"event_id":"evt-b"}`),
			},
			{
				EventID:    "evt-c",
				GroupID:    "grp-1",
				Timestamp:  hourTwo,
				ProjectID:  "1",
				Level:      "error",
				Title:      "boom",
				RawPayload: json.RawMessage(`{"event_id":"evt-c"}`),
			},
			{
				EventID:    "evt-other",
				GroupID:    "grp-2",
				Timestamp:  hourTwo,
				ProjectID:  "1",
				Level:      "error",
				Title:      "other",
				RawPayload: json.RawMessage(`{"event_id":"evt-other"}`),
			},
		},
		Feedback: []model.FeedbackRecord{
			{
				ID:                "fb-a",
				AssociatedEventID: "evt-a",
				ProjectID:         "1",
				Timestamp:         hourOne.Add(time.Minute),
				Name:              "Alice",
				Message:           "Crashed at login",
				Payload:           json.RawMessage(`{}`),
			},
			{
				ID:                "fb-c",
				AssociatedEventID: "evt-c",
				ProjectID:         "1",
				Timestamp:         hourTwo.Add(time.Minute),
				Name:              "Bob",
				Message:           "Froze on reconnect",
				Payload:           json.RawMessage(`{}`),
			},
			{
				ID:                "fb-other",
				AssociatedEventID: "evt-other",
				ProjectID:         "1",
				Timestamp:         hourTwo.Add(2 * time.Minute),
				Name:              "Charlie",
				Message:           "Unrelated issue",
				Payload:           json.RawMessage(`{}`),
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	buckets, err := store.QueryIssueHourlyCounts(ctx, "grp-1", hourOne.Add(-time.Hour), hourTwo.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, buckets, 2)
	assert.Equal(t, time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC), buckets[0].Hour)
	assert.Equal(t, int64(2), buckets[0].Count)
	assert.Equal(t, time.Date(2026, 7, 1, 11, 0, 0, 0, time.UTC), buckets[1].Hour)
	assert.Equal(t, int64(1), buckets[1].Count)

	feedback, err := store.QueryFeedbackByEventIDs(ctx, "uzir", []string{"evt-a", "evt-c", "evt-a"}, 10)
	require.NoError(t, err)
	require.Len(t, feedback, 2)
	assert.Equal(t, "fb-c", feedback[0].ID)
	assert.Equal(t, "fb-a", feedback[1].ID)

	emptyFeedback, err := store.QueryFeedbackByEventIDs(ctx, "1", nil, 10)
	require.NoError(t, err)
	assert.Empty(t, emptyFeedback)
}
