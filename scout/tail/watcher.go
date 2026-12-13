// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tail

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

const maxFreshOnReopenEntries = 4096

type readerKey struct {
	source string
	path   string
}

// Watcher discovers log files matching configured source globs, rescans
// periodically for newly appeared files, runs one reader goroutine per active
// file, and tracks observability counters.
type Watcher struct {
	sources               []compiledSource
	store                 checkpoint.Store
	fingerprintBytes      int
	maxLineBytes          int
	rescanInterval        time.Duration
	pollInterval          time.Duration
	multilineFlushTimeout time.Duration
	multilineMaxBytes     int
	handler               Handler
	warn                  func(string)

	mu                  sync.Mutex
	activeReaders       map[readerKey]struct{}
	freshOnReopen       map[readerKey]uint64
	freshReopenSequence uint64
	wg                  sync.WaitGroup

	statsMu                 sync.RWMutex
	sourcesMatched          map[string]int
	zeroMatchScans          map[string]int64
	currentUnreadableFiles  int
	unreadableFilesBySource map[string]int

	unreadableFiles atomic.Int64
	readErrors      atomic.Int64
	linesDropped    atomic.Int64
	parseFailures   atomic.Int64
	recordsEmitted  atomic.Int64
}

// NewWatcher validates cfg fail-closed and constructs a Watcher that delivers
// complete records to handler.
func NewWatcher(cfg WatcherConfig, handler Handler) (*Watcher, error) {
	if handler == nil {
		return nil, errors.New("tail: handler must not be nil")
	}
	if cfg.FingerprintBytes < 0 {
		return nil, fmt.Errorf("tail: fingerprint_bytes must not be negative, got %d", cfg.FingerprintBytes)
	}
	if cfg.MaxLineBytes < 0 {
		return nil, fmt.Errorf("tail: max_line_bytes must not be negative, got %d", cfg.MaxLineBytes)
	}
	if cfg.RescanInterval < 0 {
		return nil, fmt.Errorf("tail: rescan_interval must not be negative, got %s", cfg.RescanInterval)
	}
	if cfg.PollInterval < 0 {
		return nil, fmt.Errorf("tail: poll_interval must not be negative, got %s", cfg.PollInterval)
	}
	if cfg.MultilineFlushTimeout < 0 {
		return nil, fmt.Errorf("tail: multiline_flush_timeout must not be negative, got %s", cfg.MultilineFlushTimeout)
	}
	if cfg.MultilineMaxBytes < 0 {
		return nil, fmt.Errorf("tail: multiline_max_bytes must not be negative, got %d", cfg.MultilineMaxBytes)
	}

	fingerprintBytes := cfg.FingerprintBytes
	if fingerprintBytes == 0 {
		fingerprintBytes = DefaultFingerprintBytes
	}
	maxLineBytes := cfg.MaxLineBytes
	if maxLineBytes == 0 {
		maxLineBytes = DefaultMaxLineBytes
	}
	rescanInterval := cfg.RescanInterval
	if rescanInterval == 0 {
		rescanInterval = DefaultRescanInterval
	}
	pollInterval := cfg.PollInterval
	if pollInterval == 0 {
		pollInterval = DefaultPollInterval
	}
	multilineFlushTimeout := cfg.MultilineFlushTimeout
	if multilineFlushTimeout == 0 {
		multilineFlushTimeout = DefaultMultilineFlushTimeout
	}
	multilineMaxBytes := cfg.MultilineMaxBytes
	if multilineMaxBytes == 0 {
		multilineMaxBytes = DefaultMultilineMaxBytes
	}

	warnFn := cfg.WarnFunc
	if warnFn == nil {
		warnFn = func(message string) {
			_, _ = fmt.Fprintf(os.Stderr, "warning: tail: %s\n", message)
		}
	}

	compiled := make([]compiledSource, 0, len(cfg.Sources))
	seenSources := make(map[string]struct{}, len(cfg.Sources))
	sourcesMatched := make(map[string]int, len(cfg.Sources))
	zeroMatchScans := make(map[string]int64, len(cfg.Sources))
	unreadableFilesBySource := make(map[string]int, len(cfg.Sources))

	for i, src := range cfg.Sources {
		name := strings.TrimSpace(src.Name)
		if name == "" {
			return nil, fmt.Errorf("tail: sources[%d].name must not be empty", i)
		}
		if _, dup := seenSources[name]; dup {
			return nil, fmt.Errorf("tail: duplicate source name %q", name)
		}
		seenSources[name] = struct{}{}

		if len(src.Paths) == 0 {
			return nil, fmt.Errorf("tail: sources[%d].paths (%s) must not be empty", i, name)
		}
		paths := make([]string, 0, len(src.Paths))
		for j, pattern := range src.Paths {
			trimmed := strings.TrimSpace(pattern)
			if trimmed == "" {
				return nil, fmt.Errorf("tail: sources[%d].paths[%d] (%s) must not be empty", i, j, name)
			}
			if _, err := filepath.Match(trimmed, ""); err != nil {
				return nil, fmt.Errorf("tail: sources[%d].paths[%d] (%s) invalid glob %q: %w", i, j, name, pattern, err)
			}
			paths = append(paths, trimmed)
		}

		format := strings.TrimSpace(src.Format)
		if format == "" {
			format = formatPlain
		}
		if !isValidFormat(format) {
			return nil, fmt.Errorf("tail: sources[%d].format (%s) must be one of plain, json, logfmt, got %q", i, name, src.Format)
		}

		defaultSeverity := strings.TrimSpace(src.DefaultSeverity)
		if defaultSeverity == "" {
			defaultSeverity = "info"
		}
		if !isCanonicalSeverity(defaultSeverity) {
			return nil, fmt.Errorf("tail: sources[%d].default_severity (%s) must be one of trace, debug, info, warn, error, fatal, got %q", i, name, src.DefaultSeverity)
		}

		var startPattern *regexp.Regexp
		if src.MultilineStartPattern != "" {
			re, err := regexp.Compile(src.MultilineStartPattern)
			if err != nil {
				return nil, fmt.Errorf("tail: sources[%d].multiline_start_pattern (%s) is invalid: %w", i, name, err)
			}
			startPattern = re
		}

		compiled = append(compiled, compiledSource{
			name:            name,
			paths:           paths,
			service:         strings.TrimSpace(src.Service),
			format:          format,
			defaultSeverity: defaultSeverity,
			startPattern:    startPattern,
		})
		sourcesMatched[name] = 0
		zeroMatchScans[name] = 0
		unreadableFilesBySource[name] = 0
	}

	return &Watcher{
		sources:                 compiled,
		store:                   cfg.Store,
		fingerprintBytes:        fingerprintBytes,
		maxLineBytes:            maxLineBytes,
		rescanInterval:          rescanInterval,
		pollInterval:            pollInterval,
		multilineFlushTimeout:   multilineFlushTimeout,
		multilineMaxBytes:       multilineMaxBytes,
		handler:                 handler,
		warn:                    warnFn,
		activeReaders:           make(map[readerKey]struct{}),
		freshOnReopen:           make(map[readerKey]uint64),
		sourcesMatched:          sourcesMatched,
		zeroMatchScans:          zeroMatchScans,
		unreadableFilesBySource: unreadableFilesBySource,
	}, nil
}

