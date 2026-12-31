// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ErrDataDirLocked is returned when another live Store (in this process or
// another observe-server process) already holds the exclusive write lock for
// the data directory.
var ErrDataDirLocked = errors.New("storage data directory is locked by another writer")

const dataDirLockFilename = "meta.db.lock"

var (
	activeDataDirLocksMu sync.Mutex
	activeDataDirLocks   = make(map[string]struct{})
)

type dataDirLock struct {
	key  string
	path string
	file *os.File
	once sync.Once
}

func canonicalLockKey(dataDir string) string {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return filepath.Clean(dataDir)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(abs)
}

func acquireDataDirLock(dataDir string) (*dataDirLock, error) {
	key := canonicalLockKey(dataDir)

	activeDataDirLocksMu.Lock()
	if _, held := activeDataDirLocks[key]; held {
		activeDataDirLocksMu.Unlock()
		return nil, fmt.Errorf("%w: %q is already open for writing", ErrDataDirLocked, dataDir)
	}
	activeDataDirLocks[key] = struct{}{}
	activeDataDirLocksMu.Unlock()

	releaseInProcess := func() {
		activeDataDirLocksMu.Lock()
		delete(activeDataDirLocks, key)
		activeDataDirLocksMu.Unlock()
	}

	lockPath := filepath.Join(dataDir, dataDirLockFilename)
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, privateFileMode)
	if err != nil {
		releaseInProcess()
		return nil, fmt.Errorf("open data directory lock %q: %w", lockPath, err)
	}
	if err := tightenPath(lockPath, privateFileMode); err != nil {
		_ = file.Close()
		releaseInProcess()
		return nil, err
	}
	if err := tryLockFile(file); err != nil {
		_ = file.Close()
		releaseInProcess()
		if errors.Is(err, ErrDataDirLocked) {
			return nil, fmt.Errorf("%w: %q is locked by another running observe-server process", ErrDataDirLocked, dataDir)
		}
		return nil, fmt.Errorf("lock data directory %q: %w", lockPath, err)
	}

	return &dataDirLock{
		key:  key,
		path: lockPath,
		file: file,
	}, nil
}

// checkDataDirLock checks whether another live Store (in this process or
// another observe-server process) currently holds the exclusive write lock for
// dataDir without creating meta.db.lock or modifying any files on disk.
func checkDataDirLock(dataDir string) error {
	key := canonicalLockKey(dataDir)

	activeDataDirLocksMu.Lock()
	_, held := activeDataDirLocks[key]
	activeDataDirLocksMu.Unlock()
	if held {
		return fmt.Errorf("%w: %q is already open for writing", ErrDataDirLocked, dataDir)
	}

	lockPath := filepath.Join(dataDir, dataDirLockFilename)
	if err := probeLockFile(lockPath); err != nil {
		if errors.Is(err, ErrDataDirLocked) {
			return fmt.Errorf("%w: %q is locked by another running observe-server process", ErrDataDirLocked, dataDir)
		}
		return fmt.Errorf("probe data directory lock %q: %w", lockPath, err)
	}
	return nil
}

func (l *dataDirLock) release() error {
	if l == nil {
		return nil
	}
	var releaseErr error
	l.once.Do(func() {
		if l.file != nil {
			if err := unlockFile(l.file); err != nil {
				releaseErr = errors.Join(releaseErr, err)
			}
			if err := l.file.Close(); err != nil {
				releaseErr = errors.Join(releaseErr, err)
			}
		}
		activeDataDirLocksMu.Lock()
		delete(activeDataDirLocks, l.key)
		activeDataDirLocksMu.Unlock()
	})
	return releaseErr
}
