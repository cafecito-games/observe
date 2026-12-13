// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tail

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"regexp"
	"time"

	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

const readChunkSize = 32 * 1024

var errFileTooShort = errors.New("tail: file shorter than fingerprint window")

type compiledSource struct {
	name            string
	paths           []string
	service         string
	format          string
	defaultSeverity string
	startPattern    *regexp.Regexp
}

type fileReader struct {
	source                compiledSource
	path                  string
	store                 checkpoint.Store
	fingerprintBytes      int
	maxLineBytes          int
	pollInterval          time.Duration
	multilineFlushTimeout time.Duration
	handler               Handler
	warn                  func(string)

	onLineDropped  func(n int64)
	onParseFailure func()
	onRecordEmit   func()
	onUnreadable   func()
	onReadError    func()

	file               *os.File
	identity           checkpoint.Identity
	readOffset         int64
	prefixHasher       hash.Hash
	partial            []byte
	partialStartOffset int64
	dropping           bool
	readBuf            []byte

	multiline       *multilineAssembler
	lastMultilineAt time.Time
}

func newFileReader(
	source compiledSource,
	path string,
	watcher *Watcher,
	resumeFromStore bool,
) (*fileReader, error) {
	chunkSize := max(min(readChunkSize, watcher.maxLineBytes), 256)

	reader := &fileReader{
		source:                source,
		path:                  path,
		store:                 watcher.store,
		fingerprintBytes:      watcher.fingerprintBytes,
		maxLineBytes:          watcher.maxLineBytes,
		pollInterval:          watcher.pollInterval,
		multilineFlushTimeout: watcher.multilineFlushTimeout,
		handler:               watcher.handler,
		warn:                  watcher.warn,
		onLineDropped:         watcher.addLinesDropped,
		onParseFailure:        watcher.incParseFailures,
		onRecordEmit:          watcher.incRecordsEmitted,
		onUnreadable:          watcher.incUnreadableFiles,
		onReadError:           watcher.incReadErrors,
		readBuf:               make([]byte, chunkSize),
		multiline:             newMultilineAssembler(source.startPattern, watcher.multilineMaxBytes),
	}

	if err := reader.openHandle(resumeFromStore); err != nil {
		return nil, err
	}
	return reader, nil
}

func identifyOpenFile(file *os.File, fingerprintBytes int) (checkpoint.Identity, bool, error) {
	info, err := file.Stat()
	if err != nil {
		return checkpoint.Identity{}, false, err
	}
	if !info.Mode().IsRegular() {
		return checkpoint.Identity{}, false, fmt.Errorf("tail: %q is not a regular file", file.Name())
	}

	size := info.Size()
	if size < int64(fingerprintBytes) {
		return checkpoint.Identity{}, false, nil
	}

	hasher := sha256.New()
	copied, err := io.CopyN(hasher, file, int64(fingerprintBytes))
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return checkpoint.Identity{}, false, nil
		}
		return checkpoint.Identity{}, false, err
	}
	if copied < int64(fingerprintBytes) {
		return checkpoint.Identity{}, false, nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return checkpoint.Identity{}, false, err
	}

	return checkpoint.Identity{
		Fingerprint: hex.EncodeToString(hasher.Sum(nil)),
		Size:        size,
	}, true, nil
}

func (r *fileReader) openHandle(resumeFromStore bool) error {
	file, err := os.Open(r.path)
	if err != nil {
		return err
	}

	id, ok, idErr := identifyOpenFile(file, r.fingerprintBytes)
	if idErr != nil {
		_ = file.Close()
		return idErr
	}
	if !ok {
		_ = file.Close()
		return errFileTooShort
	}

	startOffset := int64(0)
	if resumeFromStore && r.store != nil {
		var (
			stored int64
			found  bool
		)
		if openFileStore, ok := r.store.(interface {
			OffsetForOpenFile(file *os.File, id checkpoint.Identity) (int64, bool)
		}); ok {
			stored, found = openFileStore.OffsetForOpenFile(file, id)
		} else if verifiedStore, ok := r.store.(interface {
			OffsetForFile(path string, id checkpoint.Identity) (int64, bool)
		}); ok {
			stored, found = verifiedStore.OffsetForFile(r.path, id)
		} else {
			stored, found = r.store.Offset(id)
		}
		if found {
			if id.Truncated(stored) {
				r.warn(fmt.Sprintf("source %q file %q truncated (stored offset %d > size %d); resetting to 0", r.source.name, r.path, stored, id.Size))
				startOffset = 0
			} else if stored > 0 {
				startOffset = stored
			}
		}
	}

	prefixHasher := sha256.New()
	if startOffset > 0 {
		copied, copyErr := io.CopyN(prefixHasher, file, startOffset)
		if copyErr != nil || copied != startOffset {
			_ = file.Close()
			if copyErr != nil {
				return copyErr
			}
			return io.ErrUnexpectedEOF
		}
	}

	r.file = file
	r.identity = id
	r.readOffset = startOffset
	r.prefixHasher = prefixHasher
	r.partial = r.partial[:0]
	r.partialStartOffset = startOffset
	r.dropping = false
	r.multiline.Reset()
	r.lastMultilineAt = time.Time{}
	return nil
}

