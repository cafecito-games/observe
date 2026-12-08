// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package archive

import (
	"archive/tar"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// CompressFile compresses srcPath with zstd (default level 3) and writes the result atomically to dstPath.
func CompressFile(srcPath, dstPath string) (retErr error) {
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open source %q: %w", srcPath, err)
	}
	defer func() { _ = srcFile.Close() }()

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return fmt.Errorf("create destination directory for %q: %w", dstPath, err)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), ".observe-zst-*")
	if err != nil {
		return fmt.Errorf("create temp file for %q: %w", dstPath, err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		if retErr != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	encoder, err := zstd.NewWriter(tmpFile, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return fmt.Errorf("create zstd encoder: %w", err)
	}
	if _, err := io.Copy(encoder, srcFile); err != nil {
		_ = encoder.Close()
		return fmt.Errorf("compress %q: %w", srcPath, err)
	}
	if err := encoder.Close(); err != nil {
		return fmt.Errorf("finalize zstd stream for %q: %w", dstPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp file for %q: %w", dstPath, err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("rename compressed file to %q: %w", dstPath, err)
	}
	return nil
}

// DecompressFile decompresses a zstd-compressed srcPath and writes the output atomically to dstPath.
func DecompressFile(srcPath, dstPath string) (retErr error) {
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open compressed source %q: %w", srcPath, err)
	}
	defer func() { _ = srcFile.Close() }()

	decoder, err := zstd.NewReader(srcFile)
	if err != nil {
		return fmt.Errorf("create zstd decoder: %w", err)
	}
	defer decoder.Close()

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return fmt.Errorf("create destination directory for %q: %w", dstPath, err)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), ".observe-unzst-*")
	if err != nil {
		return fmt.Errorf("create temp file for %q: %w", dstPath, err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		if retErr != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, decoder); err != nil {
		return fmt.Errorf("decompress %q: %w", srcPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close decompressed temp file for %q: %w", dstPath, err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("rename decompressed file to %q: %w", dstPath, err)
	}
	return nil
}

// CompressDirTarZstd archives all regular files under srcDir into a deterministic zstd-compressed tar file at dstPath.
func CompressDirTarZstd(srcDir, dstPath string) (retErr error) {
	info, err := os.Stat(srcDir)
	if err != nil {
		return fmt.Errorf("stat source directory %q: %w", srcDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source path %q is not a directory", srcDir)
	}

	var relPaths []string
	if err := filepath.WalkDir(srcDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		relPaths = append(relPaths, rel)
		return nil
	}); err != nil {
		return fmt.Errorf("walk %q: %w", srcDir, err)
	}
	slices.Sort(relPaths)

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return fmt.Errorf("create destination directory for %q: %w", dstPath, err)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), ".observe-tarzst-*")
	if err != nil {
		return fmt.Errorf("create temp archive for %q: %w", dstPath, err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		if retErr != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	encoder, err := zstd.NewWriter(tmpFile, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return fmt.Errorf("create zstd encoder: %w", err)
	}
	tarWriter := tar.NewWriter(encoder)

	for _, rel := range relPaths {
		fullPath := filepath.Join(srcDir, rel)
		fileInfo, err := os.Stat(fullPath)
		if err != nil {
			_ = tarWriter.Close()
			_ = encoder.Close()
			return fmt.Errorf("stat %q: %w", fullPath, err)
		}
		header, err := tar.FileInfoHeader(fileInfo, "")
		if err != nil {
			_ = tarWriter.Close()
			_ = encoder.Close()
			return fmt.Errorf("build tar header for %q: %w", rel, err)
		}
		header.Name = strings.TrimPrefix(filepath.ToSlash(rel), "./")
		if err := tarWriter.WriteHeader(header); err != nil {
			_ = tarWriter.Close()
			_ = encoder.Close()
			return fmt.Errorf("write tar header for %q: %w", rel, err)
		}
		if err := copyFileToWriter(fullPath, tarWriter); err != nil {
			_ = tarWriter.Close()
			_ = encoder.Close()
			return err
		}
	}

	if err := tarWriter.Close(); err != nil {
		_ = encoder.Close()
		return fmt.Errorf("finalize tar archive %q: %w", dstPath, err)
	}
	if err := encoder.Close(); err != nil {
		return fmt.Errorf("finalize zstd archive %q: %w", dstPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp archive %q: %w", dstPath, err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("rename tar.zst archive to %q: %w", dstPath, err)
	}
	return nil
}

func copyFileToWriter(path string, dst io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = file.Close() }()
	if _, err := io.Copy(dst, file); err != nil {
		return fmt.Errorf("read %q: %w", path, err)
	}
	return nil
}
