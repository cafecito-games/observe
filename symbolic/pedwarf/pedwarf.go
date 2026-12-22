// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package pedwarf reads AMD64 MinGW PE images with embedded or split DWARF.
package pedwarf

import (
	"cmp"
	"debug/dwarf"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/cafecito-games/observe/symbolic/debugid"
)

// Object contains the validated image identity and in-memory DWARF. File
// handles are closed before returning. DWARF addresses remain absolute.
type Object struct {
	DebugID      string
	DebugIDBytes [debugid.ByteLen]byte
	ImageBase    uint64
	DWARF        *dwarf.Data
}

// HasSignature checks both DOS and NT signatures without reading DWARF.
// debug/pe.NewFile also accepts COFF objects, which are not PE images.
func HasSignature(file io.ReaderAt) bool {
	var dos [64]byte
	if _, err := file.ReadAt(dos[:], 0); err != nil || string(dos[:2]) != "MZ" {
		return false
	}
	offset := binary.LittleEndian.Uint32(dos[0x3c:])
	var signature [4]byte
	if offset < uint32(len(dos)) {
		return false
	}
	_, err := file.ReadAt(signature[:], int64(offset))
	return err == nil && string(signature[:]) == "PE\x00\x00"
}

// Open reads a PE image containing DWARF, including an archived .debug file.
func Open(path string) (*Object, error) {
	return open(path, false)
}

// OpenPair reads a stripped image with its MinGW objcopy --only-keep-debug
// companion. Stripping changes the section offsets and SizeOfImage.
func OpenPair(imagePath, debugPath string) (*Object, error) {
	image, err := open(imagePath, true)
	if err != nil {
		return nil, err
	}
	debug, err := Open(debugPath)
	if err != nil {
		return nil, err
	}
	// Each open enforces AMD64 independently.
	if image.DebugIDBytes != debug.DebugIDBytes || image.ImageBase != debug.ImageBase {
		return nil, &FileError{Path: debugPath, Cause: fmt.Errorf("%w: GUID or image base differs from %s", ErrPairMismatch, imagePath)}
	}
	return debug, nil
}

func open(path string, stripped bool) (*Object, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	obj, err := readImage(file, stripped)
	if err != nil {
		return nil, &FileError{Path: path, Cause: err}
	}
	return obj, nil
}

func readImage(file *os.File, stripped bool) (*Object, error) {
	if !HasSignature(file) {
		return nil, ErrNotPE
	}
	image, err := pe.NewFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotPE, err)
	}
	header, ok := image.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || image.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return nil, ErrUnsupportedMachine
	}
	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if err := validateSections(image, header, uint64(stat.Size())); err != nil {
		return nil, err
	}
	guid, err := readGUID(file, image, header)
	if err != nil {
		return nil, err
	}
	obj := &Object{ImageBase: header.ImageBase}
	obj.DebugIDBytes, obj.DebugID = debugid.FromWindowsGUID(guid)
	if stripped {
		if image.Section(".debug_info") != nil || image.Section(".zdebug_info") != nil {
			return nil, fmt.Errorf("%w: expected a stripped image", ErrAmbiguousPair)
		}
		return obj, nil
	}
	if err := validateDWARF(image); err != nil {
		return nil, err
	}
	obj.DWARF, err = image.DWARF()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoDWARF, err)
	}
	return obj, nil
}

// Validate both address spaces in wide arithmetic. The objcopy companion
// has virtual sections without raw data, and raw order can differ from RVA order.
func validateSections(image *pe.File, header *pe.OptionalHeader64, fileSize uint64) error {
	virtualEnd := uint64(header.SizeOfHeaders)
	for _, s := range image.Sections {
		start := uint64(s.VirtualAddress)
		end := start + uint64(s.VirtualSize)
		if start < virtualEnd || end > uint64(header.SizeOfImage) {
			return fmt.Errorf("%w: invalid virtual bounds for %s", ErrNotPE, s.Name)
		}
		virtualEnd = end
	}
	sections := slices.Clone(image.Sections)
	slices.SortFunc(sections, func(a, b *pe.Section) int { return cmp.Compare(a.Offset, b.Offset) })
	rawEnd := uint64(header.SizeOfHeaders)
	for _, s := range sections {
		if s.Size == 0 {
			continue
		}
		start := uint64(s.Offset)
		end := start + uint64(s.Size)
		if start < rawEnd || end > fileSize {
			return fmt.Errorf("%w: invalid file bounds for %s", ErrNotPE, s.Name)
		}
		rawEnd = end
	}
	return nil
}

func validateDWARF(image *pe.File) error {
	// debug/pe allocates the declared decompressed length before reading
	// compressed data. The MinGW producer emits uncompressed sections.
	for _, section := range image.Sections {
		if !strings.HasPrefix(section.Name, ".debug_") && !strings.HasPrefix(section.Name, ".zdebug_") {
			continue
		}
		var magic [4]byte
		if section.Size >= 12 {
			if _, err := section.ReadAt(magic[:], 0); err != nil {
				return fmt.Errorf("%w: %v", ErrNoDWARF, err)
			}
			if string(magic[:]) == "ZLIB" {
				return fmt.Errorf("%w: compressed %s", ErrNoDWARF, section.Name)
			}
		}
	}
	for _, name := range []string{".debug_info", ".debug_abbrev", ".debug_line"} {
		if s := image.Section(name); s == nil || s.Size == 0 {
			return fmt.Errorf("%w: missing %s", ErrNoDWARF, name)
		}
	}
	return nil
}
