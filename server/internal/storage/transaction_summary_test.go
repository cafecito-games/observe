// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func transactionSummarySelect(hasSummaryCols bool) sq.SelectBuilder {
	b := sq.Select("event_id, ts_ns, duration_ms, status, service").From("transactions")
	if hasSummaryCols {
		return b.Columns("summary_version, start_ns, error_count, services_json, payload_zstd")
	}
	return b.Columns("0, 0, 0, '[]', payload_zstd")
}

func TestIsErrorTransactionStatusClassifier(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		status  string
		isError bool
	}{
		{name: "empty", status: "", isError: false},
		{name: "whitespace only", status: " \t\n ", isError: false},
		{name: "ok lowercase", status: "ok", isError: false},
		{name: "ok uppercase padded", status: "  OK  ", isError: false},
		{name: "unknown lowercase", status: "unknown", isError: false},
		{name: "unknown mixed case", status: "UnKnOwN", isError: false},
		{name: "unset lowercase", status: "unset", isError: false},
		{name: "unset uppercase padded", status: "\tUNSET ", isError: false},
		{name: "unknown_error is error", status: "unknown_error", isError: true},
		{name: "internal_error", status: "internal_error", isError: true},
		{name: "cancelled", status: "cancelled", isError: true},
		{name: "canceled", status: "canceled", isError: true},
		{name: "deadline_exceeded", status: "deadline_exceeded", isError: true},
		{name: "not_found", status: "not_found", isError: true},
		{name: "permission_denied", status: "permission_denied", isError: true},
		{name: "unavailable", status: "unavailable", isError: true},
		{name: "custom error status", status: "payment_declined", isError: true},
		{name: "custom error uppercase", status: "HTTP_503", isError: true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, testCase.isError, isErrorTransactionStatus(testCase.status))
		})
	}
}

