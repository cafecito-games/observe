// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
)

// ProjectQueueBudgetConfig bounds how much queued work a single project may
// hold across the ingest pipeline and storage writer queue before its new
// requests are shed. Zero fields default to unlimited (legacy behavior).
type ProjectQueueBudgetConfig struct {
	// MaxQueuedBytes bounds the combined queued bytes a single project may hold
	// across the ingest queue and storage writer queue before its writes are shed.
	MaxQueuedBytes int64 `yaml:"max_queued_bytes"`

	// MaxOutstandingEnvelopes bounds how many accepted envelopes a single
	// project may have queued or awaiting storage persistence at once.
	MaxOutstandingEnvelopes int `yaml:"max_outstanding_envelopes"`
}

// Configured reports whether any per-project queue budget is finite.
func (q ProjectQueueBudgetConfig) Configured() bool {
	return q.MaxQueuedBytes > 0 || q.MaxOutstandingEnvelopes > 0
}

// ProjectStorageQuotaConfig bounds the measurable retained logical bytes
// (SQLite partition rows and attachment payloads) a single project may retain
// locally. Zero max_retained_bytes disables the quota (legacy behavior).
type ProjectStorageQuotaConfig struct {
	// MaxRetainedBytes is the high-water mark at or above which new ingest for
	// this project is shed with HTTP 429 until retained bytes drop below
	// ResumeRetainedBytes.
	MaxRetainedBytes int64 `yaml:"max_retained_bytes"`

	// ResumeRetainedBytes is the low-water mark strictly below which a shedding
	// project resumes accepting ingest. Defaults to 95% of MaxRetainedBytes
	// when MaxRetainedBytes > 0 and ResumeRetainedBytes is omitted.
	ResumeRetainedBytes int64 `yaml:"resume_retained_bytes"`
}

// Configured reports whether a retained storage quota is enabled for the project.
func (s ProjectStorageQuotaConfig) Configured() bool {
	return s.MaxRetainedBytes > 0
}

// EffectiveResumeRetainedBytes returns the configured ResumeRetainedBytes,
// defaulting to 95% of MaxRetainedBytes when MaxRetainedBytes is positive and
// ResumeRetainedBytes is unset.
func (s ProjectStorageQuotaConfig) EffectiveResumeRetainedBytes() int64 {
	if s.MaxRetainedBytes <= 0 {
		return 0
	}
	if s.ResumeRetainedBytes > 0 {
		return min(s.ResumeRetainedBytes, s.MaxRetainedBytes)
	}
	return DefaultResumeDiskBytes(s.MaxRetainedBytes)
}

func (p *ProjectConfig) applyIsolationDefaults() {
	if p.StorageQuota.MaxRetainedBytes > 0 && p.StorageQuota.ResumeRetainedBytes == 0 {
		p.StorageQuota.ResumeRetainedBytes = DefaultResumeDiskBytes(p.StorageQuota.MaxRetainedBytes)
	}
}

// ValidateProjectIsolation validates every project's queue_budget and
// storage_quota settings against both per-project invariants and effective
// global ceilings. It fails closed without activating any partial policy.
func (c *Config) ValidateProjectIsolation() error {
	if c == nil {
		return nil
	}
	var errs []error
	for index, project := range c.Projects {
		errs = append(errs, c.validateProjectIsolation(index, project)...)
	}
	return errors.Join(errs...)
}

func (c *Config) validateProjectIsolation(index int, project ProjectConfig) []error {
	var errs []error
	prefix := fmt.Sprintf("projects[%d] (%s)", index, project.ID)

	globalMaxQueuedBytes := c.Storage.MaxQueuedBytes
	if globalMaxQueuedBytes <= 0 {
		globalMaxQueuedBytes = DefaultMaxQueuedBytes
	}
	globalQueueSize := c.Server.QueueSize
	if globalQueueSize <= 0 {
		globalQueueSize = DefaultQueueSize
	}

	if project.QueueBudget.MaxQueuedBytes < 0 {
		errs = append(errs, fmt.Errorf("%s: queue_budget.max_queued_bytes cannot be negative", prefix))
	} else if project.QueueBudget.MaxQueuedBytes > 0 && project.QueueBudget.MaxQueuedBytes > globalMaxQueuedBytes {
		errs = append(errs, fmt.Errorf(
			"%s: queue_budget.max_queued_bytes (%d) cannot exceed storage.max_queued_bytes (%d)",
			prefix, project.QueueBudget.MaxQueuedBytes, globalMaxQueuedBytes,
		))
	}

	if project.QueueBudget.MaxOutstandingEnvelopes < 0 {
		errs = append(errs, fmt.Errorf("%s: queue_budget.max_outstanding_envelopes cannot be negative", prefix))
	} else if project.QueueBudget.MaxOutstandingEnvelopes > 0 && project.QueueBudget.MaxOutstandingEnvelopes > globalQueueSize {
		errs = append(errs, fmt.Errorf(
			"%s: queue_budget.max_outstanding_envelopes (%d) cannot exceed server.queue_size (%d)",
			prefix, project.QueueBudget.MaxOutstandingEnvelopes, globalQueueSize,
		))
	}

	if project.StorageQuota.MaxRetainedBytes < 0 {
		errs = append(errs, fmt.Errorf("%s: storage_quota.max_retained_bytes cannot be negative", prefix))
	}
	if project.StorageQuota.ResumeRetainedBytes < 0 {
		errs = append(errs, fmt.Errorf("%s: storage_quota.resume_retained_bytes cannot be negative", prefix))
	}
	if project.StorageQuota.MaxRetainedBytes == 0 && project.StorageQuota.ResumeRetainedBytes > 0 {
		errs = append(errs, fmt.Errorf("%s: storage_quota.resume_retained_bytes requires storage_quota.max_retained_bytes to be set", prefix))
	}
	if project.StorageQuota.MaxRetainedBytes > 0 && project.StorageQuota.ResumeRetainedBytes > project.StorageQuota.MaxRetainedBytes {
		errs = append(errs, fmt.Errorf(
			"%s: storage_quota.resume_retained_bytes (%d) cannot exceed storage_quota.max_retained_bytes (%d)",
			prefix, project.StorageQuota.ResumeRetainedBytes, project.StorageQuota.MaxRetainedBytes,
		))
	}
	if project.StorageQuota.MaxRetainedBytes > 0 && c.Storage.MaxDiskBytes > 0 && project.StorageQuota.MaxRetainedBytes > c.Storage.MaxDiskBytes {
		errs = append(errs, fmt.Errorf(
			"%s: storage_quota.max_retained_bytes (%d) cannot exceed storage.max_disk_bytes (%d)",
			prefix, project.StorageQuota.MaxRetainedBytes, c.Storage.MaxDiskBytes,
		))
	}

	return errs
}
