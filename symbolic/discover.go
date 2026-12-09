// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package symbolic

import (
	"cmp"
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
	var objects []*Object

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
			elfObj, err := elfdwarf.OpenPair(path, debugPath)
			if err != nil {
				closeAll(objects)
				return nil, err
			}
			objects = append(objects, fromELF(elfObj))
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
			closeAll(objects)
			return nil, err
		}

		if info.IsDir() {
			if machodwarf.IsBundle(path) {
				bundleObjs, openErr := machodwarf.Open(path, machodwarf.OpenOptions{Arch: opts.Arch})
				if openErr != nil {
					closeAll(objects)
					return nil, openErr
				}
				for _, obj := range bundleObjs {
					objects = append(objects, fromMachO(obj))
				}
				continue
			}

			dirObjs, walkErr := discoverDirectory(path, opts)
			if walkErr != nil {
				closeAll(objects)
				return nil, walkErr
			}
			objects = append(objects, dirObjs...)
			continue
		}

		fileObjs, openErr := openExplicitFile(path, opts)
		if openErr != nil {
			closeAll(objects)
			return nil, openErr
		}
		objects = append(objects, fileObjs...)
	}

	if len(objects) == 0 {
		return nil, &NoObjectsFoundError{Paths: cleaned}
	}

	sortObjects(objects)
	return objects, nil
}

func discoverDirectory(root string, opts DiscoverOptions) ([]*Object, error) {
	var objects []*Object
	var regularFiles []string

	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && machodwarf.IsBundle(path) {
				bundleObjs, openErr := machodwarf.Open(path, machodwarf.OpenOptions{Arch: opts.Arch})
				if openErr != nil {
					return openErr
				}
				for _, obj := range bundleObjs {
					objects = append(objects, fromMachO(obj))
				}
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
		closeAll(objects)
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
			elfObj, err := elfdwarf.OpenPair(filePath, debugPath)
			if err != nil {
				closeAll(objects)
				return nil, err
			}
			objects = append(objects, fromELF(elfObj))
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
			closeAll(objects)
			return nil, err
		}
		if !ok {
			continue
		}

		switch {
		case elfdwarf.HasELFMagic(magic[:]):
			elfObj, openErr := elfdwarf.Open(filePath)
			if openErr != nil {
				if errors.Is(openErr, elfdwarf.ErrNotELF) {
					continue
				}
				closeAll(objects)
				return nil, openErr
			}
			objects = append(objects, fromELF(elfObj))

		case machodwarf.HasMachOMagic(magic[:]):
			machoObjs, openErr := machodwarf.Open(filePath, machodwarf.OpenOptions{Arch: opts.Arch})
			if openErr != nil {
				if errors.Is(openErr, machodwarf.ErrNotMachO) {
					// Skip non-Mach-O files sharing 0xcafebabe magic (e.g. Java class files).
					continue
				}
				closeAll(objects)
				return nil, openErr
			}
			for _, obj := range machoObjs {
				objects = append(objects, fromMachO(obj))
			}
		}
	}

	if len(objects) == 0 {
		return nil, &NoObjectsFoundError{Paths: []string{root}}
	}

	sortObjects(objects)
	return objects, nil
}

func openExplicitFile(path string, opts DiscoverOptions) ([]*Object, error) {
	magic, ok, err := readMagic(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, &UnrecognizedObjectError{Path: path}
	}

	switch {
	case elfdwarf.HasELFMagic(magic[:]):
		elfObj, openErr := elfdwarf.Open(path)
		if openErr != nil {
			if errors.Is(openErr, elfdwarf.ErrNotELF) {
				return nil, &UnrecognizedObjectError{Path: path, Cause: openErr}
			}
			return nil, openErr
		}
		return []*Object{fromELF(elfObj)}, nil

	case machodwarf.HasMachOMagic(magic[:]):
		machoObjs, openErr := machodwarf.Open(path, machodwarf.OpenOptions{Arch: opts.Arch})
		if openErr != nil {
			if errors.Is(openErr, machodwarf.ErrNotMachO) {
				return nil, &UnrecognizedObjectError{Path: path, Cause: openErr}
			}
			return nil, openErr
		}
		result := make([]*Object, len(machoObjs))
		for idx, obj := range machoObjs {
			result[idx] = fromMachO(obj)
		}
		return result, nil

	default:
		return nil, &UnrecognizedObjectError{Path: path}
	}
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
