// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symcache

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"slices"
	"unicode/utf8"
)

const validationChunkBytes = 64 * 1024

// Reader performs concurrent-safe, stateless address lookups against a validated symcache.
type Reader struct {
	source io.ReaderAt
	header Header
}

// OpenBytes validates and opens a symcache backed by an in-memory or memory-mapped byte slice.
func OpenBytes(data []byte) (*Reader, error) {
	return Open(bytes.NewReader(data), int64(len(data)))
}

// Open validates the entire symcache at open time and returns an immutable Reader.
// On any validation or I/O error, Open returns a nil Reader.
func Open(source io.ReaderAt, size int64) (*Reader, error) {
	if source == nil {
		return nil, fmt.Errorf("%w: nil reader", ErrInvalidMagic)
	}
	if size < int64(len(Magic)) {
		return nil, fmt.Errorf("%w: file size %d shorter than magic", ErrInvalidMagic, size)
	}

	var magicBuffer [len(Magic)]byte
	if err := readExactAt(source, magicBuffer[:], 0); err != nil {
		return nil, err
	}
	if string(magicBuffer[:]) != Magic {
		return nil, fmt.Errorf("%w: got %q", ErrInvalidMagic, string(magicBuffer[:]))
	}

	if size < HeaderSize {
		return nil, fmt.Errorf("%w: file size %d shorter than %d-byte header", ErrSectionOutOfBounds, size, HeaderSize)
	}

	var headerBuffer [HeaderSize]byte
	copy(headerBuffer[:len(Magic)], magicBuffer[:])
	if err := readExactAt(source, headerBuffer[len(Magic):], int64(len(Magic))); err != nil {
		return nil, err
	}

	header := decodeHeader(headerBuffer[:])
	if header.FormatVersion != FormatVersion {
		return nil, &UnsupportedVersionError{
			Found:     header.FormatVersion,
			Supported: FormatVersion,
		}
	}

	if err := validateSectionBounds(header, uint64(size)); err != nil {
		return nil, err
	}

	if err := validateFilesSection(source, header); err != nil {
		return nil, err
	}

	if err := validateFuncsSection(source, header); err != nil {
		return nil, err
	}

	if err := validateRangesSection(source, header); err != nil {
		return nil, err
	}

	return &Reader{
		source: source,
		header: header,
	}, nil
}

// Header returns a copy of the validated symcache header.
func (r *Reader) Header() Header {
	return r.header
}

// FormatVersion returns the symcache format version from the header.
func (r *Reader) FormatVersion() uint32 {
	return r.header.FormatVersion
}

// DebugID returns the 16-byte debug object identifier from the header.
func (r *Reader) DebugID() [16]byte {
	return r.header.DebugID
}

// Arch returns the CPU architecture recorded in the header.
func (r *Reader) Arch() Arch {
	return r.header.Arch
}

// ObjectKind returns the binary container format recorded in the header.
func (r *Reader) ObjectKind() ObjectKind {
	return r.header.ObjectKind
}

// Lookup resolves an image-relative address to its full stack frame chain, innermost frame first.
// Addresses below the first range, in a gap, or at/after the terminator return (nil, false, nil).
func (r *Reader) Lookup(relativeAddr uint32) ([]Frame, bool, error) {
	if r.header.RangesCount == 0 {
		return nil, false, nil
	}

	low := uint32(0)
	high := r.header.RangesCount
	var matched rangeRecord
	hasMatch := false

	for low < high {
		mid := low + (high-low)/2
		entry, err := r.readRange(mid)
		if err != nil {
			return nil, false, err
		}
		if entry.relAddr <= relativeAddr {
			matched = entry
			hasMatch = true
			low = mid + 1
		} else {
			high = mid
		}
	}

	if !hasMatch {
		return nil, false, nil
	}

	matchedIndex := low - 1
	if matchedIndex == r.header.RangesCount-1 || matched.leafFunc == NoFunc {
		return nil, false, nil
	}

	var frames []Frame
	funcIndex := matched.leafFunc
	fileIndex := matched.file
	line := matched.line

	for {
		fn, err := r.readFunc(funcIndex)
		if err != nil {
			return nil, false, err
		}
		funcName, err := r.readString(fn.nameOffset, fn.nameLength)
		if err != nil {
			return nil, false, err
		}
		var filePath string
		if fileIndex != NoFile {
			fileEntry, err := r.readFile(fileIndex)
			if err != nil {
				return nil, false, err
			}
			filePath, err = r.readString(fileEntry.pathOffset, fileEntry.pathLength)
			if err != nil {
				return nil, false, err
			}
		}

		frames = append(frames, Frame{
			Function: funcName,
			File:     filePath,
			Line:     line,
		})

		if fn.parent == NoParent {
			break
		}
		funcIndex = fn.parent
		fileIndex = fn.callFile
		line = fn.callLine
	}

	return frames, true, nil
}

