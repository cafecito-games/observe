// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

type testMetaDB struct {
	mu      sync.Mutex
	writeDB *sql.DB
	readDB  *sql.DB
}

func newTestMetaDB(t *testing.T) *testMetaDB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "meta.db")
	dsn := "file:" + filepath.ToSlash(dbPath) + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	writeDB, err := sql.Open("sqlite", dsn)
	require.NoError(t, err)
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = writeDB.Close() })

	_, err = writeDB.Exec(`
		CREATE TABLE IF NOT EXISTS dashboards (
			name       TEXT PRIMARY KEY,
			document   TEXT NOT NULL,
			revision   INTEGER NOT NULL,
			created_at TIMESTAMP NOT NULL,
			updated_at TIMESTAMP NOT NULL,
			updated_by TEXT NOT NULL DEFAULT ''
		);
	`)
	require.NoError(t, err)

	readDSN := "file:" + filepath.ToSlash(dbPath) + "?mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)"
	readDB, err := sql.Open("sqlite", readDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = readDB.Close() })

	return &testMetaDB{writeDB: writeDB, readDB: readDB}
}

func (db *testMetaDB) MetaReadDB() *sql.DB {
	return db.readDB
}

func (db *testMetaDB) WithMetaWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	db.mu.Lock()
	defer db.mu.Unlock()

	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type panicMetaDB struct{}

func (panicMetaDB) MetaReadDB() *sql.DB {
	panic("MetaReadDB must not be called for invalid dashboard names")
}

func (panicMetaDB) WithMetaWriteTx(context.Context, func(tx *sql.Tx) error) error {
	panic("WithMetaWriteTx must not be called for invalid dashboard names")
}

// mustLoadGoldenV1 returns a valid two-section board as JSON. It is built from
// the shared document types rather than read from a fixture file, so that a
// schema change that would invalidate it fails to compile here instead of
// failing at run time against stale JSON. The canonical document fixture lives
// with the schema, in the sdk/go/dashboard package.
func mustLoadGoldenV1(t *testing.T) []byte {
	t.Helper()
	board := dashboard.Dashboard{
		Version:   1,
		Dashboard: "checkout-health",
		Title:     "Checkout health",
		Project:   "checkout-api",
		Range:     "1h",
		Refresh:   "10s",
		Queries: map[string]dashboard.NamedQuery{
			"checkout_latency": {Metric: "api.latency"},
		},
		Sections: []dashboard.Section{
			{
				ID:    "overview",
				Title: "Overview",
				Rows: []dashboard.Row{{
					Height: dashboard.RowHeightCompact,
					Widgets: []dashboard.Widget{{
						Type:  dashboard.WidgetTypeStat,
						Title: "p99 checkout",
						Query: "checkout_latency",
						Agg:   "p99",
						Unit:  "ms",
					}},
				}},
			},
			{
				ID:    "payments-path",
				Title: "Payments path",
				Rows: []dashboard.Row{{
					Height: dashboard.RowHeightMedium,
					Widgets: []dashboard.Widget{
						{
							Type:  dashboard.WidgetTypeTimeseries,
							Title: "Latency",
							Query: "checkout_latency",
							Agg:   "p99",
						},
						{
							Type:     dashboard.WidgetTypeNote,
							Title:    "Runbook",
							Markdown: "Original runbook text",
						},
					},
				}},
			},
		},
	}
	require.NoError(t, board.Validate(), "the constructed golden board must be valid")
	raw, err := json.Marshal(board)
	require.NoError(t, err)
	return raw
}

func int64Ptr(v int64) *int64 { return new(v) }

