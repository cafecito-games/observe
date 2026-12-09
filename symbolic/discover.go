// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolic

import (
	"cmp"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/cafecito-games/observe/symbolic/elfdwarf"
	"github.com/cafecito-games/observe/symbolic/machodwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const magicFatLE uint32 = 0xbebafeca

// TargetKind identifies the on-disk form of a discovered debug object target.
type TargetKind uint8

const (
	// TargetKindBundle is a Mach-O dSYM bundle directory.
	TargetKindBundle TargetKind = iota + 1
	// TargetKindMachO is a bare thin or universal (fat) Mach-O file.
	TargetKindMachO
	// TargetKindELF is a standalone ELF file.
	TargetKindELF
	// TargetKindELFPair is a stripped ELF file paired with its .debug companion.
	TargetKindELFPair
)

// Target describes a discovered debug object location on disk without loading
// its DWARF sections. Pass a Target to OpenTarget to load its Object(s) on
// demand and release them before opening the next target.
type Target struct {
	// Kind identifies whether this target is a dSYM bundle, bare Mach-O,
	// standalone ELF, or ELF + .debug pair.
	Kind TargetKind
	// ObjectKind is the binary container format (Mach-O or ELF).
	ObjectKind symcache.ObjectKind
	// Path is the primary filesystem path (bundle directory, bare binary, or
	// the .debug file for an ELF pair).
	Path string
	// CompanionPath is the stripped ELF object path for TargetKindELFPair, or
	// empty for all other target kinds.
	CompanionPath string
}

// DiscoverOptions configures debug object discovery across files, bundles,
// pairs, and directories.
type DiscoverOptions struct {
	// Arch filters universal (fat) Mach-O binaries to the requested architecture.
	// Leave zero (symcache.ArchUnknown) to emit every slice.
	Arch symcache.Arch
}

// Discover opens a dSYM bundle, a bare Mach-O or ELF file, or walks a directory
// to locate all usable debug objects. Results are deterministically ordered.
func Discover(path string, opts DiscoverOptions) ([]*Object, error) {
	return DiscoverPaths([]string{path}, opts)
}

// DiscoverPaths opens one or more paths, supporting any combination of dSYM
// bundles, bare Mach-O/ELF files, explicit .so + .so.debug pairs, and
// directories to walk recursively. Results are deterministically ordered.
func DiscoverPaths(paths []string, opts DiscoverOptions) ([]*Object, error) {
	targets, err := DiscoverTargets(paths, opts)
	if err != nil {
		return nil, err
	}

	var objects []*Object
	for _, target := range targets {
		opened, openErr := OpenTarget(target, opts)
		if openErr != nil {
			closeAll(objects)
			return nil, openErr
		}
		objects = append(objects, opened...)
	}

	if len(objects) == 0 {
		cleaned := make([]string, len(paths))
		for idx, rawPath := range paths {
			cleaned[idx] = filepath.Clean(rawPath)
		}
		return nil, &NoObjectsFoundError{Paths: cleaned}
	}

	sortObjects(objects)
	return objects, nil
}

// DiscoverTargets locates debug object targets across one or more paths
// (supporting dSYM bundles, bare Mach-O/ELF files, explicit .so + .so.debug
// pairs, and directories to walk recursively) without opening DWARF sections.
// Results are deterministically ordered.
func DiscoverTargets(paths []string, _ DiscoverOptions) ([]Target, error) {
	if len(paths) == 0 {
		return nil, &NoObjectsFoundError{}
	}

	cleaned := make([]string, len(paths))
	pathSet := make(map[string]struct{}, len(paths))
	for idx, rawPath := range paths {
		clean := filepath.Clean(rawPath)
		cleaned[idx] = clean
		pathSet[clean] = struct{}{}
	}

	consumed := make(map[string]struct{}, len(cleaned))
	var targets []Target

	// First pair any explicitly provided <file> + <file>.debug ELF companions.
	for _, path := range cleaned {
		if _, already := consumed[path]; already {
			continue
		}
		debugPath := path + ".debug"
		if _, hasDebug := pathSet[debugPath]; !hasDebug {
			continue
		}
		if _, already := consumed[debugPath]; already {
			continue
		}
		if isRegularELF(path) && isRegularELF(debugPath) {
			targets = append(targets, Target{
				Kind:          TargetKindELFPair,
				ObjectKind:    symcache.ObjectKindELF,
				Path:          debugPath,
				CompanionPath: path,
			})
			consumed[path] = struct{}{}
			consumed[debugPath] = struct{}{}
		}
	}

	for _, path := range cleaned {
		if _, already := consumed[path]; already {
			continue
		}
		consumed[path] = struct{}{}

		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}

		if info.IsDir() {
			if machodwarf.IsBundle(path) {
				targets = append(targets, Target{
					Kind:       TargetKindBundle,
					ObjectKind: symcache.ObjectKindMachO,
					Path:       path,
				})
				continue
			}

			dirTargets, walkErr := discoverDirectoryTargets(path)
			if walkErr != nil {
				return nil, walkErr
			}
			targets = append(targets, dirTargets...)
			continue
		}

		fileTarget, classifyErr := classifyExplicitFile(path)
		if classifyErr != nil {
			return nil, classifyErr
		}
		targets = append(targets, fileTarget)
	}

	if len(targets) == 0 {
		return nil, &NoObjectsFoundError{Paths: cleaned}
	}

	sortTargets(targets)
	return targets, nil
}

