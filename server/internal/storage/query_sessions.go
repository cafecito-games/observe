// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/model"
)

// QuerySessions returns hourly release-health session rollups and crash-free rates across partitions.
func (s *Store) QuerySessions(ctx context.Context, query model.SessionQuery) ([]model.SessionRollup, error) {
	projectID := s.resolveProjectID(query.Project)
	days, err := s.partitionDaysInRange(query.From, query.To)
	if err != nil {
		return nil, err
	}

	type rollupKey struct {
		projectID   string
		bucketHour  int64
		release     string
		environment string
	}
	merged := make(map[rollupKey]*model.SessionRollup)

	for _, day := range days {
		partErr := s.withReadPartition(day, func(db *sql.DB) error {
			b := sq.Select(`project_id, bucket_hour, release, environment, total, ok, errored, crashed, abnormal`).
				From("session_rollups")

			if projectID != "" {
				b = b.Where("project_id = ?", projectID)
			}
			if !query.From.IsZero() {
				b = b.Where("bucket_hour >= ?", (query.From.UTC().Unix()/3600)*3600)
			}
			if !query.To.IsZero() {
				b = b.Where("bucket_hour <= ?", query.To.UTC().Unix())
			}
			if query.Release != "" {
				b = b.Where("release = ?", query.Release)
			}
			if query.Environment != "" {
				b = b.Where("environment = ?", query.Environment)
			}

			rows, qErr := queryRows(ctx, db, b)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()

			for rows.Next() {
				var (
					proj, rel, env               string
					hour                         int64
					total, ok, errored, cr, abnr int64
				)
				if scanErr := rows.Scan(&proj, &hour, &rel, &env, &total, &ok, &errored, &cr, &abnr); scanErr != nil {
					return scanErr
				}
				key := rollupKey{projectID: proj, bucketHour: hour, release: rel, environment: env}
				entry, exists := merged[key]
				if !exists {
					entry = &model.SessionRollup{
						ProjectID:   proj,
						BucketHour:  time.Unix(hour, 0).UTC(),
						Release:     rel,
						Environment: env,
					}
					merged[key] = entry
				}
				entry.Total += total
				entry.OK += ok
				entry.Errored += errored
				entry.Crashed += cr
				entry.Abnormal += abnr
			}
			return rows.Err()
		})
		if partErr != nil {
			return nil, fmt.Errorf("query sessions in partition %q: %w", day, partErr)
		}
	}

	result := make([]model.SessionRollup, 0, len(merged))
	for _, entry := range merged {
		if entry.Total > 0 {
			entry.CrashFreeRate = float64(entry.Total-entry.Crashed) / float64(entry.Total)
		} else {
			entry.CrashFreeRate = 1.0
		}
		result = append(result, *entry)
	}

	slices.SortFunc(result, func(left, right model.SessionRollup) int {
		if cmp := left.BucketHour.Compare(right.BucketHour); cmp != 0 {
			return cmp
		}
		if left.Release != right.Release {
			return strings.Compare(left.Release, right.Release)
		}
		return strings.Compare(left.Environment, right.Environment)
	})
	return result, nil
}
