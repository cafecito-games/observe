// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/model"
)

const defaultTransactionLimit = 100

// QueryTransactions searches performance transactions across partitions.
func (s *Store) QueryTransactions(ctx context.Context, query model.TransactionQuery) ([]model.TransactionRecord, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = defaultTransactionLimit
	}
	projectID := s.resolveProjectID(query.Project)
	days, err := s.partitionDaysInRange(query.From, query.To)
	if err != nil {
		return nil, err
	}

	results := []model.TransactionRecord{}
	for _, day := range days {
		if len(results) >= limit {
			break
		}
		remaining := limit - len(results)
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			b := sq.Select(`event_id, trace_id, span_id, ts_ns, project_id, name, op, status, duration_ms,
				       service, server_id, environment, release, span_count, tags_json, payload_zstd`).From("transactions")

			if projectID != "" {
				b = b.Where("project_id = ?", projectID)
			}
			if !query.From.IsZero() {
				b = b.Where("ts_ns >= ?", query.From.UTC().UnixNano())
			}
			if !query.To.IsZero() {
				b = b.Where("ts_ns <= ?", query.To.UTC().UnixNano())
			}
			if query.Op != "" {
				b = b.Where("op = ?", query.Op)
			}
			if query.Name != "" {
				b = b.Where("INSTR(LOWER(name), LOWER(?)) > 0", query.Name)
			}
			if query.Service != "" {
				b = b.Where("service = ?", query.Service)
			}
			if query.ServerID != "" {
				b = b.Where("server_id = ?", query.ServerID)
			}
			if query.MinDurationMs > 0 {
				b = b.Where("duration_ms >= ?", query.MinDurationMs)
			}

			rows, qErr := queryRows(ctx, db, b.OrderBy("ts_ns DESC").Suffix("LIMIT ?", remaining))
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				rec, scanErr := scanTransactionRecord(rows)
				if scanErr != nil {
					return scanErr
				}
				results = append(results, rec)
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query transactions in partition %q: %w", day, partErr)
		}
	}
	return results, nil
}

func scanTransactionRecord(rows *sql.Rows) (model.TransactionRecord, error) {
	var (
		rec         model.TransactionRecord
		tsNS        int64
		tagsJSON    string
		payloadZstd []byte
	)
	if err := rows.Scan(
		&rec.EventID, &rec.TraceID, &rec.SpanID, &tsNS, &rec.ProjectID,
		&rec.Name, &rec.Op, &rec.Status, &rec.DurationMs,
		&rec.Service, &rec.ServerID, &rec.Environment, &rec.Release,
		&rec.SpanCount, &tagsJSON, &payloadZstd,
	); err != nil {
		return model.TransactionRecord{}, err
	}
	rec.Timestamp = time.Unix(0, tsNS).UTC()
	if tagsJSON != "" && tagsJSON != "{}" {
		var tags map[string]string
		if err := json.Unmarshal([]byte(tagsJSON), &tags); err == nil {
			rec.Tags = tags
		}
	}
	if len(payloadZstd) > 0 {
		raw, err := decompressPayload(payloadZstd)
		if err != nil {
			return model.TransactionRecord{}, fmt.Errorf("decompress transaction %q payload: %w", rec.EventID, err)
		}
		rec.RawPayload = json.RawMessage(raw)
	}
	return rec, nil
}
