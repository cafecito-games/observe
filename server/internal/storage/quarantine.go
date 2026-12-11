// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	// DefaultQuarantineListLimit is the default sample count returned by ListQuarantineSamples.
	DefaultQuarantineListLimit = 50

	// MaxQuarantineListLimit is the maximum sample count returned by ListQuarantineSamples.
	MaxQuarantineListLimit = 500
)

// ErrQuarantineBudgetExhausted is returned when storing a suspect sample would
// exceed the project's configured max_quarantine_bytes ceiling.
var ErrQuarantineBudgetExhausted = errors.New("quarantine budget exhausted")

// StoreQuarantineSample atomically prunes expired quarantine rows for the
// sample's project, enforces maxBytes under metaWriteMu, and persists the
// scrubbed suspect summary in meta.db.
func (s *Store) StoreQuarantineSample(
	ctx context.Context,
	sample model.QuarantineSample,
	maxBytes int64,
	now time.Time,
) (model.QuarantineSample, error) {
	if s == nil || s.readOnly || s.metaWriteDB == nil {
		return model.QuarantineSample{}, ErrReadOnly
	}

	projectID := strings.TrimSpace(sample.ProjectID)
	if projectID == "" {
		return model.QuarantineSample{}, errors.New("quarantine sample project_id is required")
	}
	if maxBytes <= 0 {
		return model.QuarantineSample{}, ErrQuarantineBudgetExhausted
	}

	if now.IsZero() {
		now = s.currentTime()
	} else {
		now = now.UTC()
	}
	detectedAt := sample.DetectedAt
	if detectedAt.IsZero() {
		detectedAt = now
	} else {
		detectedAt = detectedAt.UTC()
	}
	expiresAt := sample.ExpiresAt.UTC()
	if expiresAt.IsZero() || !expiresAt.After(now) {
		return model.QuarantineSample{}, errors.New("quarantine sample expires_at must be in the future")
	}

	payload := bytes.TrimSpace(sample.Payload)
	if len(payload) == 0 || !json.Valid(payload) {
		return model.QuarantineSample{}, errors.New("quarantine sample payload must be valid JSON")
	}
	sizeBytes := int64(len(payload))
	nowNs := now.UnixNano()
	detectedNs := detectedAt.UnixNano()
	expiresNs := expiresAt.UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return model.QuarantineSample{}, fmt.Errorf("begin store quarantine sample tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	deleteResult, err := tx.ExecContext(ctx, `
		DELETE FROM quarantine_samples
		WHERE project_id = ? AND expires_ns <= ?
	`, projectID, nowNs)
	if err != nil {
		return model.QuarantineSample{}, fmt.Errorf("prune expired quarantine samples before insert: %w", err)
	}
	deletedExpired, _ := deleteResult.RowsAffected()

	var usedBytes int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(size_bytes), 0)
		FROM quarantine_samples
		WHERE project_id = ?
	`, projectID).Scan(&usedBytes); err != nil {
		return model.QuarantineSample{}, fmt.Errorf("sum quarantine bytes for project %q: %w", projectID, err)
	}

	if sizeBytes > maxBytes || usedBytes > maxBytes-sizeBytes {
		if deletedExpired > 0 {
			_ = tx.Commit()
		}
		return model.QuarantineSample{}, ErrQuarantineBudgetExhausted
	}

	insertResult, err := tx.ExecContext(ctx, `
		INSERT INTO quarantine_samples (
			project_id, detected_ns, expires_ns, rule_kind, rule_target,
			reason, record_count, envelope_bytes, size_bytes, payload_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		projectID,
		detectedNs,
		expiresNs,
		strings.TrimSpace(sample.RuleKind),
		strings.TrimSpace(sample.RuleTarget),
		strings.TrimSpace(sample.Reason),
		sample.RecordCount,
		sample.EnvelopeBytes,
		sizeBytes,
		string(payload),
	)
	if err != nil {
		return model.QuarantineSample{}, fmt.Errorf("insert quarantine sample: %w", err)
	}
	id, err := insertResult.LastInsertId()
	if err != nil {
		return model.QuarantineSample{}, fmt.Errorf("quarantine sample last insert id: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return model.QuarantineSample{}, fmt.Errorf("commit quarantine sample tx: %w", err)
	}

	stored := sample
	stored.ID = id
	stored.ProjectID = projectID
	stored.DetectedAt = detectedAt
	stored.ExpiresAt = expiresAt
	stored.RuleKind = strings.TrimSpace(sample.RuleKind)
	stored.RuleTarget = strings.TrimSpace(sample.RuleTarget)
	stored.Reason = strings.TrimSpace(sample.Reason)
	stored.SizeBytes = sizeBytes
	stored.Payload = append(json.RawMessage(nil), payload...)
	return stored, nil
}

// ListQuarantineSamples returns non-expired scrubbed quarantine samples ordered
// newest-first. When project is non-empty, it filters by project ID or slug.
func (s *Store) ListQuarantineSamples(
	ctx context.Context,
	project string,
	limit int,
	now time.Time,
) ([]model.QuarantineSample, error) {
	if s == nil || s.archiveMode || s.metaReadDB == nil {
		return []model.QuarantineSample{}, nil
	}

	if now.IsZero() {
		now = s.currentTime()
	} else {
		now = now.UTC()
	}
	if limit <= 0 {
		limit = DefaultQuarantineListLimit
	}
	if limit > MaxQuarantineListLimit {
		limit = MaxQuarantineListLimit
	}

	projectID := s.resolveProjectID(project)
	nowNs := now.UnixNano()

	var (
		rows *sql.Rows
		err  error
	)
	if projectID != "" {
		rows, err = s.metaReadDB.QueryContext(ctx, `
			SELECT id, project_id, detected_ns, expires_ns, rule_kind, rule_target,
			       reason, record_count, envelope_bytes, size_bytes, payload_json
			FROM quarantine_samples
			WHERE project_id = ? AND expires_ns > ?
			ORDER BY detected_ns DESC, id DESC
			LIMIT ?
		`, projectID, nowNs, limit)
	} else {
		rows, err = s.metaReadDB.QueryContext(ctx, `
			SELECT id, project_id, detected_ns, expires_ns, rule_kind, rule_target,
			       reason, record_count, envelope_bytes, size_bytes, payload_json
			FROM quarantine_samples
			WHERE expires_ns > ?
			ORDER BY detected_ns DESC, id DESC
			LIMIT ?
		`, nowNs, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list quarantine samples: %w", err)
	}
	defer func() { _ = rows.Close() }()

	samples := []model.QuarantineSample{}
	for rows.Next() {
		var (
			item        model.QuarantineSample
			detectedNs  int64
			expiresNs   int64
			payloadJSON string
		)
		if scanErr := rows.Scan(
			&item.ID,
			&item.ProjectID,
			&detectedNs,
			&expiresNs,
			&item.RuleKind,
			&item.RuleTarget,
			&item.Reason,
			&item.RecordCount,
			&item.EnvelopeBytes,
			&item.SizeBytes,
			&payloadJSON,
		); scanErr != nil {
			return nil, fmt.Errorf("scan quarantine sample: %w", scanErr)
		}
		item.DetectedAt = time.Unix(0, detectedNs).UTC()
		item.ExpiresAt = time.Unix(0, expiresNs).UTC()
		item.Payload = json.RawMessage(payloadJSON)
		samples = append(samples, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quarantine samples: %w", err)
	}
	return samples, nil
}

// QuarantineUsedBytes returns the total non-expired quarantined payload bytes
// grouped by project_id. When project is non-empty, results are filtered to
// that project ID or slug.
func (s *Store) QuarantineUsedBytes(
	ctx context.Context,
	project string,
	now time.Time,
) (map[string]int64, error) {
	if s == nil || s.archiveMode || s.metaReadDB == nil {
		return map[string]int64{}, nil
	}

	if now.IsZero() {
		now = s.currentTime()
	} else {
		now = now.UTC()
	}

	projectID := s.resolveProjectID(project)
	nowNs := now.UnixNano()

	var (
		rows *sql.Rows
		err  error
	)
	if projectID != "" {
		rows, err = s.metaReadDB.QueryContext(ctx, `
			SELECT project_id, COALESCE(SUM(size_bytes), 0)
			FROM quarantine_samples
			WHERE project_id = ? AND expires_ns > ?
			GROUP BY project_id
		`, projectID, nowNs)
	} else {
		rows, err = s.metaReadDB.QueryContext(ctx, `
			SELECT project_id, COALESCE(SUM(size_bytes), 0)
			FROM quarantine_samples
			WHERE expires_ns > ?
			GROUP BY project_id
		`, nowNs)
	}
	if err != nil {
		return nil, fmt.Errorf("query quarantine used bytes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	usedByProject := map[string]int64{}
	for rows.Next() {
		var (
			rowProjectID string
			totalBytes   int64
		)
		if scanErr := rows.Scan(&rowProjectID, &totalBytes); scanErr != nil {
			return nil, fmt.Errorf("scan quarantine used bytes: %w", scanErr)
		}
		usedByProject[rowProjectID] = totalBytes
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate quarantine used bytes: %w", err)
	}
	return usedByProject, nil
}

// PruneExpiredQuarantineSamples deletes all expired quarantine samples
// (expires_ns <= now) from meta.db and returns the count of removed rows.
func (s *Store) PruneExpiredQuarantineSamples(ctx context.Context, now time.Time) (int64, error) {
	if s == nil || s.readOnly || s.metaWriteDB == nil {
		return 0, ErrReadOnly
	}
	if now.IsZero() {
		now = s.currentTime()
	} else {
		now = now.UTC()
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := s.metaWriteDB.ExecContext(ctx, `
		DELETE FROM quarantine_samples
		WHERE expires_ns <= ?
	`, now.UnixNano())
	if err != nil {
		return 0, fmt.Errorf("delete expired quarantine samples: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("expired quarantine samples rows affected: %w", err)
	}
	return affected, nil
}
