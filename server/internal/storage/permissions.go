// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// privateDirMode is the permission set applied to the data directory and every
	// directory beneath it. Observe's SQLite partitions hold telemetry, device
	// records, enrollment code hashes, alert rules, and APNs push tokens, so a
	// local reader must not be able to bypass API authorization.
	privateDirMode fs.FileMode = 0o700

	// privateFileMode is the permission set applied to SQLite database files and
	// their WAL/SHM sidecars.
	privateFileMode fs.FileMode = 0o600

	// groupReadableBits are the permission bits that must never be set on stored
	// telemetry, regardless of the process umask.
	groupReadableBits fs.FileMode = 0o077
)

// ensurePrivateDir creates dir along with any missing parents and then tightens
// its permissions. os.MkdirAll only masks bits through the umask, and never
// widens or narrows an existing directory, so the explicit chmod is what makes
// the final mode independent of the caller's umask.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		return err
	}
	return tightenPath(dir, privateDirMode)
}

// tightenPath clears group and other permission bits on path when they are set.
// A path that is already private is left untouched so that an operator-chosen
// stricter mode survives, and a chmod that fails on an already-private path is
// not an error.
func tightenPath(path string, desired fs.FileMode) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&groupReadableBits == 0 {
		return nil
	}
	if err := os.Chmod(path, desired); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("restrict permissions on %q: %w", path, err)
	}
	return fmt.Errorf(
		"%q is readable by other users (mode %#o) and its permissions could not be tightened; "+
			"run `chmod -R go-rwx` on the Observe data directory as its owner",
		path, info.Mode().Perm(),
	)
}

// enforcePrivateSQLiteFiles tightens a SQLite database file and the WAL and SHM
// sidecars that the driver creates alongside it. Sidecars are created lazily, so
// a missing one is not an error.
func enforcePrivateSQLiteFiles(dbPath string) error {
	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm", dbPath + "-journal"} {
		if err := tightenPath(path, privateFileMode); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
	}
	return nil
}

// tightenStorageTree walks an existing data directory and makes every directory
// and regular file beneath it private. It exists so that a store created by an
// older Observe release, or under a permissive umask, is repaired at startup.
func tightenStorageTree(dataDir string) error {
	return filepath.WalkDir(dataDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		switch {
		case entry.IsDir():
			return tightenPath(path, privateDirMode)
		case entry.Type().IsRegular():
			return tightenPath(path, privateFileMode)
		default:
			return nil
		}
	})
}
