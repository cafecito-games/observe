// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package debugid_test

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/cafecito-games/observe/symbolic/debugid"
)

func TestFormatParseNormalize(t *testing.T) {
	raw := [debugid.ByteLen]byte{
		0x11, 0x22, 0x33, 0x44,
		0x55, 0x66,
		0x77, 0x88,
		0x99, 0xaa,
		0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x01,
	}
	const want = "11223344-5566-7788-99aa-bbccddeeff01"

	if got := debugid.Format(raw); got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}

	validInputs := []string{
		"11223344-5566-7788-99aa-bbccddeeff01",
		"11223344-5566-7788-99AA-BBCCDDEEFF01",
		"{11223344-5566-7788-99AA-BBCCDDEEFF01}",
		"112233445566778899aabbccddeeff01",
		"{112233445566778899AABBCCDDEEFF01}",
		"  11223344-5566-7788-99aa-bbccddeeff01  ",
	}
	for _, input := range validInputs {
		parsed, err := debugid.Parse(input)
		if err != nil {
			t.Fatalf("Parse(%q) unexpected error: %v", input, err)
		}
		if parsed != raw {
			t.Fatalf("Parse(%q) = %x, want %x", input, parsed, raw)
		}
		normalized, err := debugid.Normalize(input)
		if err != nil {
			t.Fatalf("Normalize(%q) unexpected error: %v", input, err)
		}
		if normalized != want {
			t.Fatalf("Normalize(%q) = %q, want %q", input, normalized, want)
		}
	}

	invalidInputs := []string{
		"",
		"not-a-uuid",
		"11223344-5566-7788-99aa-bbccddeeff0",    // too short
		"11223344-5566-7788-99aa-bbccddeeff0100", // too long
		"112233445566-7788-99aa-bbccddeeff01",    // wrong hyphen placement
		"11223344-5566-7788-99aa-bbccddeeffzz",   // invalid hex
		"{11223344-5566-7788-99aa-bbccddeeff01",  // unmatched brace
	}
	for _, input := range invalidInputs {
		if _, err := debugid.Parse(input); !errors.Is(err, debugid.ErrInvalidDebugID) {
			t.Fatalf("Parse(%q) error = %v, want ErrInvalidDebugID", input, err)
		}
		if _, err := debugid.Normalize(input); !errors.Is(err, debugid.ErrInvalidDebugID) {
			t.Fatalf("Normalize(%q) error = %v, want ErrInvalidDebugID", input, err)
		}
	}
}

func TestFromMachOUUID(t *testing.T) {
	uuid := [debugid.ByteLen]byte{
		0xaa, 0xbb, 0xcc, 0xdd,
		0x11, 0x22,
		0x33, 0x44,
		0x55, 0x66,
		0x77, 0x88, 0x99, 0x00, 0xff, 0xee,
	}
	raw, formatted := debugid.FromMachOUUID(uuid)
	if raw != uuid {
		t.Fatalf("FromMachOUUID raw = %x, want %x", raw, uuid)
	}
	const want = "aabbccdd-1122-3344-5566-77889900ffee"
	if formatted != want {
		t.Fatalf("FromMachOUUID formatted = %q, want %q", formatted, want)
	}
	if codeID := debugid.FormatCodeID(uuid[:]); codeID != "aabbccdd11223344556677889900ffee" {
		t.Fatalf("FormatCodeID = %q, want %q", codeID, "aabbccdd11223344556677889900ffee")
	}
}

func TestFromELFBuildIDByteOrder(t *testing.T) {
	cases := []struct {
		name       string
		buildIDHex string
		wantUUID   string
	}{
		{
			name:       "sequential 20-byte SHA-1 build ID",
			buildIDHex: "0102030405060708090a0b0c0d0e0f1011121314",
			wantUUID:   "04030201-0605-0807-090a-0b0c0d0e0f10",
		},
		{
			name:       "sentry documented ELF build ID vector",
			buildIDHex: "f1c3bcc0279865fe3058404b2831d9e64135386c",
			wantUUID:   "c0bcc3f1-9827-fe65-3058-404b2831d9e6",
		},
		{
			name:       "exact 16-byte MD5/UUID build ID",
			buildIDHex: "d7953e9ce103347ec456083f36c07b71",
			wantUUID:   "9c3e95d7-03e1-7e34-c456-083f36c07b71",
		},
		{
			name:       "inline_fixture.elf 20-byte build ID",
			buildIDHex: "d7953e9ce103347ec456083f36c07b719a491608",
			wantUUID:   "9c3e95d7-03e1-7e34-c456-083f36c07b71",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buildID, err := hex.DecodeString(tc.buildIDHex)
			if err != nil {
				t.Fatalf("decode hex: %v", err)
			}

			raw, formatted, err := debugid.FromELFBuildID(buildID)
			if err != nil {
				t.Fatalf("FromELFBuildID unexpected error: %v", err)
			}
			if formatted != tc.wantUUID {
				t.Fatalf("FromELFBuildID formatted = %q, want %q", formatted, tc.wantUUID)
			}
			if debugid.Format(raw) != tc.wantUUID {
				t.Fatalf("Format(raw) = %q, want %q", debugid.Format(raw), tc.wantUUID)
			}
			if gotCodeID := debugid.FormatCodeID(buildID); gotCodeID != tc.buildIDHex {
				t.Fatalf("FormatCodeID = %q, want %q", gotCodeID, tc.buildIDHex)
			}
		})
	}
}

func TestFromELFBuildIDRejectsShort(t *testing.T) {
	for _, length := range []int{0, 1, 8, 15} {
		shortID := make([]byte, length)
		for idx := range shortID {
			shortID[idx] = byte(idx + 1)
		}
		_, _, err := debugid.FromELFBuildID(shortID)
		if !errors.Is(err, debugid.ErrBuildIDTooShort) {
			t.Fatalf("FromELFBuildID(len=%d) error = %v, want ErrBuildIDTooShort", length, err)
		}
	}
}