func TestStoreRoundTripMigrateValidateStoreAndRead(t *testing.T) {
	ctx := context.Background()
	db := newTestMetaDB(t)

	// Configure a v1 -> v2 migration that strips a legacy v1-only field and rewrites title.
	registry, err := dashboard.NewMigrationRegistry(2, map[int]dashboard.MigrationFunc{
		1: func(previous dashboard.Document) (dashboard.Document, error) {
			delete(previous, "legacy_v1_hint")
			if previous["title"] == "Legacy Title" {
				previous["title"] = "Migrated Title"
			}
			previous["version"] = 2
			return previous, nil
		},
	})
	require.NoError(t, err)

	now := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	store := NewStore(db,
		WithMigrationRegistry(registry),
		WithClock(func() time.Time { return now }),
	)

	v1Payload := []byte(`{
		"version": 1,
		"dashboard": "service-health",
		"title": "Legacy Title",
		"project": "api",
		"legacy_v1_hint": "drop-me",
		"sections": [
			{
				"id": "overview",
				"title": "Overview",
				"rows": [
					{
						"height": "compact",
						"widgets": [
							{"type": "note", "title": "Runbook", "markdown": "Hello"}
						]
					}
				]
			}
		]
	}`)

	res, err := store.PutRaw(ctx, "service-health", v1Payload, PutOptions{UpdatedBy: "admin"})
	require.NoError(t, err)
	assert.Equal(t, "service-health", res.Name)
	assert.Equal(t, int64(1), res.Revision)
	assert.False(t, res.DryRun)
	assert.Equal(t, now, res.CreatedAt)
	assert.Equal(t, now, res.UpdatedAt)
	assert.Equal(t, "admin", res.UpdatedBy)
	assert.Equal(t, []string{"overview"}, res.Diff.SectionsAdded)
	assert.Len(t, res.Diff.WidgetsAdded, 1)

	// Verify the stored JSON in SQLite is migrated (version=2) and re-serialized
	// without any legacy/unknown fields.
	var storedRaw string
	require.NoError(t, db.readDB.QueryRow(`SELECT document FROM dashboards WHERE name = ?`, "service-health").Scan(&storedRaw))
	assert.NotContains(t, storedRaw, "legacy_v1_hint")
	assert.Contains(t, storedRaw, `"version":2`)
	assert.Contains(t, storedRaw, `"title":"Migrated Title"`)

	got, err := store.Get(ctx, "service-health")
	require.NoError(t, err)
	assert.Equal(t, int64(1), got.Revision)
	assert.Equal(t, 2, got.Document.Version)
	assert.Equal(t, "Migrated Title", got.Document.Title)
	assert.Equal(t, "admin", got.UpdatedBy)

	summaries, err := store.List(ctx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, Summary{
		Name:        "service-health",
		Title:       "Migrated Title",
		Project:     "api",
		Revision:    1,
		UpdatedAt:   now,
		UpdatedBy:   "admin",
		WidgetCount: 1,
	}, summaries[0])

	// Delete succeeds without requiring a revision; subsequent GET returns ErrNotFound.
	require.NoError(t, store.Delete(ctx, "service-health"))
	_, err = store.Get(ctx, "service-health")
	require.ErrorIs(t, err, ErrNotFound)
	err = store.Delete(ctx, "service-health")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestStoreInvalidNameRejectedBeforeStorageAccess(t *testing.T) {
	ctx := context.Background()
	store := NewStore(panicMetaDB{})

	for _, badName := range []string{"", "UPPER", "-leading", "_leading", "has space", "a/b"} {
		_, err := store.Get(ctx, badName)
		require.ErrorIs(t, err, ErrInvalidName, "Get(%q)", badName)

		_, err = store.PutRaw(ctx, badName, []byte(`{}`), PutOptions{})
		require.ErrorIs(t, err, ErrInvalidName, "PutRaw(%q)", badName)

		err = store.Delete(ctx, badName)
		require.ErrorIs(t, err, ErrInvalidName, "Delete(%q)", badName)
	}
}

func TestStoreDryRunDoesNotPersist(t *testing.T) {
	ctx := context.Background()
	db := newTestMetaDB(t)
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	currentTime := t1
	store := NewStore(db, WithClock(func() time.Time { return currentTime }))

	golden := mustLoadGoldenV1(t)

	// Dry-run create previews revision 1 and persists nothing.
	previewCreate, err := store.PutRaw(ctx, "checkout-health", golden, PutOptions{
		UpdatedBy: "admin",
		DryRun:    true,
	})
	require.NoError(t, err)
	assert.True(t, previewCreate.DryRun)
	assert.Equal(t, int64(1), previewCreate.Revision)
	assert.Equal(t, []string{"overview", "payments-path"}, previewCreate.Diff.SectionsAdded)
	_, err = store.Get(ctx, "checkout-health")
	require.ErrorIs(t, err, ErrNotFound)

	// Real create persists revision 1.
	created, err := store.PutRaw(ctx, "checkout-health", golden, PutOptions{UpdatedBy: "admin"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), created.Revision)

	// Modify a widget and dry-run update against revision 1.
	var updated dashboard.Dashboard
	require.NoError(t, json.Unmarshal(golden, &updated))
	updated.Sections[1].Rows[0].Widgets[1].Markdown = "Updated runbook text"
	updatedBytes, err := json.Marshal(updated)
	require.NoError(t, err)

	currentTime = t2
	previewUpdate, err := store.PutRaw(ctx, "checkout-health", updatedBytes, PutOptions{
		ExpectedRevision: int64Ptr(1),
		UpdatedBy:        "device:ipad-1",
		DryRun:           true,
	})
	require.NoError(t, err)
	assert.True(t, previewUpdate.DryRun)
	assert.Equal(t, int64(2), previewUpdate.Revision)
	assert.Len(t, previewUpdate.Diff.WidgetsChanged, 1)
	assert.Equal(t, "payments-path", previewUpdate.Diff.WidgetsChanged[0].Section)

	// Verify revision 1 is completely untouched in meta.db.
	stored, err := store.Get(ctx, "checkout-health")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stored.Revision)
	assert.Equal(t, "admin", stored.UpdatedBy)
	assert.Equal(t, t1, stored.UpdatedAt)
	assert.NotEqual(t, "Updated runbook text", stored.Document.Sections[1].Rows[0].Widgets[1].Markdown)
}