func (r *Reader) readRange(index uint32) (rangeRecord, error) {
	var buffer [RangeEntrySize]byte
	offset := int64(r.header.RangesOffset) + int64(index)*RangeEntrySize
	if err := readExactAt(r.source, buffer[:], offset); err != nil {
		return rangeRecord{}, err
	}
	return decodeRangeRecord(buffer[:]), nil
}

func (r *Reader) readFunc(index uint32) (funcRecord, error) {
	var buffer [FuncEntrySize]byte
	offset := int64(r.header.FuncsOffset) + int64(index)*FuncEntrySize
	if err := readExactAt(r.source, buffer[:], offset); err != nil {
		return funcRecord{}, err
	}
	return decodeFuncRecord(buffer[:]), nil
}

func (r *Reader) readFile(index uint32) (fileRecord, error) {
	var buffer [FileEntrySize]byte
	offset := int64(r.header.FilesOffset) + int64(index)*FileEntrySize
	if err := readExactAt(r.source, buffer[:], offset); err != nil {
		return fileRecord{}, err
	}
	return decodeFileRecord(buffer[:]), nil
}

func (r *Reader) readString(offset uint32, length uint32) (string, error) {
	if length == 0 {
		return "", nil
	}
	buffer := make([]byte, length)
	fileOffset := int64(r.header.StringsOffset) + int64(offset)
	if err := readExactAt(r.source, buffer, fileOffset); err != nil {
		return "", err
	}
	return string(buffer), nil
}

type sectionSpan struct {
	name  string
	start uint64
	end   uint64
}

func validateSectionBounds(header Header, fileSize uint64) error {
	sections := []struct {
		name      string
		offset    uint32
		count     uint32
		entrySize uint64
	}{
		{name: "ranges", offset: header.RangesOffset, count: header.RangesCount, entrySize: RangeEntrySize},
		{name: "funcs", offset: header.FuncsOffset, count: header.FuncsCount, entrySize: FuncEntrySize},
		{name: "files", offset: header.FilesOffset, count: header.FilesCount, entrySize: FileEntrySize},
		{name: "strings", offset: header.StringsOffset, count: header.StringsSize, entrySize: 1},
	}

	spans := make([]sectionSpan, 0, len(sections))
	for _, section := range sections {
		start := uint64(section.offset)
		byteLength := uint64(section.count) * section.entrySize
		end := start + byteLength
		if end < start {
			return fmt.Errorf("%w: %s section size overflow", ErrSectionOutOfBounds, section.name)
		}
		if start > fileSize || end > fileSize {
			return fmt.Errorf("%w: %s section [%d, %d) exceeds file size %d", ErrSectionOutOfBounds, section.name, start, end, fileSize)
		}
		if byteLength > 0 {
			if start < HeaderSize {
				return fmt.Errorf("%w: %s section starts at %d inside header", ErrSectionOutOfBounds, section.name, start)
			}
			spans = append(spans, sectionSpan{name: section.name, start: start, end: end})
		}
	}

	slices.SortFunc(spans, func(a sectionSpan, b sectionSpan) int {
		return cmp.Compare(a.start, b.start)
	})
	for index := 1; index < len(spans); index++ {
		if spans[index].start < spans[index-1].end {
			return fmt.Errorf("%w: sections %s and %s overlap", ErrSectionOutOfBounds, spans[index-1].name, spans[index].name)
		}
	}

	return nil
}

