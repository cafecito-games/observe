// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build unix

package config

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// checkDirWritable performs a read-only check that dir exists, is a directory,
// and is writable by the current user without creating any files.
func checkDirWritable(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a directory", dir)
	}
	// Check both mode bits (so read-only dirs are caught even under root) and
	// kernel access(W_OK) (for ACLs, group permissions, and read-only mounts).
	if info.Mode().Perm()&0o222 == 0 {
		return errors.New("permission denied")
	}
	const wOK = 0x2
	if err := syscall.Access(dir, wOK); err != nil {
		return err
	}
	return nil
}
