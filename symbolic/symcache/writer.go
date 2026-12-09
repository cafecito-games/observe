// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symcache

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"math"
	"slices"
	"unicode/utf8"
)

// FuncInput describes a function record to add to a symcache Writer.
type FuncInput struct {
	Name     string
	Parent   uint32
	CallFile uint32
	CallLine uint32
}

// RangeInput describes a half-open image-relative address range [StartAddr, EndAddr)
// to add to a symcache Writer.
type RangeInput struct {
	StartAddr uint32
	EndAddr   uint32
	LeafFunc  uint32
	File      uint32
	Line      uint32
}

// Writer constructs a deterministic binary symcache with deduplicated files and UTF-8 strings.
type Writer struct {
	debugID    [16]byte
	arch       Arch
	objectKind ObjectKind

	files       []string
	fileIndices map[string]uint32
	funcs       []FuncInput
	ranges      []RangeInput
}

// NewWriter creates a new symcache Writer for the given debug object metadata.
func NewWriter(debugID [16]byte, arch Arch, objectKind ObjectKind) *Writer {
	return &Writer{
		debugID:     debugID,
		arch:        arch,
		objectKind:  objectKind,
		fileIndices: make(map[string]uint32),
	}
}

// AddFile registers a source file path and returns its stable file index.
// Duplicate paths are deduplicated and return the previously assigned index.
func (w *Writer) AddFile(path string) uint32 {
	if index, exists := w.fileIndices[path]; exists {
		return index
	}
	index := uint32(len(w.files))
	w.files = append(w.files, path)
	w.fileIndices[path] = index
	return index
}

// AddFunc registers a function record and returns its stable function index.
func (w *Writer) AddFunc(input FuncInput) uint32 {
	index := uint32(len(w.funcs))
	w.funcs = append(w.funcs, input)
	return index
}

// AddRange appends an image-relative address range [StartAddr, EndAddr).
// Ranges may be added in any order; WriteTo sorts and validates them.
func (w *Writer) AddRange(input RangeInput) {
	w.ranges = append(w.ranges, input)
}

