// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import "time"

// DebugFile represents an indexed symcache entry stored in meta.db.
type DebugFile struct {
	DebugID         string    `json:"debug_id" doc:"Canonical lowercase UUID identifying the debug object."`
	ProjectID       string    `json:"project_id" doc:"Project ID that first uploaded this debug file."`
	CodeID          string    `json:"code_id,omitempty" doc:"Optional platform code identifier (e.g. ELF build ID or Mach-O UUID)."`
	ObjectKind      string    `json:"object_kind" doc:"Source binary container format (e.g. macho, elf)."`
	Arch            string    `json:"arch" doc:"Target CPU architecture (e.g. arm64, amd64)."`
	ObjectName      string    `json:"object_name" doc:"Original object filename (e.g. game.dSYM, libgame.so.debug)."`
	Release         string    `json:"release,omitempty" doc:"Optional release version associated with this debug file."`
	OriginalSize    int64     `json:"original_size" doc:"Size in bytes of the original debug file on the client."`
	OriginalSHA256  string    `json:"original_sha256" doc:"Hex-encoded SHA-256 digest of the original debug file."`
	SymcacheRelPath string    `json:"-" doc:"Relative path to the symcache file within the server data directory."`
	SymcacheBytes   int64     `json:"symcache_bytes" doc:"Size in bytes of the stored symcache index."`
	SymcacheVersion int       `json:"symcache_version" doc:"Binary symcache format version."`
	ArchiveKey      string    `json:"archive_key,omitempty" doc:"Object-storage key for the archived original debug file, if confirmed."`
	UploadedAt      time.Time `json:"uploaded_at" doc:"UTC timestamp when the symcache was stored."`
}

// DebugFileQuery filters debug file listings.
type DebugFileQuery struct {
	DebugID    string
	Project    string
	Release    string
	ObjectKind string
	Arch       string
	Limit      int
}
