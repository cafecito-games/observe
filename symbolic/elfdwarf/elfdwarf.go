// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package elfdwarf

import (
	"bytes"
	"debug/dwarf"
	"debug/elf"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const (
	ntGNUBuildID uint32 = 3
)

var elfMagic = [4]byte{0x7f, 'E', 'L', 'F'}

// Object represents an opened ELF debug object with validated GNU build ID,
// canonical Sentry debug ID, and DWARF data ready for dwarfbuild.Build.
type Object struct {
	DebugID       string
	DebugIDBytes  [debugid.ByteLen]byte
	CodeID        string
	Arch          symcache.Arch
	ObjectKind    symcache.ObjectKind
	ObjectName    string
	ImageBase     uint64
	OriginalPath  string
	CompanionPath string
	DWARF         *dwarf.Data

	closer io.Closer
}

// Close releases the underlying file handle associated with this object.
func (o *Object) Close() error {
	if o == nil || o.closer == nil {
		return nil
	}
	closer := o.closer
	o.closer = nil
	return closer.Close()
}

// BuildOptions returns dwarfbuild.Options populated from this object's metadata.
func (o *Object) BuildOptions() dwarfbuild.Options {
	return dwarfbuild.Options{
		DebugID:    o.DebugIDBytes,
		Arch:       o.Arch,
		ObjectKind: o.ObjectKind,
		ImageBase:  o.ImageBase,
	}
}

// HasELFMagic reports whether header begins with the 4-byte ELF magic ("\x7fELF").
func HasELFMagic(header []byte) bool {
	return len(header) >= 4 && bytes.Equal(header[:4], elfMagic[:])
}

// Open opens a single ELF object file, extracts its GNU build ID and DWARF data,
// and validates every fail-closed invariant.
func Open(path string) (*Object, error) {
	elfFile, rawFile, err := openRawELF(path)
	if err != nil {
		return nil, err
	}
	closer := multiCloser{elfFile, rawFile}

	buildID, found, err := ExtractBuildID(elfFile)
	if err != nil {
		_ = closer.Close()
		return nil, err
	}
	if !found {
		_ = closer.Close()
		return nil, &MissingBuildIDError{Path: path}
	}

	debugIDBytes, canonicalDebugID, err := debugid.FromELFBuildID(buildID)
	if err != nil {
		_ = closer.Close()
		return nil, &ShortBuildIDError{Path: path, Length: len(buildID)}
	}

	if !hasDWARFSections(elfFile) {
		_ = closer.Close()
		return nil, &NoDWARFError{
			Path:          path,
			CompanionPath: findCompanionDebugFile(path),
		}
	}

	dwarfData, err := elfFile.DWARF()
	if err != nil {
		_ = closer.Close()
		return nil, &NoDWARFError{
			Path:          path,
			CompanionPath: findCompanionDebugFile(path),
			Cause:         err,
		}
	}

	imageBase, _ := extractImageBase(elfFile)
	return &Object{
		DebugID:      canonicalDebugID,
		DebugIDBytes: debugIDBytes,
		CodeID:       debugid.FormatCodeID(buildID),
		Arch:         mapMachine(elfFile.Machine),
		ObjectKind:   symcache.ObjectKindELF,
		ObjectName:   canonicalObjectName(path),
		ImageBase:    imageBase,
		OriginalPath: path,
		DWARF:        dwarfData,
		closer:       closer,
	}, nil
}

// OpenPair opens a stripped ELF object alongside its separate .debug companion
// as a single unit. Both files must carry identical GNU build IDs and matching
// architectures; DWARF data is read from debugPath.
func OpenPair(objectPath string, debugPath string) (*Object, error) {
	objectELF, objectRaw, err := openRawELF(objectPath)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = objectELF.Close()
		_ = objectRaw.Close()
	}()

	debugELF, debugRaw, err := openRawELF(debugPath)
	if err != nil {
		return nil, err
	}
	debugCloser := multiCloser{debugELF, debugRaw}

	objectBuildID, objectHasBuildID, err := ExtractBuildID(objectELF)
	if err != nil {
		_ = debugCloser.Close()
		return nil, err
	}
	if !objectHasBuildID {
		_ = debugCloser.Close()
		return nil, &MissingBuildIDError{Path: objectPath}
	}

	objectDebugIDBytes, objectDebugID, err := debugid.FromELFBuildID(objectBuildID)
	if err != nil {
		_ = debugCloser.Close()
		return nil, &ShortBuildIDError{Path: objectPath, Length: len(objectBuildID)}
	}

	debugBuildID, debugHasBuildID, err := ExtractBuildID(debugELF)
	if err != nil {
		_ = debugCloser.Close()
		return nil, err
	}
	if !debugHasBuildID {
		_ = debugCloser.Close()
		return nil, &MissingBuildIDError{Path: debugPath}
	}

	debugIDBytes, debugCanonicalID, err := debugid.FromELFBuildID(debugBuildID)
	if err != nil {
		_ = debugCloser.Close()
		return nil, &ShortBuildIDError{Path: debugPath, Length: len(debugBuildID)}
	}

	if !bytes.Equal(objectBuildID, debugBuildID) {
		_ = debugCloser.Close()
		return nil, &BuildIDMismatchError{
			ObjectPath:       objectPath,
			DebugPath:        debugPath,
			ObjectDebugID:    objectDebugID,
			DebugFileDebugID: debugCanonicalID,
			ObjectCodeID:     debugid.FormatCodeID(objectBuildID),
			DebugFileCodeID:  debugid.FormatCodeID(debugBuildID),
		}
	}

	objectArch := mapMachine(objectELF.Machine)
	debugArch := mapMachine(debugELF.Machine)
	if objectArch != debugArch {
		_ = debugCloser.Close()
		return nil, &ArchMismatchError{
			ObjectPath: objectPath,
			DebugPath:  debugPath,
			ObjectArch: objectArch,
			DebugArch:  debugArch,
		}
	}

	if !hasDWARFSections(debugELF) {
		_ = debugCloser.Close()
		return nil, &NoDWARFError{Path: debugPath}
	}

	dwarfData, err := debugELF.DWARF()
	if err != nil {
		_ = debugCloser.Close()
		return nil, &NoDWARFError{Path: debugPath, Cause: err}
	}

	imageBase, foundBase := extractImageBase(debugELF)
	if !foundBase {
		imageBase, _ = extractImageBase(objectELF)
	}

	_ = objectDebugIDBytes // Equal to debugIDBytes since raw build IDs match byte-for-byte.
	return &Object{
		DebugID:       debugCanonicalID,
		DebugIDBytes:  debugIDBytes,
		CodeID:        debugid.FormatCodeID(debugBuildID),
		Arch:          debugArch,
		ObjectKind:    symcache.ObjectKindELF,
		ObjectName:    filepath.Base(objectPath),
		ImageBase:     imageBase,
		OriginalPath:  debugPath,
		CompanionPath: objectPath,
		DWARF:         dwarfData,
		closer:        debugCloser,
	}, nil
}

