// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package machodwarf

import (
	"cmp"
	"debug/dwarf"
	"debug/macho"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const (
	loadCmdUUID uint32 = 0x1b

	magic32BE  uint32 = 0xfeedface
	magic32LE  uint32 = 0xcefaedfe
	magic64BE  uint32 = 0xfeedfacf
	magic64LE  uint32 = 0xcffaedfe
	magicFatBE uint32 = 0xcafebabe
	magicFatLE uint32 = 0xbebafeca
)

// OpenOptions configures Mach-O and dSYM bundle opening.
type OpenOptions struct {
	// Arch filters a universal (fat) or single-architecture Mach-O to the
	// requested architecture. Leave zero (symcache.ArchUnknown) to emit every
	// slice in deterministic order.
	Arch symcache.Arch
}

// Object represents a single opened Mach-O architecture slice with validated
// debug ID and DWARF data ready for dwarfbuild.Build.
type Object struct {
	DebugID      string
	DebugIDBytes [debugid.ByteLen]byte
	CodeID       string
	Arch         symcache.Arch
	ObjectKind   symcache.ObjectKind
	ObjectName   string
	ImageBase    uint64
	OriginalPath string
	BundlePath   string
	DWARF        *dwarf.Data

	cpu    macho.Cpu
	subCPU uint32
	closer io.Closer
}

// Close releases the underlying file handle associated with this object.
// For objects opened from a shared fat binary, the underlying handle is closed
// once every slice returned from Open has been closed.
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

// IsBundle reports whether path is a directory containing the standard dSYM
// layout (<bundle>/Contents/Resources/DWARF).
func IsBundle(path string) bool {
	dwarfDir := filepath.Join(path, "Contents", "Resources", "DWARF")
	info, err := os.Stat(dwarfDir)
	return err == nil && info.IsDir()
}

// HasMachOMagic reports whether header begins with a recognized Mach-O or
// universal (fat) Mach-O magic number.
func HasMachOMagic(header []byte) bool {
	if len(header) < 4 {
		return false
	}
	magic := binary.BigEndian.Uint32(header[:4])
	switch magic {
	case magic32BE, magic32LE, magic64BE, magic64LE, magicFatBE, magicFatLE:
		return true
	default:
		return false
	}
}

// isFatMagic reports whether a 4-byte header begins with a Mach-O fat magic.
func isFatMagic(header []byte) bool {
	if len(header) < 4 {
		return false
	}
	magic := binary.BigEndian.Uint32(header[:4])
	return magic == magicFatBE || magic == magicFatLE
}

// Open opens a dSYM bundle directory, a bare Mach-O file, or a universal (fat)
// Mach-O binary. It returns one deterministically ordered Object per slice.
func Open(path string, opts OpenOptions) ([]*Object, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}

	if info.IsDir() {
		return openBundle(path, opts)
	}
	return openFile(path, "", opts)
}

func openBundle(bundlePath string, opts OpenOptions) ([]*Object, error) {
	if !IsBundle(bundlePath) {
		return nil, &NotMachOError{Path: bundlePath}
	}

	dwarfDir := filepath.Join(bundlePath, "Contents", "Resources", "DWARF")
	entries, err := os.ReadDir(dwarfDir)
	if err != nil {
		return nil, err
	}

	var filePaths []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		fullPath := filepath.Join(dwarfDir, entry.Name())
		stat, statErr := os.Stat(fullPath)
		if statErr != nil {
			return nil, statErr
		}
		if stat.Mode().IsRegular() {
			filePaths = append(filePaths, fullPath)
		}
	}
	slices.Sort(filePaths)

	if len(filePaths) == 0 {
		return nil, &EmptyBundleError{Path: bundlePath}
	}

	var objects []*Object
	for _, filePath := range filePaths {
		opened, openErr := openFile(filePath, bundlePath, opts)
		if openErr != nil {
			closeAll(objects)
			return nil, openErr
		}
		objects = append(objects, opened...)
	}

	sortObjects(objects)
	return objects, nil
}

