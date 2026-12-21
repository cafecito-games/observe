// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symcache

import (
	"encoding/binary"
	"fmt"
	"strings"
)

const (
	// Magic is the 8-byte file signature at the start of every symcache file.
	Magic = "OBSVSYMC"

	// FormatVersion is the sole authoritative symcache binary format version.
	FormatVersion uint32 = 1

	// HeaderSize is the fixed size in bytes of the binary symcache header.
	HeaderSize = 64

	// RangeEntrySize is the fixed size in bytes of each entry in the ranges section.
	RangeEntrySize = 16

	// FuncEntrySize is the fixed size in bytes of each entry in the funcs section.
	FuncEntrySize = 20

	// FileEntrySize is the fixed size in bytes of each entry in the files section.
	FileEntrySize = 8

	// NoParent is the sentinel parent index for a non-inlined function.
	NoParent uint32 = 0xFFFFFFFF

	// NoFunc is the sentinel leaf function index used for gap and terminator range entries.
	NoFunc uint32 = 0xFFFFFFFF

	// NoFile is the sentinel file index indicating no source file is associated with a frame or call site.
	NoFile uint32 = 0xFFFFFFFF
)

// Arch identifies the CPU architecture of the debug object indexed by a symcache.
type Arch uint16

const (
	// ArchUnknown indicates an unspecified or unrecognized architecture.
	ArchUnknown Arch = 0
	// ArchARM64 identifies 64-bit ARM (AArch64).
	ArchARM64 Arch = 1
	// ArchAMD64 identifies 64-bit x86 (x86_64).
	ArchAMD64 Arch = 2
	// ArchARM identifies 32-bit ARM.
	ArchARM Arch = 3
	// ArchX86 identifies 32-bit x86.
	ArchX86 Arch = 4
)

// String returns a human-readable name for the architecture.
func (a Arch) String() string {
	switch a {
	case ArchUnknown:
		return "unknown"
	case ArchARM64:
		return "arm64"
	case ArchAMD64:
		return "amd64"
	case ArchARM:
		return "arm"
	case ArchX86:
		return "x86"
	default:
		return fmt.Sprintf("arch(%d)", uint16(a))
	}
}

// ParseArch parses an architecture name (including common toolchain aliases such
// as "aarch64", "x86_64", and "i386") into a canonical Arch constant.
func ParseArch(name string) (Arch, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "arm64", "arm64e", "aarch64":
		return ArchARM64, true
	case "amd64", "x86_64", "x86-64", "x64":
		return ArchAMD64, true
	case "arm", "armv7", "armv7s", "armv7k", "armeabi", "armeabi-v7a":
		return ArchARM, true
	case "x86", "i386", "i686":
		return ArchX86, true
	default:
		return ArchUnknown, false
	}
}

// ObjectKind identifies the binary container format of the source debug object.
type ObjectKind uint8

const (
	// ObjectKindUnknown indicates an unspecified or unrecognized object format.
	ObjectKindUnknown ObjectKind = 0
	// ObjectKindMachO identifies an Apple Mach-O / dSYM debug object.
	ObjectKindMachO ObjectKind = 1
	// ObjectKindELF identifies an ELF debug object.
	ObjectKindELF ObjectKind = 2
	// ObjectKindPE identifies a Windows Portable Executable debug object.
	ObjectKindPE ObjectKind = 3
)

// String returns a human-readable name for the object kind.
func (k ObjectKind) String() string {
	switch k {
	case ObjectKindUnknown:
		return "unknown"
	case ObjectKindMachO:
		return "macho"
	case ObjectKindELF:
		return "elf"
	case ObjectKindPE:
		return "pe"
	default:
		return fmt.Sprintf("object_kind(%d)", uint8(k))
	}
}

// ParseObjectKind parses a canonical object kind name ("macho", "elf", or "pe").
func ParseObjectKind(name string) (ObjectKind, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "macho":
		return ObjectKindMachO, true
	case "elf":
		return ObjectKindELF, true
	case "pe":
		return ObjectKindPE, true
	default:
		return ObjectKindUnknown, false
	}
}

// Header describes the fixed 64-byte header of a symcache file.
type Header struct {
	FormatVersion uint32
	DebugID       [16]byte
	Arch          Arch
	ObjectKind    ObjectKind
	RangesOffset  uint32
	RangesCount   uint32
	FuncsOffset   uint32
	FuncsCount    uint32
	FilesOffset   uint32
	FilesCount    uint32
	StringsOffset uint32
	StringsSize   uint32
}

// Frame represents a single resolved stack frame returned by a symcache lookup.
type Frame struct {
	Function string
	File     string
	Line     uint32
}

type rangeRecord struct {
	relAddr  uint32
	leafFunc uint32
	file     uint32
	line     uint32
}