func validateFilesSection(source io.ReaderAt, header Header) error {
	if header.FilesCount == 0 {
		return nil
	}
	stringsSize := uint64(header.StringsSize)
	entriesPerChunk := uint32(validationChunkBytes / FileEntrySize)
	chunk := make([]byte, validationChunkBytes)
	paths := make([]validationSpan, min(entriesPerChunk, header.FilesCount))

	for start := uint32(0); start < header.FilesCount; start += entriesPerChunk {
		batch := min(entriesPerChunk, header.FilesCount-start)
		slice := chunk[:int(batch)*FileEntrySize]
		fileOffset := int64(header.FilesOffset) + int64(start)*FileEntrySize
		if err := readExactAt(source, slice, fileOffset); err != nil {
			return err
		}
		for item := range batch {
			record := decodeFileRecord(slice[int(item)*FileEntrySize : int(item+1)*FileEntrySize])
			if uint64(record.pathOffset)+uint64(record.pathLength) > stringsSize {
				return fmt.Errorf("%w: file %d path [%d, +%d) exceeds strings size %d", ErrStringOutOfBounds, start+item, record.pathOffset, record.pathLength, stringsSize)
			}
			paths[item] = validationSpan{record.pathOffset, record.pathOffset + record.pathLength, start + item}
		}
		if index, err := validateUTF8Spans(source, header.StringsOffset, paths[:batch], chunk); err != nil {
			return fmt.Errorf("%w: file %d path", err, index)
		}
	}
	return nil
}

func validateFuncsSection(source io.ReaderAt, header Header) error {
	if header.FuncsCount == 0 {
		return nil
	}
	stringsSize := uint64(header.StringsSize)
	parents := make([]uint32, header.FuncsCount)
	entriesPerChunk := uint32(validationChunkBytes / FuncEntrySize)
	chunk := make([]byte, validationChunkBytes)
	names := make([]validationSpan, min(entriesPerChunk, header.FuncsCount))

	for start := uint32(0); start < header.FuncsCount; start += entriesPerChunk {
		batch := min(entriesPerChunk, header.FuncsCount-start)
		slice := chunk[:int(batch)*FuncEntrySize]
		fileOffset := int64(header.FuncsOffset) + int64(start)*FuncEntrySize
		if err := readExactAt(source, slice, fileOffset); err != nil {
			return err
		}
		for item := range batch {
			funcIndex := start + item
			record := decodeFuncRecord(slice[int(item)*FuncEntrySize : int(item+1)*FuncEntrySize])
			if uint64(record.nameOffset)+uint64(record.nameLength) > stringsSize {
				return fmt.Errorf("%w: function %d name [%d, +%d) exceeds strings size %d", ErrStringOutOfBounds, funcIndex, record.nameOffset, record.nameLength, stringsSize)
			}
			names[item] = validationSpan{record.nameOffset, record.nameOffset + record.nameLength, funcIndex}
			if record.parent != NoParent && record.parent >= header.FuncsCount {
				return fmt.Errorf("%w: function %d parent %d >= %d", ErrInvalidParent, funcIndex, record.parent, header.FuncsCount)
			}
			if record.callFile != NoFile && record.callFile >= header.FilesCount {
				return fmt.Errorf("%w: function %d call file %d >= %d", ErrInvalidFileIndex, funcIndex, record.callFile, header.FilesCount)
			}
			parents[funcIndex] = record.parent
		}
		if index, err := validateUTF8Spans(source, header.StringsOffset, names[:batch], chunk); err != nil {
			return fmt.Errorf("%w: function %d name", err, index)
		}
	}

	return detectParentCycles(parents)
}

// validationSpan holds a bounds-checked string interval and its original record index.
type validationSpan struct {
	start, end, index uint32
}