func TestDeriveTransactionContributionServicesAndErrors(t *testing.T) {
	t.Parallel()

	endTime := time.Date(2026, 12, 10, 12, 4, 1, 500_000_000, time.UTC)
	explicitStart := endTime.Add(-1250 * time.Millisecond)

	cases := []struct {
		name             string
		input            transactionContributionInput
		wantStartNS      int64
		wantErrorCount   int
		wantServices     []string
		wantServicesJSON string
	}{
		{
			name: "root ok with child errors and deduplicated unicode sorted services",
			input: transactionContributionInput{
				PartitionDay: "2026-12-10",
				EventID:      "tx-mixed",
				EndNS:        endTime.UnixNano(),
				DurationMs:   1250,
				RootStatus:   "ok",
				RootService:  " checkout-api ",
				RawPayload: json.RawMessage(`{
					"start_timestamp": "` + explicitStart.Format(time.RFC3339Nano) + `",
					"spans": [
						{"span_id": "s1", "status": "ok", "data": {"service": "postgres"}},
						{"span_id": "s2", "status": "unknown", "data": {"service.name": "redis"}},
						{"span_id": "s3", "status": "unset", "attributes": {"service": "  "}},
						{"span_id": "s4", "status": "deadline_exceeded", "attributes": {"service": "stripe", "service.name": "ignored-when-service-set"}},
						{"span_id": "s5", "status": "custom_boom", "data": {"service": "data-svc"}, "attributes": {"service": "alpha-svc"}},
						{"span_id": "s6", "status": "", "tags": {"service": "checkout-api"}},
						{"span_id": "s7", "status": "OK", "service": "zeta-svc"},
						{"span_id": "s8", "status": "unknown_error", "tags": {"service.name": "Éclair"}}
					]
				}`),
			},
			wantStartNS:      explicitStart.UnixNano(),
			wantErrorCount:   3,
			wantServices:     []string{"alpha-svc", "checkout-api", "postgres", "redis", "stripe", "zeta-svc", "Éclair"},
			wantServicesJSON: `["alpha-svc","checkout-api","postgres","redis","stripe","zeta-svc","Éclair"]`,
		},
		{
			name: "root error plus child errors and duration derived start",
			input: transactionContributionInput{
				PartitionDay: "2026-12-10",
				EventID:      "tx-root-err",
				EndNS:        endTime.UnixNano(),
				DurationMs:   42.5,
				RootStatus:   "internal_error",
				RootService:  "api",
				RawPayload: json.RawMessage(`{
					"spans": [
						{"span_id": "s1", "status": "cancelled", "data": {"service": "api"}},
						{"span_id": "s2", "status": "ok"}
					]
				}`),
			},
			wantStartNS:      endTime.UnixNano() - 42_500_000,
			wantErrorCount:   2,
			wantServices:     []string{"api"},
			wantServicesJSON: `["api"]`,
		},
		{
			name: "numeric unix float start_timestamp and empty services",
			input: transactionContributionInput{
				PartitionDay: "2026-12-10",
				EventID:      "tx-numeric-start",
				EndNS:        endTime.UnixNano(),
				DurationMs:   0,
				RootStatus:   "unset",
				RootService:  "   ",
				RawPayload: json.RawMessage(`{
					"start_timestamp": 1765368240.25,
					"spans": []
				}`),
			},
			wantStartNS:      time.Unix(1765368240, 250_000_000).UTC().UnixNano(),
			wantErrorCount:   0,
			wantServices:     []string{},
			wantServicesJSON: `[]`,
		},
		{
			name: "numeric string unix float start_timestamp matches protocol parser",
			input: transactionContributionInput{
				PartitionDay: "2026-12-10",
				EventID:      "tx-numeric-string-start",
				EndNS:        endTime.UnixNano(),
				DurationMs:   0,
				RootStatus:   "ok",
				RootService:  "api",
				RawPayload: json.RawMessage(`{
					"start_timestamp": "1765368240.25",
					"spans": []
				}`),
			},
			wantStartNS:      time.Unix(1765368240, 250_000_000).UTC().UnixNano(),
			wantErrorCount:   0,
			wantServices:     []string{"api"},
			wantServicesJSON: `["api"]`,
		},
		{
			name: "numeric string unix integer start_timestamp matches protocol parser",
			input: transactionContributionInput{
				PartitionDay: "2026-12-10",
				EventID:      "tx-numeric-int-string-start",
				EndNS:        endTime.UnixNano(),
				DurationMs:   0,
				RootStatus:   "ok",
				RootService:  "api",
				RawPayload: json.RawMessage(`{
					"start_timestamp": "1765368240",
					"spans": []
				}`),
			},
			wantStartNS:      time.Unix(1765368240, 0).UTC().UnixNano(),
			wantErrorCount:   0,
			wantServices:     []string{"api"},
			wantServicesJSON: `["api"]`,
		},
		{
			name: "root status falls back to payload contexts trace status when column empty",
			input: transactionContributionInput{
				PartitionDay: "2026-12-10",
				EventID:      "tx-ctx-status",
				EndNS:        endTime.UnixNano(),
				DurationMs:   10,
				RootStatus:   "",
				RootService:  "worker",
				RawPayload: json.RawMessage(`{
					"contexts": {"trace": {"status": "aborted"}},
					"spans": []
				}`),
			},
			wantStartNS:      endTime.UnixNano() - 10_000_000,
			wantErrorCount:   1,
			wantServices:     []string{"worker"},
			wantServicesJSON: `["worker"]`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, err := deriveTransactionContribution(testCase.input)
			require.NoError(t, err)
			assert.Equal(t, transactionSummaryVersionCurrent, got.Version())
			assert.Equal(t, testCase.wantStartNS, got.StartNS())
			assert.Equal(t, testCase.wantErrorCount, got.ErrorCount())
			assert.Equal(t, testCase.wantErrorCount > 0, got.HasError())
			assert.Equal(t, testCase.wantServices, got.Services())
			assert.Equal(t, testCase.wantServicesJSON, got.ServicesJSON())

			// Verify Services() returns a defensive copy so the contribution remains immutable.
			copied := got.Services()
			if len(copied) > 0 {
				copied[0] = "mutated"
				assert.Equal(t, testCase.wantServices, got.Services())
			}
		})
	}
}