// ExtractBuildID locates and hand-parses SHT_NOTE sections (falling back to
// PT_NOTE program headers when no SHT_NOTE section matches) for owner "GNU" and
// type NT_GNU_BUILD_ID (3).
func ExtractBuildID(elfFile *elf.File) ([]byte, bool, error) {
	for _, section := range elfFile.Sections {
		if section.Type != elf.SHT_NOTE || section.Size == 0 {
			continue
		}
		data, err := section.Data()
		if err != nil {
			return nil, false, err
		}
		if buildID, ok := parseGNUBuildIDNote(data, elfFile.ByteOrder); ok {
			return buildID, true, nil
		}
	}

	for _, prog := range elfFile.Progs {
		if prog.Type != elf.PT_NOTE || prog.Filesz == 0 {
			continue
		}
		data, err := io.ReadAll(prog.Open())
		if err != nil {
			return nil, false, err
		}
		if buildID, ok := parseGNUBuildIDNote(data, elfFile.ByteOrder); ok {
			return buildID, true, nil
		}
	}

	return nil, false, nil
}

func parseGNUBuildIDNote(data []byte, byteOrder binary.ByteOrder) ([]byte, bool) {
	offset := uint64(0)
	limit := uint64(len(data))

	for offset+12 <= limit {
		nameSize := uint64(byteOrder.Uint32(data[offset : offset+4]))
		descSize := uint64(byteOrder.Uint32(data[offset+4 : offset+8]))
		noteType := byteOrder.Uint32(data[offset+8 : offset+12])
		offset += 12

		namePadded := align4(nameSize)
		if nameSize > limit-offset || namePadded > limit-offset {
			break
		}
		nameBytes := data[offset : offset+nameSize]
		offset += namePadded

		if descSize > limit-offset {
			break
		}
		descBytes := data[offset : offset+descSize]

		if noteType == ntGNUBuildID && isGNUOwner(nameBytes) {
			copied := make([]byte, len(descBytes))
			copy(copied, descBytes)
			return copied, true
		}

		descPadded := align4(descSize)
		if descPadded > limit-offset {
			break
		}
		offset += descPadded
	}
	return nil, false
}

