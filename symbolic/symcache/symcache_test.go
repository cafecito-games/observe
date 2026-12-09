// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symcache

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func testDebugID() [16]byte {
	return [16]byte{
		0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef,
		0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10,
	}
}

func TestRoundTripTable(t *testing.T) {
	type lookupExpectation struct {
		address uint32
		found   bool
		frames  []Frame
	}

	tests := []struct {
		name            string
		build           func() *Writer
		expectedFiles   uint32
		expectedStrings uint32
		lookups         []lookupExpectation
	}{
		{
			name: "empty symcache",
			build: func() *Writer {
				return NewWriter(testDebugID(), ArchARM64, ObjectKindMachO)
			},
			expectedFiles:   0,
			expectedStrings: 0,
			lookups: []lookupExpectation{
				{address: 0, found: false},
				{address: 0x1000, found: false},
				{address: math.MaxUint32, found: false},
			},
		},
		{
			name: "single non-inlined range",
			build: func() *Writer {
				writer := NewWriter(testDebugID(), ArchAMD64, ObjectKindELF)
				mainFile := writer.AddFile("src/main.cpp")
				mainFunc := writer.AddFunc(FuncInput{
					Name:     "main",
					Parent:   NoParent,
					CallFile: NoFile,
					CallLine: 0,
				})
				writer.AddRange(RangeInput{
					StartAddr: 0x1000,
					EndAddr:   0x1040,
					LeafFunc:  mainFunc,
					File:      mainFile,
					Line:      42,
				})
				return writer
			},
			expectedFiles:   1,
			expectedStrings: uint32(len("src/main.cpp") + len("main")),
			lookups: []lookupExpectation{
				{address: 0x0FFF, found: false},
				{
					address: 0x1000,
					found:   true,
					frames:  []Frame{{Function: "main", File: "src/main.cpp", Line: 42}},
				},
				{
					address: 0x1020,
					found:   true,
					frames:  []Frame{{Function: "main", File: "src/main.cpp", Line: 42}},
				},
				{
					address: 0x103F,
					found:   true,
					frames:  []Frame{{Function: "main", File: "src/main.cpp", Line: 42}},
				},
				{address: 0x1040, found: false},
				{address: 0x2000, found: false},
			},
		},
		{
			name: "range without source file",
			build: func() *Writer {
				writer := NewWriter(testDebugID(), ArchARM64, ObjectKindMachO)
				stubFunc := writer.AddFunc(FuncInput{
					Name:     "_start",
					Parent:   NoParent,
					CallFile: NoFile,
					CallLine: 0,
				})
				writer.AddRange(RangeInput{
					StartAddr: 0x200,
					EndAddr:   0x210,
					LeafFunc:  stubFunc,
					File:      NoFile,
					Line:      0,
				})
				return writer
			},
			expectedFiles:   0,
			expectedStrings: uint32(len("_start")),
			lookups: []lookupExpectation{
				{
					address: 0x204,
					found:   true,
					frames:  []Frame{{Function: "_start", File: "", Line: 0}},
				},
				{address: 0x210, found: false},
			},
		},
		{
			name: "deeply nested inline chain",
			build: func() *Writer {
				writer := NewWriter(testDebugID(), ArchARM64, ObjectKindMachO)
				fileA := writer.AddFile("engine/loop.cpp")
				fileB := writer.AddFile("engine/physics.cpp")
				fileC := writer.AddFile("engine/math.h")
				fileD := writer.AddFile("engine/vec3.h")

				funcRoot := writer.AddFunc(FuncInput{
					Name:     "Engine::Tick",
					Parent:   NoParent,
					CallFile: NoFile,
					CallLine: 0,
				})
				funcStep := writer.AddFunc(FuncInput{
					Name:     "Physics::Step",
					Parent:   funcRoot,
					CallFile: fileA,
					CallLine: 110,
				})
				funcIntegrate := writer.AddFunc(FuncInput{
					Name:     "Physics::Integrate",
					Parent:   funcStep,
					CallFile: fileB,
					CallLine: 245,
				})
				funcNormalize := writer.AddFunc(FuncInput{
					Name:     "Math::Normalize",
					Parent:   funcIntegrate,
					CallFile: fileB,
					CallLine: 301,
				})
				funcDot := writer.AddFunc(FuncInput{
					Name:     "Vec3::Dot",
					Parent:   funcNormalize,
					CallFile: fileC,
					CallLine: 88,
				})
				funcMul := writer.AddFunc(FuncInput{
					Name:     "Vec3::Mul",
					Parent:   funcDot,
					CallFile: fileD,
					CallLine: 19,
				})

				writer.AddRange(RangeInput{
					StartAddr: 0x4000,
					EndAddr:   0x4020,
					LeafFunc:  funcMul,
					File:      fileD,
					Line:      7,
				})
				return writer
			},
			expectedFiles: 4,
			expectedStrings: uint32(
				len("engine/loop.cpp") + len("engine/physics.cpp") + len("engine/math.h") + len("engine/vec3.h") +
					len("Engine::Tick") + len("Physics::Step") + len("Physics::Integrate") +
					len("Math::Normalize") + len("Vec3::Dot") + len("Vec3::Mul"),
			),
			lookups: []lookupExpectation{
				{
					address: 0x4008,
					found:   true,
					frames: []Frame{
						{Function: "Vec3::Mul", File: "engine/vec3.h", Line: 7},
						{Function: "Vec3::Dot", File: "engine/vec3.h", Line: 19},
						{Function: "Math::Normalize", File: "engine/math.h", Line: 88},
						{Function: "Physics::Integrate", File: "engine/physics.cpp", Line: 301},
						{Function: "Physics::Step", File: "engine/physics.cpp", Line: 245},
						{Function: "Engine::Tick", File: "engine/loop.cpp", Line: 110},
					},
				},
			},
		},
		{
			name: "duplicate strings deduplicated and gapped unsorted ranges",
			build: func() *Writer {
				writer := NewWriter(testDebugID(), ArchAMD64, ObjectKindELF)
				fileFirst := writer.AddFile("shared.cpp")
				fileDup := writer.AddFile("shared.cpp")
				if fileFirst != fileDup {
					t.Fatalf("expected duplicate file path to reuse index: got %d and %d", fileFirst, fileDup)
				}

				funcOuter := writer.AddFunc(FuncInput{
					Name:     "shared.cpp",
					Parent:   NoParent,
					CallFile: NoFile,
					CallLine: 0,
				})
				funcInnerA := writer.AddFunc(FuncInput{
					Name:     "helper",
					Parent:   funcOuter,
					CallFile: fileFirst,
					CallLine: 10,
				})
				funcInnerB := writer.AddFunc(FuncInput{
					Name:     "helper",
					Parent:   funcOuter,
					CallFile: fileDup,
					CallLine: 20,
				})

				// Add ranges out of order with a gap between 0x1020 and 0x2000.
				writer.AddRange(RangeInput{
					StartAddr: 0x2000,
					EndAddr:   0x2010,
					LeafFunc:  funcInnerB,
					File:      fileDup,
					Line:      55,
				})
				writer.AddRange(RangeInput{
					StartAddr: 0x1000,
					EndAddr:   0x1020,
					LeafFunc:  funcInnerA,
					File:      fileFirst,
					Line:      44,
				})
				return writer
			},
			expectedFiles:   1,
			expectedStrings: uint32(len("shared.cpp") + len("helper")),
			lookups: []lookupExpectation{
				{address: 0x0FFF, found: false},
				{
					address: 0x1000,
					found:   true,
					frames: []Frame{
						{Function: "helper", File: "shared.cpp", Line: 44},
						{Function: "shared.cpp", File: "shared.cpp", Line: 10},
					},
				},
				{address: 0x1020, found: false},
				{address: 0x1FFF, found: false},
				{
					address: 0x200F,
					found:   true,
					frames: []Frame{
						{Function: "helper", File: "shared.cpp", Line: 55},
						{Function: "shared.cpp", File: "shared.cpp", Line: 20},
					},
				},
				{address: 0x2010, found: false},
			},
		},
		{
			name: "maximal uint32 addresses",
			build: func() *Writer {
				writer := NewWriter(testDebugID(), ArchARM, ObjectKindELF)
				fileIdx := writer.AddFile("edge.c")
				lowFunc := writer.AddFunc(FuncInput{
					Name:     "at_zero",
					Parent:   NoParent,
					CallFile: NoFile,
				})
				highFunc := writer.AddFunc(FuncInput{
					Name:     "at_max",
					Parent:   NoParent,
					CallFile: NoFile,
				})
				writer.AddRange(RangeInput{
					StartAddr: 0,
					EndAddr:   1,
					LeafFunc:  lowFunc,
					File:      fileIdx,
					Line:      1,
				})
				writer.AddRange(RangeInput{
					StartAddr: math.MaxUint32 - 1,
					EndAddr:   math.MaxUint32,
					LeafFunc:  highFunc,
					File:      fileIdx,
					Line:      2,
				})
				return writer
			},
			expectedFiles:   1,
			expectedStrings: uint32(len("edge.c") + len("at_zero") + len("at_max")),
			lookups: []lookupExpectation{
				{
					address: 0,
					found:   true,
					frames:  []Frame{{Function: "at_zero", File: "edge.c", Line: 1}},
				},
				{address: 1, found: false},
				{address: math.MaxUint32 - 2, found: false},
				{
					address: math.MaxUint32 - 1,
					found:   true,
					frames:  []Frame{{Function: "at_max", File: "edge.c", Line: 2}},
				},
				{address: math.MaxUint32, found: false},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			data, err := testCase.build().Bytes()
			if err != nil {
				t.Fatalf("Bytes() failed: %v", err)
			}

			reader, err := OpenBytes(data)
			if err != nil {
				t.Fatalf("OpenBytes() failed: %v", err)
			}

			header := reader.Header()
			if header.FormatVersion != FormatVersion {
				t.Errorf("FormatVersion = %d, want %d", header.FormatVersion, FormatVersion)
			}
			if header.FilesCount != testCase.expectedFiles {
				t.Errorf("FilesCount = %d, want %d", header.FilesCount, testCase.expectedFiles)
			}
			if header.StringsSize != testCase.expectedStrings {
				t.Errorf("StringsSize = %d, want %d", header.StringsSize, testCase.expectedStrings)
			}

			for _, query := range testCase.lookups {
				frames, found, lookupErr := reader.Lookup(query.address)
				if lookupErr != nil {
					t.Fatalf("Lookup(%#x) unexpected error: %v", query.address, lookupErr)
				}
				if found != query.found {
					t.Errorf("Lookup(%#x) found = %v, want %v", query.address, found, query.found)
				}
				if !reflect.DeepEqual(frames, query.frames) {
					t.Errorf("Lookup(%#x) frames = %#v, want %#v", query.address, frames, query.frames)
				}
			}
		})
	}
}