func TestTransactionWriterRoundTripAndIdempotentReplay(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)))

	endTime := time.Date(2026, 12, 10, 14, 0, 1, 0, time.UTC)
	startTime := endTime.Add(-350 * time.Millisecond)
	day := endTime.Format(dayLayout)

	record := model.TransactionRecord{
		EventID:     "tx-roundtrip-1",
		TraceID:     "trace-roundtrip-1",
		SpanID:      "span-root-1",
		Timestamp:   endTime,
		ProjectID:   "1",
		Name:        "POST /checkout",
		Op:          "http.server",
		Status:      "ok",
		DurationMs:  350,
		Service:     "checkout-api",
		ServerID:    "srv-1",
		Environment: "production",
		Release:     "2026.12.10",
		SpanCount:   2,
		Tags:        map[string]string{"service": "checkout-api", "tier": "edge"},
		RawPayload: json.RawMessage(`{
			"start_timestamp": "` + startTime.Format(time.RFC3339Nano) + `",
			"spans": [
				{"span_id": "s1", "status": "ok", "data": {"service": "postgres"}},
				{"span_id": "s2", "status": "unavailable", "attributes": {"service.name": "stripe"}}
			]
		}`),
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID:    "1",
		Transactions: []model.TransactionRecord{record},
	}))
	require.NoError(t, store.Flush(ctx))

	readStored := func() storedTransactionSummaryRow {
		t.Helper()
		var got storedTransactionSummaryRow
		err := store.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			require.True(t, handle.hasTransactionSummaryCols)
			rows, qErr := queryRows(ctx, handle.db, transactionSummarySelect(handle.hasTransactionSummaryCols).Where("event_id = ?", record.EventID))
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()
			require.True(t, rows.Next())
			var scanErr error
			got, scanErr = scanStoredTransactionSummaryRow(rows, day)
			if scanErr != nil {
				return scanErr
			}
			return rows.Err()
		})
		require.NoError(t, err)
		return got
	}

	firstStored := readStored()
	assert.Equal(t, transactionSummaryVersionCurrent, firstStored.SummaryVersion)
	assert.Equal(t, startTime.UnixNano(), firstStored.StartNS)
	assert.Equal(t, 1, firstStored.ErrorCount)
	assert.Equal(t, `["checkout-api","postgres","stripe"]`, firstStored.ServicesJSON)

	// Replaying the exact same event produces byte-equivalent derived columns.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID:    "1",
		Transactions: []model.TransactionRecord{record},
	}))
	require.NoError(t, store.Flush(ctx))

	replayedStored := readStored()
	assert.Equal(t, firstStored.SummaryVersion, replayedStored.SummaryVersion)
	assert.Equal(t, firstStored.StartNS, replayedStored.StartNS)
	assert.Equal(t, firstStored.ErrorCount, replayedStored.ErrorCount)
	assert.Equal(t, firstStored.ServicesJSON, replayedStored.ServicesJSON)

	// Existing public TransactionRecord queries and JSON must not expose the internal columns.
	queried, err := store.QueryTransactions(ctx, model.TransactionQuery{
		Project: "1",
		From:    endTime.Add(-time.Minute),
		To:      endTime.Add(time.Minute),
	})
	require.NoError(t, err)
	require.Len(t, queried, 1)
	assert.Equal(t, record.EventID, queried[0].EventID)

	encodedJSON, err := json.Marshal(queried[0])
	require.NoError(t, err)
	var publicFields map[string]any
	require.NoError(t, json.Unmarshal(encodedJSON, &publicFields))
	assert.NotContains(t, publicFields, "summary_version")
	assert.NotContains(t, publicFields, "start_ns")
	assert.NotContains(t, publicFields, "error_count")
	assert.NotContains(t, publicFields, "services_json")

	traceBundle, err := store.GetTrace(ctx, record.TraceID)
	require.NoError(t, err)
	require.Len(t, traceBundle.Transactions, 1)
	assert.Equal(t, record.EventID, traceBundle.Transactions[0].EventID)
}