type funcRecord struct {
	nameOffset uint32
	nameLength uint32
	parent     uint32
	callFile   uint32
	callLine   uint32
}

type fileRecord struct {
	pathOffset uint32
	pathLength uint32
}

func encodeHeader(buffer []byte, header Header) {
	copy(buffer[0:8], Magic)
	binary.LittleEndian.PutUint32(buffer[8:12], header.FormatVersion)
	copy(buffer[12:28], header.DebugID[:])
	binary.LittleEndian.PutUint16(buffer[28:30], uint16(header.Arch))
	buffer[30] = uint8(header.ObjectKind)
	buffer[31] = 0
	binary.LittleEndian.PutUint32(buffer[32:36], header.RangesOffset)
	binary.LittleEndian.PutUint32(buffer[36:40], header.RangesCount)
	binary.LittleEndian.PutUint32(buffer[40:44], header.FuncsOffset)
	binary.LittleEndian.PutUint32(buffer[44:48], header.FuncsCount)
	binary.LittleEndian.PutUint32(buffer[48:52], header.FilesOffset)
	binary.LittleEndian.PutUint32(buffer[52:56], header.FilesCount)
	binary.LittleEndian.PutUint32(buffer[56:60], header.StringsOffset)
	binary.LittleEndian.PutUint32(buffer[60:64], header.StringsSize)
}

func decodeHeader(buffer []byte) Header {
	var header Header
	header.FormatVersion = binary.LittleEndian.Uint32(buffer[8:12])
	copy(header.DebugID[:], buffer[12:28])
	header.Arch = Arch(binary.LittleEndian.Uint16(buffer[28:30]))
	header.ObjectKind = ObjectKind(buffer[30])
	header.RangesOffset = binary.LittleEndian.Uint32(buffer[32:36])
	header.RangesCount = binary.LittleEndian.Uint32(buffer[36:40])
	header.FuncsOffset = binary.LittleEndian.Uint32(buffer[40:44])
	header.FuncsCount = binary.LittleEndian.Uint32(buffer[44:48])
	header.FilesOffset = binary.LittleEndian.Uint32(buffer[48:52])
	header.FilesCount = binary.LittleEndian.Uint32(buffer[52:56])
	header.StringsOffset = binary.LittleEndian.Uint32(buffer[56:60])
	header.StringsSize = binary.LittleEndian.Uint32(buffer[60:64])
	return header
}

func encodeRangeRecord(buffer []byte, record rangeRecord) {
	binary.LittleEndian.PutUint32(buffer[0:4], record.relAddr)
	binary.LittleEndian.PutUint32(buffer[4:8], record.leafFunc)
	binary.LittleEndian.PutUint32(buffer[8:12], record.file)
	binary.LittleEndian.PutUint32(buffer[12:16], record.line)
}

func decodeRangeRecord(buffer []byte) rangeRecord {
	return rangeRecord{
		relAddr:  binary.LittleEndian.Uint32(buffer[0:4]),
		leafFunc: binary.LittleEndian.Uint32(buffer[4:8]),
		file:     binary.LittleEndian.Uint32(buffer[8:12]),
		line:     binary.LittleEndian.Uint32(buffer[12:16]),
	}
}

func encodeFuncRecord(buffer []byte, record funcRecord) {
	binary.LittleEndian.PutUint32(buffer[0:4], record.nameOffset)
	binary.LittleEndian.PutUint32(buffer[4:8], record.nameLength)
	binary.LittleEndian.PutUint32(buffer[8:12], record.parent)
	binary.LittleEndian.PutUint32(buffer[12:16], record.callFile)
	binary.LittleEndian.PutUint32(buffer[16:20], record.callLine)
}

func decodeFuncRecord(buffer []byte) funcRecord {
	return funcRecord{
		nameOffset: binary.LittleEndian.Uint32(buffer[0:4]),
		nameLength: binary.LittleEndian.Uint32(buffer[4:8]),
		parent:     binary.LittleEndian.Uint32(buffer[8:12]),
		callFile:   binary.LittleEndian.Uint32(buffer[12:16]),
		callLine:   binary.LittleEndian.Uint32(buffer[16:20]),
	}
}

func encodeFileRecord(buffer []byte, record fileRecord) {
	binary.LittleEndian.PutUint32(buffer[0:4], record.pathOffset)
	binary.LittleEndian.PutUint32(buffer[4:8], record.pathLength)
}

func decodeFileRecord(buffer []byte) fileRecord {
	return fileRecord{
		pathOffset: binary.LittleEndian.Uint32(buffer[0:4]),
		pathLength: binary.LittleEndian.Uint32(buffer[4:8]),
	}
}
