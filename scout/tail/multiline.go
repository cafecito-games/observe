// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package tail

import (
	"regexp"
	"strings"
)

// multilineEvent is a completed log message produced by multilineAssembler.
type multilineEvent struct {
	body       string
	offset     int64
	anchorHash string
}

// multilineAssembler joins continuation lines onto a preceding start line
// according to an optional startPattern regexp, enforcing maxBytes on the
// assembled record.
//
// When a multiline record exceeds maxBytes, what fits within the cap is
// emitted and subsequent continuation lines until the next startPattern match
// are dropped and counted.
type multilineAssembler struct {
	startPattern *regexp.Regexp
	maxBytes     int

	buf            strings.Builder
	hasRecord      bool
	lastOffset     int64
	lastAnchorHash string
	overflowed     bool
}

func newMultilineAssembler(startPattern *regexp.Regexp, maxBytes int) *multilineAssembler {
	return &multilineAssembler{
		startPattern: startPattern,
		maxBytes:     maxBytes,
	}
}

// Push processes one complete line (without trailing newline) whose terminator
// ends at endOffset. It returns zero or one completed record to emit, plus the
// number of lines dropped due to multiline size cap overflow.
func (m *multilineAssembler) Push(line string, endOffset int64, anchorHash string) (emitted *multilineEvent, dropped int64) {
	if m.startPattern == nil {
		if strings.TrimSpace(line) == "" {
			return nil, 0
		}
		return &multilineEvent{body: line, offset: endOffset, anchorHash: anchorHash}, 0
	}

	if m.startPattern.MatchString(line) {
		emitted = m.Flush()
		m.overflowed = false
		if strings.TrimSpace(line) == "" {
			return emitted, 0
		}
		if len(line) > m.maxBytes {
			// A single line already larger than maxBytes is dropped cleanly.
			m.overflowed = true
			return emitted, 1
		}
		m.buf.WriteString(line)
		m.hasRecord = true
		m.lastOffset = endOffset
		m.lastAnchorHash = anchorHash
		return emitted, 0
	}

	// Continuation line (does not match startPattern).
	if m.overflowed {
		return nil, 1
	}

	if !m.hasRecord {
		// Continuation line arrived before any start line. Skip blank lines,
		// otherwise buffer it so it is never silently dropped or merged into
		// the next start line.
		if strings.TrimSpace(line) == "" {
			return nil, 0
		}
		if len(line) > m.maxBytes {
			m.overflowed = true
			return nil, 1
		}
		m.buf.WriteString(line)
		m.hasRecord = true
		m.lastOffset = endOffset
		m.lastAnchorHash = anchorHash
		return nil, 0
	}

	// Append continuation line to active record if within maxBytes.
	if m.buf.Len()+1+len(line) > m.maxBytes {
		emitted = m.Flush()
		m.overflowed = true
		return emitted, 1
	}

	m.buf.WriteByte('\n')
	m.buf.WriteString(line)
	m.lastOffset = endOffset
	m.lastAnchorHash = anchorHash
	return nil, 0
}

// HasPending reports whether a complete multiline record is currently buffered
// awaiting either a new start line or flush timeout.
func (m *multilineAssembler) HasPending() bool {
	return m.hasRecord
}

// Flush emits and clears any buffered multiline record.
func (m *multilineAssembler) Flush() *multilineEvent {
	if !m.hasRecord {
		return nil
	}
	body := m.buf.String()
	offset := m.lastOffset
	anchorHash := m.lastAnchorHash
	m.buf.Reset()
	m.hasRecord = false
	m.lastOffset = 0
	m.lastAnchorHash = ""
	if strings.TrimSpace(body) == "" {
		return nil
	}
	return &multilineEvent{body: body, offset: offset, anchorHash: anchorHash}
}

// Reset discards any buffered multiline record (used on file truncation).
func (m *multilineAssembler) Reset() {
	m.buf.Reset()
	m.hasRecord = false
	m.lastOffset = 0
	m.lastAnchorHash = ""
	m.overflowed = false
}