func TestLegacyPartitionTransactionsMigrationReopenAndEquivalence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	partitionsDir := filepath.Join(dataDir, "partitions")
	require.NoError(t, os.MkdirAll(partitionsDir, 0o700))

	legacyEnd := time.Date(2026, 12, 9, 15, 0, 1, 0, time.UTC)
	legacyStart := legacyEnd.Add(-200 * time.Millisecond)
	day := legacyEnd.Format(dayLayout)
	partPath := filepath.Join(partitionsDir, day+".db")

	sharedPayload := json.RawMessage(`{
		"start_timestamp": "` + legacyStart.Format(time.RFC3339Nano) + `",
		"spans": [
			{"span_id": "c1", "status": "ok", "data": {"service": "postgres"}},
			{"span_id": "c2", "status": "deadline_exceeded", "attributes": {"service": "billing"}},
			{"span_id": "c3", "status": "unset", "tags": {"service": "api"}}
		]
	}`)
	compressedPayload, err := compressPayload(sharedPayload)
	require.NoError(t, err)

	// Build a pre-upgrade partition lacking summary_version, start_ns, error_count, services_json.
	legacyDB, err := openWriterDB(partPath)
	require.NoError(t, err)
	_, err = legacyDB.Exec(`
		CREATE TABLE transactions (
			event_id        TEXT PRIMARY KEY,
			trace_id        TEXT NOT NULL,
			span_id         TEXT NOT NULL,
			ts_ns           INTEGER NOT NULL,
			project_id      TEXT NOT NULL,
			name            TEXT NOT NULL,
			op              TEXT NOT NULL DEFAULT '',
			status          TEXT NOT NULL DEFAULT '',
			duration_ms     REAL NOT NULL,
			service         TEXT NOT NULL DEFAULT '',
			server_id       TEXT NOT NULL DEFAULT '',
			environment     TEXT NOT NULL DEFAULT '',
			release         TEXT NOT NULL DEFAULT '',
			span_count      INTEGER NOT NULL DEFAULT 0,
			tags_json       TEXT NOT NULL DEFAULT '{}',
			payload_zstd    BLOB NOT NULL
		);
		CREATE INDEX idx_tx_proj ON transactions(project_id, ts_ns DESC);
		CREATE INDEX idx_tx_trace ON transactions(trace_id);
	`)
	require.NoError(t, err)
	_, err = legacyDB.Exec(`
		INSERT INTO transactions (
			event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
			service, server_id, environment, release, span_count, tags_json, payload_zstd
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		"legacy-tx-1", "trace-legacy", "span-legacy", legacyEnd.UnixNano(),
		"1", "POST /pay", "http.server", "ok", 200.0,
		"api", "srv-1", "prod", "1.0.0", 3, `{"service":"api"}`, compressedPayload,
	)
	require.NoError(t, err)
	require.NoError(t, legacyDB.Close())

	// Also verify sealed/offline OpenArchive on the unmigrated legacy partition works read-only.
	archiveZstPath := filepath.Join(t.TempDir(), day+".db.zst")
	require.NoError(t, archive.CompressFile(partPath, archiveZstPath))
	archivedStore, err := OpenArchive(archiveZstPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = archivedStore.Close() })

	var archivedLegacyContribution transactionContribution
	err = archivedStore.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		assert.False(t, handle.hasTransactionSummaryCols)
		rows, qErr := queryRows(ctx, handle.db, transactionSummarySelect(handle.hasTransactionSummaryCols).Where("event_id = ?", "legacy-tx-1"))
		if qErr != nil {
			return qErr
		}
		defer func() { _ = rows.Close() }()
		require.True(t, rows.Next())
		row, scanErr := scanStoredTransactionSummaryRow(rows, day)
		if scanErr != nil {
			return scanErr
		}
		budget := newLegacyTransactionDerivationBudget(5, 1<<20)
		var resolveErr error
		archivedLegacyContribution, resolveErr = resolveTransactionContribution(ctx, row, budget)
		assert.Equal(t, 1, budget.DerivedRows())
		assert.Positive(t, budget.DecompressedBytes())
		return resolveErr
	})
	require.NoError(t, err)

	// Open the live store against the unmigrated partition.
	store, err := Open(
		config.StorageConfig{DataDir: dataDir},
		[]config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"key1"}}},
		fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)),
	)
	require.NoError(t, err)

	// Pre-migration read via existing public QueryTransactions works and caches a pre-migration handle.
	preMigrationTxs, err := store.QueryTransactions(ctx, model.TransactionQuery{
		Project: "1",
		From:    legacyEnd.Add(-time.Minute),
		To:      legacyEnd.Add(time.Minute),
	})
	require.NoError(t, err)
	require.Len(t, preMigrationTxs, 1)
	assert.Equal(t, "legacy-tx-1", preMigrationTxs[0].EventID)

	// Ingest a new transaction with the exact same payload into the same day's partition.
	// This must migrate the partition additively, keep legacy-tx-1 at summary_version=0,
	// write new-tx-2 at summary_version=1, and refresh any cached reader handle.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Transactions: []model.TransactionRecord{{
			EventID:     "new-tx-2",
			TraceID:     "trace-new",
			SpanID:      "span-new",
			Timestamp:   legacyEnd,
			ProjectID:   "1",
			Name:        "POST /pay",
			Op:          "http.server",
			Status:      "ok",
			DurationMs:  200.0,
			Service:     "api",
			ServerID:    "srv-1",
			Environment: "prod",
			Release:     "1.0.0",
			SpanCount:   3,
			Tags:        map[string]string{"service": "api"},
			RawPayload:  sharedPayload,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	var (
		legacyRow  storedTransactionSummaryRow
		newRow     storedTransactionSummaryRow
		legacyConv transactionContribution
		newConv    transactionContribution
	)
	err = store.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		require.True(t, handle.hasTransactionSummaryCols, "cached reader handle must refresh after write migration")
		rows, qErr := queryRows(ctx, handle.db, transactionSummarySelect(handle.hasTransactionSummaryCols).OrderBy("event_id ASC"))
		if qErr != nil {
			return qErr
		}
		defer func() { _ = rows.Close() }()

		budget := newLegacyTransactionDerivationBudget(1, 1<<20)
		for rows.Next() {
			row, scanErr := scanStoredTransactionSummaryRow(rows, day)
			if scanErr != nil {
				return scanErr
			}
			resolved, resolveErr := resolveTransactionContribution(ctx, row, budget)
			if resolveErr != nil {
				return resolveErr
			}
			switch row.EventID {
			case "legacy-tx-1":
				legacyRow = row
				legacyConv = resolved
			case "new-tx-2":
				newRow = row
				newConv = resolved
			}
		}
		// Only legacy-tx-1 should have charged the legacy budget; new-tx-2 is version 1.
		assert.Equal(t, 1, budget.DerivedRows())
		return rows.Err()
	})
	require.NoError(t, err)

	// Legacy row remains summary_version=0 on disk (never rewritten with guessed values).
	assert.Equal(t, transactionSummaryVersionLegacy, legacyRow.SummaryVersion)
	assert.Equal(t, int64(0), legacyRow.StartNS)
	assert.Equal(t, 0, legacyRow.ErrorCount)
	assert.Equal(t, "[]", legacyRow.ServicesJSON)

	// New row is persisted with summary_version=1.
	assert.Equal(t, transactionSummaryVersionCurrent, newRow.SummaryVersion)

	// Legacy derivation (both live and offline archive) is equivalent to new ingest!
	assert.Equal(t, newConv.Version(), legacyConv.Version())
	assert.Equal(t, newConv.StartNS(), legacyConv.StartNS())
	assert.Equal(t, newConv.ErrorCount(), legacyConv.ErrorCount())
	assert.Equal(t, newConv.Services(), legacyConv.Services())
	assert.Equal(t, newConv.ServicesJSON(), legacyConv.ServicesJSON())
	assert.Equal(t, newConv, archivedLegacyContribution)

	// Close and reopen the store to verify migration persistence and idempotency.
	require.NoError(t, store.Close())

	reopened, err := Open(
		config.StorageConfig{DataDir: dataDir},
		[]config.ProjectConfig{{ID: "1", Slug: "game", PublicKeys: []string{"key1"}}},
		fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })

	writeDB, err := reopened.getOrOpenWritePartition(day)
	require.NoError(t, err)
	migratedAgain, err := ensureTransactionSummaryColumns(writeDB)
	require.NoError(t, err)
	assert.False(t, migratedAgain, "re-running migration on an already migrated partition must be a no-op")
}

func TestInterruptedTransactionSummaryMigrationConverges(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "2026-12-10.db")
	db, err := openWriterDB(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	// Simulate an interrupted migration where only summary_version and start_ns were added.
	_, err = db.Exec(`
		CREATE TABLE transactions (
			event_id        TEXT PRIMARY KEY,
			trace_id        TEXT NOT NULL,
			span_id         TEXT NOT NULL,
			ts_ns           INTEGER NOT NULL,
			project_id      TEXT NOT NULL,
			name            TEXT NOT NULL,
			op              TEXT NOT NULL DEFAULT '',
			status          TEXT NOT NULL DEFAULT '',
			duration_ms     REAL NOT NULL,
			service         TEXT NOT NULL DEFAULT '',
			server_id       TEXT NOT NULL DEFAULT '',
			environment     TEXT NOT NULL DEFAULT '',
			release         TEXT NOT NULL DEFAULT '',
			span_count      INTEGER NOT NULL DEFAULT 0,
			tags_json       TEXT NOT NULL DEFAULT '{}',
			payload_zstd    BLOB NOT NULL,
			summary_version INTEGER NOT NULL DEFAULT 0,
			start_ns        INTEGER NOT NULL DEFAULT 0
		);
	`)
	require.NoError(t, err)

	payload, err := compressPayload(json.RawMessage(`{"spans":[]}`))
	require.NoError(t, err)
	_, err = db.Exec(`
		INSERT INTO transactions (
			event_id, trace_id, span_id, ts_ns, project_id, name, duration_ms, payload_zstd
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, "partial-1", "trace-partial", "span-partial", time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC).UnixNano(), "1", "GET /", 15.0, payload)
	require.NoError(t, err)

	assert.False(t, partitionHasTransactionSummaryColumns(db))

	migrated, err := ensureTransactionSummaryColumns(db)
	require.NoError(t, err)
	assert.True(t, migrated)
	assert.True(t, partitionHasTransactionSummaryColumns(db))

	// Replaying migration again is idempotent.
	migratedSecond, err := ensureTransactionSummaryColumns(db)
	require.NoError(t, err)
	assert.False(t, migratedSecond)

	// Existing row was preserved intact with summary_version=0.
	var (
		version      int
		startNS      int64
		errorCount   int
		servicesJSON string
	)
	err = db.QueryRow(`SELECT summary_version, start_ns, error_count, services_json FROM transactions WHERE event_id = 'partial-1'`).
		Scan(&version, &startNS, &errorCount, &servicesJSON)
	require.NoError(t, err)
	assert.Equal(t, 0, version)
	assert.Equal(t, int64(0), startNS)
	assert.Equal(t, 0, errorCount)
	assert.JSONEq(t, "[]", servicesJSON)
}