// Run starts scanning and tailing configured sources until ctx is canceled.
// It waits for all spawned file reader goroutines to exit cleanly before
// returning.
func (w *Watcher) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		w.wg.Wait()
	}()

	w.scan(runCtx)

	ticker := time.NewTicker(w.rescanInterval)
	defer ticker.Stop()

	for {
		select {
		case <-runCtx.Done():
			return nil
		case <-ticker.C:
			w.scan(runCtx)
		}
	}
}

func (w *Watcher) scan(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}

	scanUnreadable := 0
	matchedBySource := make(map[string]int, len(w.sources))
	unreadableBySource := make(map[string]int, len(w.sources))
	zeroSources := make([]string, 0)

	for _, source := range w.sources {
		unreadableBySource[source.name] = 0
		matchedPaths := make(map[string]struct{})
		for _, pattern := range source.paths {
			matches, err := filepath.Glob(pattern)
			if err != nil {
				w.incReadErrors()
				w.warn(fmt.Sprintf("source %q glob %q failed: %v", source.name, pattern, err))
				continue
			}
			for _, match := range matches {
				matchedPaths[filepath.Clean(match)] = struct{}{}
			}
		}

		matchedBySource[source.name] = len(matchedPaths)
		if len(matchedPaths) == 0 {
			zeroSources = append(zeroSources, source.name)
			w.warn(fmt.Sprintf("source %q matched zero files for patterns %v", source.name, source.paths))
			continue
		}

		sortedPaths := make([]string, 0, len(matchedPaths))
		for path := range matchedPaths {
			sortedPaths = append(sortedPaths, path)
		}
		slices.Sort(sortedPaths)

		for _, path := range sortedPaths {
			if ctx.Err() != nil {
				return
			}
			key := readerKey{source: source.name, path: path}
			if w.hasActiveReader(key) {
				continue
			}

			_, ok, err := checkpoint.Identify(path, w.fingerprintBytes)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if errors.Is(err, os.ErrPermission) {
					scanUnreadable++
					unreadableBySource[source.name]++
					w.incUnreadableFiles()
					w.warn(fmt.Sprintf("source %q unreadable file %q: %v", source.name, path, err))
				} else {
					w.incReadErrors()
					w.warn(fmt.Sprintf("source %q skipping invalid path %q: %v", source.name, path, err))
				}
				continue
			}
			if !ok {
				// File is shorter than fingerprint_bytes; wait until next scan.
				continue
			}

			if openErr := w.startReader(ctx, source, path); errors.Is(openErr, os.ErrPermission) {
				scanUnreadable++
				unreadableBySource[source.name]++
			}
		}
	}

	w.statsMu.Lock()
	maps.Copy(w.sourcesMatched, matchedBySource)
	maps.Copy(w.unreadableFilesBySource, unreadableBySource)
	for _, name := range zeroSources {
		w.zeroMatchScans[name]++
	}
	w.currentUnreadableFiles = scanUnreadable
	w.statsMu.Unlock()
}