func TestHeaderMetadataAndFileOpen(t *testing.T) {
	debugID := testDebugID()
	writer := NewWriter(debugID, ArchARM64, ObjectKindMachO)
	fileIdx := writer.AddFile("app.swift")
	funcIdx := writer.AddFunc(FuncInput{Name: "run", Parent: NoParent, CallFile: NoFile})
	writer.AddRange(RangeInput{
		StartAddr: 0x100,
		EndAddr:   0x200,
		LeafFunc:  funcIdx,
		File:      fileIdx,
		Line:      12,
	})

	filePath := filepath.Join(t.TempDir(), "test.symcache")
	outFile, err := os.Create(filePath)
	if err != nil {
		t.Fatalf("os.Create: %v", err)
	}
	written, err := writer.WriteTo(outFile)
	if err != nil {
		_ = outFile.Close()
		t.Fatalf("WriteTo: %v", err)
	}
	if err := outFile.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	inFile, err := os.Open(filePath)
	if err != nil {
		t.Fatalf("os.Open: %v", err)
	}
	defer func() { _ = inFile.Close() }()

	stat, err := inFile.Stat()
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if stat.Size() != written {
		t.Fatalf("file size %d != written %d", stat.Size(), written)
	}

	reader, err := Open(inFile, stat.Size())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if reader.FormatVersion() != FormatVersion {
		t.Errorf("FormatVersion() = %d, want %d", reader.FormatVersion(), FormatVersion)
	}
	if reader.DebugID() != debugID {
		t.Errorf("DebugID() = %x, want %x", reader.DebugID(), debugID)
	}
	if reader.Arch() != ArchARM64 {
		t.Errorf("Arch() = %v, want %v", reader.Arch(), ArchARM64)
	}
	if reader.ObjectKind() != ObjectKindMachO {
		t.Errorf("ObjectKind() = %v, want %v", reader.ObjectKind(), ObjectKindMachO)
	}

	frames, found, err := reader.Lookup(0x150)
	if err != nil || !found {
		t.Fatalf("Lookup(0x150) = (%v, %v, %v), want found", frames, found, err)
	}
	want := []Frame{{Function: "run", File: "app.swift", Line: 12}}
	if !reflect.DeepEqual(frames, want) {
		t.Errorf("frames = %#v, want %#v", frames, want)
	}
}

