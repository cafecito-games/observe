// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

var (
	// ErrNotFound is returned when no dashboard exists under the requested name.
	ErrNotFound = errors.New("dashboard not found")

	// ErrInvalidName is returned when a dashboard name fails the identifier pattern.
	ErrInvalidName = errors.New("invalid dashboard name")

	// ErrNameMismatch is returned when the path dashboard name disagrees with the document's dashboard field.
	ErrNameMismatch = errors.New("dashboard name mismatch")

	// ErrUnavailable is returned when dashboard storage is not configured or read-only.
	ErrUnavailable = errors.New("dashboard storage is unavailable")
)

// InvalidPayloadError indicates a structurally malformed JSON dashboard payload
// (syntax error, unknown field, non-object payload, or non-integer version).
type InvalidPayloadError struct {
	Err error
}

// Error implements the error interface.
func (e *InvalidPayloadError) Error() string {
	if e == nil || e.Err == nil {
		return "invalid dashboard payload"
	}
	return e.Err.Error()
}

// Unwrap returns the underlying decode error.
func (e *InvalidPayloadError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ConflictError is returned when a PUT fails optimistic concurrency checks because
// the board already exists and the submitted revision is absent or stale (or a
// revision was supplied for a board that does not exist).
type ConflictError struct {
	Name            string
	CurrentRevision int64
	UpdatedAt       *time.Time
	UpdatedBy       string
}

// Error implements the error interface.
func (e *ConflictError) Error() string {
	if e == nil {
		return "dashboard revision conflict"
	}
	if e.CurrentRevision == 0 {
		return fmt.Sprintf("dashboard %q does not exist (expected revision does not match current revision 0)", e.Name)
	}
	return fmt.Sprintf("dashboard %q revision conflict: current revision is %d", e.Name, e.CurrentRevision)
}

// MetaDB abstracts read and serialized single-transaction write access to meta.db.
type MetaDB interface {
	MetaReadDB() *sql.DB
	WithMetaWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error
}

// Record holds a persisted dashboard document and its server-managed metadata.
type Record struct {
	Name      string              `json:"name" doc:"Unique dashboard identifier."`
	Revision  int64               `json:"revision" doc:"Monotonic integer revision incremented on every persisted write."`
	CreatedAt time.Time           `json:"created_at" doc:"UTC timestamp when the dashboard was first created."`
	UpdatedAt time.Time           `json:"updated_at" doc:"UTC timestamp when the dashboard was last updated."`
	UpdatedBy string              `json:"updated_by" doc:"Device or token identity that performed the last write."`
	Document  dashboard.Dashboard `json:"document" doc:"Migrated, validated dashboard document."`
}

// Summary describes a stored dashboard without transferring its full document body.
type Summary struct {
	Name        string    `json:"name" doc:"Unique dashboard identifier."`
	Title       string    `json:"title" doc:"Dashboard display title."`
	Project     string    `json:"project,omitempty" doc:"Optional default project ID or slug."`
	Revision    int64     `json:"revision" doc:"Current monotonic integer revision."`
	UpdatedAt   time.Time `json:"updated_at" doc:"UTC timestamp when the dashboard was last updated."`
	UpdatedBy   string    `json:"updated_by" doc:"Device or token identity that performed the last write."`
	WidgetCount int       `json:"widget_count" doc:"Total number of widgets across all sections and rows."`
}

// PutOptions configures optimistic concurrency, actor provenance, and dry-run behaviour for PutRaw.
type PutOptions struct {
	ExpectedRevision *int64
	UpdatedBy        string
	DryRun           bool
}

// PutResult reports the outcome of a dashboard PUT (persisted or dry-run preview).
type PutResult struct {
	Name      string         `json:"name" doc:"Unique dashboard identifier."`
	Revision  int64          `json:"revision" doc:"Persisted revision (or projected next revision on dry run)."`
	DryRun    bool           `json:"dry_run" doc:"Whether this request was evaluated without persisting changes."`
	CreatedAt time.Time      `json:"created_at" doc:"UTC timestamp when the dashboard was created."`
	UpdatedAt time.Time      `json:"updated_at" doc:"UTC timestamp of this write (or preview timestamp on dry run)."`
	UpdatedBy string         `json:"updated_by" doc:"Device or token identity recorded for this write."`
	Diff      dashboard.Diff `json:"diff" doc:"Structural diff of sections and widgets added, removed, and changed."`
}

// StoreOption customizes a Store instance.
type StoreOption func(*Store)

// WithMigrationRegistry overrides the schema migration registry used on writes.
func WithMigrationRegistry(registry *dashboard.MigrationRegistry) StoreOption {
	return func(s *Store) {
		if registry != nil {
			s.migrations = registry
		}
	}
}

// WithClock overrides the UTC clock used for created_at and updated_at timestamps.
func WithClock(clock func() time.Time) StoreOption {
	return func(s *Store) {
		if clock != nil {
			s.clock = clock
		}
	}
}

// Store persists and queries dashboards in meta.db using transactional writes
// and optimistic concurrency control.
type Store struct {
	db         MetaDB
	migrations *dashboard.MigrationRegistry
	clock      func() time.Time
}

// NewStore constructs a dashboard Store backed by meta.db.
func NewStore(db MetaDB, opts ...StoreOption) *Store {
	s := &Store{
		db:         db,
		migrations: dashboard.DefaultMigrationRegistry(),
		clock:      func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// List returns summaries for all stored dashboards ordered by name ascending.
func (s *Store) List(ctx context.Context) ([]Summary, error) {
	readDB := s.readDB()
	if readDB == nil {
		return nil, ErrUnavailable
	}

	rows, err := readDB.QueryContext(ctx, `
		SELECT name, document, revision, updated_at, updated_by
		FROM dashboards
		ORDER BY name ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list dashboards: %w", err)
	}
	defer func() { _ = rows.Close() }()

	summaries := []Summary{}
	for rows.Next() {
		var (
			name       string
			docJSON    string
			revision   int64
			rawUpdated any
			updatedBy  string
		)
		if scanErr := rows.Scan(&name, &docJSON, &revision, &rawUpdated, &updatedBy); scanErr != nil {
			return nil, fmt.Errorf("scan dashboard summary: %w", scanErr)
		}
		updatedAt, parseErr := parseSQLiteTimestamp(rawUpdated)
		if parseErr != nil {
			return nil, fmt.Errorf("parse dashboard %q updated_at: %w", name, parseErr)
		}
		var board dashboard.Dashboard
		if unmarshalErr := json.Unmarshal([]byte(docJSON), &board); unmarshalErr != nil {
			return nil, fmt.Errorf("unmarshal dashboard %q document: %w", name, unmarshalErr)
		}
		summaries = append(summaries, Summary{
			Name:        name,
			Title:       board.Title,
			Project:     board.Project,
			Revision:    revision,
			UpdatedAt:   updatedAt,
			UpdatedBy:   updatedBy,
			WidgetCount: board.WidgetCount(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dashboards: %w", err)
	}
	return summaries, nil
}

// Get retrieves a single stored dashboard record by name.
// Invalid names are rejected with ErrInvalidName before any storage access.
func (s *Store) Get(ctx context.Context, name string) (Record, error) {
	if !dashboard.IsValidDashboardName(name) {
		return Record{}, fmt.Errorf("%w: %q (must match %s)", ErrInvalidName, name, dashboard.NamePattern)
	}

	readDB := s.readDB()
	if readDB == nil {
		return Record{}, ErrUnavailable
	}

	record, found, err := queryRecord(ctx, readDB, name)
	if err != nil {
		return Record{}, err
	}
	if !found {
		return Record{}, ErrNotFound
	}
	return record, nil
}

// PutRaw validates name, decodes, migrates, validates, re-serializes, checks optimistic
// concurrency, computes the structural diff, and (unless DryRun is true) atomically
// persists the dashboard in a single meta.db transaction.
func (s *Store) PutRaw(ctx context.Context, name string, rawDocument []byte, opts PutOptions) (PutResult, error) {
	if !dashboard.IsValidDashboardName(name) {
		return PutResult{}, fmt.Errorf("%w: %q (must match %s)", ErrInvalidName, name, dashboard.NamePattern)
	}

	board, err := s.prepareBoardForPut(name, rawDocument)
	if err != nil {
		return PutResult{}, err
	}

	// Always re-serialize from the migrated, validated struct so no unknown
	// field or unmigrated shape can survive into meta.db.
	canonicalJSON, err := json.Marshal(board)
	if err != nil {
		return PutResult{}, fmt.Errorf("marshal validated dashboard %q: %w", name, err)
	}

	if s == nil || s.db == nil {
		return PutResult{}, ErrUnavailable
	}

	now := s.clock().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	updatedBy := strings.TrimSpace(opts.UpdatedBy)

	if opts.DryRun {
		readDB := s.readDB()
		if readDB == nil {
			return PutResult{}, ErrUnavailable
		}
		existing, found, queryErr := queryRecord(ctx, readDB, name)
		if queryErr != nil {
			return PutResult{}, queryErr
		}
		if conflictErr := checkRevision(name, existing, found, opts.ExpectedRevision); conflictErr != nil {
			return PutResult{}, conflictErr
		}
		var prevDoc *dashboard.Dashboard
		nextRevision := int64(1)
		createdAt := now
		if found {
			prevCopy := existing.Document
			prevDoc = &prevCopy
			nextRevision = existing.Revision + 1
			createdAt = existing.CreatedAt
		}
		return PutResult{
			Name:      name,
			Revision:  nextRevision,
			DryRun:    true,
			CreatedAt: createdAt,
			UpdatedAt: now,
			UpdatedBy: updatedBy,
			Diff:      dashboard.ComputeDiff(prevDoc, board),
		}, nil
	}

	var result PutResult
	txErr := s.db.WithMetaWriteTx(ctx, func(tx *sql.Tx) error {
		existing, found, queryErr := queryRecord(ctx, tx, name)
		if queryErr != nil {
			return queryErr
		}
		if conflictErr := checkRevision(name, existing, found, opts.ExpectedRevision); conflictErr != nil {
			return conflictErr
		}

		if !found {
			if _, execErr := tx.ExecContext(ctx, `
				INSERT INTO dashboards (name, document, revision, created_at, updated_at, updated_by)
				VALUES (?, ?, 1, ?, ?, ?)
			`, name, string(canonicalJSON), nowStr, nowStr, updatedBy); execErr != nil {
				return fmt.Errorf("insert dashboard %q: %w", name, execErr)
			}
			result = PutResult{
				Name:      name,
				Revision:  1,
				DryRun:    false,
				CreatedAt: now,
				UpdatedAt: now,
				UpdatedBy: updatedBy,
				Diff:      dashboard.ComputeDiff(nil, board),
			}
			return nil
		}

		nextRevision := existing.Revision + 1
		execResult, execErr := tx.ExecContext(ctx, `
			UPDATE dashboards
			SET document = ?, revision = ?, updated_at = ?, updated_by = ?
			WHERE name = ? AND revision = ?
		`, string(canonicalJSON), nextRevision, nowStr, updatedBy, name, existing.Revision)
		if execErr != nil {
			return fmt.Errorf("update dashboard %q: %w", name, execErr)
		}
		rowsAffected, rowsErr := execResult.RowsAffected()
		if rowsErr != nil {
			return fmt.Errorf("check updated dashboard %q rows: %w", name, rowsErr)
		}
		if rowsAffected != 1 {
			updatedAt := existing.UpdatedAt
			return &ConflictError{
				Name:            name,
				CurrentRevision: existing.Revision,
				UpdatedAt:       &updatedAt,
				UpdatedBy:       existing.UpdatedBy,
			}
		}

		prevCopy := existing.Document
		result = PutResult{
			Name:      name,
			Revision:  nextRevision,
			DryRun:    false,
			CreatedAt: existing.CreatedAt,
			UpdatedAt: now,
			UpdatedBy: updatedBy,
			Diff:      dashboard.ComputeDiff(&prevCopy, board),
		}
		return nil
	})
	if txErr != nil {
		return PutResult{}, txErr
	}
	return result, nil
}

// Delete removes a stored dashboard by name without requiring a revision.
// Invalid names are rejected with ErrInvalidName before any storage access;
// missing dashboards return ErrNotFound.
func (s *Store) Delete(ctx context.Context, name string) error {
	if !dashboard.IsValidDashboardName(name) {
		return fmt.Errorf("%w: %q (must match %s)", ErrInvalidName, name, dashboard.NamePattern)
	}
	if s == nil || s.db == nil {
		return ErrUnavailable
	}

	return s.db.WithMetaWriteTx(ctx, func(tx *sql.Tx) error {
		execResult, err := tx.ExecContext(ctx, `DELETE FROM dashboards WHERE name = ?`, name)
		if err != nil {
			return fmt.Errorf("delete dashboard %q: %w", name, err)
		}
		rowsAffected, err := execResult.RowsAffected()
		if err != nil {
			return fmt.Errorf("check deleted dashboard %q rows: %w", name, err)
		}
		if rowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) prepareBoardForPut(pathName string, rawDocument []byte) (dashboard.Dashboard, error) {
	doc, err := dashboard.DecodeDocument(rawDocument)
	if err != nil {
		return dashboard.Dashboard{}, &InvalidPayloadError{Err: err}
	}

	version, hasValidIntVersion, versionErr := inspectDocumentVersion(doc)
	if versionErr != nil {
		return dashboard.Dashboard{}, &InvalidPayloadError{Err: versionErr}
	}

	var boardBytes []byte
	if hasValidIntVersion && version >= 1 {
		if version > s.migrations.LatestVersion() {
			return dashboard.Dashboard{}, &dashboard.UnsupportedVersionError{
				Version:    version,
				MaxVersion: s.migrations.LatestVersion(),
			}
		}
		migrated, migrateErr := s.migrations.Migrate(doc)
		if migrateErr != nil {
			return dashboard.Dashboard{}, migrateErr
		}
		encoded, marshalErr := json.Marshal(migrated)
		if marshalErr != nil {
			return dashboard.Dashboard{}, fmt.Errorf("marshal migrated dashboard document: %w", marshalErr)
		}
		boardBytes = encoded
	} else {
		// Version is omitted or <= 0: decode strictly and let Validate() collect
		// the missing/invalid version alongside every other validation error.
		boardBytes = rawDocument
	}

	board, err := decodeDashboardStrict(boardBytes)
	if err != nil {
		return dashboard.Dashboard{}, &InvalidPayloadError{Err: err}
	}

	if board.Dashboard != pathName {
		return dashboard.Dashboard{}, fmt.Errorf("%w: path name %q does not match document dashboard %q", ErrNameMismatch, pathName, board.Dashboard)
	}

	if err := s.migrations.Validate(board); err != nil {
		return dashboard.Dashboard{}, err
	}
	return board, nil
}

func inspectDocumentVersion(doc dashboard.Document) (int, bool, error) {
	rawVersion, exists := doc["version"]
	if !exists || rawVersion == nil {
		return 0, false, nil
	}
	switch typed := rawVersion.(type) {
	case int:
		return typed, true, nil
	case int32:
		return int(typed), true, nil
	case int64:
		if typed > math.MaxInt || typed < math.MinInt {
			return 0, false, fmt.Errorf("dashboard version %d is out of range", typed)
		}
		return int(typed), true, nil
	case json.Number:
		text := typed.String()
		if strings.ContainsAny(text, ".eE") {
			return 0, false, fmt.Errorf("dashboard version %q must be a positive integer", text)
		}
		parsed, err := strconv.Atoi(text)
		if err != nil {
			return 0, false, fmt.Errorf("dashboard version %q must be a positive integer", text)
		}
		return parsed, true, nil
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) || math.Trunc(typed) != typed || typed > float64(math.MaxInt) || typed < float64(math.MinInt) {
			return 0, false, fmt.Errorf("dashboard version %v must be a positive integer", typed)
		}
		return int(typed), true, nil
	default:
		return 0, false, fmt.Errorf("dashboard version must be a positive integer, got %T", rawVersion)
	}
}

func decodeDashboardStrict(raw []byte) (dashboard.Dashboard, error) {
	var board dashboard.Dashboard
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&board); err != nil {
		return dashboard.Dashboard{}, fmt.Errorf("decode dashboard document: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return dashboard.Dashboard{}, fmt.Errorf("decode dashboard document: %w", err)
		}
		return dashboard.Dashboard{}, errors.New("decode dashboard document: unexpected trailing data")
	}
	return board, nil
}

func checkRevision(name string, existing Record, found bool, expected *int64) error {
	if !found {
		if expected != nil {
			return &ConflictError{
				Name:            name,
				CurrentRevision: 0,
			}
		}
		return nil
	}
	if expected == nil || *expected != existing.Revision {
		updatedAt := existing.UpdatedAt
		return &ConflictError{
			Name:            name,
			CurrentRevision: existing.Revision,
			UpdatedAt:       &updatedAt,
			UpdatedBy:       existing.UpdatedBy,
		}
	}
	return nil
}

func (s *Store) readDB() *sql.DB {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.MetaReadDB()
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func queryRecord(ctx context.Context, querier rowQuerier, name string) (Record, bool, error) {
	var (
		record     Record
		docJSON    string
		rawCreated any
		rawUpdated any
	)
	err := querier.QueryRowContext(ctx, `
		SELECT name, document, revision, created_at, updated_at, updated_by
		FROM dashboards
		WHERE name = ?
	`, name).Scan(&record.Name, &docJSON, &record.Revision, &rawCreated, &rawUpdated, &record.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("get dashboard %q: %w", name, err)
	}

	createdAt, err := parseSQLiteTimestamp(rawCreated)
	if err != nil {
		return Record{}, false, fmt.Errorf("parse dashboard %q created_at: %w", name, err)
	}
	updatedAt, err := parseSQLiteTimestamp(rawUpdated)
	if err != nil {
		return Record{}, false, fmt.Errorf("parse dashboard %q updated_at: %w", name, err)
	}
	if err := json.Unmarshal([]byte(docJSON), &record.Document); err != nil {
		return Record{}, false, fmt.Errorf("unmarshal dashboard %q document: %w", name, err)
	}
	record.CreatedAt = createdAt
	record.UpdatedAt = updatedAt
	return record, true, nil
}

func parseSQLiteTimestamp(raw any) (time.Time, error) {
	switch typed := raw.(type) {
	case time.Time:
		return typed.UTC(), nil
	case string:
		return parseTimestampString(typed)
	case []byte:
		return parseTimestampString(string(typed))
	case int64:
		return time.Unix(typed, 0).UTC(), nil
	default:
		return time.Time{}, fmt.Errorf("unsupported timestamp value %T", raw)
	}
}

func parseTimestampString(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, errors.New("empty timestamp")
	}
	if ts, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return ts.UTC(), nil
	}
	if ts, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return ts.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("invalid timestamp %q", raw)
}
