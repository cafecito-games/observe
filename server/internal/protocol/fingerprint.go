// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/cafecito-games/observe/server/internal/model"
)

const defaultFingerprintPlaceholder = "{{ default }}"

var (
	uuidPattern       = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	ulidPattern       = regexp.MustCompile(`\b[0-7][0-9A-HJKMNP-TV-Za-hjkmnp-tv-z]{25}\b`)
	prefixedHexRegex  = regexp.MustCompile(`\b0[xX][0-9a-fA-F]+\b`)
	bareHexRegex      = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	numberPattern     = regexp.MustCompile(`\d+(?:\.\d+)?`)
	whitespacePattern = regexp.MustCompile(`\s+`)
)

// StackFrame holds the stack frame attributes extracted from a Sentry event.
type StackFrame = model.StackFrame

// ExceptionInfo holds a single exception and its stacktrace frames.
type ExceptionInfo = model.ExceptionInfo

// ThreadInfo holds a single thread and its stacktrace frames.
type ThreadInfo = model.ThreadInfo

// DebugImage describes a loaded binary image reported in a Sentry event's debug_meta.images list.
type DebugImage = model.DebugImage

// FingerprintInput contains the fields used to compute a deterministic issue group ID.
type FingerprintInput struct {
	ProjectID   string
	Fingerprint []string
	Exceptions  []ExceptionInfo
	Logger      string
	Message     string
}

// ComputeFingerprint computes a deterministic 16-hex-char SHA-256 prefix for issue grouping.
//
// Precedence:
//  1. Explicit fingerprint array (without "{{ default }}")
//  2. (project, exception.type, top in-app stack frame module/filename/function)
//  3. (project, exception.type, normalized exception.value)
//  4. (project, logger, normalized message)
func ComputeFingerprint(input FingerprintInput) string {
	explicitParts, hasDefault := classifyExplicitFingerprint(input.Fingerprint)
	if len(explicitParts) > 0 && !hasDefault {
		components := make([]string, 0, 2+len(explicitParts))
		components = append(components, "explicit", input.ProjectID)
		components = append(components, explicitParts...)
		return hashComponents(components)
	}

	defaultComponents := computeDefaultComponents(input)
	if !hasDefault || len(explicitParts) == 0 {
		return hashComponents(defaultComponents)
	}

	// Explicit fingerprint included "{{ default }}" plus additional discriminator parts.
	combined := make([]string, 0, len(defaultComponents)+len(explicitParts))
	for _, rawPart := range input.Fingerprint {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		if part == defaultFingerprintPlaceholder {
			combined = append(combined, defaultComponents...)
		} else {
			combined = append(combined, part)
		}
	}
	return hashComponents(combined)
}

// NormalizeMessage replaces dynamic tokens (UUIDs, ULIDs, hex IDs/addresses, and numbers)
// with stable placeholders so equivalent error messages hash to the same issue group.
func NormalizeMessage(message string) string {
	if message == "" {
		return ""
	}
	normalized := uuidPattern.ReplaceAllString(message, "<uuid>")
	normalized = ulidPattern.ReplaceAllStringFunc(normalized, func(token string) string {
		if containsDigit(token) {
			return "<ulid>"
		}
		return token
	})
	normalized = prefixedHexRegex.ReplaceAllString(normalized, "<hex>")
	normalized = bareHexRegex.ReplaceAllStringFunc(normalized, func(token string) string {
		if len(token) >= 16 || containsDigit(token) {
			return "<hex>"
		}
		return token
	})
	normalized = numberPattern.ReplaceAllString(normalized, "<num>")
	normalized = whitespacePattern.ReplaceAllString(strings.TrimSpace(normalized), " ")
	return normalized
}

func classifyExplicitFingerprint(fingerprint []string) (custom []string, hasDefault bool) {
	for _, rawPart := range fingerprint {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		if part == defaultFingerprintPlaceholder {
			hasDefault = true
			continue
		}
		custom = append(custom, part)
	}
	return custom, hasDefault
}

func computeDefaultComponents(input FingerprintInput) []string {
	if exc, ok := primaryException(input.Exceptions); ok {
		if frame, hasFrame := topInAppFrame(exc.Frames); hasFrame {
			filename := frame.Filename
			if filename == "" {
				filename = frame.AbsPath
			}
			return []string{
				"exception-frame",
				input.ProjectID,
				exc.Type,
				frame.Module,
				filename,
				frame.Function,
			}
		}
		return []string{
			"exception-value",
			input.ProjectID,
			exc.Type,
			NormalizeMessage(exc.Value),
		}
	}

	return []string{
		"message",
		input.ProjectID,
		input.Logger,
		NormalizeMessage(input.Message),
	}
}

func primaryException(exceptions []ExceptionInfo) (ExceptionInfo, bool) {
	if len(exceptions) == 0 {
		return ExceptionInfo{}, false
	}

	// Sentry orders exception chains from innermost cause to outermost exception.
	// Prefer the outermost exception with frames, otherwise the outermost non-empty exception.
	for index := len(exceptions) - 1; index >= 0; index-- {
		if len(exceptions[index].Frames) > 0 {
			return exceptions[index], true
		}
	}
	for index := len(exceptions) - 1; index >= 0; index-- {
		exc := exceptions[index]
		if exc.Type != "" || exc.Value != "" {
			return exc, true
		}
	}
	return exceptions[len(exceptions)-1], true
}

func topInAppFrame(frames []StackFrame) (StackFrame, bool) {
	// Sentry orders stacktrace frames bottom-to-top; the topmost frame is last.
	for index := len(frames) - 1; index >= 0; index-- {
		frame := frames[index]
		if frame.InApp && !frameIsEmpty(frame) {
			return frame, true
		}
	}
	for index := len(frames) - 1; index >= 0; index-- {
		frame := frames[index]
		if !frameIsEmpty(frame) {
			return frame, true
		}
	}
	return StackFrame{}, false
}

func frameIsEmpty(frame StackFrame) bool {
	return frame.Module == "" && frame.Filename == "" && frame.AbsPath == "" && frame.Function == ""
}

func containsDigit(token string) bool {
	for index := range len(token) {
		if token[index] >= '0' && token[index] <= '9' {
			return true
		}
	}
	return false
}

func hashComponents(components []string) string {
	hasher := sha256.New()
	for index, part := range components {
		if index > 0 {
			_, _ = hasher.Write([]byte{0})
		}
		_, _ = hasher.Write([]byte(part))
	}
	sum := hasher.Sum(nil)
	return hex.EncodeToString(sum[:8])
}
