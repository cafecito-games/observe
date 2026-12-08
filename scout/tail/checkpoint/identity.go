// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package checkpoint

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Identity uniquely describes a log file's content prefix and observed size.
//
// Fingerprint is the hex-encoded SHA-256 hash of the file's first
// fingerprintBytes bytes and remains stable as content is appended. Size is
// the file's byte length at the time of identification; it disambiguates two
// files that share an identical opening prefix and enables truncation
// detection when a stored offset exceeds the file's current size.
type Identity struct {
	Fingerprint string `json:"fingerprint"`
	Size        int64  `json:"size"`
}

// Truncated reports whether storedOffset exceeds the file's current size.
func (id Identity) Truncated(storedOffset int64) bool {
	return storedOffset > id.Size
}

// Identify returns a stable identity for the file at path: a SHA-256 hash of
// its first fingerprintBytes bytes together with its current size.
//
// ok is false when the file is shorter than fingerprintBytes, in which case
// the file does not have a stable identity yet and no fallback to inode or
// path is performed. Callers typically pass config.DefaultFingerprintBytes
// (from scout/config) or the configured logs.fingerprint_bytes value.
func Identify(path string, fingerprintBytes int) (Identity, bool, error) {
	if strings.TrimSpace(path) == "" {
		return Identity{}, false, errors.New("checkpoint: file path must not be empty")
	}
	if fingerprintBytes <= 0 {
		return Identity{}, false, fmt.Errorf("checkpoint: fingerprint_bytes must be greater than 0, got %d", fingerprintBytes)
	}

	file, err := os.Open(path)
	if err != nil {
		return Identity{}, false, fmt.Errorf("checkpoint: open %q: %w", path, err)
	}
	defer func() {
		_ = file.Close()
	}()

	info, err := file.Stat()
	if err != nil {
		return Identity{}, false, fmt.Errorf("checkpoint: stat %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return Identity{}, false, fmt.Errorf("checkpoint: %q is not a regular file", path)
	}

	size := info.Size()
	if size < int64(fingerprintBytes) {
		return Identity{}, false, nil
	}

	hasher := sha256.New()
	copied, err := io.CopyN(hasher, file, int64(fingerprintBytes))
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			// File was truncated below fingerprintBytes between Stat and Read.
			return Identity{}, false, nil
		}
		return Identity{}, false, fmt.Errorf("checkpoint: read %q: %w", path, err)
	}
	if copied < int64(fingerprintBytes) {
		return Identity{}, false, nil
	}

	return Identity{
		Fingerprint: hex.EncodeToString(hasher.Sum(nil)),
		Size:        size,
	}, true, nil
}