// OpenTarget opens a single discovered Target and loads its DWARF data. It
// returns one Object for ELF, thin Mach-O, or single-slice dSYM targets, and
// one Object per matching slice for universal (fat) Mach-O targets. Callers
// must Close every returned Object when finished.
func OpenTarget(target Target, opts DiscoverOptions) ([]*Object, error) {
	switch target.Kind {
	case TargetKindBundle, TargetKindMachO:
		machoObjs, err := machodwarf.Open(target.Path, machodwarf.OpenOptions{Arch: opts.Arch})
		if err != nil {
			if errors.Is(err, machodwarf.ErrNotMachO) {
				return nil, &UnrecognizedObjectError{Path: target.Path, Cause: err}
			}
			return nil, err
		}
		objects := make([]*Object, len(machoObjs))
		for idx, obj := range machoObjs {
			objects[idx] = fromMachO(obj)
		}
		sortObjects(objects)
		return objects, nil

	case TargetKindELF:
		elfObj, err := elfdwarf.Open(target.Path)
		if err != nil {
			if errors.Is(err, elfdwarf.ErrNotELF) {
				return nil, &UnrecognizedObjectError{Path: target.Path, Cause: err}
			}
			return nil, err
		}
		return []*Object{fromELF(elfObj)}, nil

	case TargetKindELFPair:
		elfObj, err := elfdwarf.OpenPair(target.CompanionPath, target.Path)
		if err != nil {
			return nil, err
		}
		return []*Object{fromELF(elfObj)}, nil

	default:
		return nil, &UnrecognizedObjectError{Path: target.Path}
	}
}

func discoverDirectoryTargets(root string) ([]Target, error) {
	var targets []Target
	var regularFiles []string

	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && machodwarf.IsBundle(path) {
				targets = append(targets, Target{
					Kind:       TargetKindBundle,
					ObjectKind: symcache.ObjectKindMachO,
					Path:       path,
				})
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() {
			regularFiles = append(regularFiles, path)
			return nil
		}
		// Follow symlinks to regular files.
		if entry.Type()&fs.ModeSymlink != 0 {
			info, statErr := os.Stat(path)
			if statErr == nil && info.Mode().IsRegular() {
				regularFiles = append(regularFiles, path)
			}
		}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	slices.Sort(regularFiles)
	fileSet := make(map[string]struct{}, len(regularFiles))
	for _, filePath := range regularFiles {
		fileSet[filePath] = struct{}{}
	}

	consumed := make(map[string]struct{}, len(regularFiles))

	// Pair <file> and <file>.debug ELF companions discovered in the same directory.
	for _, filePath := range regularFiles {
		if _, already := consumed[filePath]; already {
			continue
		}
		debugPath := filePath + ".debug"
		if _, hasDebug := fileSet[debugPath]; !hasDebug {
			continue
		}
		if _, already := consumed[debugPath]; already {
			continue
		}
		if isRegularELF(filePath) && isRegularELF(debugPath) {
			targets = append(targets, Target{
				Kind:          TargetKindELFPair,
				ObjectKind:    symcache.ObjectKindELF,
				Path:          debugPath,
				CompanionPath: filePath,
			})
			consumed[filePath] = struct{}{}
			consumed[debugPath] = struct{}{}
		}
	}

	for _, filePath := range regularFiles {
		if _, already := consumed[filePath]; already {
			continue
		}
		magic, ok, err := readMagic(filePath)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}

		switch {
		case elfdwarf.HasELFMagic(magic[:]):
			valid, _, probeErr := probeELFHeader(filePath)
			if probeErr != nil {
				return nil, probeErr
			}
			if !valid {
				continue
			}
			targets = append(targets, Target{
				Kind:       TargetKindELF,
				ObjectKind: symcache.ObjectKindELF,
				Path:       filePath,
			})

		case machodwarf.HasMachOMagic(magic[:]):
			valid, _, probeErr := probeMachOHeader(filePath, magic)
			if probeErr != nil {
				return nil, probeErr
			}
			if !valid {
				// Skip non-Mach-O files sharing 0xcafebabe magic (e.g. Java class files).
				continue
			}
			targets = append(targets, Target{
				Kind:       TargetKindMachO,
				ObjectKind: symcache.ObjectKindMachO,
				Path:       filePath,
			})
		}
	}

	if len(targets) == 0 {
		return nil, &NoObjectsFoundError{Paths: []string{root}}
	}

	sortTargets(targets)
	return targets, nil
}

