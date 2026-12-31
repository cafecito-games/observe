// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build !unix && !windows

package storage

import "os"

func tryLockFile(_ *os.File) error {
	return nil
}

func unlockFile(_ *os.File) error {
	return nil
}

func probeLockFile(_ string) error {
	return nil
}
