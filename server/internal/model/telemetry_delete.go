// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import "time"

// MetricDeleteFilter identifies ingested metric points (and now-empty series metadata)
// to delete within a single project.
type MetricDeleteFilter struct {
	Project     string
	Name        string
	Environment string
	Release     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// MetricDeleteResult reports the impact of a metric deletion (or dry-run preview).
type MetricDeleteResult struct {
	DryRun                              bool             `json:"dry_run" doc:"Whether this request was evaluated without deleting data."`
	ProjectID                           string           `json:"project_id" doc:"Resolved project identifier scoped by the delete."`
	SeriesMatched                       int              `json:"series_matched" doc:"Number of metric series matching the filter."`
	SeriesPruned                        int              `json:"series_pruned" doc:"Number of matched metric series with no remaining points that were (or would be) removed from metric_series."`
	Buckets10sDeleted                   int64            `json:"buckets_10s_deleted" doc:"Number of 10-second metric buckets removed (or that would be removed)."`
	Buckets1mDeleted                    int64            `json:"buckets_1m_deleted" doc:"Number of 1-minute metric buckets removed (or that would be removed)."`
	PartitionsAffected                  int              `json:"partitions_affected" doc:"Number of daily partitions containing matching data."`
	CoarseBucketsDeleted                map[string]int64 `json:"coarse_buckets_deleted,omitempty" doc:"Number of coarse metric buckets removed per resolution name (or that would be removed)."`
	CoarseBucketsRebuilt                map[string]int64 `json:"coarse_buckets_rebuilt,omitempty" doc:"Number of partially affected coarse metric buckets rebuilt from surviving 1-minute buckets per resolution name (or that would be rebuilt)."`
	CoarseBucketsDestroyedUnrebuildable map[string]int64 `json:"coarse_buckets_destroyed_unrebuildable,omitempty" doc:"Number of partially affected coarse metric buckets deleted outright per resolution name because one or more covered daily partitions were missing or not rolled up."`
	RollupPeriodsAffected               int              `json:"rollup_periods_affected" doc:"Number of coarse rollup period files containing matching data."`
}

// LogDeleteFilter identifies ingested log records to delete within a single project.
type LogDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// LogDeleteResult reports the impact of a log deletion (or dry-run preview).
type LogDeleteResult struct {
	DryRun             bool   `json:"dry_run" doc:"Whether this request was evaluated without deleting data."`
	ProjectID          string `json:"project_id" doc:"Resolved project identifier scoped by the delete."`
	LogsDeleted        int64  `json:"logs_deleted" doc:"Number of log records removed (or that would be removed)."`
	PartitionsAffected int    `json:"partitions_affected" doc:"Number of daily partitions containing matching data."`
}

// EventDeleteFilter identifies ingested error events to delete within a single project.
type EventDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// EventDeleteResult reports the impact of an event deletion (or dry-run preview).
type EventDeleteResult struct {
	DryRun             bool   `json:"dry_run" doc:"Whether this request was evaluated without deleting data."`
	ProjectID          string `json:"project_id" doc:"Resolved project identifier scoped by the delete."`
	EventsDeleted      int64  `json:"events_deleted" doc:"Number of event records removed (or that would be removed)."`
	AttachmentsDeleted int64  `json:"attachments_deleted" doc:"Number of event attachments removed (or that would be removed)."`
	IssueGroupsDeleted int    `json:"issue_groups_deleted" doc:"Number of issue groups left with zero remaining events that were (or would be) removed."`
	IssueGroupsUpdated int    `json:"issue_groups_updated" doc:"Number of issue groups whose metadata was (or would be) recomputed from remaining events."`
	PartitionsAffected int    `json:"partitions_affected" doc:"Number of daily partitions containing matching data."`
}

// TraceDeleteFilter identifies ingested performance transactions to delete within a single project.
type TraceDeleteFilter struct {
	Project     string
	Environment string
	Release     string
	Service     string
	From        time.Time
	To          time.Time
	DryRun      bool
}

// TraceDeleteResult reports the impact of a trace/transaction deletion (or dry-run preview).
type TraceDeleteResult struct {
	DryRun              bool   `json:"dry_run" doc:"Whether this request was evaluated without deleting data."`
	ProjectID           string `json:"project_id" doc:"Resolved project identifier scoped by the delete."`
	TransactionsDeleted int64  `json:"transactions_deleted" doc:"Number of transaction records removed (or that would be removed)."`
	PartitionsAffected  int    `json:"partitions_affected" doc:"Number of daily partitions containing matching data."`
}

// IssueDeleteOptions configures deletion of a single issue group and its events.
type IssueDeleteOptions struct {
	Project string
	DryRun  bool
}

// IssueDeleteResult reports the impact of deleting an issue group and its events (or dry-run preview).
type IssueDeleteResult struct {
	DryRun             bool   `json:"dry_run" doc:"Whether this request was evaluated without deleting data."`
	GroupID            string `json:"group_id" doc:"Deleted (or previewed) issue group identifier."`
	ProjectID          string `json:"project_id" doc:"Project identifier owning the issue group."`
	Deleted            bool   `json:"deleted" doc:"True when the issue group was deleted; false on dry-run previews."`
	EventsDeleted      int64  `json:"events_deleted" doc:"Number of event records removed (or that would be removed)."`
	AttachmentsDeleted int64  `json:"attachments_deleted" doc:"Number of event attachments removed (or that would be removed)."`
	PartitionsAffected int    `json:"partitions_affected" doc:"Number of daily partitions containing matching events."`
}