func TestStoreOptimisticConcurrencyAndRace(t *testing.T) {
	ctx := context.Background()
	db := newTestMetaDB(t)
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	store := NewStore(db, WithClock(func() time.Time { return t1 }))

	baseDoc := []byte(`{
		"version": 1,
		"dashboard": "race-board",
		"title": "Initial",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "v1"}]}]
		}]
	}`)

	// Creating with an explicit revision must fail with 409 Conflict (current revision 0).
	_, err := store.PutRaw(ctx, "race-board", baseDoc, PutOptions{ExpectedRevision: int64Ptr(1), UpdatedBy: "admin"})
	var conflictErr *ConflictError
	require.ErrorAs(t, err, &conflictErr)
	assert.Equal(t, int64(0), conflictErr.CurrentRevision)

	// Initial create omitting revision succeeds.
	created, err := store.PutRaw(ctx, "race-board", baseDoc, PutOptions{UpdatedBy: "admin"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), created.Revision)

	// Updating an existing board without revision must fail with 409 carrying current metadata.
	_, err = store.PutRaw(ctx, "race-board", baseDoc, PutOptions{UpdatedBy: "ci"})
	require.ErrorAs(t, err, &conflictErr)
	assert.Equal(t, int64(1), conflictErr.CurrentRevision)
	require.NotNil(t, conflictErr.UpdatedAt)
	assert.Equal(t, t1, *conflictErr.UpdatedAt)
	assert.Equal(t, "admin", conflictErr.UpdatedBy)

	// Two concurrent writers racing on revision 1: exactly one wins, the other gets ConflictError.
	writerADoc := []byte(`{
		"version": 1,
		"dashboard": "race-board",
		"title": "Writer A",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "writer-a"}]}]
		}]
	}`)
	writerBDoc := []byte(`{
		"version": 1,
		"dashboard": "race-board",
		"title": "Writer B",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "writer-b"}]}]
		}]
	}`)

	startCh := make(chan struct{})
	type outcome struct {
		actor string
		res   PutResult
		err   error
	}
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	for _, writer := range []struct {
		actor string
		body  []byte
	}{
		{actor: "device:ipad-a", body: writerADoc},
		{actor: "device:ipad-b", body: writerBDoc},
	} {
		wg.Go(func() {
			<-startCh
			res, putErr := store.PutRaw(ctx, "race-board", writer.body, PutOptions{
				ExpectedRevision: int64Ptr(1),
				UpdatedBy:        writer.actor,
			})
			results <- outcome{actor: writer.actor, res: res, err: putErr}
		})
	}
	close(startCh)
	wg.Wait()
	close(results)

	var winner, loser outcome
	for out := range results {
		if out.err == nil {
			winner = out
		} else {
			loser = out
		}
	}

	require.NotEmpty(t, winner.actor, "exactly one writer must succeed")
	assert.Equal(t, int64(2), winner.res.Revision)

	require.ErrorAs(t, loser.err, &conflictErr)
	assert.Equal(t, int64(2), conflictErr.CurrentRevision)
	assert.Equal(t, winner.actor, conflictErr.UpdatedBy)

	stored, err := store.Get(ctx, "race-board")
	require.NoError(t, err)
	assert.Equal(t, int64(2), stored.Revision)
	assert.Equal(t, winner.actor, stored.UpdatedBy)
	if winner.actor == "device:ipad-a" {
		assert.Equal(t, "Writer A", stored.Document.Title)
	} else {
		assert.Equal(t, "Writer B", stored.Document.Title)
	}
}

