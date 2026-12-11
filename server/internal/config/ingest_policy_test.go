// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func generateTestEd25519PublicKeyPEM(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	require.NoError(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: der,
	})
	return pub, priv, string(pemBytes)
}

func indentYAML(value string, spaces int) string {
	prefix := strings.Repeat(" ", spaces)
	lines := strings.Split(strings.TrimSpace(value), "\n")
	for index := range lines {
		lines[index] = prefix + lines[index]
	}
	return strings.Join(lines, "\n")
}

func TestParse_IngestPolicySignedValidFormats(t *testing.T) {
	pubPEM, _, pemText := generateTestEd25519PublicKeyPEM(t)
	pubFile, _, filePEMText := generateTestEd25519PublicKeyPEM(t)
	pubRawURL, _, _ := generateTestEd25519PublicKeyPEM(t)
	pubStdB64, _, _ := generateTestEd25519PublicKeyPEM(t)
	pubHex, _, _ := generateTestEd25519PublicKeyPEM(t)

	keyFile := filepath.Join(t.TempDir(), "issuer-file.pub")
	require.NoError(t, os.WriteFile(keyFile, []byte(filePEMText), 0o600))

	yamlData := "server:\n" +
		"  query_token: query-secret\n" +
		"projects:\n" +
		"  - id: \"1\"\n" +
		"    slug: game-client\n" +
		"    ingest_policy:\n" +
		"      mode: signed\n" +
		"      audience: observe-ingest\n" +
		"      max_token_ttl: 10m\n" +
		"      clock_skew: 15s\n" +
		"      issuers:\n" +
		"        - id: auth.example.com\n" +
		"          keys:\n" +
		"            - kid: key-pem-inline\n" +
		"              public_key: |\n" +
		indentYAML(pemText, 16) + "\n" +
		"            - kid: key-file\n" +
		"              public_key_file: " + keyFile + "\n" +
		"            - kid: key-env-rawurl\n" +
		"              public_key_env: OBSERVE_ISSUER_KEY_RAWURL\n" +
		"            - kid: key-std-b64\n" +
		"              public_key: " + base64.StdEncoding.EncodeToString(pubStdB64) + "\n" +
		"            - kid: key-hex\n" +
		"              public_key: " + hex.EncodeToString(pubHex) + "\n"

	cfg, err := Parse([]byte(yamlData), func(key string) string {
		if key == "OBSERVE_ISSUER_KEY_RAWURL" {
			return base64.RawURLEncoding.EncodeToString(pubRawURL)
		}
		return ""
	})
	require.NoError(t, err)

	project, ok := cfg.FindProject("game-client")
	require.True(t, ok)
	assert.Equal(t, IngestPolicyModeSigned, project.EffectiveIngestMode())
	assert.Equal(t, "observe-ingest", project.IngestPolicy.Audience)
	assert.Equal(t, 10*time.Minute, project.IngestPolicy.EffectiveMaxTokenTTL())
	assert.Equal(t, 15*time.Second, project.IngestPolicy.EffectiveClockSkew())
	require.Len(t, project.IngestPolicy.Issuers, 1)
	assert.Equal(t, "auth.example.com", project.IngestPolicy.Issuers[0].ID)
	require.Len(t, project.IngestPolicy.Issuers[0].Keys, 5)
	assert.Equal(t, pubPEM, project.IngestPolicy.Issuers[0].Keys[0].ParsedPublicKey())
	assert.Equal(t, pubFile, project.IngestPolicy.Issuers[0].Keys[1].ParsedPublicKey())
	assert.Equal(t, pubRawURL, project.IngestPolicy.Issuers[0].Keys[2].ParsedPublicKey())
	assert.Equal(t, pubStdB64, project.IngestPolicy.Issuers[0].Keys[3].ParsedPublicKey())
	assert.Equal(t, pubHex, project.IngestPolicy.Issuers[0].Keys[4].ParsedPublicKey())
}

