// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/symbolic/debugid"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/pedwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

func TestDifsUploadPE(t *testing.T) {
	const id = "93c1a16f-14e7-c915-0fe1-a57c06313b3d"
	dll := symbolicFixturePath(t, "pe", "sample.dll")
	split := symbolicFixturePath(t, "pe", "split")
	image := filepath.Join(split, "sample.dll")
	debug := image + ".debug"

	for _, tc := range []struct {
		name     string
		paths    []string
		original string
	}{
		{"full", []string{dll}, dll},
		{"split", []string{debug, image}, debug},
		{"overlap", []string{split, image, debug}, debug},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeDifsServer(t, "test-token")
			args := []string{"--url", fake.apiServer.URL, "--token", fake.expectedToken, "difs", "upload", "--project", "game", "--json"}
			code, out, stderr := execDifsCLI(t, "", nil, append(args, tc.paths...)...)
			require.Equal(t, exitCodeOK, code, stderr)
			var summary difsUploadSummary
			require.NoError(t, json.Unmarshal([]byte(out), &summary))
			require.Len(t, summary.Results, 1)
			item := summary.Results[0]
			assert.Equal(t, difUploadStatusUploaded, item.Status)
			assert.Equal(t, id, item.DebugID)
			assert.Equal(t, "sample.dll", item.ObjectName)
			assert.Equal(t, "pe", item.ObjectKind)
			assert.Equal(t, "x86_64", item.Arch)
			assert.Equal(t, map[string]int{id: 1}, fake.uploadAttemptsByID)
			cache, err := symcache.OpenBytes(fake.symcaches[id])
			require.NoError(t, err)
			assert.Equal(t, symcache.ObjectKindPE, cache.ObjectKind())
			assert.Equal(t, symcache.ArchAMD64, cache.Arch())
			assert.Equal(t, id, debugid.Format(cache.DebugID()))
			original, err := os.ReadFile(tc.original)
			require.NoError(t, err)
			assert.Equal(t, original, fake.archivedOriginals[item.ArchiveKey])
			code, _, stderr = execDifsCLI(t, "", nil, "--url", fake.apiServer.URL, "--token", fake.expectedToken, "difs", "rebuild", id)
			require.Equal(t, exitCodeOK, code, stderr)
			assert.Equal(t, 2, fake.uploadAttemptsByID[id])
		})
	}
}

func TestDifsUploadPEUnusableDWARF(t *testing.T) {
	image, err := os.ReadFile(symbolicFixturePath(t, "pe", "sample.dll"))
	require.NoError(t, err)
	p, err := pe.NewFile(bytes.NewReader(image))
	require.NoError(t, err)
	info := p.Section(".debug_info")
	require.NotNil(t, info)
	// Keep the DWARF 5 unit header but erase every DIE.
	clear(image[info.Offset+12 : info.Offset+info.VirtualSize])
	path := filepath.Join(t.TempDir(), "empty.dll")
	require.NoError(t, os.WriteFile(path, image, 0o600))
	assertPEFileError(t, path, dwarfbuild.ErrNoUsableUnits, path)
}

func TestDifsUploadPEFileErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*testing.T, []byte)
		want error
	}{
		{"stripped alone", nil, pedwarf.ErrNoDWARF},
		{"bad GUID", func(t *testing.T, image []byte) {
			pos := bytes.Index(image, []byte("RSDS"))
			require.GreaterOrEqual(t, pos, 0)
			clear(image[pos+4 : pos+20])
		}, pedwarf.ErrInvalidRSDS},
		{"missing RSDS", func(_ *testing.T, image []byte) {
			optional := binary.LittleEndian.Uint32(image[0x3c:]) + 24
			directory := optional + 112 + 8*pe.IMAGE_DIRECTORY_ENTRY_DEBUG
			clear(image[directory : directory+8])
		}, pedwarf.ErrMissingRSDS},
		{"invalid SizeOfImage", func(_ *testing.T, image []byte) {
			optional := binary.LittleEndian.Uint32(image[0x3c:]) + 24
			clear(image[optional+56 : optional+60])
		}, pedwarf.ErrNotPE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			image, err := os.ReadFile(symbolicFixturePath(t, "pe", "split", "sample.dll"))
			require.NoError(t, err)
			if tc.edit != nil {
				tc.edit(t, image)
			}
			path := filepath.Join(t.TempDir(), "broken.dll")
			require.NoError(t, os.WriteFile(path, image, 0o600))
			assertPEFileError(t, path, tc.want, path)
		})
	}
}

func assertPEFileError(t *testing.T, path string, want error, paths ...string) {
	t.Helper()
	fake := newFakeDifsServer(t, "test-token")
	var stderr bytes.Buffer
	app := newCLIApp(nil, io.Discard, &stderr)
	root := app.newRootCommand()
	app.root = root
	root.SetOut(io.Discard)
	root.SetErr(&stderr)
	root.SetArgs(append([]string{"--url", fake.apiServer.URL, "--token", fake.expectedToken, "difs", "upload", "--project", "game"}, paths...))
	err := root.ExecuteContext(t.Context())
	assert.Empty(t, fake.uploadAttemptsByID)
	assert.Contains(t, stderr.String(), path)
	require.ErrorIs(t, err, want)
	var fileErr *pedwarf.FileError
	require.ErrorAs(t, err, &fileErr)
	assert.Equal(t, path, fileErr.Path)
}

func TestDifsUploadPEDebugLink(t *testing.T) {
	for _, name := range []string{"absent", "bad CRC", "damaged companion", "wrong name", "swapped companion"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.CopyFS(dir, os.DirFS(symbolicFixturePath(t, "pe", "split"))))
			path := filepath.Join(dir, "sample.dll")
			image, err := os.ReadFile(path)
			require.NoError(t, err)
			p, err := pe.NewFile(bytes.NewReader(image))
			require.NoError(t, err)
			link := p.Section(".gnu_debuglink")
			require.NotNil(t, link)
			switch name {
			case "absent":
				image = bytes.Replace(image, []byte(".gnu_debuglink"), []byte(".old_debuglink"), 1)
			case "bad CRC":
				image[link.Offset+link.VirtualSize-1] ^= 1
			case "damaged companion":
				companion, readErr := os.ReadFile(path + ".debug")
				require.NoError(t, readErr)
				companion[2] ^= 1 // MS-DOS stub, leaves GUID, base and DWARF intact.
				require.NoError(t, os.WriteFile(path+".debug", companion, 0o600))
			case "wrong name":
				image[link.Offset] ^= 1
			case "swapped companion":
				copyFileForTest(t, symbolicFixturePath(t, "pe", "sample.exe"), path+".debug")
				assertPEFileError(t, path+".debug", pedwarf.ErrPairMismatch, dir)
				return
			}
			require.NoError(t, os.WriteFile(path, image, 0o600))
			if name != "absent" {
				assertPEFileError(t, path, pedwarf.ErrPairMismatch, dir)
				return
			}
			fake := newFakeDifsServer(t, "test-token")
			code, _, stderr := execDifsCLI(t, "", nil, "--url", fake.apiServer.URL, "--token", fake.expectedToken, "difs", "upload", "--project", "game", dir)
			require.Equal(t, exitCodeOK, code, stderr)
			assert.Len(t, fake.symcaches, 1)
		})
	}
}
