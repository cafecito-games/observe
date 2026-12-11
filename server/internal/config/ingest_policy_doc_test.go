// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func TestIngestAuthDocExampleParsesCleanly(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "ingest-auth.md"))
	require.NoError(t, err)

	doc := string(docBytes)
	const startMarker = "<!-- example-ingest-policy:start -->"
	const endMarker = "<!-- example-ingest-policy:end -->"

	startIdx := strings.Index(doc, startMarker)
	require.NotEqual(t, -1, startIdx)
	afterStart := doc[startIdx+len(startMarker):]
	endIdx := strings.Index(afterStart, endMarker)
	require.NotEqual(t, -1, endIdx)

	snippet := strings.TrimSpace(afterStart[:endIdx])
	snippet = strings.TrimPrefix(snippet, "```yaml")
	snippet = strings.TrimSuffix(strings.TrimSpace(snippet), "```")

	pubQ3, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	pubQ4, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	env := map[string]string{
		"OBSERVE_QUERY_TOKEN":                    "doc-query-token",
		"OBSERVE_PRIVATE_INGEST_KEY_GAME_SERVER": "doc-private-game-server-key",
		"OBSERVE_ISSUER_KEY_2026_Q3":             base64.RawURLEncoding.EncodeToString(pubQ3),
		"OBSERVE_ISSUER_KEY_2026_Q4":             base64.RawURLEncoding.EncodeToString(pubQ4),
		"OBSERVE_KEY_WEB_APP":                    "doc-public-web-app-key",
	}

	cfg, err := config.Parse([]byte(strings.TrimSpace(snippet)+"\n"), func(key string) string {
		return env[key]
	})
	require.NoError(t, err, "documented ingest_policy example in docs/ingest-auth.md must parse and validate cleanly")

	gameServer, ok := cfg.FindProject("game-server")
	require.True(t, ok)
	assert.Equal(t, config.IngestPolicyModePrivate, gameServer.EffectiveIngestMode())
	assert.Equal(t, []string{"doc-private-game-server-key"}, gameServer.IngestPolicy.PrivateKeys)

	gameClient, ok := cfg.FindProject("game-client")
	require.True(t, ok)
	assert.Equal(t, config.IngestPolicyModeSigned, gameClient.EffectiveIngestMode())
	assert.Equal(t, "observe-ingest", gameClient.IngestPolicy.Audience)
	require.Len(t, gameClient.IngestPolicy.Issuers, 1)
	require.Len(t, gameClient.IngestPolicy.Issuers[0].Keys, 2)

	webApp, ok := cfg.FindProject("web-app")
	require.True(t, ok)
	assert.Equal(t, config.IngestPolicyModePublic, webApp.EffectiveIngestMode())
}
