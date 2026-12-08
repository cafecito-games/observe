// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	testRSAPrivateKeyOnce sync.Once
	testRSAPrivateKey     *rsa.PrivateKey
	testRSAPrivateKeyErr  error
)

func mustTestRSAPrivateKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testRSAPrivateKeyOnce.Do(func() {
		testRSAPrivateKey, testRSAPrivateKeyErr = rsa.GenerateKey(rand.Reader, 2048)
	})
	require.NoError(t, testRSAPrivateKeyErr)
	return testRSAPrivateKey
}

func encodeTestRSAPKCS1PEM(key *rsa.PrivateKey) string {
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

func encodeTestRSAPKCS8PEM(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: der,
	}))
}

func TestParse_GitHubConfigDefaultsAndEnvOverrides(t *testing.T) {
	key := mustTestRSAPrivateKey(t)
	pemPKCS1 := encodeTestRSAPKCS1PEM(key)

	t.Run("defaults without github section", func(t *testing.T) {
		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
`
		cfg, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, DefaultGitHubAPIBaseURL, cfg.GitHub.APIBaseURL)
		assert.Equal(t, DefaultGitHubWebBaseURL, cfg.GitHub.WebBaseURL)
		assert.False(t, cfg.GitHub.HasStaticApp())
		assert.Empty(t, cfg.GitHub.Token)
	})

	t.Run("headless PAT token_env resolved", func(t *testing.T) {
		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
github:
  token_env: GITHUB_TOKEN
`
		cfg, err := Parse([]byte(yamlData), func(name string) string {
			if name == "GITHUB_TOKEN" {
				return "ghp_test123"
			}
			return ""
		})
		require.NoError(t, err)
		assert.Equal(t, "ghp_test123", cfg.GitHub.Token)
		assert.False(t, cfg.GitHub.HasStaticApp())
	})

	t.Run("unset token_env fails closed", func(t *testing.T) {
		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
github:
  token_env: MISSING_GH_TOKEN
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "github.token_env names MISSING_GH_TOKEN, which is unset or empty")
	})

	t.Run("static GitHub App via env and key file", func(t *testing.T) {
		keyPath := filepath.Join(t.TempDir(), "app.pem")
		require.NoError(t, os.WriteFile(keyPath, []byte(pemPKCS1), 0o600))

		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
github:
  app_id: 424242
  app_slug: observe-ci
  client_id: Iv1.abc123
  client_secret_env: GH_APP_SECRET
  private_key_file: ` + keyPath + `
  api_base_url: http://127.0.0.1:9001/
  web_base_url: http://127.0.0.1:9002/
`
		cfg, err := Parse([]byte(yamlData), func(name string) string {
			if name == "GH_APP_SECRET" {
				return "super-secret"
			}
			return ""
		})
		require.NoError(t, err)
		assert.True(t, cfg.GitHub.HasStaticApp())
		assert.Equal(t, "http://127.0.0.1:9001", cfg.GitHub.APIBaseURL)
		assert.Equal(t, "http://127.0.0.1:9002", cfg.GitHub.WebBaseURL)

		resolved, err := ResolveGitHubAppSettings(cfg.GitHub)
		require.NoError(t, err)
		require.NotNil(t, resolved)
		assert.Equal(t, int64(424242), resolved.AppID)
		assert.Equal(t, "observe-ci", resolved.Slug)
		assert.Equal(t, "observe-ci", resolved.Name)
		assert.Equal(t, "http://127.0.0.1:9002/apps/observe-ci", resolved.HTMLURL)
		assert.Equal(t, "Iv1.abc123", resolved.ClientID)
		assert.Equal(t, "super-secret", resolved.ClientSecret)
		require.NotNil(t, resolved.PrivateKey)
	})

	t.Run("static GitHub App via single-line escaped env PEM PKCS8", func(t *testing.T) {
		pemPKCS8 := encodeTestRSAPKCS8PEM(t, key)
		escaped := strings.ReplaceAll(strings.TrimSpace(pemPKCS8), "\n", `\n`)

		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
github:
  app_id: 100
  app_slug: observe-env
  client_id: Iv1.xyz
  client_secret: direct-secret
  private_key_env: GH_PRIVATE_KEY
`
		cfg, err := Parse([]byte(yamlData), func(name string) string {
			if name == "GH_PRIVATE_KEY" {
				return escaped
			}
			return ""
		})
		require.NoError(t, err)

		resolved, err := ResolveGitHubAppSettings(cfg.GitHub)
		require.NoError(t, err)
		require.NotNil(t, resolved)
		assert.Equal(t, int64(100), resolved.AppID)
		assert.NotNil(t, resolved.PrivateKey)
	})

	t.Run("partial static GitHub App fails closed", func(t *testing.T) {
		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
github:
  app_id: 99
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "github.app_slug")
		assert.Contains(t, err.Error(), "github.client_id")
		assert.Contains(t, err.Error(), "github.client_secret")
		assert.Contains(t, err.Error(), "private_key")
	})

	t.Run("rejects conflicting private key sources", func(t *testing.T) {
		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
github:
  app_id: 99
  app_slug: conflict
  client_id: Iv1.abc
  client_secret: secret
  private_key_file: /tmp/key.pem
  private_key_env: GH_KEY
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cannot both be set")
	})

	t.Run("rejects invalid API and Web base URLs", func(t *testing.T) {
		yamlData := `
server:
  query_token: test-token
projects:
  - id: "1"
    public_keys: ["k1"]
github:
  api_base_url: ftp://invalid.example
  web_base_url: https://user:pass@github.com
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "github.api_base_url")
		assert.Contains(t, err.Error(), "github.web_base_url")
	})
}

func TestParseGitHubPrivateKey_RejectsNonRSAAndShortKeys(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	require.NoError(t, err)
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER}))

	_, err = ParseGitHubPrivateKey(ecPEM)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must be an RSA private key")

	shortKey, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	shortPEM := encodeTestRSAPKCS1PEM(shortKey)
	_, err = ParseGitHubPrivateKey(shortPEM)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least 2048 bits")

	_, err = ParseGitHubPrivateKey("not-a-pem")
	require.Error(t, err)
}