func (w *Watcher) hasActiveReader(key readerKey) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, exists := w.activeReaders[key]
	return exists
}

func (w *Watcher) startReader(ctx context.Context, source compiledSource, path string) error {
	key := readerKey{source: source.name, path: path}

	w.mu.Lock()
	if _, exists := w.activeReaders[key]; exists {
		w.mu.Unlock()
		return nil
	}
	_, startFresh := w.freshOnReopen[key]
	reader, err := newFileReader(source, path, w, !startFresh)
	if err != nil {
		w.mu.Unlock()
		if errors.Is(err, os.ErrPermission) {
			w.incUnreadableFiles()
			w.warn(fmt.Sprintf("source %q unreadable file %q: %v", source.name, path, err))
		} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errFileTooShort) {
			w.incReadErrors()
			w.warn(fmt.Sprintf("source %q failed to open %q: %v", source.name, path, err))
		}
		return err
	}

	delete(w.freshOnReopen, key)
	w.activeReaders[key] = struct{}{}
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		resetOnReopen := false
		defer func() {
			w.mu.Lock()
			delete(w.activeReaders, key)
			if resetOnReopen {
				w.markFreshOnReopenLocked(key)
			}
			w.mu.Unlock()
			w.wg.Done()
		}()
		resetOnReopen = reader.run(ctx)
	}()
	return nil
}

func (w *Watcher) markFreshOnReopenLocked(key readerKey) {
	if w.store == nil {
		return
	}
	w.freshReopenSequence++
	w.freshOnReopen[key] = w.freshReopenSequence
	if len(w.freshOnReopen) <= maxFreshOnReopenEntries {
		return
	}
	var (
		oldestKey      readerKey
		oldestSequence uint64
		hasOldest      bool
	)
	for candidateKey, sequence := range w.freshOnReopen {
		if !hasOldest || sequence < oldestSequence {
			oldestKey = candidateKey
			oldestSequence = sequence
			hasOldest = true
		}
	}
	if hasOldest {
		delete(w.freshOnReopen, oldestKey)
	}
}

// Stats returns a point-in-time snapshot of Watcher observability counters.
func (w *Watcher) Stats() Stats {
	w.statsMu.RLock()
	matchedCopy := maps.Clone(w.sourcesMatched)
	zeroCopy := maps.Clone(w.zeroMatchScans)
	currentUnreadable := w.currentUnreadableFiles
	unreadableBySourceCopy := maps.Clone(w.unreadableFilesBySource)
	w.statsMu.RUnlock()

	return Stats{
		SourcesMatched:          matchedCopy,
		ZeroMatchScans:          zeroCopy,
		UnreadableFiles:         w.unreadableFiles.Load(),
		CurrentUnreadableFiles:  currentUnreadable,
		UnreadableFilesBySource: unreadableBySourceCopy,
		ReadErrors:              w.readErrors.Load(),
		LinesDropped:            w.linesDropped.Load(),
		ParseFailures:           w.parseFailures.Load(),
		RecordsEmitted:          w.recordsEmitted.Load(),
	}
}

// SourceScanResult holds the result of a one-shot local scan of configured
// log sources.
type SourceScanResult struct {
	SourcesMatched          map[string]int
	UnreadableFilesBySource map[string]int
}

// InspectSources evaluates the glob patterns and file readability of sources
// once without starting any background reader goroutines.
func InspectSources(sources []SourceConfig, fingerprintBytes int) SourceScanResult {
	if fingerprintBytes <= 0 {
		fingerprintBytes = DefaultFingerprintBytes
	}
	matchedBySource := make(map[string]int, len(sources))
	unreadableBySource := make(map[string]int, len(sources))

	for _, source := range sources {
		name := strings.TrimSpace(source.Name)
		if name == "" {
			continue
		}
		matchedPaths := make(map[string]struct{})
		for _, pattern := range source.Paths {
			matches, err := filepath.Glob(strings.TrimSpace(pattern))
			if err != nil {
				continue
			}
			for _, match := range matches {
				matchedPaths[filepath.Clean(match)] = struct{}{}
			}
		}

		matchedBySource[name] = len(matchedPaths)
		unreadable := 0
		for path := range matchedPaths {
			if _, _, err := checkpoint.Identify(path, fingerprintBytes); errors.Is(err, os.ErrPermission) {
				unreadable++
			}
		}
		unreadableBySource[name] = unreadable
	}

	return SourceScanResult{
		SourcesMatched:          matchedBySource,
		UnreadableFilesBySource: unreadableBySource,
	}
}

func (w *Watcher) incUnreadableFiles() {
	w.unreadableFiles.Add(1)
}

func (w *Watcher) incReadErrors() {
	w.readErrors.Add(1)
}

func (w *Watcher) addLinesDropped(n int64) {
	w.linesDropped.Add(n)
}

func (w *Watcher) incParseFailures() {
	w.parseFailures.Add(1)
}

func (w *Watcher) incRecordsEmitted() {
	w.recordsEmitted.Add(1)
}
