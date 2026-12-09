// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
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

// NormalizeFramePath strips compDir from rawPath when compDir is a matching
// directory prefix, falling back to the path basename when compDir is absent or
// does not match. It never returns an absolute path.
func NormalizeFramePath(rawPath, compDir string) string {
	trimmedPath := strings.TrimSpace(rawPath)
	if trimmedPath == "" {
		return ""
	}
	cleanPath := cleanSlashPath(trimmedPath)
	if cleanPath == "" || cleanPath == "." || cleanPath == "/" || cleanPath == ".." {
		return ""
	}

	trimmedCompDir := strings.TrimSpace(compDir)
	if trimmedCompDir != "" {
		cleanCompDir := cleanSlashPath(trimmedCompDir)
		if cleanCompDir != "" && cleanCompDir != "." && cleanCompDir != "/" && cleanCompDir != ".." {
			if relative, ok := strings.CutPrefix(cleanPath, cleanCompDir+"/"); ok && relative != "" && !isAbsoluteSlashPath(relative) {
				return relative
			}
		}
	}

	base := path.Base(cleanPath)
	if base == "." || base == "/" || base == ".." || strings.HasSuffix(base, ":") {
		return ""
	}
	return base
}

func cleanSlashPath(value string) string {
	return path.Clean(strings.ReplaceAll(value, `\`, "/"))
}

func isAbsoluteSlashPath(value string) bool {
	if strings.HasPrefix(value, "/") {
		return true
	}
	return len(value) >= 2 && value[1] == ':'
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
		if frame, hasFrame := selectFingerprintFrame(exc.Frames); hasFrame {
			module := frame.Module
			filename := frame.Filename
			if filename == "" {
				filename = frame.AbsPath
			}
			if frame.Resolved {
				filename = NormalizeFramePath(filename, frame.CompDir)
				if filename == "" {
					module = ""
				}
			}
			return []string{
				"exception-frame",
				input.ProjectID,
				exc.Type,
				module,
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

// selectFingerprintFrame chooses the stack frame used for default exception grouping.
//
// Preference order:
//  1. Topmost in-app frame resolved by the symbolication pipeline with a non-empty function.
//  2. Topmost frame resolved by the symbolication pipeline with a non-empty function.
//     Tier 2 relies on Apple and Android system symbols not being resolved (a stated
//     non-goal); if system symbol sources are ever added, system frames such as abort or
//     __pthread_kill would resolve and Tier 2 would select them, so frame selection must
//     be revisited before enabling system symbols.
//  3. Unresolved fallback matching pre-symbolication behavior: topmost in-app non-empty
//     frame, then topmost non-empty frame. Resolved frames with an empty function name are
//     ineligible in all tiers.
func selectFingerprintFrame(frames []StackFrame) (StackFrame, bool) {
	// Sentry orders stacktrace frames bottom-to-top; the topmost frame is last.
	for index := len(frames) - 1; index >= 0; index-- {
		frame := frames[index]
		if frame.Resolved && frame.InApp && strings.TrimSpace(frame.Function) != "" {
			return frame, true
		}
	}
	for index := len(frames) - 1; index >= 0; index-- {
		frame := frames[index]
		if frame.Resolved && strings.TrimSpace(frame.Function) != "" {
			return frame, true
		}
	}
	return topInAppFrame(frames)
}

func topInAppFrame(frames []StackFrame) (StackFrame, bool) {
	// Sentry orders stacktrace frames bottom-to-top; the topmost frame is last.
	for index := len(frames) - 1; index >= 0; index-- {
		frame := frames[index]
		if frame.Resolved && strings.TrimSpace(frame.Function) == "" {
			continue
		}
		if frame.InApp && !frameIsEmpty(frame) {
			return frame, true
		}
	}
	for index := len(frames) - 1; index >= 0; index-- {
		frame := frames[index]
		if frame.Resolved && strings.TrimSpace(frame.Function) == "" {
			continue
		}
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
