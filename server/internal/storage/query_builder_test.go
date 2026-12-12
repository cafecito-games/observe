// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"testing"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/stretchr/testify/require"
)

func TestLogSelectBindsProjectionBeforeFilters(t *testing.T) {
	t.Parallel()

	filter := logFilterSpec{
		projectID:   "O'Brien ?",
		from:        time.Unix(0, 100),
		to:          time.Unix(0, 300),
		exclusiveTo: true,
		levels:      []string{"info", "warn"},
	}
	const search = `"test phrase"`
	statement, args, err := logSelect(filter, search).
		Column("(l.ts_ns / ?) * ? AS bucket_ns", 10, 10).
		Column("COUNT(*)").
		GroupBy("bucket_ns").ToSql()
	require.NoError(t, err)
	require.NotContains(t, statement, filter.projectID)
	require.NotContains(t, statement, search)
	require.Contains(t, statement, "l.ts_ns < ?")
	require.Equal(t, []any{10, 10, search, filter.projectID, int64(100), int64(300), "info", "warn"}, args)
}

func TestTelemetryDeletePreviewAndWriteBindSameFilters(t *testing.T) {
	t.Parallel()

	predicate := buildTelemetryDeleteWhere("project", "prod", "v1.2", "a?b", time.Unix(0, 10), time.Unix(0, 20))
	preview, readArgs, err := sq.Select("COUNT(*)").From("logs").Where(predicate).ToSql()
	require.NoError(t, err)
	write, writeArgs, err := sq.Delete("logs").Where(predicate).ToSql()
	require.NoError(t, err)
	require.NotContains(t, preview, "a?b")
	require.NotContains(t, write, "a?b")
	require.Equal(t, []any{"project", "prod", "v1.2", "a?b", int64(10), int64(20)}, readArgs)
	require.Equal(t, readArgs, writeArgs)
}
