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

	plainStatement, plainArgs, err := logSelect(filter).
		Column("(l.ts_ns / ?) * ? AS bucket_ns", 10, 10).
		Column("COUNT(*)").
		GroupBy("bucket_ns").ToSql()
	require.NoError(t, err)
	require.NotContains(t, plainStatement, filter.projectID)
	require.NotContains(t, plainStatement, "logs_fts")
	require.Contains(t, plainStatement, "l.ts_ns < ?")
	require.Equal(t, []any{10, 10, filter.projectID, int64(100), int64(300), "info", "warn"}, plainArgs)

	const search = `"test phrase"`
	ftsStatement, ftsArgs, err := logFTSSelect(filter, search, 10, 200).
		Column("(l.ts_ns / ?) * ? AS bucket_ns", 10, 10).
		Column("COUNT(*)").
		GroupBy("bucket_ns").ToSql()
	require.NoError(t, err)
	require.NotContains(t, ftsStatement, filter.projectID)
	require.NotContains(t, ftsStatement, search)
	require.Contains(t, ftsStatement, "FROM logs_fts CROSS JOIN logs l ON l.id = logs_fts.rowid")
	require.Contains(t, ftsStatement, "logs_fts.rowid >= ? AND logs_fts.rowid <= ?")
	require.Contains(t, ftsStatement, "l.ts_ns < ?")
	require.Equal(t, []any{10, 10, search, int64(10), int64(200), filter.projectID, int64(100), int64(300), "info", "warn"}, ftsArgs)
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