func classifyExplicitFile(path string) (Target, error) {
	magic, ok, err := readMagic(path)
	if err != nil {
		return Target{}, err
	}
	if !ok {
		return Target{}, &UnrecognizedObjectError{Path: path}
	}

	switch {
	case elfdwarf.HasELFMagic(magic[:]):
		valid, cause, probeErr := probeELFHeader(path)
		if probeErr != nil {
			return Target{}, probeErr
		}
		if !valid {
			return Target{}, &UnrecognizedObjectError{Path: path, Cause: cause}
		}
		return Target{
			Kind:       TargetKindELF,
			ObjectKind: symcache.ObjectKindELF,
			Path:       path,
		}, nil

	case machodwarf.HasMachOMagic(magic[:]):
		valid, cause, probeErr := probeMachOHeader(path, magic)
		if probeErr != nil {
			return Target{}, probeErr
		}
		if !valid {
			return Target{}, &UnrecognizedObjectError{Path: path, Cause: cause}
		}
		return Target{
			Kind:       TargetKindMachO,
			ObjectKind: symcache.ObjectKindMachO,
			Path:       path,
		}, nil

	default:
		return Target{}, &UnrecognizedObjectError{Path: path}
	}
}

func probeELFHeader(path string) (bool, error, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, nil, err
	}
	defer func() {
		_ = file.Close()
	}()

	elfFile, parseErr := elf.NewFile(file)
	if parseErr != nil {
		return false, parseErr, nil
	}
	_ = elfFile.Close()
	return true, nil, nil
}

func probeMachOHeader(path string, magic [4]byte) (bool, error, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, nil, err
	}
	defer func() {
		_ = file.Close()
	}()

	magicNum := binary.BigEndian.Uint32(magic[:])
	if magicNum == macho.MagicFat || magicNum == magicFatLE {
		fatFile, parseErr := macho.NewFatFile(file)
		if parseErr != nil {
			return false, parseErr, nil
		}
		_ = fatFile.Close()
		return true, nil, nil
	}

	machoFile, parseErr := macho.NewFile(file)
	if parseErr != nil {
		return false, parseErr, nil
	}
	_ = machoFile.Close()
	return true, nil, nil
}

func readMagic(path string) ([4]byte, bool, error) {
	var magic [4]byte
	file, err := os.Open(path)
	if err != nil {
		return magic, false, err
	}
	defer func() {
		_ = file.Close()
	}()

	_, readErr := io.ReadFull(file, magic[:])
	if readErr != nil {
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			return magic, false, nil
		}
		return magic, false, readErr
	}
	return magic, true, nil
}

func isRegularELF(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	magic, ok, err := readMagic(path)
	return err == nil && ok && elfdwarf.HasELFMagic(magic[:])
}

func sortTargets(targets []Target) {
	slices.SortFunc(targets, func(left, right Target) int {
		if order := cmp.Compare(left.ObjectKind, right.ObjectKind); order != 0 {
			return order
		}
		if order := cmp.Compare(left.Path, right.Path); order != 0 {
			return order
		}
		return cmp.Compare(left.CompanionPath, right.CompanionPath)
	})
}

func sortObjects(objects []*Object) {
	slices.SortFunc(objects, func(left, right *Object) int {
		if order := cmp.Compare(left.ObjectKind, right.ObjectKind); order != 0 {
			return order
		}
		if order := cmp.Compare(left.Arch, right.Arch); order != 0 {
			return order
		}
		if order := cmp.Compare(left.DebugID, right.DebugID); order != 0 {
			return order
		}
		return cmp.Compare(left.OriginalPath, right.OriginalPath)
	})
}

func closeAll(objects []*Object) {
	for _, obj := range objects {
		_ = obj.Close()
	}
}