func buildFixtureBytes(t *testing.T) ([]byte, Header) {
	t.Helper()
	writer := NewWriter(testDebugID(), ArchARM64, ObjectKindELF)
	fileA := writer.AddFile("alpha.cpp")
	fileB := writer.AddFile("beta.cpp")

	outer := writer.AddFunc(FuncInput{Name: "outer", Parent: NoParent, CallFile: NoFile, CallLine: 0})
	middle := writer.AddFunc(FuncInput{Name: "middle", Parent: outer, CallFile: fileA, CallLine: 10})
	inner := writer.AddFunc(FuncInput{Name: "inner", Parent: middle, CallFile: fileB, CallLine: 20})

	writer.AddRange(RangeInput{StartAddr: 0x1000, EndAddr: 0x1100, LeafFunc: outer, File: fileA, Line: 5})
	writer.AddRange(RangeInput{StartAddr: 0x1100, EndAddr: 0x1200, LeafFunc: inner, File: fileB, Line: 30})

	data, err := writer.Bytes()
	if err != nil {
		t.Fatalf("buildFixtureBytes: %v", err)
	}
	reader, err := OpenBytes(data)
	if err != nil {
		t.Fatalf("buildFixtureBytes OpenBytes: %v", err)
	}
	return data, reader.Header()
}