func TestComputeDiffAllChangeKinds(t *testing.T) {
	prev := &dashboard.Dashboard{
		Version:   1,
		Dashboard: "diff-board",
		Title:     "Diff Board",
		Sections: []dashboard.Section{
			{
				ID:    "overview",
				Title: "Overview",
				Rows: []dashboard.Row{
					{
						Height: dashboard.RowHeightCompact,
						Widgets: []dashboard.Widget{
							{Type: dashboard.WidgetTypeNote, Title: "Keep", Markdown: "unchanged"},
							{Type: dashboard.WidgetTypeNote, Title: "Edit Me", Markdown: "before"},
							{Type: dashboard.WidgetTypeNote, Title: "Remove Me", Markdown: "gone"},
						},
					},
				},
			},
			{
				ID:    "old-section",
				Title: "Old Section",
				Rows: []dashboard.Row{
					{
						Height: dashboard.RowHeightMedium,
						Widgets: []dashboard.Widget{
							{Type: dashboard.WidgetTypeAlertStatus, Title: "Old Alerts"},
						},
					},
				},
			},
		},
	}

	next := dashboard.Dashboard{
		Version:   1,
		Dashboard: "diff-board",
		Title:     "Diff Board",
		Sections: []dashboard.Section{
			{
				ID:    "overview",
				Title: "Overview",
				Rows: []dashboard.Row{
					{
						Height: dashboard.RowHeightCompact,
						Widgets: []dashboard.Widget{
							{Type: dashboard.WidgetTypeNote, Title: "Keep", Markdown: "unchanged"},
							{Type: dashboard.WidgetTypeNote, Title: "Edit Me", Markdown: "after"},
						},
					},
					{
						Height: dashboard.RowHeightMedium,
						Widgets: []dashboard.Widget{
							{Type: dashboard.WidgetTypeNote, Title: "Added In Row 1", Markdown: "new"},
						},
					},
				},
			},
			{
				ID:    "new-section",
				Title: "New Section",
				Rows: []dashboard.Row{
					{
						Height: dashboard.RowHeightTall,
						Widgets: []dashboard.Widget{
							{Type: dashboard.WidgetTypeIssueList, Title: "Top Issues"},
						},
					},
				},
			},
		},
	}

	diff := dashboard.ComputeDiff(prev, next)
	assert.Equal(t, []string{"new-section"}, diff.SectionsAdded)
	assert.Equal(t, []string{"old-section"}, diff.SectionsRemoved)
	assert.Equal(t, []dashboard.WidgetChange{
		{Section: "new-section", Row: 0, Widget: 0, Type: dashboard.WidgetTypeIssueList, Title: "Top Issues"},
		{Section: "overview", Row: 1, Widget: 0, Type: dashboard.WidgetTypeNote, Title: "Added In Row 1"},
	}, diff.WidgetsAdded)
	assert.Equal(t, []dashboard.WidgetChange{
		{Section: "old-section", Row: 0, Widget: 0, Type: dashboard.WidgetTypeAlertStatus, Title: "Old Alerts"},
		{Section: "overview", Row: 0, Widget: 2, Type: dashboard.WidgetTypeNote, Title: "Remove Me"},
	}, diff.WidgetsRemoved)
	assert.Equal(t, []dashboard.WidgetChange{
		{Section: "overview", Row: 0, Widget: 1, Type: dashboard.WidgetTypeNote, Title: "Edit Me"},
	}, diff.WidgetsChanged)

	// Identical dashboard produces empty (non-nil) diff slices.
	sameDiff := dashboard.ComputeDiff(&next, next)
	assert.NotNil(t, sameDiff.SectionsAdded)
	assert.Empty(t, sameDiff.SectionsAdded)
	assert.NotNil(t, sameDiff.SectionsRemoved)
	assert.Empty(t, sameDiff.SectionsRemoved)
	assert.NotNil(t, sameDiff.WidgetsAdded)
	assert.Empty(t, sameDiff.WidgetsAdded)
	assert.NotNil(t, sameDiff.WidgetsRemoved)
	assert.Empty(t, sameDiff.WidgetsRemoved)
	assert.NotNil(t, sameDiff.WidgetsChanged)
	assert.Empty(t, sameDiff.WidgetsChanged)
}

