// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/symbolic"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
)

func TestIngestEnrichmentPE(t *testing.T) {
	const id = "93c1a16f-14e7-c915-0fe1-a57c06313b3d"
	cfg := newTestConfig(t)
	cfg.Projects[0].UploadKeys = []string{testDebugFileUploadToken}
	srv, _ := startTestServer(t, cfg)
	api := client.New("http://"+srv.IngestAddr(), testDebugFileUploadToken)

	// Use the exact MinGW output from symbolic/testdata/pe/generate.sh.
	dll := filepath.Join("..", "..", "..", "symbolic", "testdata", "pe", "sample.dll")
	objects, err := symbolic.Discover(dll, symbolic.DiscoverOptions{})
	require.NoError(t, err)
	require.Len(t, objects, 1)
	obj := objects[0]
	defer func() { _ = obj.Close() }()
	cache, _, err := dwarfbuild.Build(obj.DWARF, obj.BuildOptions())
	require.NoError(t, err)
	original, err := os.ReadFile(dll)
	require.NoError(t, err)
	req := client.UploadDebugFileSymcacheRequest{
		Project: "1", DebugID: id, ObjectName: obj.ObjectName, ObjectKind: "pe", Arch: "x86_64",
		OriginalSHA256: fmt.Sprintf("%x", sha256.Sum256(original)), OriginalSize: int64(len(original)),
		ContentLength: int64(len(cache)),
	}
	for attempt := range 2 {
		result, uploadErr := api.UploadDebugFileSymcache(t.Context(), req, bytes.NewReader(cache))
		require.NoError(t, uploadErr)
		assert.Equal(t, attempt == 0, result.Created)
		assert.Equal(t, attempt == 1, result.AlreadyPresent())
		assert.Equal(t, "pe", result.DebugFile.ObjectKind)
		assert.Equal(t, "x86_64", result.DebugFile.Arch)
	}

	// This load base differs from the DLL preferred base. addr2line -fi at
	// preferred base + 0x1000 gives twice (line 5) inlined into sample (line 9).
	for index, tc := range []struct {
		name, kind, debugID string
		resolve             bool
	}{
		{"matched", "pe", id, true},
		{"wrong byte order", "pe", "6fa1c193-e714-15c9-0fe1-a57c06313b3d", false},
		{"zero", "pe", "00000000-0000-0000-0000-000000000000", false},
		{"malformed", "pe", "not-a-uuid", false},
		{"ELF identity", "elf", id, false},
		{"Mach-O identity", "macho", id, false},
		{"unknown kind", "unknown", id, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eventID := fmt.Sprintf("%032x", index+1)
			envelope := fmt.Sprintf(`{"event_id":"%[1]s"}
{"type":"event"}
{"event_id":"%[1]s","level":"fatal","exception":{"values":[{"type":"EXCEPTION_ACCESS_VIOLATION","stacktrace":{"frames":[{"instruction_addr":"0x7ffc1af61000","in_app":true}]}}]},"debug_meta":{"images":[{"type":"%[2]s","debug_id":"%[3]s","image_addr":"0x7ffc1af60000","image_size":"0x9000"}]}}
`, eventID, tc.kind, tc.debugID)
			postEnrichmentEnvelope(t, srv, []byte(envelope))
			require.NoError(t, srv.Flush(t.Context()))
			event := getQueryEvent(t, srv, eventID)
			assert.Contains(t, string(event.RawPayload), tc.debugID)
			assert.NotContains(t, string(event.RawPayload), "twice")
			if !tc.resolve {
				assert.Equal(t, model.SymbolicationStatusMissingSymbols, event.SymbolicationStatus)
				assert.Empty(t, event.ResolvedExceptions)
				return
			}
			require.Equal(t, model.SymbolicationStatusSymbolicated, event.SymbolicationStatus)
			require.Len(t, event.ResolvedExceptions, 1)
			frames := event.ResolvedExceptions[0].Frames
			require.Len(t, frames, 2)
			for i, name := range []string{"sample", "twice"} {
				assert.True(t, frames[i].Resolved)
				assert.Equal(t, name, frames[i].Function)
				assert.Equal(t, "sample.c", filepath.Base(frames[i].Filename))
				assert.Equal(t, []int{9, 5}[i], frames[i].LineNumber)
			}
		})
	}
}
