// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symcache

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type countingReaderAt struct {
	io.ReaderAt
	calls, bytesRead, largestRead int
}

func (r *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	r.calls++
	r.bytesRead += n
	r.largestRead = max(r.largestRead, len(p))
	return n, err
}

func TestOpenStringReads(t *testing.T) {
	const count = 16384
	function := func(i int) FuncInput {
		return FuncInput{
			Name:     fmt.Sprintf("engine::scene::Renderer<Material%05d>::draw_geometry(const Transform&, double)", i),
			Parent:   NoParent,
			CallFile: NoFile,
		}
	}
	for _, mode := range []string{"files", "functions", "interleaved"} {
		t.Run(mode, func(t *testing.T) {
			writer := NewWriter(testDebugID(), ArchAMD64, ObjectKindPE)
			for i := range count {
				if mode == "files" {
					writer.AddFile(fmt.Sprintf("engine/scene/renderer/material_%05d.cpp", i))
					continue
				}
				writer.AddFunc(function(i))
				if mode == "interleaved" && i >= count/2 {
					// Alternate new names with eight earlier names spaced more than
					// a chunk apart, in a different order from the string table.
					writer.AddFunc(function((i * 5 % 8) * 1024))
				}
			}
			data, err := writer.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "large.symcache")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()

			source := &countingReaderAt{ReaderAt: file}
			reader, err := Open(source, int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			header := reader.Header()
			t.Logf("%d files, %d functions, %d bytes: %d ReadAt calls, %d bytes read",
				header.FilesCount, header.FuncsCount, len(data), source.calls, source.bytesRead)
			if source.calls > count/100 {
				t.Errorf("Open made %d reads, want at most %d", source.calls, count/100)
			}
			if source.largestRead > validationChunkBytes {
				t.Errorf("Open requested %d bytes in one read, want at most %d", source.largestRead, validationChunkBytes)
			}
			// Every byte is referenced. Allow one reread of each distant
			// name per record batch, without reading across the gaps.
			maxBytes := len(data)
			if mode == "interleaved" {
				const batch = validationChunkBytes / FuncEntrySize
				batches := (int(header.FuncsCount) + batch - 1) / batch
				maxBytes += batches * 8 * len(function(0).Name)
			}
			if source.bytesRead < len(data) || source.bytesRead > maxBytes {
				t.Errorf("Open read %d bytes, want %d to %d", source.bytesRead, len(data), maxBytes)
			}
		})
	}
}

func TestOpenOversizedStrings(t *testing.T) {
	for split := 1; split < 4; split++ {
		t.Run(fmt.Sprintf("split after byte %d", split), func(t *testing.T) {
			// Split a four-byte rune across two reads, then cross another boundary.
			value := strings.Repeat("a", validationChunkBytes-split) + "🌍" + strings.Repeat("b", validationChunkBytes)
			writer := NewWriter(testDebugID(), ArchAMD64, ObjectKindPE)
			file := writer.AddFile(value)
			function := writer.AddFunc(FuncInput{Name: value, Parent: NoParent, CallFile: NoFile})
			writer.AddRange(RangeInput{StartAddr: 1, EndAddr: 2, LeafFunc: function, File: file})
			data, err := writer.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			source := &countingReaderAt{ReaderAt: bytes.NewReader(data)}
			reader, err := Open(source, int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			if source.largestRead > validationChunkBytes {
				t.Errorf("Open requested %d bytes in one read, want at most %d", source.largestRead, validationChunkBytes)
			}
			frames, found, err := reader.Lookup(1)
			if err != nil || !found || len(frames) != 1 || frames[0].File != value || frames[0].Function != value {
				t.Fatalf("Lookup failed to reproduce oversized path and name: found %t, error %v", found, err)
			}
			start := int(reader.Header().StringsOffset)
			for index, replacement := range map[int]byte{
				validationChunkBytes - 1: 0xff,
				validationChunkBytes:     'x',  // missing continuation after a split
				len(value) - 1:           0xc3, // incomplete final rune
			} {
				corrupt := bytes.Clone(data)
				corrupt[start+index] = replacement
				if got, err := OpenBytes(corrupt); got != nil || !errors.Is(err, ErrInvalidUTF8) {
					t.Errorf("bad byte at %d: got (%v, %v), want nil and ErrInvalidUTF8", index, got, err)
				}
			}
			fail := failingReaderAt{bytes.NewReader(data), int64(start + validationChunkBytes), io.ErrClosedPipe}
			if got, err := Open(fail, int64(len(data))); got != nil || !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("failed read after split: got (%v, %v), want nil and io.ErrClosedPipe", got, err)
			}
		})
	}
}

func TestOpenValidatesSharedSpansIndependently(t *testing.T) {
	writer := NewWriter(testDebugID(), ArchAMD64, ObjectKindPE)
	for _, name := range []string{"café", "other", "", "café"} {
		writer.AddFunc(FuncInput{Name: name, Parent: NoParent, CallFile: NoFile})
	}
	data, err := writer.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	// The entire blob remains valid UTF-8, but the last reference now
	// starts or ends inside a character of the first name.
	for _, span := range []stringRef{{offset: 0, length: 4}, {offset: 4, length: 1}} {
		corrupt := bytes.Clone(data)
		entry := corrupt[reader.Header().FuncsOffset+3*FuncEntrySize:]
		record := decodeFuncRecord(entry)
		record.nameOffset, record.nameLength = span.offset, span.length
		encodeFuncRecord(entry, record)
		if got, err := OpenBytes(corrupt); got != nil || !errors.Is(err, ErrInvalidUTF8) || !strings.Contains(err.Error(), "function 3 name") {
			t.Errorf("span %+v: got (%v, %v), want nil and ErrInvalidUTF8 for function 3", span, got, err)
		}
	}
}

type failingReaderAt struct {
	io.ReaderAt
	failAt int64
	err    error
}

func (r failingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off <= r.failAt && r.failAt < off+int64(len(p)) {
		n, _ := r.ReaderAt.ReadAt(p[:r.failAt-off], off)
		return n, r.err
	}
	return r.ReaderAt.ReadAt(p, off)
}

func TestOpenStringReadFailure(t *testing.T) {
	data, header := buildFixtureBytes(t)
	for _, tc := range []struct {
		name string
		at   int64
		err  error
		want error
	}{
		{"file path", int64(header.StringsOffset) + 2, io.ErrClosedPipe, io.ErrClosedPipe},
		{"last function", int64(len(data)) - 1, io.EOF, io.EOF},
		{"short read without error", int64(len(data)) - 1, nil, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := failingReaderAt{bytes.NewReader(data), tc.at, tc.err}
			if reader, err := Open(source, int64(len(data))); reader != nil || !errors.Is(err, tc.want) {
				t.Fatalf("Open = (%v, %v), want nil and %v", reader, err, tc.want)
			}
		})
	}
}