func align4(size uint64) uint64 {
	return (size + 3) &^ 3
}

func isGNUOwner(nameBytes []byte) bool {
	trimmed := bytes.TrimRight(nameBytes, "\x00")
	return bytes.Equal(trimmed, []byte("GNU"))
}

func openRawELF(path string) (*elf.File, *os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() {
		return nil, nil, &NotELFError{Path: path}
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}

	var magicBytes [4]byte
	if _, readErr := io.ReadFull(file, magicBytes[:]); readErr != nil {
		_ = file.Close()
		return nil, nil, &NotELFError{Path: path, Cause: readErr}
	}
	if !HasELFMagic(magicBytes[:]) {
		_ = file.Close()
		return nil, nil, &NotELFError{Path: path}
	}

	elfFile, err := elf.NewFile(file)
	if err != nil {
		_ = file.Close()
		return nil, nil, &NotELFError{Path: path, Cause: err}
	}
	return elfFile, file, nil
}

func hasDWARFSections(elfFile *elf.File) bool {
	for _, section := range elfFile.Sections {
		if section.Type == elf.SHT_NOBITS || section.Size == 0 {
			continue
		}
		if section.Name == ".debug_info" || section.Name == ".zdebug_info" {
			return true
		}
	}
	return false
}

func extractImageBase(elfFile *elf.File) (uint64, bool) {
	var imageBase uint64
	found := false
	for _, prog := range elfFile.Progs {
		if prog.Type != elf.PT_LOAD {
			continue
		}
		if !found || prog.Vaddr < imageBase {
			imageBase = prog.Vaddr
			found = true
		}
	}
	return imageBase, found
}

func mapMachine(machine elf.Machine) symcache.Arch {
	switch machine {
	case elf.EM_AARCH64:
		return symcache.ArchARM64
	case elf.EM_X86_64:
		return symcache.ArchAMD64
	case elf.EM_ARM:
		return symcache.ArchARM
	case elf.EM_386:
		return symcache.ArchX86
	default:
		return symcache.ArchUnknown
	}
}

func canonicalObjectName(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, ".debug")
}

func findCompanionDebugFile(path string) string {
	if strings.HasSuffix(path, ".debug") {
		return ""
	}
	companion := path + ".debug"
	info, err := os.Stat(companion)
	if err == nil && info.Mode().IsRegular() {
		return companion
	}
	return ""
}

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var firstErr error
	for _, closer := range m {
		if closer == nil {
			continue
		}
		if err := closer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