func TestTransactionContributionFailClosedContract(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	endTime := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)
	validPayload, err := compressPayload(json.RawMessage(`{"spans":[{"status":"internal_error","data":{"service":"db"}}]}`))
	require.NoError(t, err)

	t.Run("unknown summary version fails closed", func(t *testing.T) {
		t.Parallel()
		for _, version := range []int{-1, 2, 99} {
			_, resolveErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
				PartitionDay:   "2026-12-10",
				EventID:        "evt-unknown-ver",
				EndNS:          endTime.UnixNano(),
				SummaryVersion: version,
				StartNS:        endTime.UnixNano(),
				ServicesJSON:   "[]",
				PayloadZstd:    validPayload,
			}, nil)
			require.ErrorIs(t, resolveErr, ErrUnsupportedTransactionSummaryVersion)
			assert.Contains(t, resolveErr.Error(), "2026-12-10")
			assert.Contains(t, resolveErr.Error(), "evt-unknown-ver")
		}
	})

	t.Run("malformed services_json on versioned row fails closed", func(t *testing.T) {
		t.Parallel()
		malformedValues := []string{
			"",
			"   ",
			"not-json",
			"null",
			"{}",
			"[123]",
			"[null]",
			`[""]`,
			`["   "]`,
			`["api"] trailing`,
		}
		for _, rawServices := range malformedValues {
			_, resolveErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
				PartitionDay:   "2026-12-10",
				EventID:        "evt-bad-services",
				EndNS:          endTime.UnixNano(),
				RootService:    "api",
				SummaryVersion: transactionSummaryVersionCurrent,
				StartNS:        endTime.UnixNano(),
				ErrorCount:     0,
				ServicesJSON:   rawServices,
			}, nil)
			require.ErrorIs(t, resolveErr, ErrCorruptTransactionData, "services_json=%q", rawServices)
			assert.Contains(t, resolveErr.Error(), "2026-12-10")
			assert.Contains(t, resolveErr.Error(), "evt-bad-services")
		}
	})

	t.Run("negative stored start_ns or error_count on versioned row fails closed", func(t *testing.T) {
		t.Parallel()
		_, startErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
			PartitionDay:   "2026-12-10",
			EventID:        "evt-neg-start",
			SummaryVersion: transactionSummaryVersionCurrent,
			StartNS:        -1,
			ErrorCount:     0,
			ServicesJSON:   "[]",
		}, nil)
		require.ErrorIs(t, startErr, ErrCorruptTransactionData)

		_, countErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
			PartitionDay:   "2026-12-10",
			EventID:        "evt-neg-count",
			SummaryVersion: transactionSummaryVersionCurrent,
			StartNS:        endTime.UnixNano(),
			ErrorCount:     -1,
			ServicesJSON:   "[]",
		}, nil)
		require.ErrorIs(t, countErr, ErrCorruptTransactionData)
	})

	t.Run("corrupt or missing payload_zstd on legacy row fails closed", func(t *testing.T) {
		t.Parallel()
		badZstd := []struct {
			name string
			blob []byte
		}{
			{name: "empty blob", blob: nil},
			{name: "invalid zstd bytes", blob: []byte("definitely-not-zstd")},
		}
		for _, testCase := range badZstd {
			_, resolveErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
				PartitionDay:   "2026-12-10",
				EventID:        "evt-corrupt-zstd",
				EndNS:          endTime.UnixNano(),
				SummaryVersion: transactionSummaryVersionLegacy,
				PayloadZstd:    testCase.blob,
			}, nil)
			require.ErrorIs(t, resolveErr, ErrCorruptTransactionData, testCase.name)
			assert.Contains(t, resolveErr.Error(), "2026-12-10")
			assert.Contains(t, resolveErr.Error(), "evt-corrupt-zstd")
		}
	})

	t.Run("corrupt JSON payload fails closed", func(t *testing.T) {
		t.Parallel()
		badPayloads := []string{
			"",
			"{not-json",
			"null",
			"[]",
			`{}{} `,
			`{"spans":"not-an-array"}`,
			`{"spans":[123]}`,
			`{"spans":[{"status":42}]}`,
			`{"start_timestamp":"not-a-timestamp"}`,
			`{"start_timestamp":"-10"}`,
			`{"start_timestamp":"1e30"}`,
			`{"start_timestamp":-10}`,
			`{"start_timestamp":1e30}`,
			`{"contexts":{"trace":{"status":99}}}`,
		}
		for _, payloadText := range badPayloads {
			compressed, compErr := compressPayload([]byte(payloadText))
			require.NoError(t, compErr)
			if payloadText == "" {
				// compressPayload turns empty input into "{}", so test empty directly via deriveTransactionContribution.
				_, deriveErr := deriveTransactionContribution(transactionContributionInput{
					PartitionDay: "2026-12-10",
					EventID:      "evt-bad-json",
					EndNS:        endTime.UnixNano(),
					RawPayload:   nil,
				})
				require.ErrorIs(t, deriveErr, ErrCorruptTransactionData)
				continue
			}

			_, resolveErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
				PartitionDay:   "2026-12-10",
				EventID:        "evt-bad-json",
				EndNS:          endTime.UnixNano(),
				SummaryVersion: transactionSummaryVersionLegacy,
				PayloadZstd:    compressed,
			}, nil)
			require.ErrorIs(t, resolveErr, ErrCorruptTransactionData, "payload=%q", payloadText)
			assert.Contains(t, resolveErr.Error(), "2026-12-10")
			assert.Contains(t, resolveErr.Error(), "evt-bad-json")
		}
	})

	t.Run("negative or overflowing times and durations fail closed", func(t *testing.T) {
		t.Parallel()
		badInputs := []transactionContributionInput{
			{
				PartitionDay: "2026-12-10",
				EventID:      "neg-end",
				EndNS:        -1,
				DurationMs:   10,
				RawPayload:   []byte(`{}`),
			},
			{
				PartitionDay: "2026-12-10",
				EventID:      "neg-duration",
				EndNS:        endTime.UnixNano(),
				DurationMs:   -0.1,
				RawPayload:   []byte(`{}`),
			},
			{
				PartitionDay: "2026-12-10",
				EventID:      "nan-duration",
				EndNS:        endTime.UnixNano(),
				DurationMs:   math.NaN(),
				RawPayload:   []byte(`{}`),
			},
			{
				PartitionDay: "2026-12-10",
				EventID:      "inf-duration",
				EndNS:        endTime.UnixNano(),
				DurationMs:   math.Inf(1),
				RawPayload:   []byte(`{}`),
			},
			{
				PartitionDay: "2026-12-10",
				EventID:      "overflow-duration",
				EndNS:        endTime.UnixNano(),
				DurationMs:   1e16,
				RawPayload:   []byte(`{}`),
			},
			{
				PartitionDay: "2026-12-10",
				EventID:      "duration-exceeds-end",
				EndNS:        1_000_000,
				DurationMs:   5,
				RawPayload:   []byte(`{}`),
			},
		}
		for _, input := range badInputs {
			_, deriveErr := deriveTransactionContribution(input)
			require.ErrorIs(t, deriveErr, ErrCorruptTransactionData, input.EventID)
		}
	})

	t.Run("writer rejects invalid batch without committing partial rows", func(t *testing.T) {
		t.Parallel()
		store := openTestStore(t, nil, fixedClock(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Transactions: []model.TransactionRecord{
				{
					EventID:    "good-tx",
					TraceID:    "trace-batch",
					SpanID:     "span-good",
					Timestamp:  endTime,
					ProjectID:  "1",
					Name:       "GET /good",
					DurationMs: 10,
					RawPayload: json.RawMessage(`{"spans":[]}`),
				},
				{
					EventID:    "bad-tx",
					TraceID:    "trace-batch",
					SpanID:     "span-bad",
					Timestamp:  endTime,
					ProjectID:  "1",
					Name:       "GET /bad",
					DurationMs: -5,
					RawPayload: json.RawMessage(`{"spans":[]}`),
				},
			},
		}))
		flushErr := store.Flush(ctx)
		require.ErrorIs(t, flushErr, ErrCorruptTransactionData)

		// Neither transaction should have been committed because the batch rolled back.
		stored, qErr := store.QueryTransactions(ctx, model.TransactionQuery{
			Project: "1",
			From:    endTime.Add(-time.Minute),
			To:      endTime.Add(time.Minute),
		})
		require.NoError(t, qErr)
		assert.Empty(t, stored)
	})

	t.Run("context cancellation aborts promptly without charging budget", func(t *testing.T) {
		t.Parallel()
		cancelledCtx, cancel := context.WithCancel(ctx)
		cancel()

		budget := newLegacyTransactionDerivationBudget(10, 1<<20)
		_, resolveErr := resolveTransactionContribution(cancelledCtx, storedTransactionSummaryRow{
			PartitionDay:   "2026-12-10",
			EventID:        "evt-cancelled",
			EndNS:          endTime.UnixNano(),
			SummaryVersion: transactionSummaryVersionLegacy,
			PayloadZstd:    validPayload,
		}, budget)
		require.ErrorIs(t, resolveErr, context.Canceled)
		assert.Equal(t, 0, budget.DerivedRows())
		assert.Equal(t, int64(0), budget.DecompressedBytes())
	})

	t.Run("legacy row and payload byte budgets fail closed", func(t *testing.T) {
		t.Parallel()
		legacyRow := storedTransactionSummaryRow{
			PartitionDay:   "2026-12-10",
			EventID:        "evt-budget",
			EndNS:          endTime.UnixNano(),
			SummaryVersion: transactionSummaryVersionLegacy,
			PayloadZstd:    validPayload,
		}

		// Zero row budget rejects immediately.
		zeroRowBudget := newLegacyTransactionDerivationBudget(0, -1)
		_, zeroErr := resolveTransactionContribution(ctx, legacyRow, zeroRowBudget)
		require.ErrorIs(t, zeroErr, ErrQueryBudgetExceeded)
		assert.Equal(t, 0, zeroRowBudget.DerivedRows())

		// Row budget of 1 allows the first legacy row and rejects the second.
		oneRowBudget := newLegacyTransactionDerivationBudget(1, -1)
		_, firstErr := resolveTransactionContribution(ctx, legacyRow, oneRowBudget)
		require.NoError(t, firstErr)
		assert.Equal(t, 1, oneRowBudget.DerivedRows())

		_, secondErr := resolveTransactionContribution(ctx, legacyRow, oneRowBudget)
		require.ErrorIs(t, secondErr, ErrQueryBudgetExceeded)
		assert.Equal(t, 1, oneRowBudget.DerivedRows())

		// Payload byte budget rejects payloads exceeding the limit during streaming
		// decompression without decompressing an oversized payload in full.
		tinyByteBudget := newLegacyTransactionDerivationBudget(-1, 4)
		_, byteErr := resolveTransactionContribution(ctx, legacyRow, tinyByteBudget)
		require.ErrorIs(t, byteErr, ErrQueryBudgetExceeded)
		assert.Equal(t, int64(0), tinyByteBudget.DecompressedBytes())

		largePayload := []byte(`{"padding":"` + strings.Repeat("a", 512*1024) + `","spans":[]}`)
		largeCompressed, compErr := compressPayload(largePayload)
		require.NoError(t, compErr)
		largeRow := storedTransactionSummaryRow{
			PartitionDay:   "2026-12-10",
			EventID:        "evt-large-budget",
			EndNS:          endTime.UnixNano(),
			SummaryVersion: transactionSummaryVersionLegacy,
			PayloadZstd:    largeCompressed,
		}
		boundedBudget := newLegacyTransactionDerivationBudget(5, 128)
		_, largeErr := resolveTransactionContribution(ctx, largeRow, boundedBudget)
		require.ErrorIs(t, largeErr, ErrQueryBudgetExceeded)
		assert.Equal(t, int64(0), boundedBudget.DecompressedBytes())

		// Corrupt zstd under a bounded byte budget still fails closed as corrupt data.
		corruptBoundedBudget := newLegacyTransactionDerivationBudget(5, 1024)
		_, corruptBoundedErr := resolveTransactionContribution(ctx, storedTransactionSummaryRow{
			PartitionDay:   "2026-12-10",
			EventID:        "evt-corrupt-bounded",
			EndNS:          endTime.UnixNano(),
			SummaryVersion: transactionSummaryVersionLegacy,
			PayloadZstd:    []byte("not-valid-zstd"),
		}, corruptBoundedBudget)
		require.ErrorIs(t, corruptBoundedErr, ErrCorruptTransactionData)
	})
}

func TestEnsureTransactionSummaryColumnsRejectsMissingTable(t *testing.T) {
	t.Parallel()

	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	_, err = ensureTransactionSummaryColumns(db)
	require.Error(t, err)
}
