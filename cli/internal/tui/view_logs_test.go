// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tui

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

type pagedLogDataSource struct {
	DataSource
	onQuery func(ctx context.Context, query client.LogQuery) (*client.LogPage, error)
}

func (p *pagedLogDataSource) QueryLogs(ctx context.Context, query client.LogQuery) (*client.LogPage, error) {
	return p.onQuery(ctx, query)
}

func TestFetchLogsThroughEmptyPagesFollowsCursorUntilMatch(t *testing.T) {
	t.Parallel()

	var seenCursors []string
	source := &pagedLogDataSource{
		onQuery: func(_ context.Context, query client.LogQuery) (*client.LogPage, error) {
			seenCursors = append(seenCursors, query.Cursor)
			switch query.Cursor {
			case "":
				return &client.LogPage{Logs: []client.LogRecord{}, NextCursor: "cur-1", HasMore: true}, nil
			case "cur-1":
				return &client.LogPage{Logs: []client.LogRecord{}, NextCursor: "cur-2", HasMore: true}, nil
			case "cur-2":
				return &client.LogPage{
					Logs: []client.LogRecord{
						{ID: 7, Timestamp: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC), Level: "error", Service: "api", Body: "rare match"},
					},
					HasMore: false,
				}, nil
			default:
				t.Fatalf("unexpected cursor %q", query.Cursor)
				return nil, nil
			}
		},
	}

	page, err := fetchLogsThroughEmptyPages(context.Background(), source, client.LogQuery{Search: "rare"})
	require.NoError(t, err)
	require.Len(t, page.Logs, 1)
	assert.Equal(t, "rare match", page.Logs[0].Body)
	assert.False(t, page.HasMore)
	assert.Equal(t, []string{"", "cur-1", "cur-2"}, seenCursors)
}

func TestFetchLogsThroughEmptyPagesReturnsIncompleteOnDeadline(t *testing.T) {
	t.Parallel()

	calls := 0
	source := &pagedLogDataSource{
		onQuery: func(_ context.Context, query client.LogQuery) (*client.LogPage, error) {
			calls++
			if calls == 1 {
				return &client.LogPage{Logs: []client.LogRecord{}, NextCursor: "cur-1", HasMore: true}, nil
			}
			return nil, context.DeadlineExceeded
		},
	}

	page, err := fetchLogsThroughEmptyPages(context.Background(), source, client.LogQuery{Search: "rare"})
	require.NoError(t, err)
	require.NotNil(t, page)
	assert.Empty(t, page.Logs)
	assert.True(t, page.HasMore)
	assert.Equal(t, "cur-1", page.NextCursor)
	assert.Equal(t, 2, calls)
}

func TestRenderLogsIncompleteVsEmptyState(t *testing.T) {
	t.Parallel()

	model := NewModel(nil, Options{InitialTab: TabLogs})
	updated, _ := model.Update(logsLoadedMsg{
		page: &client.LogPage{
			Logs:       []client.LogRecord{},
			NextCursor: "cur-1",
			HasMore:    true,
		},
	})
	incompleteModel := updated.(Model)
	renderedIncomplete := incompleteModel.renderLogs(120, 30)
	assert.Contains(t, renderedIncomplete, "Search incomplete")
	assert.NotContains(t, renderedIncomplete, "No logs matched the current filters.")

	updated, _ = incompleteModel.Update(logsLoadedMsg{
		page: &client.LogPage{
			Logs:    []client.LogRecord{},
			HasMore: false,
		},
	})
	emptyModel := updated.(Model)
	renderedEmpty := emptyModel.renderLogs(120, 30)
	assert.Contains(t, renderedEmpty, "No logs matched the current filters.")
	assert.NotContains(t, renderedEmpty, "Search incomplete")
}