func TestFailClosedCorruptions(t *testing.T) {
	validBytes, header := buildFixtureBytes(t)

	cloneValid := func() []byte {
		copied := make([]byte, len(validBytes))
		copy(copied, validBytes)
		return copied
	}

	t.Run("nil reader", func(t *testing.T) {
		reader, err := Open(nil, 64)
		if reader != nil || !errors.Is(err, ErrInvalidMagic) {
			t.Fatalf("Open(nil) = (%v, %v), want nil reader and ErrInvalidMagic", reader, err)
		}
	})

	t.Run("magic absent (empty file)", func(t *testing.T) {
		reader, err := OpenBytes(nil)
		if reader != nil || !errors.Is(err, ErrInvalidMagic) {
			t.Fatalf("OpenBytes(nil) = (%v, %v), want nil reader and ErrInvalidMagic", reader, err)
		}
	})

	t.Run("magic absent (short file)", func(t *testing.T) {
		reader, err := OpenBytes([]byte("OBSV"))
		if reader != nil || !errors.Is(err, ErrInvalidMagic) {
			t.Fatalf("OpenBytes(short) = (%v, %v), want nil reader and ErrInvalidMagic", reader, err)
		}
	})

	t.Run("magic wrong", func(t *testing.T) {
		corrupt := cloneValid()
		corrupt[0] = 'X'
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInvalidMagic) {
			t.Fatalf("OpenBytes(bad magic) = (%v, %v), want nil reader and ErrInvalidMagic", reader, err)
		}
	})

	t.Run("truncated header with valid magic", func(t *testing.T) {
		corrupt := cloneValid()[:32]
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrSectionOutOfBounds) {
			t.Fatalf("OpenBytes(truncated header) = (%v, %v), want nil reader and ErrSectionOutOfBounds", reader, err)
		}
	})

	t.Run("format_version newer than supported", func(t *testing.T) {
		corrupt := cloneValid()
		binary.LittleEndian.PutUint32(corrupt[8:12], FormatVersion+7)
		reader, err := OpenBytes(corrupt)
		if reader != nil {
			t.Fatalf("expected nil reader, got %v", reader)
		}
		if !errors.Is(err, ErrVersionTooNew) {
			t.Fatalf("err = %v, want ErrVersionTooNew", err)
		}
		var versionErr *UnsupportedVersionError
		if !errors.As(err, &versionErr) {
			t.Fatalf("err %T does not match *UnsupportedVersionError", err)
		}
		if versionErr.Found != FormatVersion+7 || versionErr.Supported != FormatVersion {
			t.Errorf("UnsupportedVersionError = %+v, want Found=%d Supported=%d", versionErr, FormatVersion+7, FormatVersion)
		}
		message := err.Error()
		if !strings.Contains(message, "8") || !strings.Contains(message, "1") {
			t.Errorf("error message %q should name both found and supported versions", message)
		}
	})

	t.Run("format_version older than supported", func(t *testing.T) {
		corrupt := cloneValid()
		binary.LittleEndian.PutUint32(corrupt[8:12], 0)
		reader, err := OpenBytes(corrupt)
		if reader != nil {
			t.Fatalf("expected nil reader, got %v", reader)
		}
		if !errors.Is(err, ErrVersionTooOld) {
			t.Fatalf("err = %v, want ErrVersionTooOld", err)
		}
		var versionErr *UnsupportedVersionError
		if !errors.As(err, &versionErr) {
			t.Fatalf("err %T does not match *UnsupportedVersionError", err)
		}
		if versionErr.Found != 0 || versionErr.Supported != FormatVersion {
			t.Errorf("UnsupportedVersionError = %+v, want Found=0 Supported=%d", versionErr, FormatVersion)
		}
		if !strings.Contains(err.Error(), "rebuild") {
			t.Errorf("error message %q should report rebuild is needed", err.Error())
		}
	})

	t.Run("section offset out of file bounds", func(t *testing.T) {
		corrupt := cloneValid()
		binary.LittleEndian.PutUint32(corrupt[32:36], uint32(len(corrupt)+16))
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrSectionOutOfBounds) {
			t.Fatalf("OpenBytes(ranges offset OOB) = (%v, %v), want ErrSectionOutOfBounds", reader, err)
		}
	})

	t.Run("section count exceeds file bounds", func(t *testing.T) {
		corrupt := cloneValid()
		binary.LittleEndian.PutUint32(corrupt[36:40], 0xFFFFFFFF)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrSectionOutOfBounds) {
			t.Fatalf("OpenBytes(ranges count overflow) = (%v, %v), want ErrSectionOutOfBounds", reader, err)
		}
	})

	t.Run("section overlaps header", func(t *testing.T) {
		corrupt := cloneValid()
		binary.LittleEndian.PutUint32(corrupt[32:36], 16)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrSectionOutOfBounds) {
			t.Fatalf("OpenBytes(section overlaps header) = (%v, %v), want ErrSectionOutOfBounds", reader, err)
		}
	})

	t.Run("sections overlap each other", func(t *testing.T) {
		corrupt := cloneValid()
		binary.LittleEndian.PutUint32(corrupt[40:44], header.RangesOffset)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrSectionOutOfBounds) {
			t.Fatalf("OpenBytes(overlapping sections) = (%v, %v), want ErrSectionOutOfBounds", reader, err)
		}
	})

	t.Run("ranges not sorted ascending (descending)", func(t *testing.T) {
		corrupt := cloneValid()
		// Swap rel_addr of range[0] (0x1000) and range[1] (0x1100).
		r0 := int(header.RangesOffset)
		r1 := int(header.RangesOffset) + RangeEntrySize
		binary.LittleEndian.PutUint32(corrupt[r0:r0+4], 0x1100)
		binary.LittleEndian.PutUint32(corrupt[r1:r1+4], 0x1000)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrRangesUnsorted) {
			t.Fatalf("OpenBytes(unsorted ranges) = (%v, %v), want ErrRangesUnsorted", reader, err)
		}
	})

	t.Run("ranges not strictly ascending (duplicate addr)", func(t *testing.T) {
		corrupt := cloneValid()
		r1 := int(header.RangesOffset) + RangeEntrySize
		binary.LittleEndian.PutUint32(corrupt[r1:r1+4], 0x1000)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrRangesUnsorted) {
			t.Fatalf("OpenBytes(duplicate range addr) = (%v, %v), want ErrRangesUnsorted", reader, err)
		}
	})

	t.Run("string offset/length exceeding blob in files", func(t *testing.T) {
		corrupt := cloneValid()
		f0 := int(header.FilesOffset)
		binary.LittleEndian.PutUint32(corrupt[f0+4:f0+8], header.StringsSize+1)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrStringOutOfBounds) {
			t.Fatalf("OpenBytes(file string OOB) = (%v, %v), want ErrStringOutOfBounds", reader, err)
		}
	})

	t.Run("string offset/length exceeding blob in funcs with uint32 overflow", func(t *testing.T) {
		corrupt := cloneValid()
		fn0 := int(header.FuncsOffset)
		binary.LittleEndian.PutUint32(corrupt[fn0:fn0+4], 1)
		binary.LittleEndian.PutUint32(corrupt[fn0+4:fn0+8], math.MaxUint32)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrStringOutOfBounds) {
			t.Fatalf("OpenBytes(func string overflow) = (%v, %v), want ErrStringOutOfBounds", reader, err)
		}
	})

	t.Run("parent index out of range", func(t *testing.T) {
		corrupt := cloneValid()
		fn0 := int(header.FuncsOffset)
		binary.LittleEndian.PutUint32(corrupt[fn0+8:fn0+12], header.FuncsCount)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInvalidParent) {
			t.Fatalf("OpenBytes(invalid parent) = (%v, %v), want ErrInvalidParent", reader, err)
		}
	})

	t.Run("inline chain self-cycle", func(t *testing.T) {
		corrupt := cloneValid()
		fn0 := int(header.FuncsOffset)
		binary.LittleEndian.PutUint32(corrupt[fn0+8:fn0+12], 0)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInlineCycle) {
			t.Fatalf("OpenBytes(self cycle) = (%v, %v), want ErrInlineCycle", reader, err)
		}
	})

	t.Run("inline chain multi-node cycle", func(t *testing.T) {
		corrupt := cloneValid()
		// Fixture has inner(2) -> middle(1) -> outer(0) -> NoParent.
		// Point outer(0).parent = 2 to form 0 -> 2 -> 1 -> 0.
		fn0 := int(header.FuncsOffset)
		binary.LittleEndian.PutUint32(corrupt[fn0+8:fn0+12], 2)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInlineCycle) {
			t.Fatalf("OpenBytes(multi-node cycle) = (%v, %v), want ErrInlineCycle", reader, err)
		}
	})

	t.Run("range leaf_func index out of range", func(t *testing.T) {
		corrupt := cloneValid()
		r0 := int(header.RangesOffset)
		binary.LittleEndian.PutUint32(corrupt[r0+4:r0+8], header.FuncsCount)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInvalidFuncIndex) {
			t.Fatalf("OpenBytes(invalid leaf_func) = (%v, %v), want ErrInvalidFuncIndex", reader, err)
		}
	})

	t.Run("range file index out of range", func(t *testing.T) {
		corrupt := cloneValid()
		r0 := int(header.RangesOffset)
		binary.LittleEndian.PutUint32(corrupt[r0+8:r0+12], header.FilesCount)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInvalidFileIndex) {
			t.Fatalf("OpenBytes(invalid range file) = (%v, %v), want ErrInvalidFileIndex", reader, err)
		}
	})

	t.Run("func call_file index out of range", func(t *testing.T) {
		corrupt := cloneValid()
		fn1 := int(header.FuncsOffset) + FuncEntrySize
		binary.LittleEndian.PutUint32(corrupt[fn1+12:fn1+16], header.FilesCount)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInvalidFileIndex) {
			t.Fatalf("OpenBytes(invalid call_file) = (%v, %v), want ErrInvalidFileIndex", reader, err)
		}
	})

	t.Run("missing terminator range entry", func(t *testing.T) {
		corrupt := cloneValid()
		lastRange := int(header.RangesOffset) + int(header.RangesCount-1)*RangeEntrySize
		binary.LittleEndian.PutUint32(corrupt[lastRange+4:lastRange+8], 0)
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrMissingTerminator) {
			t.Fatalf("OpenBytes(missing terminator) = (%v, %v), want ErrMissingTerminator", reader, err)
		}
	})

	t.Run("invalid UTF-8 in file path", func(t *testing.T) {
		corrupt := cloneValid()
		fileEntry := decodeFileRecord(corrupt[header.FilesOffset : header.FilesOffset+FileEntrySize])
		corrupt[header.StringsOffset+fileEntry.pathOffset] = 0xff
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInvalidUTF8) {
			t.Fatalf("OpenBytes(invalid file UTF-8) = (%v, %v), want ErrInvalidUTF8", reader, err)
		}
	})

	t.Run("invalid UTF-8 in function name", func(t *testing.T) {
		corrupt := cloneValid()
		funcEntry := decodeFuncRecord(corrupt[header.FuncsOffset : header.FuncsOffset+FuncEntrySize])
		corrupt[header.StringsOffset+funcEntry.nameOffset] = 0xff
		reader, err := OpenBytes(corrupt)
		if reader != nil || !errors.Is(err, ErrInvalidUTF8) {
			t.Fatalf("OpenBytes(invalid func UTF-8) = (%v, %v), want ErrInvalidUTF8", reader, err)
		}
	})

	t.Run("invalid UTF-8 mid-codepoint slice in function name", func(t *testing.T) {
		writer := NewWriter(testDebugID(), ArchARM64, ObjectKindELF)
		fileIdx := writer.AddFile("café.cpp")
		funcIdx := writer.AddFunc(FuncInput{Name: "café", Parent: NoParent, CallFile: NoFile})
		writer.AddRange(RangeInput{StartAddr: 0x100, EndAddr: 0x200, LeafFunc: funcIdx, File: fileIdx, Line: 1})
		encoded, err := writer.Bytes()
		if err != nil {
			t.Fatalf("Bytes(): %v", err)
		}
		validReader, err := OpenBytes(encoded)
		if err != nil {
			t.Fatalf("OpenBytes(): %v", err)
		}
		hdr := validReader.Header()
		// "café" is bytes 'c','a','f',0xc3,0xa9; slicing length 4 cuts off the trailing byte of 'é'.
		funcOff := int(hdr.FuncsOffset)
		binary.LittleEndian.PutUint32(encoded[funcOff+4:funcOff+8], 4)
		reader, err := OpenBytes(encoded)
		if reader != nil || !errors.Is(err, ErrInvalidUTF8) {
			t.Fatalf("OpenBytes(mid-codepoint slice) = (%v, %v), want ErrInvalidUTF8", reader, err)
		}
	})
}

