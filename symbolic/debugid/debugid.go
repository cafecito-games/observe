// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package debugid

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	// ByteLen is the exact number of raw bytes in a canonical debug ID UUID.
	ByteLen = 16
)

var (
	// ErrInvalidDebugID indicates that a debug ID string cannot be parsed as a 16-byte UUID.
	ErrInvalidDebugID = errors.New("debugid: invalid debug ID")

	// ErrBuildIDTooShort indicates that an ELF GNU build ID has fewer than 16 bytes.
	ErrBuildIDTooShort = errors.New("debugid: ELF build ID shorter than 16 bytes")
)

// Format formats a 16-byte debug ID in canonical Sentry/Observe form:
// lowercase hyphenated UUID without braces (xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx).
func Format(raw [ByteLen]byte) string {
	var encoded [36]byte
	hex.Encode(encoded[0:8], raw[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], raw[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], raw[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], raw[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], raw[10:16])
	return string(encoded[:])
}

// Parse parses a debug ID string into its 16-byte representation. It accepts
// standard hyphenated UUIDs (36 characters), compact 32-character hex UUIDs,
// uppercase or lowercase hex digits, and optional surrounding braces ("{...}").
func Parse(value string) ([ByteLen]byte, error) {
	var out [ByteLen]byte

	trimmed := strings.TrimSpace(value)
	if len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' {
		trimmed = trimmed[1 : len(trimmed)-1]
	}

	var compact string
	switch len(trimmed) {
	case 36:
		if trimmed[8] != '-' || trimmed[13] != '-' || trimmed[18] != '-' || trimmed[23] != '-' {
			return out, fmt.Errorf("%w: malformed hyphenation in %q", ErrInvalidDebugID, value)
		}
		compact = trimmed[0:8] + trimmed[9:13] + trimmed[14:18] + trimmed[19:23] + trimmed[24:36]
	case 32:
		compact = trimmed
	default:
		return out, fmt.Errorf("%w: unexpected length %d in %q", ErrInvalidDebugID, len(trimmed), value)
	}

	decoded, err := hex.DecodeString(compact)
	if err != nil || len(decoded) != ByteLen {
		return out, fmt.Errorf("%w: invalid hex in %q", ErrInvalidDebugID, value)
	}
	copy(out[:], decoded)
	return out, nil
}

// Normalize parses a debug ID string and returns its canonical lowercase
// hyphenated UUID form without braces.
func Normalize(value string) (string, error) {
	raw, err := Parse(value)
	if err != nil {
		return "", err
	}
	return Format(raw), nil
}

// FromMachOUUID converts a 16-byte Mach-O LC_UUID directly into canonical debug
// ID bytes and its formatted lowercase UUID string.
func FromMachOUUID(uuid [ByteLen]byte) ([ByteLen]byte, string) {
	return uuid, Format(uuid)
}

// FromELFBuildID converts an ELF NT_GNU_BUILD_ID descriptor into canonical
// Sentry debug ID bytes and string. Per Sentry's convention, the first 16 bytes
// are interpreted as a UUID whose first three fields (4, 2, and 2 bytes) are
// little-endian and whose final 8 bytes are big-endian.
//
// Build IDs shorter than 16 bytes are rejected with ErrBuildIDTooShort and are
// never zero-padded.
func FromELFBuildID(buildID []byte) ([ByteLen]byte, string, error) {
	var raw [ByteLen]byte
	if len(buildID) < ByteLen {
		return raw, "", fmt.Errorf("%w: got %d bytes, need at least %d", ErrBuildIDTooShort, len(buildID), ByteLen)
	}

	raw, formatted := FromWindowsGUID([ByteLen]byte(buildID))
	return raw, formatted, nil
}

// FromWindowsGUID converts the mixed-endian bytes of a Windows GUID to
// canonical UUID order. The CodeView age is separate from this identifier.
func FromWindowsGUID(guid [ByteLen]byte) ([ByteLen]byte, string) {
	var raw [ByteLen]byte
	// Field 1: 4-byte little-endian -> big-endian UUID bytes [0:4].
	raw[0] = guid[3]
	raw[1] = guid[2]
	raw[2] = guid[1]
	raw[3] = guid[0]

	// Field 2: 2-byte little-endian -> big-endian UUID bytes [4:6].
	raw[4] = guid[5]
	raw[5] = guid[4]

	// Field 3: 2-byte little-endian -> big-endian UUID bytes [6:8].
	raw[6] = guid[7]
	raw[7] = guid[6]

	// Field 4: 8-byte big-endian -> UUID bytes [8:16].
	copy(raw[8:16], guid[8:16])

	return raw, Format(raw)
}

// FormatCodeID formats raw code identifier bytes (such as a full ELF GNU build
// ID or Mach-O UUID) as a lowercase hexadecimal string.
func FormatCodeID(raw []byte) string {
	return hex.EncodeToString(raw)
}
