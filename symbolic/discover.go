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
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/cafecito-games/observe/symbolic/elfdwarf"
	"github.com/cafecito-games/observe/symbolic/machodwarf"
	"github.com/cafecito-games/observe/symbolic/pedwarf"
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
	// TargetKindPE is a standalone PE image.
	TargetKindPE
	// TargetKindPEPair is a stripped PE image paired with its .debug companion.
	TargetKindPEPair
)

// Target describes a discovered debug object location on disk without loading
// its DWARF sections. Pass a Target to OpenTarget to load its Object(s) on
// demand and release them before opening the next target.
type Target struct {
	// Kind identifies a dSYM bundle, standalone file or .debug pair.
	Kind TargetKind
	// ObjectKind is the binary container format (Mach-O, ELF or PE).
	ObjectKind symcache.ObjectKind
	// Path is the primary filesystem path (bundle directory, bare binary, or
	// the .debug file for a pair).
	Path string
	// CompanionPath is the stripped image path for a pair, otherwise empty.
	CompanionPath string
}

// DiscoverOptions configures debug object discovery across files, bundles,
// pairs, and directories.
type DiscoverOptions struct {
	// Arch filters universal (fat) Mach-O binaries to the requested architecture.
	// Leave zero (symcache.ArchUnknown) to emit every slice.
	Arch symcache.Arch
}

// Discover opens a dSYM bundle, a bare object file, or walks a directory
// to locate all usable debug objects. Results are deterministically ordered.
func Discover(path string, opts DiscoverOptions) ([]*Object, error) {
	return DiscoverPaths([]string{path}, opts)
}

// DiscoverPaths opens one or more paths, supporting any combination of dSYM
// bundles, bare Mach-O/ELF/PE files, explicit image + .debug pairs, and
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
// (supporting dSYM bundles, bare Mach-O/ELF/PE files, explicit image + .debug
// pairs, and directories to walk recursively) without opening DWARF sections.
// Results are deterministically ordered.
func DiscoverTargets(paths []string, _ DiscoverOptions) ([]Target, error) {
	if len(paths) == 0 {
		return nil, &NoObjectsFoundError{}
	}

	// Index all inputs together before pairing. This includes invalid files
	// from directory walks, so a bad sibling cannot silently break a pair.
	files := make(map[string]Target)
	cleaned := make([]string, len(paths))
	for idx, rawPath := range paths {
		path := filepath.Clean(rawPath)
		cleaned[idx] = path
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}

		if info.IsDir() && !machodwarf.IsBundle(path) {
			if err := discoverDirectoryTargets(path, files); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := addTarget(files, path, info.IsDir(), true); err != nil {
			return nil, err
		}
	}

	targets, err := pairTargets(files)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, &NoObjectsFoundError{Paths: cleaned}
	}
	sortTargets(targets)
	return targets, nil
}

// Keep the caller's spelling in diagnostics while deduplicating absolute and
// relative paths. Unrecognized files are ignored only in directory walks.
func addTarget(files map[string]Target, path string, bundle, explicit bool) (bool, error) {
	key, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	if previous, ok := files[key]; ok && previous.Kind != 0 {
		return true, nil
	}
	if bundle {
		files[key] = Target{Kind: TargetKindBundle, ObjectKind: symcache.ObjectKindMachO, Path: path}
		return true, nil
	}
	target, err := classifyExplicitFile(path)
	if !explicit && errors.Is(err, ErrUnrecognizedObject) {
		target.Path = path
		files[key] = target
		return false, nil
	}
	if err != nil {
		return false, err
	}
	files[key] = target
	return true, nil
}

func pairTargets(files map[string]Target) ([]Target, error) {
	var targets []Target
	for _, key := range slices.Sorted(maps.Keys(files)) {
		target, ok := files[key]
		if !ok {
			continue
		}
		debugKey := key + ".debug"
		if debug, exists := files[debugKey]; exists {
			switch {
			case target.Kind == TargetKindPE || debug.Kind == TargetKindPE:
				if target.Kind == 0 {
					return nil, &UnrecognizedObjectError{Path: target.Path}
				}
				if debug.Kind == 0 {
					return nil, &UnrecognizedObjectError{Path: debug.Path}
				}
				if target.Kind != debug.Kind {
					return nil, &pedwarf.FileError{Path: debug.Path, Cause: pedwarf.ErrPairMismatch}
				}
				if _, chained := files[debugKey+".debug"]; chained {
					return nil, &pedwarf.FileError{Path: debug.Path, Cause: pedwarf.ErrAmbiguousPair}
				}
				target.Kind = TargetKindPEPair
			case target.ObjectKind == symcache.ObjectKindELF && debug.ObjectKind == symcache.ObjectKindELF:
				target.Kind = TargetKindELFPair
			}
			if target.Kind == TargetKindPEPair || target.Kind == TargetKindELFPair {
				target.CompanionPath = target.Path
				target.Path = debug.Path
				delete(files, debugKey)
			}
		}
		if target.Kind != 0 {
			targets = append(targets, target)
		}
	}
	return targets, nil
}

// OpenTarget opens a single discovered Target and loads its DWARF data. It
// returns one Object for PE, ELF, thin Mach-O, or single-slice dSYM targets, and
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

	case TargetKindPE, TargetKindPEPair:
		var obj *pedwarf.Object
		var err error
		if target.Kind == TargetKindPEPair {
			obj, err = pedwarf.OpenPair(target.CompanionPath, target.Path)
		} else {
			obj, err = pedwarf.Open(target.Path)
		}
		if err != nil {
			return nil, err
		}
		return []*Object{fromPE(obj, target)}, nil

	default:
		return nil, &UnrecognizedObjectError{Path: target.Path}
	}
}

func discoverDirectoryTargets(root string, files map[string]Target) error {
	found := false
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && machodwarf.IsBundle(path) {
				if _, err := addTarget(files, path, true, false); err != nil {
					return err
				}
				found = true
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			// Follow symlinks only to regular files.
			if entry.Type()&fs.ModeSymlink == 0 {
				return nil
			}
			info, statErr := os.Stat(path)
			if statErr != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		recognized, err := addTarget(files, path, false, false)
		found = found || recognized
		return err
	})
	if walkErr != nil {
		return walkErr
	}
	if !found {
		return &NoObjectsFoundError{Paths: []string{root}}
	}
	return nil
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
			// ELF pairs are identified by magic. Keep that evidence on a
			// directory walk so OpenPair rejects a damaged sibling instead
			// of accepting the other half as a standalone image.
			return Target{ObjectKind: symcache.ObjectKindELF}, &UnrecognizedObjectError{Path: path, Cause: cause}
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

	case string(magic[:2]) == "MZ":
		file, err := os.Open(path)
		if err != nil {
			return Target{}, err
		}
		defer func() { _ = file.Close() }()
		if !pedwarf.HasSignature(file) {
			return Target{}, &UnrecognizedObjectError{Path: path, Cause: pedwarf.ErrNotPE}
		}
		return Target{Kind: TargetKindPE, ObjectKind: symcache.ObjectKindPE, Path: path}, nil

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
