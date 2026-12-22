// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"debug/pe"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"

	"github.com/cafecito-games/observe/symbolic"
	"github.com/cafecito-games/observe/symbolic/pedwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

// Windows DIF metadata uses the toolchain name for symcache.ArchAMD64.
func difArch(object *symbolic.Object) string {
	if object.ObjectKind == symcache.ObjectKindPE && object.Arch == symcache.ArchAMD64 {
		return "x86_64"
	}
	return object.Arch.String()
}

// symbolic.OpenTarget has already checked both PE identities. If objcopy
// emitted a debuglink, also verify the named companion byte-for-byte before
// publishing anything for this pair. Never follow a path from the section.
func checkPEDebugLink(imagePath, debugPath string) error {
	image, err := pe.Open(imagePath)
	if err != nil {
		return &pedwarf.FileError{Path: imagePath, Cause: err}
	}
	defer func() { _ = image.Close() }()

	mismatch := func(reason string) error {
		return &pedwarf.FileError{Path: imagePath, Cause: fmt.Errorf("%w: .gnu_debuglink %s for %s", pedwarf.ErrPairMismatch, reason, debugPath)}
	}
	var link *pe.Section
	for _, section := range image.Sections {
		if section.Name == ".gnu_debuglink" {
			if link != nil {
				return mismatch("is ambiguous")
			}
			link = section
		}
	}
	if link == nil {
		return nil
	}

	// NUL-terminated basename, padding to a four-byte boundary, then CRC32.
	// Bound the read by the actual basename, not an untrusted section length.
	name := filepath.Base(debugPath)
	crcOffset := (len(name) + 1 + 3) &^ 3
	data := make([]byte, crcOffset+4)
	if link.VirtualSize != uint32(len(data)) || link.Size < link.VirtualSize {
		return mismatch("has invalid size")
	}
	if _, err := link.ReadAt(data, 0); err != nil || string(data[:len(name)]) != name || data[len(name)] != 0 {
		return mismatch("has invalid name")
	}

	debug, err := os.Open(debugPath)
	if err != nil {
		return err
	}
	defer func() { _ = debug.Close() }()
	hash := crc32.NewIEEE()
	if _, err := io.Copy(hash, debug); err != nil {
		return &pedwarf.FileError{Path: debugPath, Cause: err}
	}
	if hash.Sum32() != binary.LittleEndian.Uint32(data[crcOffset:]) {
		return mismatch("CRC mismatch")
	}
	return nil
}
