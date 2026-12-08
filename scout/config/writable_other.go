// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build !unix

package config

import (
	"errors"
	"fmt"
	"os"
)

func checkDirWritable(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a directory", dir)
	}
	if info.Mode().Perm()&0o222 == 0 {
		return errors.New("permission denied")
	}
	return nil
}