func TestParse_IngestPolicySignedZeroClockSkewAllowed(t *testing.T) {
	pub, _, _ := generateTestEd25519PublicKeyPEM(t)
	rawB64 := base64.RawURLEncoding.EncodeToString(pub)

	yamlData := `
server:
  query_token: query-secret
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      clock_skew: 0s
      issuers:
        - id: game-auth
          keys:
            - kid: k1
              public_key: ` + rawB64 + `
`
	cfg, err := Parse([]byte(yamlData), nil)
	require.NoError(t, err)
	assert.Equal(t, time.Duration(0), cfg.Projects[0].IngestPolicy.EffectiveClockSkew())
	assert.Equal(t, DefaultIngestMaxTokenTTL, cfg.Projects[0].IngestPolicy.EffectiveMaxTokenTTL())
}

func TestParse_IngestPolicyPrivateValidAndDistinct(t *testing.T) {
	t.Run("resolves literal and environment private keys without requiring public_keys", func(t *testing.T) {
		yamlData := `
server:
  query_token: query-secret
  admin_token: admin-secret
projects:
  - id: "1"
    slug: backend
    ingest_policy:
      mode: private
      private_keys: [" literal-priv-1 "]
      private_keys_env: [PRIV_KEY_ENV, PRIV_KEY_DUP]
`
		env := map[string]string{
			"PRIV_KEY_ENV": " env-priv-2 ",
			"PRIV_KEY_DUP": "literal-priv-1",
		}
		cfg, err := Parse([]byte(yamlData), func(key string) string { return env[key] })
		require.NoError(t, err)

		project, ok := cfg.FindProject("backend")
		require.True(t, ok)
		assert.Equal(t, IngestPolicyModePrivate, project.EffectiveIngestMode())
		assert.Equal(t, []string{"literal-priv-1", "env-priv-2"}, project.IngestPolicy.PrivateKeys)
	})

	t.Run("rejects private key equal to query_token, admin_token, public_keys, or upload_keys without leaking secret", func(t *testing.T) {
		cases := []struct {
			name        string
			secret      string
			wantContain string
		}{
			{"query token", "super-secret-query-token", "must not equal server.query_token"},
			{"admin token", "super-secret-admin-token", "must not equal server.admin_token"},
			{"public key", "super-secret-public-key", "must not equal any projects[].public_keys value"},
			{"upload key", "super-secret-upload-key", "must not equal any projects[].upload_keys value"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				yamlData := `
server:
  query_token: super-secret-query-token
  admin_token: super-secret-admin-token
projects:
  - id: "1"
    public_keys: ["super-secret-public-key"]
    upload_keys: ["super-secret-upload-key"]
  - id: "2"
    ingest_policy:
      mode: private
      private_keys: ["` + tc.secret + `"]
`
				_, err := Parse([]byte(yamlData), nil)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantContain)
				assert.NotContains(t, err.Error(), tc.secret, "validation errors must never echo secret material")
			})
		}
	})

	t.Run("rejects unset private_keys_env even alongside literal key", func(t *testing.T) {
		yamlData := `
server:
  query_token: query-secret
projects:
  - id: "1"
    ingest_policy:
      mode: private
      private_keys: ["literal-priv"]
      private_keys_env: [MISSING_PRIV_KEY]
`
		_, err := Parse([]byte(yamlData), func(string) string { return "" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MISSING_PRIV_KEY")
	})
}

func TestParse_IngestPolicyFailClosedInvalidAndConflicting(t *testing.T) {
	pub, _, _ := generateTestEd25519PublicKeyPEM(t)
	validB64 := base64.RawURLEncoding.EncodeToString(pub)

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecDER, err := x509.MarshalPKIXPublicKey(&ecKey.PublicKey)
	require.NoError(t, err)
	ecPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecDER}))

	cases := []struct {
		name        string
		yamlData    string
		wantContain string
	}{
		{
			name: "omitted mode with explicit policy fields",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    public_keys: ["k1"]
    ingest_policy:
      audience: observe-ingest
`,
			wantContain: "ingest_policy.mode is required",
		},
		{
			name: "unknown mode",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    public_keys: ["k1"]
    ingest_policy:
      mode: hybrid
`,
			wantContain: `ingest_policy.mode "hybrid" must be`,
		},
		{
			name: "public mode with signed fields",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    public_keys: ["k1"]
    ingest_policy:
      mode: public
      audience: observe-ingest
`,
			wantContain: "audience is only valid",
		},
		{
			name: "public mode with private keys",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    public_keys: ["k1"]
    ingest_policy:
      mode: public
      private_keys: ["priv-1"]
`,
			wantContain: "private_keys and private_keys_env are only valid",
		},
		{
			name: "signed mode with private keys",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      private_keys: ["priv-1"]
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "private_keys and private_keys_env cannot be set",
		},
		{
			name: "signed mode missing issuers",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
`,
			wantContain: "at least one trusted issuer",
		},
		{
			name: "signed mode duplicate issuer id",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
        - id: auth
          keys:
            - kid: k2
              public_key: ` + validB64 + `
`,
			wantContain: `duplicate issuer id "auth"`,
		},
		{
			name: "signed mode missing audience",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "ingest_policy.audience is required",
		},
		{
			name: "signed mode negative max_token_ttl",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      max_token_ttl: -5m
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "max_token_ttl cannot be negative",
		},
		{
			name: "signed mode excessive max_token_ttl",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      max_token_ttl: 48h
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "max_token_ttl",
		},
		{
			name: "signed mode negative clock_skew",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      clock_skew: -1s
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "clock_skew cannot be negative",
		},
		{
			name: "signed mode clock_skew exceeds 5m cap",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      clock_skew: 6m
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "clock_skew (6m0s) cannot exceed 5m0s",
		},
		{
			name: "signed mode clock_skew exceeds max_token_ttl",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      max_token_ttl: 20s
      clock_skew: 30s
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "clock_skew (30s) cannot exceed ingest_policy.max_token_ttl (20s)",
		},
		{
			name: "signed mode duplicate kid",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: `duplicate kid "k1"`,
		},
		{
			name: "signed mode non-ed25519 key",
			yamlData: "server:\n  query_token: q\nprojects:\n  - id: \"1\"\n    ingest_policy:\n      mode: signed\n      audience: observe-ingest\n      issuers:\n        - id: auth\n          keys:\n            - kid: k1\n              public_key: |\n" +
				indentYAML(ecPEM, 16) + "\n",
			wantContain: "must be an Ed25519 public key",
		},
		{
			name: "signed mode multiple key sources conflict",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
              public_key_env: SOME_ENV
`,
			wantContain: "only one of public_key, public_key_env, or public_key_file",
		},
		{
			name: "signed mode kid exceeds maximum length",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth
          keys:
            - kid: ` + strings.Repeat("k", MaxIngestKeyIDLength+1) + `
              public_key: ` + validB64 + `
`,
			wantContain: "exceeds maximum length of 128 bytes",
		},
		{
			name: "private mode key exceeds bearer wire limit",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: private
      private_keys: ["` + strings.Repeat("p", MaxIngestBearerTokenBytes+1) + `"]
`,
			wantContain: "must not exceed 4096 bytes",
		},
		{
			name: "private mode missing keys",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: private
`,
			wantContain: "at least one private key",
		},
		{
			name: "private mode with issuers conflict",
			yamlData: `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: private
      private_keys: ["priv-1"]
      issuers:
        - id: auth
          keys:
            - kid: k1
              public_key: ` + validB64 + `
`,
			wantContain: "issuers cannot be set",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yamlData), func(string) string { return "" })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantContain)
			assert.NotContains(t, err.Error(), strings.Repeat("p", 64), "private key material must never be echoed in errors")
		})
	}

	t.Run("exact maximum kid and private key lengths are accepted", func(t *testing.T) {
		yamlData := `
server:
  query_token: q
projects:
  - id: "1"
    ingest_policy:
      mode: signed
      audience: observe-ingest
      issuers:
        - id: auth
          keys:
            - kid: ` + strings.Repeat("k", MaxIngestKeyIDLength) + `
              public_key: ` + validB64 + `
  - id: "2"
    ingest_policy:
      mode: private
      private_keys: ["` + strings.Repeat("p", MaxIngestBearerTokenBytes) + `"]
`
		_, err := Parse([]byte(yamlData), nil)
		require.NoError(t, err)
	})
}