// validateUTF8Spans reuses one decoded record chunk as string scratch. Ordering
// the references by offset groups distant repeats without breaking contiguous
// runs of new names. Never read across a gap between referenced spans.
func validateUTF8Spans(source io.ReaderAt, stringsOffset uint32, spans []validationSpan, scratch []byte) (uint32, error) {
	slices.SortFunc(spans, func(a, b validationSpan) int {
		if c := cmp.Compare(a.start, b.start); c != 0 {
			return c
		}
		return cmp.Compare(a.end, b.end)
	})
	spans = slices.CompactFunc(spans, func(a, b validationSpan) bool {
		return a.start == b.start && a.end == b.end
	})

	for len(spans) > 0 {
		first := spans[0]
		start, end := first.start, first.end
		if start == end {
			spans = spans[1:]
			continue
		}
		offset := int64(stringsOffset) + int64(start)
		if end-start > uint32(len(scratch)) {
			if err := validateLongString(source, offset, end-start, scratch); err != nil {
				return first.index, err
			}
			spans = spans[1:]
			continue
		}

		count := 1
		for count < len(spans) {
			next := spans[count]
			if next.start > end || next.end-start > uint32(len(scratch)) {
				break
			}
			end = max(end, next.end)
			count++
		}
		if err := readExactAt(source, scratch[:end-start], offset); err != nil {
			return first.index, err
		}
		// A valid run can still contain a reference that cuts a rune in half.
		for _, span := range spans[:count] {
			if !utf8.Valid(scratch[span.start-start : span.end-start]) {
				return span.index, ErrInvalidUTF8
			}
		}
		spans = spans[count:]
	}
	return 0, nil
}

func validateLongString(source io.ReaderAt, offset int64, remaining uint32, scratch []byte) error {
	carry := 0
	for remaining > 0 {
		n := min(remaining, uint32(len(scratch)-carry))
		chunk := scratch[:carry+int(n)]
		if err := readExactAt(source, chunk[carry:], offset); err != nil {
			return err
		}
		offset += int64(n)
		remaining -= n

		// Only an incomplete final rune may carry into the next chunk.
		end := len(chunk)
		if remaining > 0 {
			last := end - 1
			for last > 0 && !utf8.RuneStart(chunk[last]) {
				last--
			}
			if !utf8.FullRune(chunk[last:]) {
				end = last
			}
		}
		if !utf8.Valid(chunk[:end]) {
			return ErrInvalidUTF8
		}
		carry = copy(scratch, chunk[end:])
	}
	return nil
}

func validateRangesSection(source io.ReaderAt, header Header) error {
	if header.RangesCount == 0 {
		return nil
	}
	entriesPerChunk := uint32(validationChunkBytes / RangeEntrySize)
	chunk := make([]byte, int(entriesPerChunk)*RangeEntrySize)

	var previousAddr uint32
	var lastLeafFunc uint32

	for start := uint32(0); start < header.RangesCount; start += entriesPerChunk {
		batch := min(entriesPerChunk, header.RangesCount-start)
		slice := chunk[:int(batch)*RangeEntrySize]
		fileOffset := int64(header.RangesOffset) + int64(start)*RangeEntrySize
		if err := readExactAt(source, slice, fileOffset); err != nil {
			return err
		}
		for item := range batch {
			rangeIndex := start + item
			record := decodeRangeRecord(slice[int(item)*RangeEntrySize : int(item+1)*RangeEntrySize])
			if rangeIndex > 0 && record.relAddr <= previousAddr {
				return fmt.Errorf("%w: range %d address %#x <= previous %#x", ErrRangesUnsorted, rangeIndex, record.relAddr, previousAddr)
			}
			if record.leafFunc != NoFunc && record.leafFunc >= header.FuncsCount {
				return fmt.Errorf("%w: range %d leaf function %d >= %d", ErrInvalidFuncIndex, rangeIndex, record.leafFunc, header.FuncsCount)
			}
			if record.file != NoFile && record.file >= header.FilesCount {
				return fmt.Errorf("%w: range %d file %d >= %d", ErrInvalidFileIndex, rangeIndex, record.file, header.FilesCount)
			}
			previousAddr = record.relAddr
			lastLeafFunc = record.leafFunc
		}
	}

	if lastLeafFunc != NoFunc {
		return fmt.Errorf("%w: final range entry has leaf_func=%d instead of terminator", ErrMissingTerminator, lastLeafFunc)
	}

	return nil
}

func readExactAt(source io.ReaderAt, destination []byte, offset int64) error {
	readCount, err := source.ReadAt(destination, offset)
	if err != nil {
		if err == io.EOF && readCount == len(destination) {
			return nil
		}
		return err
	}
	if readCount != len(destination) {
		return io.ErrUnexpectedEOF
	}
	return nil
}