func openFile(path string, bundlePath string, opts OpenOptions) ([]*Object, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	var magicBytes [4]byte
	if _, readErr := io.ReadFull(file, magicBytes[:]); readErr != nil {
		_ = file.Close()
		return nil, &NotMachOError{Path: path, Cause: readErr}
	}
	if !HasMachOMagic(magicBytes[:]) {
		_ = file.Close()
		return nil, &NotMachOError{Path: path}
	}

	if isFatMagic(magicBytes[:]) {
		return openFatFile(file, path, bundlePath, opts)
	}
	return openThinFile(file, path, bundlePath, opts)
}

func openFatFile(file *os.File, path string, bundlePath string, opts OpenOptions) ([]*Object, error) {
	fatFile, err := macho.NewFatFile(file)
	if err != nil {
		_ = file.Close()
		return nil, &NotMachOError{Path: path, Cause: err}
	}

	presentArches := collectPresentArches(fatFile.Arches)

	var matched []macho.FatArch
	for _, slice := range fatFile.Arches {
		sliceArch := mapCPU(slice.Cpu)
		if opts.Arch != symcache.ArchUnknown && sliceArch != opts.Arch {
			continue
		}
		matched = append(matched, slice)
	}

	if len(matched) == 0 {
		_ = fatFile.Close()
		_ = file.Close()
		return nil, &MissingArchError{
			Path:      path,
			Requested: opts.Arch,
			Present:   presentArches,
		}
	}

	shared := newSharedCloser(len(matched), fatFile, file)
	objects := make([]*Object, 0, len(matched))
	for _, slice := range matched {
		obj, buildErr := buildObject(slice.File, path, bundlePath, shared.handle())
		if buildErr != nil {
			closeAll(objects)
			_ = fatFile.Close()
			_ = file.Close()
			return nil, buildErr
		}
		objects = append(objects, obj)
	}

	sortObjects(objects)
	return objects, nil
}

func openThinFile(file *os.File, path string, bundlePath string, opts OpenOptions) ([]*Object, error) {
	machoFile, err := macho.NewFile(file)
	if err != nil {
		_ = file.Close()
		return nil, &NotMachOError{Path: path, Cause: err}
	}

	arch := mapCPU(machoFile.Cpu)
	if opts.Arch != symcache.ArchUnknown && arch != opts.Arch {
		_ = machoFile.Close()
		_ = file.Close()
		return nil, &MissingArchError{
			Path:      path,
			Requested: opts.Arch,
			Present:   []symcache.Arch{arch},
		}
	}

	closer := multiCloser{machoFile, file}
	obj, buildErr := buildObject(machoFile, path, bundlePath, closer)
	if buildErr != nil {
		_ = closer.Close()
		return nil, buildErr
	}
	return []*Object{obj}, nil
}

func buildObject(machoFile *macho.File, path string, bundlePath string, closer io.Closer) (*Object, error) {
	arch := mapCPU(machoFile.Cpu)

	rawUUID, foundUUID := extractLCUUID(machoFile)
	if !foundUUID {
		return nil, &MissingUUIDError{Path: path, Arch: arch}
	}

	if !hasDWARFSections(machoFile) {
		return nil, &NoDWARFError{
			Path:          path,
			Arch:          arch,
			CompanionPath: findCompanionDebugFile(path),
		}
	}

	dwarfData, err := machoFile.DWARF()
	if err != nil {
		return nil, &NoDWARFError{
			Path:          path,
			Arch:          arch,
			CompanionPath: findCompanionDebugFile(path),
			Cause:         err,
		}
	}

	debugIDBytes, canonicalDebugID := debugid.FromMachOUUID(rawUUID)
	return &Object{
		DebugID:      canonicalDebugID,
		DebugIDBytes: debugIDBytes,
		CodeID:       debugid.FormatCodeID(rawUUID[:]),
		Arch:         arch,
		ObjectKind:   symcache.ObjectKindMachO,
		ObjectName:   filepath.Base(path),
		ImageBase:    extractImageBase(machoFile),
		OriginalPath: path,
		BundlePath:   bundlePath,
		DWARF:        dwarfData,
		cpu:          machoFile.Cpu,
		subCPU:       machoFile.SubCpu,
		closer:       closer,
	}, nil
}