func (r *fileReader) closeHandle() {
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

func (r *fileReader) run(ctx context.Context) (resetOnReopen bool) {
	defer r.closeHandle()

	// Perform an immediate initial read before waiting on pollInterval.
	if err := r.drainCurrentHandle(ctx); err != nil {
		return false
	}

	pollTicker := time.NewTicker(r.pollInterval)
	defer pollTicker.Stop()

	var flushTimer *time.Timer
	var flushCh <-chan time.Time
	resetFlushTimer := func() {
		if flushTimer != nil {
			if !flushTimer.Stop() {
				select {
				case <-flushTimer.C:
				default:
				}
			}
			flushCh = nil
		}
		if r.multiline.HasPending() {
			wait := max(r.multilineFlushTimeout-time.Since(r.lastMultilineAt), 0)
			if flushTimer == nil {
				flushTimer = time.NewTimer(wait)
			} else {
				flushTimer.Reset(wait)
			}
			flushCh = flushTimer.C
		}
	}
	defer func() {
		if flushTimer != nil {
			flushTimer.Stop()
		}
	}()

	resetFlushTimer()

	for {
		select {
		case <-ctx.Done():
			return false
		case <-flushCh:
			flushCh = nil
			if event := r.multiline.Flush(); event != nil {
				if err := r.emitEvent(ctx, event); err != nil {
					return false
				}
			}
		case <-pollTicker.C:
			done, reset, err := r.poll(ctx)
			if err != nil || done {
				return reset
			}
			resetFlushTimer()
		}
	}
}

// poll checks path identity via checkpoint.Identify to detect rotation,
// truncation, deletion, or growth, then reads any new complete lines.
// resetOnReopen reports whether the next reader opened for r.path should start
// at offset 0 instead of consulting the checkpoint store (for example after a
// live rotation or truncation).
func (r *fileReader) poll(ctx context.Context) (done bool, resetOnReopen bool, err error) {
	pathID, ok, idErr := checkpoint.Identify(r.path, r.fingerprintBytes)
	if idErr != nil {
		notExist := errors.Is(idErr, os.ErrNotExist)
		// Drain the already-open handle before exiting so no trailing lines
		// written before deletion or replacement are lost.
		if drainErr := r.drainAndFlushEOF(ctx); drainErr != nil {
			return true, notExist, drainErr
		}
		if notExist {
			return true, true, nil
		}
		if errors.Is(idErr, os.ErrPermission) {
			r.onUnreadable()
		} else {
			r.onReadError()
		}
		r.warn(fmt.Sprintf("source %q file %q unavailable: %v", r.source.name, r.path, idErr))
		return true, false, nil
	}

	handleInfo, handleStatErr := r.file.Stat()
	handleTruncated := handleStatErr == nil && handleInfo.Size() < r.readOffset

	if !ok {
		// Path is currently shorter than fingerprintBytes. Distinguish in-place
		// truncation of our open handle from rotation to a brand-new small file.
		if handleTruncated {
			if flushErr := r.flushPendingMultiline(ctx); flushErr != nil {
				return true, true, flushErr
			}
			r.warn(fmt.Sprintf("source %q file %q truncated (offset %d > size %d); resetting to 0", r.source.name, r.path, r.readOffset, handleInfo.Size()))
			return true, true, nil
		}
		if drainErr := r.drainAndFlushEOF(ctx); drainErr != nil {
			return true, true, drainErr
		}
		return true, true, nil
	}

	// Detect rotation when the content fingerprint changes, when the open file
	// descriptor is no longer the file currently at r.path (which also catches
	// same-prefix, same-size replacements), or when pathID's size cannot belong
	// to our open handle.
	pathInfo, pathStatErr := os.Stat(r.path)
	detachedHandle := handleStatErr == nil && pathStatErr == nil && !os.SameFile(handleInfo, pathInfo)
	samePrefixRotated := pathID.Fingerprint == r.identity.Fingerprint &&
		handleStatErr == nil &&
		!handleTruncated &&
		(detachedHandle || pathID.Size > handleInfo.Size() || pathID.Truncated(r.readOffset))

	if pathID.Fingerprint != r.identity.Fingerprint || samePrefixRotated {
		if handleTruncated {
			if flushErr := r.flushPendingMultiline(ctx); flushErr != nil {
				return true, true, flushErr
			}
			r.warn(fmt.Sprintf("source %q file %q truncated (offset %d > size %d); resetting to 0", r.source.name, r.path, r.readOffset, handleInfo.Size()))
		} else {
			// Rotation: always drain the old handle to EOF before switching.
			if drainErr := r.drainAndFlushEOF(ctx); drainErr != nil {
				return true, true, drainErr
			}
		}

		r.closeHandle()
		if openErr := r.openHandle(false); openErr != nil {
			if errors.Is(openErr, os.ErrNotExist) || errors.Is(openErr, errFileTooShort) {
				return true, true, nil
			}
			if errors.Is(openErr, os.ErrPermission) {
				r.onUnreadable()
			} else {
				r.onReadError()
			}
			r.warn(fmt.Sprintf("source %q failed to open rotated file %q: %v", r.source.name, r.path, openErr))
			return true, true, openErr
		}
		if drainErr := r.drainCurrentHandle(ctx); drainErr != nil {
			return true, false, drainErr
		}
		return false, false, nil
	}

	// Same fingerprint, and file shrunk below our read offset: in-place truncation.
	if pathID.Truncated(r.readOffset) || handleTruncated {
		if flushErr := r.flushPendingMultiline(ctx); flushErr != nil {
			return true, true, flushErr
		}
		truncatedSize := pathID.Size
		if handleTruncated && handleInfo.Size() < truncatedSize {
			truncatedSize = handleInfo.Size()
		}
		r.warn(fmt.Sprintf("source %q file %q truncated (offset %d > size %d); resetting to 0", r.source.name, r.path, r.readOffset, truncatedSize))
		if _, seekErr := r.file.Seek(0, io.SeekStart); seekErr != nil {
			r.onReadError()
			r.warn(fmt.Sprintf("source %q failed to seek truncated file %q to 0: %v", r.source.name, r.path, seekErr))
			return true, true, seekErr
		}
		r.identity = checkpoint.Identity{
			Fingerprint: pathID.Fingerprint,
			Size:        truncatedSize,
		}
		r.readOffset = 0
		r.prefixHasher.Reset()
		r.partial = r.partial[:0]
		r.partialStartOffset = 0
		r.dropping = false
		r.multiline.Reset()
		r.lastMultilineAt = time.Time{}

		if drainErr := r.drainCurrentHandle(ctx); drainErr != nil {
			return true, false, drainErr
		}
		return false, false, nil
	}

	// Same file, unchanged or appended. Update identity size before reading.
	r.identity = pathID
	if drainErr := r.drainCurrentHandle(ctx); drainErr != nil {
		return true, false, drainErr
	}
	return false, false, nil
}

func (r *fileReader) flushPendingMultiline(ctx context.Context) error {
	if event := r.multiline.Flush(); event != nil {
		return r.emitEvent(ctx, event)
	}
	return nil
}

// drainAndFlushEOF reads all remaining complete lines from the open handle,
// then flushes any buffered complete multiline record. Partial lines without
// a trailing newline are never emitted.
func (r *fileReader) drainAndFlushEOF(ctx context.Context) error {
	if r.file == nil {
		return nil
	}
	if info, err := r.file.Stat(); err == nil && info.Size() > r.identity.Size {
		r.identity.Size = info.Size()
	}
	if err := r.drainCurrentHandle(ctx); err != nil {
		return err
	}
	if event := r.multiline.Flush(); event != nil {
		if err := r.emitEvent(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

// drainCurrentHandle reads available bytes from r.file in bounded chunks until
// EOF, emitting only complete newline-terminated lines.
func (r *fileReader) drainCurrentHandle(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		n, readErr := r.file.Read(r.readBuf)
		if n > 0 {
			chunkBaseOffset := r.readOffset
			r.readOffset += int64(n)
			if r.readOffset > r.identity.Size {
				r.identity.Size = r.readOffset
			}
			if err := r.processChunk(ctx, r.readBuf[:n], chunkBaseOffset); err != nil {
				return err
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			r.onReadError()
			r.warn(fmt.Sprintf("source %q read error on %q: %v", r.source.name, r.path, readErr))
			return readErr
		}
		if n == 0 {
			return nil
		}
	}
}

func (r *fileReader) processChunk(ctx context.Context, chunk []byte, chunkBaseOffset int64) error {
	for len(chunk) > 0 {
		idx := bytes.IndexByte(chunk, '\n')
		if idx < 0 {
			_, _ = r.prefixHasher.Write(chunk)
			// No newline in the remaining chunk. Buffer up to maxLineBytes;
			// once exceeded, discard bytes in O(1) memory until the next '\n'.
			if !r.dropping {
				if len(r.partial)+len(chunk) > r.maxLineBytes {
					r.dropping = true
					r.partial = r.partial[:0]
				} else {
					r.partial = append(r.partial, chunk...)
				}
			}
			return nil
		}

		_, _ = r.prefixHasher.Write(chunk[:idx+1])
		lineAnchorHash := hex.EncodeToString(r.prefixHasher.Sum(nil))
		lineEndOffset := chunkBaseOffset + int64(idx) + 1
		segment := chunk[:idx]

		if r.dropping {
			r.onLineDropped(1)
			r.warn(fmt.Sprintf("source %q file %q dropped oversized line at offset %d (limit %d bytes)", r.source.name, r.path, r.partialStartOffset, r.maxLineBytes))
			r.dropping = false
			r.partial = r.partial[:0]
		} else {
			trimmedSegment := segment
			var lineBytes []byte
			if len(r.partial) == 0 {
				if len(trimmedSegment) > 0 && trimmedSegment[len(trimmedSegment)-1] == '\r' {
					trimmedSegment = trimmedSegment[:len(trimmedSegment)-1]
				}
				lineBytes = trimmedSegment
			} else {
				if len(trimmedSegment) > 0 && trimmedSegment[len(trimmedSegment)-1] == '\r' {
					trimmedSegment = trimmedSegment[:len(trimmedSegment)-1]
				} else if len(trimmedSegment) == 0 && r.partial[len(r.partial)-1] == '\r' {
					r.partial = r.partial[:len(r.partial)-1]
				}
				if len(r.partial)+len(trimmedSegment) <= r.maxLineBytes {
					lineBytes = append(r.partial, trimmedSegment...)
				} else {
					lineBytes = nil
				}
			}

			totalLen := len(r.partial) + len(trimmedSegment)
			if len(r.partial) == 0 {
				totalLen = len(trimmedSegment)
			}

			if totalLen > r.maxLineBytes {
				r.onLineDropped(1)
				r.warn(fmt.Sprintf("source %q file %q dropped oversized line at offset %d (limit %d bytes)", r.source.name, r.path, r.partialStartOffset, r.maxLineBytes))
				r.partial = r.partial[:0]
			} else {
				line := string(lineBytes)
				r.partial = r.partial[:0]
				if err := r.handleCompleteLine(ctx, line, lineEndOffset, lineAnchorHash); err != nil {
					return err
				}
			}
		}

		chunk = chunk[idx+1:]
		chunkBaseOffset = lineEndOffset
		r.partialStartOffset = lineEndOffset
	}
	return nil
}

func (r *fileReader) handleCompleteLine(ctx context.Context, line string, lineEndOffset int64, anchorHash string) error {
	event, dropped := r.multiline.Push(line, lineEndOffset, anchorHash)
	if dropped > 0 {
		r.onLineDropped(dropped)
		r.warn(fmt.Sprintf("source %q file %q dropped multiline continuation exceeding cap at offset %d", r.source.name, r.path, lineEndOffset))
	}
	if r.multiline.HasPending() {
		r.lastMultilineAt = time.Now()
	}
	if event != nil {
		return r.emitEvent(ctx, event)
	}
	return nil
}

func (r *fileReader) emitEvent(ctx context.Context, event *multilineEvent) error {
	parsed := parseRecord(r.source.format, r.source.defaultSeverity, event.body)
	if parsed.parseFailed {
		r.onParseFailure()
	}

	record := Record{
		Source:     r.source.name,
		Service:    r.source.service,
		Path:       r.path,
		Identity:   r.identity,
		Offset:     event.offset,
		AnchorHash: event.anchorHash,
		Body:       event.body,
		Severity:   parsed.severity,
		Timestamp:  parsed.timestamp,
	}

	if err := r.handler(ctx, record); err != nil {
		return err
	}
	r.onRecordEmit()
	return nil
}