// Bytes serializes the symcache into a newly allocated byte slice.
func (w *Writer) Bytes() ([]byte, error) {
	var buffer bytes.Buffer
	if _, err := w.WriteTo(&buffer); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// WriteTo validates all records and writes the deterministic binary symcache to output.
// WriteTo does not mutate the Writer's recorded inputs, so repeated calls produce identical bytes.
func (w *Writer) WriteTo(output io.Writer) (int64, error) {
	if len(w.files) > math.MaxUint32-1 {
		return 0, fmt.Errorf("%w: file count %d exceeds maximum", ErrInvalidInput, len(w.files))
	}
	if len(w.funcs) > math.MaxUint32-1 {
		return 0, fmt.Errorf("%w: function count %d exceeds maximum", ErrInvalidInput, len(w.funcs))
	}

	fileCount := uint32(len(w.files))
	funcCount := uint32(len(w.funcs))

	if err := validateWriterFuncs(w.funcs, funcCount, fileCount); err != nil {
		return 0, err
	}

	rangeRecords, err := buildRangeRecords(w.ranges, funcCount, fileCount)
	if err != nil {
		return 0, err
	}

	stringTable := newStringTable()

	fileRecords := make([]fileRecord, len(w.files))
	for index, path := range w.files {
		offset, length, err := stringTable.intern(path)
		if err != nil {
			return 0, err
		}
		fileRecords[index] = fileRecord{
			pathOffset: offset,
			pathLength: length,
		}
	}

	funcRecords := make([]funcRecord, len(w.funcs))
	for index, fn := range w.funcs {
		offset, length, err := stringTable.intern(fn.Name)
		if err != nil {
			return 0, err
		}
		funcRecords[index] = funcRecord{
			nameOffset: offset,
			nameLength: length,
			parent:     fn.Parent,
			callFile:   fn.CallFile,
			callLine:   fn.CallLine,
		}
	}

	rangesBytes := uint64(len(rangeRecords)) * RangeEntrySize
	funcsBytes := uint64(len(funcRecords)) * FuncEntrySize
	filesBytes := uint64(len(fileRecords)) * FileEntrySize
	stringsBytes := uint64(len(stringTable.data))

	rangesOffset := uint64(HeaderSize)
	funcsOffset := rangesOffset + rangesBytes
	filesOffset := funcsOffset + funcsBytes
	stringsOffset := filesOffset + filesBytes
	totalBytes := stringsOffset + stringsBytes

	if totalBytes > math.MaxUint32 {
		return 0, fmt.Errorf("%w: total symcache size %d exceeds uint32 addressable limit", ErrInvalidInput, totalBytes)
	}

	header := Header{
		FormatVersion: FormatVersion,
		DebugID:       w.debugID,
		Arch:          w.arch,
		ObjectKind:    w.objectKind,
		RangesOffset:  uint32(rangesOffset),
		RangesCount:   uint32(len(rangeRecords)),
		FuncsOffset:   uint32(funcsOffset),
		FuncsCount:    uint32(len(funcRecords)),
		FilesOffset:   uint32(filesOffset),
		FilesCount:    uint32(len(fileRecords)),
		StringsOffset: uint32(stringsOffset),
		StringsSize:   uint32(stringsBytes),
	}

	var written int64
	writeChunk := func(chunk []byte) error {
		if len(chunk) == 0 {
			return nil
		}
		count, writeErr := output.Write(chunk)
		written += int64(count)
		return writeErr
	}

	var headerBuffer [HeaderSize]byte
	encodeHeader(headerBuffer[:], header)
	if err := writeChunk(headerBuffer[:]); err != nil {
		return written, err
	}

	var rangeBuffer [RangeEntrySize]byte
	for _, record := range rangeRecords {
		encodeRangeRecord(rangeBuffer[:], record)
		if err := writeChunk(rangeBuffer[:]); err != nil {
			return written, err
		}
	}

	var funcBuffer [FuncEntrySize]byte
	for _, record := range funcRecords {
		encodeFuncRecord(funcBuffer[:], record)
		if err := writeChunk(funcBuffer[:]); err != nil {
			return written, err
		}
	}

	var fileBuffer [FileEntrySize]byte
	for _, record := range fileRecords {
		encodeFileRecord(fileBuffer[:], record)
		if err := writeChunk(fileBuffer[:]); err != nil {
			return written, err
		}
	}

	if err := writeChunk(stringTable.data); err != nil {
		return written, err
	}

	return written, nil
}

func validateWriterFuncs(funcs []FuncInput, funcCount uint32, fileCount uint32) error {
	parents := make([]uint32, len(funcs))
	for index, fn := range funcs {
		if fn.Parent != NoParent && fn.Parent >= funcCount {
			return fmt.Errorf("%w: function %d parent %d >= %d", ErrInvalidParent, index, fn.Parent, funcCount)
		}
		if fn.CallFile != NoFile && fn.CallFile >= fileCount {
			return fmt.Errorf("%w: function %d call file %d >= %d", ErrInvalidFileIndex, index, fn.CallFile, fileCount)
		}
		parents[index] = fn.Parent
	}
	return detectParentCycles(parents)
}

func buildRangeRecords(inputs []RangeInput, funcCount uint32, fileCount uint32) ([]rangeRecord, error) {
	if len(inputs) == 0 {
		return nil, nil
	}

	sorted := slices.Clone(inputs)
	slices.SortFunc(sorted, func(a RangeInput, b RangeInput) int {
		if c := cmp.Compare(a.StartAddr, b.StartAddr); c != 0 {
			return c
		}
		return cmp.Compare(a.EndAddr, b.EndAddr)
	})

	records := make([]rangeRecord, 0, len(sorted)+1)
	for index, item := range sorted {
		if item.StartAddr >= item.EndAddr {
			return nil, fmt.Errorf("%w: range %d has StartAddr %#x >= EndAddr %#x", ErrInvalidInput, index, item.StartAddr, item.EndAddr)
		}
		if item.LeafFunc == NoFunc || item.LeafFunc >= funcCount {
			return nil, fmt.Errorf("%w: range %d leaf function %d >= %d", ErrInvalidFuncIndex, index, item.LeafFunc, funcCount)
		}
		if item.File != NoFile && item.File >= fileCount {
			return nil, fmt.Errorf("%w: range %d file %d >= %d", ErrInvalidFileIndex, index, item.File, fileCount)
		}
		if index > 0 {
			previous := sorted[index-1]
			if item.StartAddr < previous.EndAddr {
				return nil, fmt.Errorf("%w: range [%#x, %#x) overlaps previous range [%#x, %#x)", ErrInvalidInput, item.StartAddr, item.EndAddr, previous.StartAddr, previous.EndAddr)
			}
			if item.StartAddr > previous.EndAddr {
				records = append(records, rangeRecord{
					relAddr:  previous.EndAddr,
					leafFunc: NoFunc,
					file:     NoFile,
					line:     0,
				})
			}
		}
		records = append(records, rangeRecord{
			relAddr:  item.StartAddr,
			leafFunc: item.LeafFunc,
			file:     item.File,
			line:     item.Line,
		})
	}

	last := sorted[len(sorted)-1]
	records = append(records, rangeRecord{
		relAddr:  last.EndAddr,
		leafFunc: NoFunc,
		file:     NoFile,
		line:     0,
	})

	if uint64(len(records)) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: range record count %d exceeds uint32", ErrInvalidInput, len(records))
	}

	return records, nil
}

type stringRef struct {
	offset uint32
	length uint32
}

type stringTable struct {
	index map[string]stringRef
	data  []byte
}

func newStringTable() *stringTable {
	return &stringTable{
		index: make(map[string]stringRef),
	}
}

func (t *stringTable) intern(value string) (uint32, uint32, error) {
	if !utf8.ValidString(value) {
		return 0, 0, fmt.Errorf("%w: %w", ErrInvalidInput, ErrInvalidUTF8)
	}
	if existing, exists := t.index[value]; exists {
		return existing.offset, existing.length, nil
	}
	if uint64(len(t.data))+uint64(len(value)) > math.MaxUint32 {
		return 0, 0, fmt.Errorf("%w: string table exceeds uint32 addressable limit", ErrInvalidInput)
	}
	ref := stringRef{
		offset: uint32(len(t.data)),
		length: uint32(len(value)),
	}
	t.data = append(t.data, value...)
	t.index[value] = ref
	return ref.offset, ref.length, nil
}

func detectParentCycles(parents []uint32) error {
	const (
		stateUnvisited uint8 = 0
		stateVisiting  uint8 = 1
		stateVisited   uint8 = 2
	)
	state := make([]uint8, len(parents))
	for start := range parents {
		if state[start] == stateVisited {
			continue
		}
		current := uint32(start)
		for current != NoParent {
			if state[current] == stateVisiting {
				return fmt.Errorf("%w: cycle involving function %d", ErrInlineCycle, current)
			}
			if state[current] == stateVisited {
				break
			}
			state[current] = stateVisiting
			current = parents[current]
		}
		current = uint32(start)
		for current != NoParent && state[current] != stateVisited {
			state[current] = stateVisited
			current = parents[current]
		}
	}
	return nil
}
