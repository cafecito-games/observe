// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardstore

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServiceGraphPublication(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace dashboard SDK")
	}
	store := NewStore(newTestMetaDB(t))
	const prefix = `{"version":1,"dashboard":"dependencies","title":"Dependencies","project":"api","sections":[{"id":"traces","title":"Traces","rows":[{"height":"medium","widgets":[{"type":"service_graph","limit":20`
	const suffix = `}]}]}]}`
	for _, dry := range []bool{true, false} {
		result, err := store.PutRaw(t.Context(), "dependencies", []byte(prefix+suffix), PutOptions{DryRun: dry, UpdatedBy: "admin"})
		require.NoError(t, err)
		require.Equal(t, int64(1), result.Revision)
	}
	for _, dry := range []bool{true, false} {
		for _, bad := range []string{`,"metric":"cpu"`, `,"unknown":1`, `,"range":"-1s"`, `,"formula":"x"`} {
			_, err := store.PutRaw(t.Context(), "dependencies", []byte(prefix+bad+suffix), PutOptions{DryRun: dry, ExpectedRevision: int64Ptr(1), UpdatedBy: "admin"})
			require.Error(t, err, bad)
		}
	}
	stored, err := store.Get(t.Context(), "dependencies")
	require.NoError(t, err)
	require.Equal(t, int64(1), stored.Revision)
}
