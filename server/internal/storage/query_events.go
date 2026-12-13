// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
)

// GetEvent retrieves a full decompressed event record and its attachment metadata by event_id.
func (s *Store) GetEvent(ctx context.Context, eventID string) (*model.EventRecord, error) {
	days, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}

	for _, day := range days {
		var found *model.EventRecord
		partErr := s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
			rows, qErr := queryRows(ctx, handle.db, eventSelect(handle.hasSymbolicationCols).Where("event_id = ?", eventID).Limit(1))
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			if !rows.Next() {
				return rows.Err()
			}
			ev, scanErr := scanEventRecord(rows)
			if scanErr != nil {
				return scanErr
			}
			if closeErr := rows.Close(); closeErr != nil {
				return closeErr
			}
			atts, attErr := loadEventAttachments(ctx, handle.db, ev.EventID)
			if attErr != nil {
				return attErr
			}
			ev.Attachments = atts
			found = &ev
			return nil
		})
		if partErr != nil {
			return nil, fmt.Errorf("get event in partition %q: %w", day, partErr)
		}
		if found != nil {
			return found, nil
		}
	}
	return nil, ErrNotFound
}

// GetAttachment retrieves an attachment's metadata and raw payload bytes.
func (s *Store) GetAttachment(ctx context.Context, eventID, filename string) (*model.AttachmentMeta, []byte, error) {
	days, err := s.listPartitionDays()
	if err != nil {
		return nil, nil, err
	}

	for _, day := range days {
		var meta *model.AttachmentMeta
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			var (
				row  model.AttachmentMeta
				tsNS int64
			)
			scanErr := db.QueryRowContext(ctx, partitiondb.GetAttachment, eventID, filename).Scan(
				&row.ID, &row.EventID, &row.ProjectID, &tsNS, &row.Filename,
				&row.ContentType, &row.AttachmentType, &row.SizeBytes, &row.SHA256, &row.RelPath,
			)
			if errors.Is(scanErr, sql.ErrNoRows) {
				return nil
			}
			if scanErr != nil {
				return scanErr
			}
			row.Timestamp = time.Unix(0, tsNS).UTC()
			meta = &row
			return nil
		})
		if partErr != nil {
			return nil, nil, fmt.Errorf("query attachment in partition %q: %w", day, partErr)
		}
		if meta == nil {
			continue
		}

		if s.archiveMode {
			return meta, nil, fmt.Errorf("attachment payload %q unavailable in standalone archive mode", meta.RelPath)
		}

		baseDir := filepath.Clean(s.cfg.DataDir)
		fullPath := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(meta.RelPath)))
		if !strings.HasPrefix(fullPath, baseDir+string(filepath.Separator)) {
			return nil, nil, fmt.Errorf("invalid attachment path %q", meta.RelPath)
		}

		data, readErr := os.ReadFile(fullPath)
		if readErr != nil {
			if errors.Is(readErr, os.ErrNotExist) {
				return nil, nil, ErrNotFound
			}
			return nil, nil, fmt.Errorf("read attachment %q: %w", meta.RelPath, readErr)
		}
		return meta, data, nil
	}

	return nil, nil, ErrNotFound
}

type resolvedStacktracesPayload struct {
	Exceptions []model.ExceptionInfo `json:"exceptions,omitempty"`
	Threads    []model.ThreadInfo    `json:"threads,omitempty"`
}

