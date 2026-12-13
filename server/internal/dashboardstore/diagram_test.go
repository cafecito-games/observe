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

func TestDiagramArchitecturePublicationPreservesPriorRevisionOnFailure(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace dashboard SDK")
	}

	store := NewStore(newTestMetaDB(t))
	goldenPath := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata", "valid_diagram_architecture.golden.json")
	validDoc, err := os.ReadFile(goldenPath)
	require.NoError(t, err)

	storedResult, err := store.PutRaw(t.Context(), "prod-architecture", validDoc, PutOptions{
		UpdatedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), storedResult.Revision)

	const ambiguousDoc = `{
		"version": 1,
		"dashboard": "prod-architecture",
		"title": "Production architecture",
		"queries": {"api_db_rps": {"metric": "db.queries.total", "agg": "rate"}},
		"sections": [{
			"id": "deployment",
			"title": "Production deployment",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"mermaid": "architecture-beta\n  service api(server)[API]\n  service db(database)[Orders]\n  api:R -- L:db\n  api:R --> L:db\n",
					"bindings": [{"target": "api:R--L:db", "query": "api_db_rps"}]
				}]
			}]
		}]
	}`
	_, err = store.PutRaw(t.Context(), "prod-architecture", []byte(ambiguousDoc), PutOptions{
		ExpectedRevision: int64Ptr(1),
		UpdatedBy:        "admin",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ambiguous")

	stored, err := store.Get(t.Context(), "prod-architecture")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stored.Revision)
}

func TestSequenceDiagramPublicationPreservesPriorRevisionOnFailure(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace dashboard SDK")
	}

	store := NewStore(newTestMetaDB(t))
	goldenPath := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata", "valid_diagram_sequence_bound.golden.json")
	validDoc, err := os.ReadFile(goldenPath)
	require.NoError(t, err)

	dryResult, err := store.PutRaw(t.Context(), "checkout-sequence-diagram", validDoc, PutOptions{
		DryRun:    true,
		UpdatedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), dryResult.Revision)

	storedResult, err := store.PutRaw(t.Context(), "checkout-sequence-diagram", validDoc, PutOptions{
		UpdatedBy: "admin",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), storedResult.Revision)

	const invalidObserveIDDoc = `{
		"version": 1,
		"dashboard": "checkout-sequence-diagram",
		"title": "Checkout request sequence",
		"queries": {"orders_lookup_p95": {"metric": "orders.lookup.latency"}},
		"sections": [{
			"id": "request-flow",
			"title": "Request flow",
			"rows": [{
				"height": "tall",
				"widgets": [{
					"type": "diagram",
					"mermaid": "sequenceDiagram\n  participant API as Checkout\n  %% observe-id: misplaced\n  Note over API: Bad\n",
					"bindings": [{"target": "misplaced", "query": "orders_lookup_p95"}]
				}]
			}]
		}]
	}`
	_, err = store.PutRaw(t.Context(), "checkout-sequence-diagram", []byte(invalidObserveIDDoc), PutOptions{
		ExpectedRevision: int64Ptr(1),
		UpdatedBy:        "admin",
	})
	require.Error(t, err)

	stored, err := store.Get(t.Context(), "checkout-sequence-diagram")
	require.NoError(t, err)
	assert.Equal(t, int64(1), stored.Revision)
}
