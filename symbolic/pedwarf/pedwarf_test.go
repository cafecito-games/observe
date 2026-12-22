// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pedwarf_test

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/observe/symbolic/pedwarf"
)

const (
	full      = "../testdata/pe/sample.dll"
	stripped  = "../testdata/pe/split/sample.dll"
	companion = stripped + ".debug"
)

func fixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mutated(t *testing.T, path string, change func([]byte)) string {
	t.Helper()
	data := fixture(t, path)
	change(data)
	out := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.WriteFile(out, data, 0600); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkError(t *testing.T, obj *pedwarf.Object, err error, path string, want error) {
	t.Helper()
	var fileErr *pedwarf.FileError
	if obj != nil || !errors.As(err, &fileErr) || fileErr.Path != path ||
		!strings.Contains(err.Error(), path) || !errors.Is(err, want) {
		t.Fatalf("got object %+v, error %v, want %v naming %s", obj, err, want, path)
	}
}

func TestOpenInvalid(t *testing.T) {
	// Offsets in the checked-in PE32+ image. Mutate one field at a time.
	data := fixture(t, full)
	le := binary.LittleEndian
	nt := int(le.Uint32(data[0x3c:]))
	optional := nt + 24
	debug := optional + 112 + 8*pe.IMAGE_DIRECTORY_ENTRY_DEBUG
	sections := optional + int(le.Uint16(data[nt+20:]))
	buildID := sections + 2*40
	entry := int(le.Uint32(data[buildID+20:]))
	cv := entry + 28
	if string(data[cv:cv+4]) != "RSDS" {
		t.Fatal("unexpected fixture layout")
	}
	put := func(offset int, value uint32) func([]byte) {
		return func(b []byte) { le.PutUint32(b[offset:], value) }
	}

	for _, tc := range []struct {
		name string
		edit func([]byte)
		want error
	}{
		{"bad MZ", put(0, 0), pedwarf.ErrNotPE},
		{"bad PE", put(nt, 0), pedwarf.ErrNotPE},
		{"bad header pointer", put(0x3c, 0xffffffff), pedwarf.ErrNotPE},
		{"ARM64", func(b []byte) { le.PutUint16(b[nt+4:], pe.IMAGE_FILE_MACHINE_ARM64) }, pedwarf.ErrUnsupportedMachine},
		{"x86", func(b []byte) { le.PutUint16(b[nt+4:], pe.IMAGE_FILE_MACHINE_I386) }, pedwarf.ErrUnsupportedMachine},
		{"no directory", func(b []byte) { clear(b[debug : debug+8]) }, pedwarf.ErrMissingRSDS},
		{"no CodeView", put(entry+12, 0), pedwarf.ErrMissingRSDS},
		{"partial directory", put(debug+4, 27), pedwarf.ErrInvalidRSDS},
		{"bad directory RVA", put(debug, 0xfffffff0), pedwarf.ErrInvalidRSDS},
		{"bad directory size", put(debug+4, 0xfffffffc), pedwarf.ErrInvalidRSDS},
		{"bad record RVA", put(entry+20, 0xffffffff), pedwarf.ErrInvalidRSDS},
		{"bad record pointer", put(entry+24, 0xffffffff), pedwarf.ErrInvalidRSDS},
		{"conflicting pointer and RVA", put(entry+24, uint32(cv-1)), pedwarf.ErrInvalidRSDS},
		{"out of section", put(entry+16, 26), pedwarf.ErrInvalidRSDS},
		{"truncated GUID", put(entry+16, 19), pedwarf.ErrInvalidRSDS},
		{"truncated age", put(entry+16, 23), pedwarf.ErrInvalidRSDS},
		{"truncated path", put(entry+16, 24), pedwarf.ErrInvalidRSDS},
		{"unterminated name", func(b []byte) { b[cv+24] = 1 }, pedwarf.ErrInvalidRSDS},
		{"bad signature", put(cv, 0), pedwarf.ErrInvalidRSDS},
		{"zero GUID", func(b []byte) { clear(b[cv+4 : cv+20]) }, pedwarf.ErrInvalidRSDS},
		{"conflicting records", func(b []byte) {
			// Two complete directory entries pointing at different GUIDs.
			le.PutUint32(b[debug+4:], 56)
			le.PutUint32(b[buildID+8:], 106)
			copy(b[entry+56:], b[cv:cv+25])
			copy(b[entry+81:], b[cv:cv+25])
			b[entry+85] ^= 1
			copy(b[entry+28:], b[entry:entry+28])
			for i := range 2 {
				le.PutUint32(b[entry+28*i+20:], le.Uint32(b[debug:])+56+uint32(i)*25)
				le.PutUint32(b[entry+28*i+24:], uint32(entry+56+25*i))
			}
		}, pedwarf.ErrInvalidRSDS},
		{"overlapping raw data", put(sections+10*40+20, le.Uint32(data[sections+9*40+20:])), pedwarf.ErrNotPE},
		{"wrapped section RVA", put(sections+10*40+12, 0xfffffff0), pedwarf.ErrNotPE},
		{"bad section offset", put(buildID+20, 0xfffffff0), pedwarf.ErrNotPE},
		{"bad debug section offset", put(sections+8*40+20, 0xfffffff0), pedwarf.ErrNotPE},
		{"compressed section size", func(b []byte) {
			pos := int(le.Uint32(b[sections+8*40+20:]))
			copy(b[pos:], "ZLIB")
			le.PutUint64(b[pos+4:], 1<<62)
		}, pedwarf.ErrNoDWARF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := mutated(t, full, tc.edit)
			obj, err := pedwarf.Open(path)
			checkError(t, obj, err, path, tc.want)
		})
	}
	obj, err := pedwarf.Open(stripped)
	checkError(t, obj, err, stripped, pedwarf.ErrNoDWARF)
}