func TestWriterValidation(t *testing.T) {
	t.Run("empty or inverted range", func(t *testing.T) {
		writer := NewWriter(testDebugID(), ArchARM64, ObjectKindELF)
		fn := writer.AddFunc(FuncInput{Name: "f", Parent: NoParent, CallFile: NoFile})
		writer.AddRange(RangeInput{StartAddr: 0x100, EndAddr: 0x100, LeafFunc: fn, File: NoFile})
		if _, err := writer.Bytes(); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("overlapping ranges", func(t *testing.T) {
		writer := NewWriter(testDebugID(), ArchARM64, ObjectKindELF)
		fn := writer.AddFunc(FuncInput{Name: "f", Parent: NoParent, CallFile: NoFile})
		writer.AddRange(RangeInput{StartAddr: 0x100, EndAddr: 0x200, LeafFunc: fn, File: NoFile})
		writer.AddRange(RangeInput{StartAddr: 0x180, EndAddr: 0x280, LeafFunc: fn, File: NoFile})
		if _, err := writer.Bytes(); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("parent cycle rejected on write", func(t *testing.T) {
		writer := NewWriter(testDebugID(), ArchARM64, ObjectKindELF)
		writer.AddFunc(FuncInput{Name: "a", Parent: 1, CallFile: NoFile})
		writer.AddFunc(FuncInput{Name: "b", Parent: 0, CallFile: NoFile})
		if _, err := writer.Bytes(); !errors.Is(err, ErrInlineCycle) {
			t.Fatalf("err = %v, want ErrInlineCycle", err)
		}
	})

	t.Run("invalid UTF-8 file path rejected on write", func(t *testing.T) {
		writer := NewWriter(testDebugID(), ArchARM64, ObjectKindELF)
		writer.AddFile("bad\xffpath.cpp")
		if _, err := writer.Bytes(); !errors.Is(err, ErrInvalidUTF8) || !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidUTF8 and ErrInvalidInput", err)
		}
	})

	t.Run("invalid UTF-8 function name rejected on write", func(t *testing.T) {
		writer := NewWriter(testDebugID(), ArchARM64, ObjectKindELF)
		writer.AddFunc(FuncInput{Name: "bad\xffFunc", Parent: NoParent, CallFile: NoFile})
		if _, err := writer.Bytes(); !errors.Is(err, ErrInvalidUTF8) || !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("err = %v, want ErrInvalidUTF8 and ErrInvalidInput", err)
		}
	})
}

func TestDeterminism(t *testing.T) {
	build := func() *Writer {
		writer := NewWriter(testDebugID(), ArchARM64, ObjectKindMachO)
		fileA := writer.AddFile("src/a.cpp")
		fileB := writer.AddFile("src/b.cpp")
		_ = writer.AddFile("src/a.cpp")

		fn0 := writer.AddFunc(FuncInput{Name: "root", Parent: NoParent, CallFile: NoFile})
		fn1 := writer.AddFunc(FuncInput{Name: "mid", Parent: fn0, CallFile: fileA, CallLine: 11})
		fn2 := writer.AddFunc(FuncInput{Name: "leaf", Parent: fn1, CallFile: fileB, CallLine: 22})

		writer.AddRange(RangeInput{StartAddr: 0x3000, EndAddr: 0x3100, LeafFunc: fn2, File: fileB, Line: 33})
		writer.AddRange(RangeInput{StartAddr: 0x1000, EndAddr: 0x1200, LeafFunc: fn0, File: fileA, Line: 1})
		return writer
	}

	firstWriter := build()
	firstRun, err := firstWriter.Bytes()
	if err != nil {
		t.Fatalf("first Bytes(): %v", err)
	}
	repeatRun, err := firstWriter.Bytes()
	if err != nil {
		t.Fatalf("repeat Bytes(): %v", err)
	}
	secondRun, err := build().Bytes()
	if err != nil {
		t.Fatalf("second Bytes(): %v", err)
	}

	if !bytes.Equal(firstRun, secondRun) {
		t.Fatalf("two independent Writer runs produced different bytes (%d vs %d)", len(firstRun), len(secondRun))
	}
	if !bytes.Equal(firstRun, repeatRun) {
		t.Fatalf("repeated WriteTo on same Writer produced different bytes")
	}
}

func TestConcurrentLookupRace(t *testing.T) {
	data, _ := buildFixtureBytes(t)

	memReader, err := OpenBytes(data)
	if err != nil {
		t.Fatalf("OpenBytes: %v", err)
	}

	filePath := filepath.Join(t.TempDir(), "concurrent.symcache")
	if err := os.WriteFile(filePath, data, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	file, err := os.Open(filePath)
	if err != nil {
		t.Fatalf("Open file: %v", err)
	}
	defer func() { _ = file.Close() }()

	fileReader, err := Open(file, int64(len(data)))
	if err != nil {
		t.Fatalf("Open(file): %v", err)
	}

	for name, reader := range map[string]*Reader{"bytes": memReader, "file": fileReader} {
		t.Run(name, func(t *testing.T) {
			const workers = 16
			const iterations = 200

			var waitGroup sync.WaitGroup
			waitGroup.Add(workers)
			for worker := range workers {
				go func(workerID int) {
					defer waitGroup.Done()
					for iter := range iterations {
						switch (workerID + iter) % 4 {
						case 0:
							frames, found, lookupErr := reader.Lookup(0x1050)
							if lookupErr != nil || !found || len(frames) != 1 || frames[0].Function != "outer" {
								t.Errorf("unexpected result for 0x1050: (%v, %v, %v)", frames, found, lookupErr)
								return
							}
						case 1:
							frames, found, lookupErr := reader.Lookup(0x1150)
							if lookupErr != nil || !found || len(frames) != 3 || frames[0].Function != "inner" || frames[2].Function != "outer" {
								t.Errorf("unexpected result for 0x1150: (%v, %v, %v)", frames, found, lookupErr)
								return
							}
						case 2:
							frames, found, lookupErr := reader.Lookup(0x0500)
							if lookupErr != nil || found || frames != nil {
								t.Errorf("unexpected result for 0x0500: (%v, %v, %v)", frames, found, lookupErr)
								return
							}
						case 3:
							frames, found, lookupErr := reader.Lookup(0x1200)
							if lookupErr != nil || found || frames != nil {
								t.Errorf("unexpected result for 0x1200: (%v, %v, %v)", frames, found, lookupErr)
								return
							}
						}
					}
				}(worker)
			}
			waitGroup.Wait()
		})
	}
}

func TestEnumStringers(t *testing.T) {
	if got := ArchARM64.String(); got != "arm64" {
		t.Errorf("ArchARM64.String() = %q, want arm64", got)
	}
	if got := Arch(99).String(); got != "arch(99)" {
		t.Errorf("Arch(99).String() = %q, want arch(99)", got)
	}
	if got := ObjectKindMachO.String(); got != "macho" {
		t.Errorf("ObjectKindMachO.String() = %q, want macho", got)
	}
	if got := ObjectKindELF.String(); got != "elf" {
		t.Errorf("ObjectKindELF.String() = %q, want elf", got)
	}
	if got := ObjectKind(42).String(); got != "object_kind(42)" {
		t.Errorf("ObjectKind(42).String() = %q, want object_kind(42)", got)
	}
}