func marshalResolvedFrames(exceptions []model.ExceptionInfo, threads []model.ThreadInfo) (string, error) {
	if len(exceptions) == 0 && len(threads) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(resolvedStacktracesPayload{
		Exceptions: exceptions,
		Threads:    threads,
	})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func eventSelect(hasSymbolicationCols bool) sq.SelectBuilder {
	b := sq.Select("event_id, group_id, ts_ns, project_id, level, service, server_id, environment, release, title, exception_type, exception_value, trace_id, tags_json, payload_zstd").
		From("events")
	if hasSymbolicationCols {
		return b.Columns("symbolication_status", "resolved_frames_json")
	}
	return b.Columns("'not_applicable'", "''")
}

func scanEventRecord(rows *sql.Rows) (model.EventRecord, error) {
	var (
		ev                 model.EventRecord
		tsNS               int64
		tagsJSON           string
		payloadZstd        []byte
		symStatus          string
		resolvedFramesJSON string
	)
	if err := rows.Scan(
		&ev.EventID, &ev.GroupID, &tsNS, &ev.ProjectID, &ev.Level,
		&ev.Service, &ev.ServerID, &ev.Environment, &ev.Release,
		&ev.Title, &ev.ExceptionType, &ev.ExceptionValue, &ev.TraceID, &tagsJSON, &payloadZstd,
		&symStatus, &resolvedFramesJSON,
	); err != nil {
		return model.EventRecord{}, err
	}
	ev.Timestamp = time.Unix(0, tsNS).UTC()
	if symStatus != "" {
		ev.SymbolicationStatus = model.SymbolicationStatus(symStatus)
	}
	if resolvedFramesJSON != "" {
		var resolved resolvedStacktracesPayload
		if err := json.Unmarshal([]byte(resolvedFramesJSON), &resolved); err == nil {
			ev.ResolvedExceptions = resolved.Exceptions
			ev.ResolvedThreads = resolved.Threads
		}
	}
	if tagsJSON != "" && tagsJSON != "{}" {
		var tags map[string]string
		if err := json.Unmarshal([]byte(tagsJSON), &tags); err == nil {
			ev.Tags = tags
		}
	}
	if len(payloadZstd) > 0 {
		raw, err := decompressPayload(payloadZstd)
		if err != nil {
			return model.EventRecord{}, fmt.Errorf("decompress event %q payload: %w", ev.EventID, err)
		}
		ev.RawPayload = json.RawMessage(raw)
	}
	return ev, nil
}

const maxAttachmentBatchEventIDs = 500

func loadEventAttachments(ctx context.Context, db *sql.DB, eventID string) ([]model.AttachmentMeta, error) {
	rows, err := db.QueryContext(ctx, partitiondb.EventAttachments, eventID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var attachments []model.AttachmentMeta
	for rows.Next() {
		var (
			att  model.AttachmentMeta
			tsNS int64
		)
		if scanErr := rows.Scan(
			&att.ID, &att.EventID, &att.ProjectID, &tsNS, &att.Filename,
			&att.ContentType, &att.AttachmentType, &att.SizeBytes, &att.SHA256, &att.RelPath,
		); scanErr != nil {
			return nil, scanErr
		}
		att.Timestamp = time.Unix(0, tsNS).UTC()
		attachments = append(attachments, att)
	}
	return attachments, rows.Err()
}

func loadEventAttachmentsBatch(ctx context.Context, db *sql.DB, eventIDs []string) (map[string][]model.AttachmentMeta, error) {
	if len(eventIDs) == 0 {
		return nil, nil
	}
	queries := partitiondb.New(db)
	attachmentsByEventID := make(map[string][]model.AttachmentMeta, len(eventIDs))
	for start := 0; start < len(eventIDs); start += maxAttachmentBatchEventIDs {
		end := min(start+maxAttachmentBatchEventIDs, len(eventIDs))
		rows, err := queries.EventAttachmentsByEventIDs(ctx, eventIDs[start:end])
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			attachmentsByEventID[row.EventID] = append(attachmentsByEventID[row.EventID], model.AttachmentMeta{
				ID:             row.ID,
				EventID:        row.EventID,
				ProjectID:      row.ProjectID,
				Timestamp:      time.Unix(0, row.TsNs).UTC(),
				Filename:       row.Filename,
				ContentType:    row.ContentType,
				AttachmentType: row.AttachmentType,
				SizeBytes:      row.SizeBytes,
				SHA256:         row.Sha256,
				RelPath:        row.RelPath,
			})
		}
	}
	return attachmentsByEventID, nil
}
