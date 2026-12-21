// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pedwarf

import (
	"debug/pe"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/cafecito-games/observe/symbolic/debugid"
)

const (
	debugEntrySize    = 28 // IMAGE_DEBUG_DIRECTORY
	debugTypeCodeView = 2
	// Signature, GUID, age and at least a NUL-terminated empty PDB name.
	minRSDSSize = 4 + debugid.ByteLen + 4 + 1
)

// fileOffset maps the whole interval to exactly one file-backed section.
// Neither PE file-alignment padding nor virtual zero-fill holds debug data.
func fileOffset(image *pe.File, rva, size uint32) (int64, error) {
	var offset int64
	for _, s := range image.Sections {
		if rva < s.VirtualAddress {
			continue
		}
		delta := rva - s.VirtualAddress
		if uint64(delta)+uint64(size) > uint64(min(s.Size, s.VirtualSize)) {
			continue
		}
		if offset != 0 {
			return 0, fmt.Errorf("%w: ambiguous RVA %#x", ErrInvalidRSDS, rva)
		}
		offset = int64(s.Offset) + int64(delta)
	}
	if offset == 0 {
		return 0, fmt.Errorf("%w: unmapped RVA %#x (size %d)", ErrInvalidRSDS, rva, size)
	}
	return offset, nil
}

func readGUID(file io.ReaderAt, image *pe.File, header *pe.OptionalHeader64) ([debugid.ByteLen]byte, error) {
	var guid [debugid.ByteLen]byte
	dir := header.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_DEBUG]
	if dir == (pe.DataDirectory{}) {
		return guid, ErrMissingRSDS
	}
	if dir.Size == 0 || dir.Size%debugEntrySize != 0 {
		return guid, fmt.Errorf("%w: invalid directory size %d", ErrInvalidRSDS, dir.Size)
	}
	offset, err := fileOffset(image, dir.VirtualAddress, dir.Size)
	if err != nil {
		return guid, err
	}

	le := binary.LittleEndian
	var entry [debugEntrySize]byte
	for i := range dir.Size / debugEntrySize {
		if _, err := file.ReadAt(entry[:], offset+int64(i)*debugEntrySize); err != nil {
			return guid, fmt.Errorf("%w: %v", ErrInvalidRSDS, err)
		}
		if le.Uint32(entry[12:]) != debugTypeCodeView {
			continue
		}
		size, rva, pointer := le.Uint32(entry[16:]), le.Uint32(entry[20:]), le.Uint32(entry[24:])
		pos, err := fileOffset(image, rva, size)
		if err != nil {
			return guid, err
		}
		if size < minRSDSSize || pos != int64(pointer) {
			return guid, fmt.Errorf("%w: invalid CodeView size or file pointer", ErrInvalidRSDS)
		}
		var record [minRSDSSize]byte
		if _, err := file.ReadAt(record[:], pos); err != nil || string(record[:4]) != "RSDS" {
			return guid, ErrInvalidRSDS
		}
		var end [1]byte
		if _, err := file.ReadAt(end[:], pos+int64(size)-1); err != nil || end[0] != 0 {
			return guid, fmt.Errorf("%w: unterminated CodeView name", ErrInvalidRSDS)
		}
		candidate := [debugid.ByteLen]byte(record[4:])
		if candidate == ([debugid.ByteLen]byte{}) || (guid != ([debugid.ByteLen]byte{}) && guid != candidate) {
			return guid, fmt.Errorf("%w: zero or conflicting GUID", ErrInvalidRSDS)
		}
		guid = candidate
	}
	if guid == ([debugid.ByteLen]byte{}) {
		return guid, ErrMissingRSDS
	}
	return guid, nil
}
