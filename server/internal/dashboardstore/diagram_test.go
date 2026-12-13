// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardstore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiagramPublicationPreservesPriorRevisionOnFailure(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace dashboard SDK")
	}

	store := NewStore(newTestMetaDB(t))
	goldenPath := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata", "valid_diagram_flowchart.golden.json")
	validDoc, err := os.ReadFile(goldenPath)
	require.NoError(t, err)

	dryResult, err := store.PutRaw(t.Context(), "checkout-diagram", validDoc, PutOptions{
		DryRun:    true,
		UpdatedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryResult.Revision)

	storedResult, err := store.PutRaw(t.Context(), "checkout-diagram", validDoc, PutOptions{
		UpdatedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), storedResult.Revision)

	const invalidDoc = `{
		"version": 1,
		"dashboard": "checkout-diagram",
		"title": "Checkout topology",
		"queries": {"checkout_p99": {"metric": "checkout.latency"}},
		"sections": [{
			"id": "topology",
			"title": "Checkout flow",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"mermaid": "flowchart LR\n  api[API] --> db[(DB)]\n",
					"bindings": [{"target": "missing", "query": "checkout_p99"}]
				}]
			}]
		}]
	}`
	_, err = store.PutRaw(t.Context(), "checkout-diagram", []byte(invalidDoc), PutOptions{
		ExpectedRevision: int64Ptr(1),
		UpdatedBy:        "admin",
	})
	require.Error(t, err)

	stored, err := store.Get(t.Context(), "checkout-diagram")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stored.Revision)
}

func TestStateDiagramPublicationPreservesPriorRevisionOnFailure(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace dashboard SDK")
	}

	store := NewStore(newTestMetaDB(t))
	goldenPath := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata", "valid_diagram_state_bound.golden.json")
	validDoc, err := os.ReadFile(goldenPath)
	require.NoError(t, err)

	dryResult, err := store.PutRaw(t.Context(), "matchmaking-state-live", validDoc, PutOptions{
		DryRun:    true,
		UpdatedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryResult.Revision)

	storedResult, err := store.PutRaw(t.Context(), "matchmaking-state-live", validDoc, PutOptions{
		UpdatedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), storedResult.Revision)

	const ambiguousDoc = `{
		"version": 1,
		"dashboard": "matchmaking-state-live",
		"title": "Player matchmaking live",
		"queries": {"matchmaking_queue_rate": {"metric": "matchmaker.queue.enqueued", "agg": "rate"}},
		"sections": [{
			"id": "lifecycle",
			"title": "Player matchmaking lifecycle",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"mermaid": "stateDiagram-v2\n  Lobby --> Matchmaking: queue\n  Lobby --> Matchmaking: queue\n",
					"bindings": [{"target": "Lobby->Matchmaking:queue", "query": "matchmaking_queue_rate"}]
				}]
			}]
		}]
	}`
	_, err = store.PutRaw(t.Context(), "matchmaking-state-live", []byte(ambiguousDoc), PutOptions{
		ExpectedRevision: int64Ptr(1),
		UpdatedBy:        "admin",
	})
	require.Error(t, err)

	stored, err := store.Get(t.Context(), "matchmaking-state-live")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stored.Revision)
}