func TestOpenPair(t *testing.T) {
	obj, err := pedwarf.OpenPair(stripped, companion)
	if err != nil || obj.DWARF == nil || obj.DebugID != "93c1a16f-14e7-c915-0fe1-a57c06313b3d" {
		t.Fatalf("pair = %+v, %v", obj, err)
	}
	// Age is not part of identity.
	age := mutated(t, companion, func(data []byte) { data[bytes.Index(data, []byte("RSDS"))+20]++ })
	if _, err := pedwarf.OpenPair(stripped, age); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		change func([]byte)
		want   error
	}{
		{"different GUID", func(data []byte) { data[bytes.Index(data, []byte("RSDS"))+4] ^= 1 }, pedwarf.ErrPairMismatch},
		{"different image base", func(data []byte) { data[0x80+24+24+2] ^= 1 }, pedwarf.ErrPairMismatch},
		{"invalid machine", func(data []byte) { binary.LittleEndian.PutUint16(data[0x84:], pe.IMAGE_FILE_MACHINE_ARM64) }, pedwarf.ErrUnsupportedMachine},
		{"missing RSDS", func(data []byte) { clear(data[0x80+24+160 : 0x80+24+168]) }, pedwarf.ErrMissingRSDS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := mutated(t, companion, tc.change)
			obj, err := pedwarf.OpenPair(stripped, path)
			checkError(t, obj, err, path, tc.want)

			path = mutated(t, stripped, tc.change)
			obj, err = pedwarf.OpenPair(path, companion)
			if tc.want == pedwarf.ErrPairMismatch {
				// A mismatch names both inputs and is reported against the companion.
				if err == nil || !strings.Contains(err.Error(), path) {
					t.Fatalf("missing image path: %v", err)
				}
				path = companion
			}
			checkError(t, obj, err, path, tc.want)
		})
	}
	obj, err = pedwarf.OpenPair(full, companion)
	checkError(t, obj, err, full, pedwarf.ErrAmbiguousPair)
	obj, err = pedwarf.OpenPair(stripped, stripped)
	checkError(t, obj, err, stripped, pedwarf.ErrNoDWARF)
}
