// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
)

// Stats returns Observe self-observability counters, queue depth, series count, and disk usage.
func (s *Store) Stats(ctx context.Context) (*model.ServerStats, error) {
	s.seriesMu.RLock()
	seriesCount := s.totalSeriesCnt
	s.seriesMu.RUnlock()

	s.discardMu.Lock()
	sdkDiscardedEvents := s.sdkDiscardedEvents.Load()
	var sdkDiscards []model.SDKDiscardCount
	if len(s.sdkDiscards) > 0 {
		sdkDiscards = make([]model.SDKDiscardCount, 0, len(s.sdkDiscards))
		for key, quantity := range s.sdkDiscards {
			sdkDiscards = append(sdkDiscards, model.SDKDiscardCount{
				ProjectID: key.projectID,
				Reason:    key.reason,
				Category:  key.category,
				Quantity:  quantity,
			})
		}
	}
	s.discardMu.Unlock()
	slices.SortFunc(sdkDiscards, func(a, b model.SDKDiscardCount) int {
		if cmp := strings.Compare(a.ProjectID, b.ProjectID); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.Reason, b.Reason); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Category, b.Category)
	})

	stats := &model.ServerStats{
		UptimeSeconds:      int64(time.Since(s.startedAt).Seconds()),
		EnvelopesAccepted:  s.envelopesAccepted.Load(),
		EnvelopesRejected:  s.envelopesRejected.Load(),
		MetricsIngested:    s.metricsIngested.Load(),
		LogsIngested:       s.logsIngested.Load(),
		EventsIngested:     s.eventsIngested.Load(),
		AttachmentsStored:  s.attachmentsStored.Load(),
		FeedbackIngested:   s.feedbackIngested.Load(),
		TransactionsStored: s.transactionsStored.Load(),
		SessionsIngested:   s.sessionsIngested.Load(),
		SDKDiscardedEvents: sdkDiscardedEvents,
		SDKDiscards:        sdkDiscards,
		UnknownItems:       s.unknownItems.Load(),
		DroppedOnBackpress: s.droppedOnBackpress.Load(),
		QueueDepth:         len(s.ingestCh),
		IngestQueuedBytes:  s.ingestGate.queuedBytes(),
		SeriesCount:        seriesCount,
		Partitions:         []model.PartitionInfo{},
	}

	if s.archiveMode {
		totalBytes, partitions, err := s.measureDiskUsage(true, nil)
		if err != nil {
			return nil, err
		}
		stats.TotalDiskBytes = totalBytes
		stats.Partitions = partitions
		return stats, nil
	}

	manifest := s.loadArchiveManifest(ctx)
	totalBytes, partitions, err := s.measureDiskUsage(true, manifest)
	if err != nil {
		return nil, err
	}
	stats.TotalDiskBytes = totalBytes
	stats.Partitions = partitions
	return stats, nil
}

// DiskUsageBytes returns the total bytes currently occupied by the store's
// metadata database, daily partitions (including active write-ahead logs),
// coarse rollup partitions, and attachments directory, using the same
// accounting as Stats.TotalDiskBytes.
func (s *Store) DiskUsageBytes() (int64, error) {
	totalBytes, _, err := s.measureDiskUsage(false, nil)
	return totalBytes, err
}

func (s *Store) measureDiskUsage(includePartitions bool, manifest map[string]manifestStatus) (int64, []model.PartitionInfo, error) {
	if s.archiveMode {
		var sizeBytes int64
		if info, err := os.Stat(s.archivePath); err == nil {
			sizeBytes = info.Size()
		}
		if !includePartitions {
			return sizeBytes, nil, nil
		}
		return sizeBytes, []model.PartitionInfo{{
			Day:       s.archiveDay,
			Path:      s.archivePath,
			SizeBytes: sizeBytes,
			Sealed:    true,
			Archived:  true,
		}}, nil
	}

	days, err := s.listPartitionDays()
	if err != nil {
		return 0, nil, err
	}

	var totalBytes int64
	metaPath := filepath.Join(s.cfg.DataDir, "meta.db")
	if info, statErr := os.Stat(metaPath); statErr == nil {
		totalBytes += info.Size()
	}
	if info, statErr := os.Stat(metaPath + "-wal"); statErr == nil {
		totalBytes += info.Size()
	}
	totalBytes += dirSizeBytes(filepath.Join(s.cfg.DataDir, "attachments"))
	totalBytes += dirSizeBytes(filepath.Join(s.cfg.DataDir, "rollups"))

	var partitions []model.PartitionInfo
	if includePartitions {
		partitions = make([]model.PartitionInfo, 0, len(days))
	}
	for _, day := range days {
		partPath := s.partitionPath(day)
		var size int64
		if info, statErr := os.Stat(partPath); statErr == nil {
			size += info.Size()
		}
		if info, statErr := os.Stat(partPath + "-wal"); statErr == nil {
			size += info.Size()
		}
		totalBytes += size

		if includePartitions {
			entry := manifest[day]
			partitions = append(partitions, model.PartitionInfo{
				Day:       day,
				Path:      partPath,
				SizeBytes: size,
				Sealed:    entry.sealed,
				Archived:  entry.archived,
			})
		}
	}
	return totalBytes, partitions, nil
}

type manifestStatus struct {
	sealed              bool
	archived            bool
	partitionUploaded   bool
	attachmentsUploaded bool
}

func (s *Store) loadArchiveManifest(ctx context.Context) map[string]manifestStatus {
	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return make(map[string]manifestStatus)
	}
	return manifest
}

func (s *Store) loadArchiveManifestStrict(ctx context.Context) (map[string]manifestStatus, error) {
	if s.metaReadDB == nil {
		return nil, errMetaReadDBUnavailable
	}
	rows, err := metadb.New(s.metaReadDB).LoadArchiveManifest(ctx)
	if err != nil {
		return nil, fmt.Errorf("load archive_manifest: %w", err)
	}
	result := make(map[string]manifestStatus, len(rows))
	for _, row := range rows {
		result[row.Day] = manifestStatus{
			sealed:              row.SealedAt > 0,
			archived:            row.PartitionUploaded != 0,
			partitionUploaded:   row.PartitionUploaded != 0,
			attachmentsUploaded: row.AttachmentsUploaded != 0,
		}
	}
	return result, nil
}

type rollupManifestKey struct {
	resolutionName string
	periodKey      string
}

type rollupManifestStatus struct {
	sealed   bool
	uploaded bool
}

func (s *Store) loadRollupManifest(ctx context.Context) map[rollupManifestKey]rollupManifestStatus {
	result := make(map[rollupManifestKey]rollupManifestStatus)
	if s.metaReadDB == nil {
		return result
	}
	rows, err := metadb.New(s.metaReadDB).LoadRollupManifest(ctx)
	if err != nil {
		return result
	}
	for _, row := range rows {
		result[rollupManifestKey{
			resolutionName: row.ResolutionName,
			periodKey:      row.PeriodKey,
		}] = rollupManifestStatus{
			sealed:   row.SealedAt > 0,
			uploaded: row.UploadedAt > 0,
		}
	}
	return result
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
