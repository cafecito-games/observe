// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package tail implements rotation-safe Linux log file tailing with content
// fingerprinting, newline framing, multiline joining, and format parsing.
package tail

import (
	"context"
	"time"

	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

// Default tailer bounds and intervals. These are re-exported by scout/config
// as the single source of truth for operators and tests.
const (
	// DefaultFingerprintBytes is the default prefix length passed to
	// checkpoint.Identify when WatcherConfig.FingerprintBytes is zero.
	DefaultFingerprintBytes = 1024

	// DefaultMaxLineBytes is the conservative maximum byte length of a single
	// log line (excluding its line terminator). Lines exceeding this cap are
	// dropped, counted, and logged rather than truncated and shipped.
	DefaultMaxLineBytes = 64 * 1024

	// DefaultRescanInterval is how often Watcher rescans configured glob
	// patterns for newly appeared or disappeared files.
	DefaultRescanInterval = 5 * time.Second

	// DefaultPollInterval is how often an active file reader polls for newly
	// appended bytes, truncation, or rotation.
	DefaultPollInterval = 250 * time.Millisecond

	// DefaultMultilineFlushTimeout is how long a buffered multiline record
	// waits without a new line before being emitted.
	DefaultMultilineFlushTimeout = 500 * time.Millisecond

	// DefaultMultilineMaxBytes is the maximum byte length of a joined
	// multiline record. When exceeded, content within the cap is emitted and
	// the remainder is dropped and counted.
	DefaultMultilineMaxBytes = 256 * 1024
)

// Record is one complete, parsed log record produced by a file reader.
type Record struct {
	// Source is the configured log source name.
	Source string
	// Service is the configured service override for this source, if any.
	Service string
	// Path is the filesystem path from which the record was read.
	Path string
	// Identity is the file identity from checkpoint.Identify at the time this
	// record was read.
	Identity checkpoint.Identity
	// Offset is the byte offset immediately after the final newline covered by
	// this record. It never covers an incomplete or partial line.
	Offset int64
	// AnchorHash is the hex-encoded SHA-256 digest of bytes [0, Offset) read
	// from the open file handle, enabling content-verified restart resume when
	// the file grows while observe-scout is stopped.
	AnchorHash string
	// Body is the complete log message body without a trailing newline.
	// It is always non-empty after trimming whitespace.
	Body string
	// Severity is the normalized Observe severity level ("trace", "debug",
	// "info", "warn", "error", or "fatal").
	Severity string
	// Timestamp is the parsed log timestamp when present in structured formats,
	// or the zero time.Time when absent or unparseable.
	Timestamp time.Time
}

// Handler consumes complete log records emitted by a Watcher.
//
// Handlers execute synchronously on the producing file reader goroutine so
// downstream backpressure (such as queue-full retries) pauses reading without
// advancing the file offset or buffering unbounded records in memory. Returning
// a non-nil error stops the producing reader for that file.
type Handler func(ctx context.Context, record Record) error

// SourceConfig configures a single log tailing source.
type SourceConfig struct {
	Name                  string
	Paths                 []string
	Service               string
	Format                string
	DefaultSeverity       string
	MultilineStartPattern string
}

// WatcherConfig configures a Watcher.
type WatcherConfig struct {
	Sources               []SourceConfig
	Store                 checkpoint.Store
	FingerprintBytes      int
	MaxLineBytes          int
	RescanInterval        time.Duration
	PollInterval          time.Duration
	MultilineFlushTimeout time.Duration
	MultilineMaxBytes     int
	WarnFunc              func(string)
}

// Stats is a point-in-time snapshot of Watcher observability counters and
// gauges, consumed by self-observability and tests.
type Stats struct {
	// SourcesMatched maps each configured source name to the number of files
	// matched on the most recent scan.
	SourcesMatched map[string]int
	// ZeroMatchScans maps each configured source name to the cumulative number
	// of scans in which its globs matched zero files.
	ZeroMatchScans map[string]int64
	// UnreadableFiles is the cumulative number of matched files that failed to
	// open due to permissions.
	UnreadableFiles int64
	// CurrentUnreadableFiles is the number of matched files that failed to open
	// due to permissions on the most recent scan.
	CurrentUnreadableFiles int
	// UnreadableFilesBySource maps each configured source name to the number of
	// matched files that failed to open due to permissions on the most recent
	// scan.
	UnreadableFilesBySource map[string]int
	// ReadErrors is the cumulative number of non-permission file errors (such
	// as directories, symlink loops, or I/O failures).
	ReadErrors int64
	// LinesDropped is the cumulative number of lines or multiline remainders
	// dropped for exceeding configured size caps.
	LinesDropped int64
	// ParseFailures is the cumulative number of records whose structured format
	// or severity could not be parsed and fell back to default_severity.
	ParseFailures int64
	// RecordsEmitted is the cumulative number of complete records delivered to
	// the Handler.
	RecordsEmitted int64
}