func TestStoreTransactionRollbackOnMidOperationWriteFailure(t *testing.T) {
	ctx := context.Background()
	db := newTestMetaDB(t)
	store := NewStore(db)

	initial := []byte(`{
		"version": 1,
		"dashboard": "atomic-board",
		"title": "Original",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "original"}]}]
		}]
	}`)
	_, err := store.PutRaw(ctx, "atomic-board", initial, PutOptions{UpdatedBy: "admin"})
	require.NoError(t, err)

	// Install a SQLite trigger that aborts updates mid-statement to simulate a storage failure.
	_, err = db.writeDB.Exec(`
		CREATE TRIGGER fail_dashboard_update
		BEFORE UPDATE ON dashboards
		BEGIN
			SELECT RAISE(ABORT, 'simulated disk I/O error');
		END;
	`)
	require.NoError(t, err)

	updated := []byte(`{
		"version": 1,
		"dashboard": "atomic-board",
		"title": "Should Not Persist",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "corrupted"}]}]
		}]
	}`)
	_, err = store.PutRaw(ctx, "atomic-board", updated, PutOptions{
		ExpectedRevision: int64Ptr(1),
		UpdatedBy:        "admin",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated disk I/O error")

	// The existing board must be completely unchanged.
	got, err := store.Get(ctx, "atomic-board")
	require.NoError(t, err)
	assert.Equal(t, int64(1), got.Revision)
	assert.Equal(t, "Original", got.Document.Title)
	assert.Equal(t, "original", got.Document.Sections[0].Rows[0].Widgets[0].Markdown)
}

func TestStoreFailClosedValidationAndErrors(t *testing.T) {
	ctx := context.Background()
	db := newTestMetaDB(t)
	store := NewStore(db)

	t.Run("unsupported version above latest", func(t *testing.T) {
		raw := []byte(`{"version":99,"dashboard":"future","title":"Future","sections":[]}`)
		_, err := store.PutRaw(ctx, "future", raw, PutOptions{})
		var unsupported *dashboard.UnsupportedVersionError
		require.ErrorAs(t, err, &unsupported)
		assert.Equal(t, 99, unsupported.Version)
		assert.Equal(t, dashboard.LatestVersion, unsupported.MaxVersion)
	})

	t.Run("path name mismatch", func(t *testing.T) {
		raw := []byte(`{"version":1,"dashboard":"other-board","title":"Other","sections":[]}`)
		_, err := store.PutRaw(ctx, "expected-board", raw, PutOptions{})
		require.ErrorIs(t, err, ErrNameMismatch)
	})

	t.Run("validation returns full error list including missing version", func(t *testing.T) {
		raw := []byte(`{
			"dashboard": "broken-board",
			"title": "",
			"sections": [{
				"id": "sec1",
				"title": "",
				"rows": [{"height": "huge", "widgets": [{"type": "unknown_widget"}]}]
			}]
		}`)
		_, err := store.PutRaw(ctx, "broken-board", raw, PutOptions{})
		var validationErrs dashboard.ValidationErrors
		require.ErrorAs(t, err, &validationErrs)
		assert.GreaterOrEqual(t, len(validationErrs), 4, "expected all validation errors, got: %v", validationErrs)
	})

	t.Run("unknown field rejected", func(t *testing.T) {
		raw := []byte(`{
			"version": 1,
			"dashboard": "smuggled",
			"title": "Smuggled",
			"extra_unknown": true,
			"sections": [{
				"id": "overview",
				"title": "Overview",
				"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "hi"}]}]
			}]
		}`)
		_, err := store.PutRaw(ctx, "smuggled", raw, PutOptions{})
		var payloadErr *InvalidPayloadError
		require.ErrorAs(t, err, &payloadErr)
		assert.Contains(t, payloadErr.Error(), "extra_unknown")
	})

	t.Run("nil error helpers", func(t *testing.T) {
		var nilPayload *InvalidPayloadError
		assert.Equal(t, "invalid dashboard payload", nilPayload.Error())
		require.NoError(t, nilPayload.Unwrap())
		var nilConflict *ConflictError
		assert.Equal(t, "dashboard revision conflict", nilConflict.Error())
	})
}