func extractLCUUID(machoFile *macho.File) ([debugid.ByteLen]byte, bool) {
	var uuid [debugid.ByteLen]byte
	for _, load := range machoFile.Loads {
		raw := load.Raw()
		if len(raw) < 24 {
			continue
		}
		cmd := machoFile.ByteOrder.Uint32(raw[0:4])
		if cmd == loadCmdUUID {
			copy(uuid[:], raw[8:24])
			return uuid, true
		}
	}
	return uuid, false
}

func hasDWARFSections(machoFile *macho.File) bool {
	for _, sec := range machoFile.Sections {
		if sec.Seg == "__DWARF" && sec.Size > 0 {
			if sec.Name == "__debug_info" || sec.Name == "debug_info" || strings.HasPrefix(sec.Name, "__debug_") {
				return true
			}
		}
	}
	return false
}

func extractImageBase(machoFile *macho.File) uint64 {
	if textSeg := machoFile.Segment("__TEXT"); textSeg != nil {
		return textSeg.Addr
	}
	var base uint64
	found := false
	for _, load := range machoFile.Loads {
		seg, ok := load.(*macho.Segment)
		if !ok || (seg.Filesz == 0 && seg.Memsz == 0) {
			continue
		}
		if !found || seg.Addr < base {
			base = seg.Addr
			found = true
		}
	}
	return base
}

func mapCPU(cpu macho.Cpu) symcache.Arch {
	switch cpu {
	case macho.CpuArm64:
		return symcache.ArchARM64
	case macho.CpuAmd64:
		return symcache.ArchAMD64
	case macho.CpuArm:
		return symcache.ArchARM
	case macho.Cpu386:
		return symcache.ArchX86
	default:
		return symcache.ArchUnknown
	}
}

func collectPresentArches(arches []macho.FatArch) []symcache.Arch {
	seen := make(map[symcache.Arch]struct{}, len(arches))
	result := make([]symcache.Arch, 0, len(arches))
	for _, slice := range arches {
		arch := mapCPU(slice.Cpu)
		if _, exists := seen[arch]; exists {
			continue
		}
		seen[arch] = struct{}{}
		result = append(result, arch)
	}
	slices.Sort(result)
	return result
}

func sortObjects(objects []*Object) {
	slices.SortFunc(objects, func(left, right *Object) int {
		if order := cmp.Compare(left.Arch, right.Arch); order != 0 {
			return order
		}
		if order := cmp.Compare(left.DebugID, right.DebugID); order != 0 {
			return order
		}
		if order := cmp.Compare(left.cpu, right.cpu); order != 0 {
			return order
		}
		if order := cmp.Compare(left.subCPU, right.subCPU); order != 0 {
			return order
		}
		return cmp.Compare(left.OriginalPath, right.OriginalPath)
	})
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

func closeAll(objects []*Object) {
	for _, obj := range objects {
		_ = obj.Close()
	}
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

type sharedCloser struct {
	mu        sync.Mutex
	remaining int
	closers   []io.Closer
}

func newSharedCloser(refs int, closers ...io.Closer) *sharedCloser {
	return &sharedCloser{
		remaining: refs,
		closers:   closers,
	}
}

func (s *sharedCloser) handle() io.Closer {
	return &sharedCloserHandle{parent: s}
}

func (s *sharedCloser) release() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remaining <= 0 {
		return nil
	}
	s.remaining--
	if s.remaining > 0 {
		return nil
	}
	var firstErr error
	for _, closer := range s.closers {
		if closer == nil {
			continue
		}
		if err := closer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	s.closers = nil
	return firstErr
}

type sharedCloserHandle struct {
	once   sync.Once
	parent *sharedCloser
}

func (h *sharedCloserHandle) Close() error {
	var closeErr error
	h.once.Do(func() {
		closeErr = h.parent.release()
	})
	return closeErr
}
