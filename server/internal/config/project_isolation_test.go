// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse_ProjectIsolationValidation(t *testing.T) {
	t.Run("omitted preserves legacy unlimited defaults", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
`), func(string) string { return "" })
		require.NoError(t, err)
		project, ok := cfg.FindProject("1")
		require.True(t, ok)
		assert.False(t, project.QueueBudget.Configured())
		assert.False(t, project.StorageQuota.Configured())
		assert.Zero(t, project.QueueBudget.MaxQueuedBytes)
		assert.Zero(t, project.QueueBudget.MaxOutstandingEnvelopes)
		assert.Zero(t, project.StorageQuota.MaxRetainedBytes)
		assert.Zero(t, project.StorageQuota.ResumeRetainedBytes)
		assert.Zero(t, project.StorageQuota.EffectiveResumeRetainedBytes())
	})

	t.Run("valid queue_budget and storage_quota with default 95 percent resume", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
  queue_size: 512
storage:
  max_queued_bytes: 33554432
  max_disk_bytes: 10737418240
projects:
  - id: "1"
    slug: public-web
    public_keys: ["k1"]
    queue_budget:
      max_queued_bytes: 4194304
      max_outstanding_envelopes: 128
    storage_quota:
      max_retained_bytes: 1073741824
  - id: "2"
    slug: trusted-backend
    public_keys: ["k2"]
`), func(string) string { return "" })
		require.NoError(t, err)

		pub, ok := cfg.FindProject("1")
		require.True(t, ok)
		assert.True(t, pub.QueueBudget.Configured())
		assert.True(t, pub.StorageQuota.Configured())
		assert.Equal(t, int64(4194304), pub.QueueBudget.MaxQueuedBytes)
		assert.Equal(t, 128, pub.QueueBudget.MaxOutstandingEnvelopes)
		assert.Equal(t, int64(1073741824), pub.StorageQuota.MaxRetainedBytes)
		assert.Equal(t, DefaultResumeDiskBytes(1073741824), pub.StorageQuota.ResumeRetainedBytes)
		assert.Equal(t, DefaultResumeDiskBytes(1073741824), pub.StorageQuota.EffectiveResumeRetainedBytes())

		trusted, ok := cfg.FindProject("2")
		require.True(t, ok)
		assert.False(t, trusted.QueueBudget.Configured())
		assert.False(t, trusted.StorageQuota.Configured())
	})

	t.Run("explicit resume_retained_bytes preserved including equality with max", func(t *testing.T) {
		cfg, err := Parse([]byte(`
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
    storage_quota:
      max_retained_bytes: 1000000
      resume_retained_bytes: 800000
  - id: "2"
    public_keys: ["k2"]
    storage_quota:
      max_retained_bytes: 1000000
      resume_retained_bytes: 1000000
`), func(string) string { return "" })
		require.NoError(t, err)

		first, _ := cfg.FindProject("1")
		assert.Equal(t, int64(800000), first.StorageQuota.ResumeRetainedBytes)
		second, _ := cfg.FindProject("2")
		assert.Equal(t, int64(1000000), second.StorageQuota.ResumeRetainedBytes)
	})

	t.Run("rejects invalid and conflicting isolation fields fail-closed", func(t *testing.T) {
		cases := []struct {
			name    string
			yaml    string
			wantErr string
		}{
			{
				name: "negative queue_budget.max_queued_bytes",
				yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
    queue_budget:
      max_queued_bytes: -1
`,
				wantErr: "queue_budget.max_queued_bytes cannot be negative",
			},
			{
				name: "negative queue_budget.max_outstanding_envelopes",
				yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
    queue_budget:
      max_outstanding_envelopes: -5
`,
				wantErr: "queue_budget.max_outstanding_envelopes cannot be negative",
			},
			{
				name: "project queue bytes exceeds global storage.max_queued_bytes",
				yaml: `
server:
  query_token: secret
  max_envelope_bytes: 1048576
storage:
  max_queued_bytes: 2097152
projects:
  - id: "1"
    public_keys: ["k1"]
    queue_budget:
      max_queued_bytes: 2097153
`,
				wantErr: "queue_budget.max_queued_bytes (2097153) cannot exceed storage.max_queued_bytes (2097152)",
			},
			{
				name: "project outstanding envelopes exceeds server.queue_size",
				yaml: `
server:
  query_token: secret
  queue_size: 64
projects:
  - id: "1"
    public_keys: ["k1"]
    queue_budget:
      max_outstanding_envelopes: 65
`,
				wantErr: "queue_budget.max_outstanding_envelopes (65) cannot exceed server.queue_size (64)",
			},
			{
				name: "negative storage_quota.max_retained_bytes",
				yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
    storage_quota:
      max_retained_bytes: -10
`,
				wantErr: "storage_quota.max_retained_bytes cannot be negative",
			},
			{
				name: "negative storage_quota.resume_retained_bytes",
				yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
    storage_quota:
      max_retained_bytes: 1000
      resume_retained_bytes: -1
`,
				wantErr: "storage_quota.resume_retained_bytes cannot be negative",
			},
			{
				name: "resume_retained_bytes without max_retained_bytes",
				yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
    storage_quota:
      resume_retained_bytes: 500
`,
				wantErr: "storage_quota.resume_retained_bytes requires storage_quota.max_retained_bytes",
			},
			{
				name: "resume_retained_bytes exceeds max_retained_bytes",
				yaml: `
server:
  query_token: secret
projects:
  - id: "1"
    public_keys: ["k1"]
    storage_quota:
      max_retained_bytes: 1000
      resume_retained_bytes: 1001
`,
				wantErr: "storage_quota.resume_retained_bytes (1001) cannot exceed storage_quota.max_retained_bytes (1000)",
			},
			{
				name: "max_retained_bytes exceeds global storage.max_disk_bytes",
				yaml: `
server:
  query_token: secret
storage:
  max_disk_bytes: 1000000
projects:
  - id: "1"
    public_keys: ["k1"]
    storage_quota:
      max_retained_bytes: 1000001
`,
				wantErr: "storage_quota.max_retained_bytes (1000001) cannot exceed storage.max_disk_bytes (1000000)",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Parse([]byte(tc.yaml), func(string) string { return "" })
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			})
		}
	})

	t.Run("example.yaml parses and validates cleanly with isolation fields", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join("..", "..", "configs", "example.yaml"))
		require.NoError(t, err)
		cfg, err := Parse(raw, func(name string) string { return "test-secret-" + name })
		require.NoError(t, err)
		require.NotEmpty(t, cfg.Projects)
	})
}
