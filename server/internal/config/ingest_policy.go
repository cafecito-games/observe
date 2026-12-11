// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

// IngestPolicyMode selects how a project authenticates incoming Sentry envelopes.
type IngestPolicyMode string

const (
	// IngestPolicyModePublic authenticates envelopes using legacy project DSN
	// public keys (X-Sentry-Auth, ?sentry_key=, or envelope header dsn).
	IngestPolicyModePublic IngestPolicyMode = "public"

	// IngestPolicyModeSigned requires short-lived Ed25519 signed sender
	// credentials in the Authorization: Bearer header with no DSN fallback.
	IngestPolicyModeSigned IngestPolicyMode = "signed"

	// IngestPolicyModePrivate requires confidential per-project service keys in
	// the Authorization: Bearer header, strictly distinct from Query/Admin,
	// public, and upload keys, with no DSN fallback.
	IngestPolicyModePrivate IngestPolicyMode = "private"

	// DefaultIngestMaxTokenTTL is the default maximum lifetime (exp - iat) for
	// signed ingest sender credentials when ingest_policy.max_token_ttl is unset.
	DefaultIngestMaxTokenTTL = 15 * time.Minute

	// MaxIngestMaxTokenTTL bounds ingest_policy.max_token_ttl so signed ingest
	// credentials remain short-lived.
	MaxIngestMaxTokenTTL = 24 * time.Hour

	// DefaultIngestClockSkew is the default clock-skew tolerance applied when
	// validating signed token nbf, iat, and exp bounds.
	DefaultIngestClockSkew = 30 * time.Second

	// MaxIngestClockSkew bounds ingest_policy.clock_skew to prevent unbounded
	// validity extension.
	MaxIngestClockSkew = 5 * time.Minute

	// MaxIngestBearerTokenBytes bounds the wire length of an Authorization
	// Bearer credential in signed and private ingest modes.
	MaxIngestBearerTokenBytes = 4096

	// MaxIngestKeyIDLength bounds the byte length of an issuer signing key ID ("kid").
	MaxIngestKeyIDLength = 128

	maxEd25519PublicKeyFileBytes = 64 << 10 // 64 KiB
)

// Canonical ingest scope names match the 8 canonical Sentry envelope categories
// handled by Observe (aligned with projects[].allowed_categories).
const (
	IngestScopeTraceMetric  = "trace_metric"
	IngestScopeLog          = "log"
	IngestScopeEvent        = "event"
	IngestScopeAttachment   = "attachment"
	IngestScopeFeedback     = "feedback"
	IngestScopeTransaction  = "transaction"
	IngestScopeSession      = "session"
	IngestScopeClientReport = "client_report"
)

var canonicalIngestScopes = []string{
	IngestScopeTraceMetric,
	IngestScopeLog,
	IngestScopeEvent,
	IngestScopeAttachment,
	IngestScopeFeedback,
	IngestScopeTransaction,
	IngestScopeSession,
	IngestScopeClientReport,
}

// CanonicalIngestScopes returns a fresh slice of all supported canonical
// envelope categories accepted in signed ingest token scopes.
func CanonicalIngestScopes() []string {
	return slices.Clone(canonicalIngestScopes)
}

// IsValidIngestScope reports whether scope is one of the 8 canonical envelope
// categories accepted in signed ingest token scopes.
func IsValidIngestScope(scope string) bool {
	return slices.Contains(canonicalIngestScopes, scope)
}

// IngestPolicyConfig defines how a project authenticates incoming telemetry
// envelopes on the Ingest HTTP listener. When omitted, the project defaults to
// legacy DSN authentication ("public").
type IngestPolicyConfig struct {
	Mode           IngestPolicyMode     `yaml:"mode"`
	Audience       string               `yaml:"audience"`
	MaxTokenTTL    time.Duration        `yaml:"max_token_ttl"`
	ClockSkew      *time.Duration       `yaml:"clock_skew"`
	Issuers        []IngestIssuerConfig `yaml:"issuers"`
	PrivateKeys    []string             `yaml:"private_keys"`
	PrivateKeysEnv []string             `yaml:"private_keys_env"`

	hasBlankPrivateKey       bool
	unresolvedPrivateKeyEnvs []string
}

// IngestIssuerConfig declares one trusted Ed25519 token issuer and its active
// verification keys indexed by key ID ("kid") for rotation.
type IngestIssuerConfig struct {
	ID   string            `yaml:"id"`
	Keys []IngestKeyConfig `yaml:"keys"`
}

// IngestKeyConfig declares one Ed25519 verification public key for an issuer.
type IngestKeyConfig struct {
	KeyID         string `yaml:"kid"`
	PublicKey     string `yaml:"public_key"`
	PublicKeyEnv  string `yaml:"public_key_env"`
	PublicKeyFile string `yaml:"public_key_file"`

	hasInlinePublicKey     bool
	unresolvedPublicKeyEnv bool
	parsedPublicKey        ed25519.PublicKey
}

// ParsedPublicKey returns a copy of the validated Ed25519 public key bytes.
func (k IngestKeyConfig) ParsedPublicKey() ed25519.PublicKey {
	if len(k.parsedPublicKey) == 0 {
		return nil
	}
	return slices.Clone(k.parsedPublicKey)
}

// EffectiveMode returns the project's active ingest policy mode, defaulting to
// IngestPolicyModePublic when omitted.
func (p IngestPolicyConfig) EffectiveMode() IngestPolicyMode {
	trimmed := IngestPolicyMode(strings.TrimSpace(string(p.Mode)))
	if trimmed == "" {
		return IngestPolicyModePublic
	}
	return trimmed
}

// EffectiveMaxTokenTTL returns the configured max token TTL or the default (15m).
func (p IngestPolicyConfig) EffectiveMaxTokenTTL() time.Duration {
	if p.MaxTokenTTL <= 0 {
		return DefaultIngestMaxTokenTTL
	}
	return p.MaxTokenTTL
}

// EffectiveClockSkew returns the configured clock skew tolerance or the default (30s).
func (p IngestPolicyConfig) EffectiveClockSkew() time.Duration {
	if p.ClockSkew == nil {
		return DefaultIngestClockSkew
	}
	return *p.ClockSkew
}

// HasNonModeSettings reports whether any policy setting besides mode is populated.
func (p IngestPolicyConfig) HasNonModeSettings() bool {
	return strings.TrimSpace(p.Audience) != "" ||
		p.MaxTokenTTL != 0 ||
		p.ClockSkew != nil ||
		len(p.Issuers) > 0 ||
		len(p.PrivateKeys) > 0 ||
		len(p.PrivateKeysEnv) > 0 ||
		p.hasBlankPrivateKey
}

// EffectiveIngestMode returns the project's effective ingest authentication mode.
func (p ProjectConfig) EffectiveIngestMode() IngestPolicyMode {
	return p.IngestPolicy.EffectiveMode()
}

// ParseEd25519PublicKey parses an Ed25519 verification public key in PKIX PEM
// ("-----BEGIN PUBLIC KEY-----") or raw 32-byte base64, base64url, or hex format.
func ParseEd25519PublicKey(raw string) (ed25519.PublicKey, error) {
	normalized := normalizePEMText(raw)
	if normalized == "" {
		return nil, errors.New("public key is empty")
	}

	var pubKey ed25519.PublicKey
	if strings.HasPrefix(normalized, "-----BEGIN") {
		block, remainder := pem.Decode([]byte(normalized))
		if block == nil {
			return nil, errors.New("public key is not valid PEM")
		}
		if len(bytes.TrimSpace(remainder)) > 0 {
			return nil, errors.New("public key PEM must contain a single block without trailing data")
		}
		if block.Type != "PUBLIC KEY" {
			return nil, fmt.Errorf("public key PEM block type %q must be PUBLIC KEY", block.Type)
		}
		if len(block.Headers) > 0 {
			return nil, errors.New("headered PEM public keys are not supported")
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, errors.New("public key is not a valid PKIX public key")
		}
		key, ok := parsed.(ed25519.PublicKey)
		if !ok {
			return nil, fmt.Errorf("public key must be an Ed25519 public key, got %T", parsed)
		}
		pubKey = key
	} else {
		if strings.ContainsFunc(normalized, unicode.IsSpace) {
			return nil, errors.New("raw Ed25519 public key must not contain whitespace")
		}
		decoded, err := decodeRawEd25519Key(normalized)
		if err != nil {
			return nil, errors.New("public key must be PKIX PEM or base64/base64url/hex encoded 32-byte Ed25519 key")
		}
		pubKey = ed25519.PublicKey(decoded)
	}

	if len(pubKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("Ed25519 public key must be %d bytes, got %d", ed25519.PublicKeySize, len(pubKey))
	}
	var zeroKey [ed25519.PublicKeySize]byte
	if bytes.Equal(pubKey, zeroKey[:]) {
		return nil, errors.New("Ed25519 public key must not be all zeros")
	}
	return slices.Clone(pubKey), nil
}

func decodeRawEd25519Key(encoded string) ([]byte, error) {
	if len(encoded) == ed25519.PublicKeySize*2 {
		if decoded, err := hex.DecodeString(encoded); err == nil && len(decoded) == ed25519.PublicKeySize {
			return decoded, nil
		}
	}
	encodings := []*base64.Encoding{
		base64.RawURLEncoding.Strict(),
		base64.URLEncoding.Strict(),
		base64.RawStdEncoding.Strict(),
		base64.StdEncoding.Strict(),
	}
	for _, enc := range encodings {
		decoded, err := enc.DecodeString(encoded)
		if err == nil && len(decoded) == ed25519.PublicKeySize {
			return decoded, nil
		}
	}
	return nil, errors.New("invalid raw Ed25519 key")
}

func applyIngestPolicyDefaults(policy *IngestPolicyConfig, lookupEnv func(string) string) {
	policy.Mode = IngestPolicyMode(strings.TrimSpace(string(policy.Mode)))
	policy.Audience = strings.TrimSpace(policy.Audience)

	for issuerIdx := range policy.Issuers {
		issuer := &policy.Issuers[issuerIdx]
		issuer.ID = strings.TrimSpace(issuer.ID)
		for keyIdx := range issuer.Keys {
			key := &issuer.Keys[keyIdx]
			key.KeyID = strings.TrimSpace(key.KeyID)
			key.PublicKey = strings.TrimSpace(key.PublicKey)
			key.PublicKeyEnv = strings.TrimSpace(key.PublicKeyEnv)
			key.PublicKeyFile = strings.TrimSpace(key.PublicKeyFile)
			key.hasInlinePublicKey = key.PublicKey != ""
			key.unresolvedPublicKeyEnv = false
			if key.PublicKey == "" && key.PublicKeyEnv != "" && lookupEnv != nil {
				resolved := strings.TrimSpace(lookupEnv(key.PublicKeyEnv))
				if resolved == "" {
					key.unresolvedPublicKeyEnv = true
				} else {
					key.PublicKey = resolved
				}
			}
		}
	}

	policy.hasBlankPrivateKey = false
	normalizedPrivateKeys := make([]string, 0, len(policy.PrivateKeys)+len(policy.PrivateKeysEnv))
	for _, key := range policy.PrivateKeys {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			policy.hasBlankPrivateKey = true
			continue
		}
		if !slices.Contains(normalizedPrivateKeys, trimmed) {
			normalizedPrivateKeys = append(normalizedPrivateKeys, trimmed)
		}
	}
	policy.unresolvedPrivateKeyEnvs = nil
	for _, rawEnvName := range policy.PrivateKeysEnv {
		envName := strings.TrimSpace(rawEnvName)
		if envName == "" {
			continue
		}
		value := ""
		if lookupEnv != nil {
			value = strings.TrimSpace(lookupEnv(envName))
		}
		if value == "" {
			policy.unresolvedPrivateKeyEnvs = append(policy.unresolvedPrivateKeyEnvs, envName)
			continue
		}
		if !slices.Contains(normalizedPrivateKeys, value) {
			normalizedPrivateKeys = append(normalizedPrivateKeys, value)
		}
	}
	policy.PrivateKeys = normalizedPrivateKeys
}

// ValidateIngestPolicy validates a project's ingest policy and resolves any
// Ed25519 public keys. It is called both by Config.Validate and by server.New
// so programmatic configs and YAML configs enforce the same single policy.
func ValidateIngestPolicy(
	prefix string,
	policy *IngestPolicyConfig,
	queryToken string,
	adminToken string,
	publicKeys map[string]struct{},
	uploadKeys map[string]struct{},
) []error {
	if policy == nil {
		return nil
	}

	rawMode := IngestPolicyMode(strings.TrimSpace(string(policy.Mode)))
	if rawMode == "" && policy.HasNonModeSettings() {
		return []error{fmt.Errorf("%s: ingest_policy.mode is required when configuring ingest_policy settings", prefix)}
	}

	switch policy.EffectiveMode() {
	case IngestPolicyModePublic:
		return validatePublicIngestPolicy(prefix, policy)
	case IngestPolicyModeSigned:
		return validateSignedIngestPolicy(prefix, policy)
	case IngestPolicyModePrivate:
		return validatePrivateIngestPolicy(prefix, policy, queryToken, adminToken, publicKeys, uploadKeys)
	default:
		return []error{fmt.Errorf(
			"%s: ingest_policy.mode %q must be %q, %q, or %q",
			prefix, rawMode, IngestPolicyModePublic, IngestPolicyModeSigned, IngestPolicyModePrivate,
		)}
	}
}

func validatePublicIngestPolicy(prefix string, policy *IngestPolicyConfig) []error {
	var errs []error
	if strings.TrimSpace(policy.Audience) != "" {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.audience is only valid when ingest_policy.mode is %q", prefix, IngestPolicyModeSigned))
	}
	if policy.MaxTokenTTL != 0 {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.max_token_ttl is only valid when ingest_policy.mode is %q", prefix, IngestPolicyModeSigned))
	}
	if policy.ClockSkew != nil {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.clock_skew is only valid when ingest_policy.mode is %q", prefix, IngestPolicyModeSigned))
	}
	if len(policy.Issuers) > 0 {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.issuers is only valid when ingest_policy.mode is %q", prefix, IngestPolicyModeSigned))
	}
	if len(policy.PrivateKeys) > 0 || len(policy.PrivateKeysEnv) > 0 || policy.hasBlankPrivateKey {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys and private_keys_env are only valid when ingest_policy.mode is %q", prefix, IngestPolicyModePrivate))
	}
	return errs
}

func validateSignedIngestPolicy(prefix string, policy *IngestPolicyConfig) []error {
	var errs []error
	if len(policy.PrivateKeys) > 0 || len(policy.PrivateKeysEnv) > 0 || policy.hasBlankPrivateKey {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys and private_keys_env cannot be set when ingest_policy.mode is %q", prefix, IngestPolicyModeSigned))
	}

	audience := strings.TrimSpace(policy.Audience)
	if audience == "" {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.audience is required when ingest_policy.mode is %q", prefix, IngestPolicyModeSigned))
	} else if hasWhitespaceOrControl(audience) {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.audience must not contain whitespace or control characters", prefix))
	}

	if policy.MaxTokenTTL < 0 {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.max_token_ttl cannot be negative", prefix))
	} else if policy.MaxTokenTTL > MaxIngestMaxTokenTTL {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.max_token_ttl (%s) cannot exceed %s", prefix, policy.MaxTokenTTL, MaxIngestMaxTokenTTL))
	}

	if policy.ClockSkew != nil {
		if *policy.ClockSkew < 0 {
			errs = append(errs, fmt.Errorf("%s: ingest_policy.clock_skew cannot be negative", prefix))
		} else if *policy.ClockSkew > MaxIngestClockSkew {
			errs = append(errs, fmt.Errorf("%s: ingest_policy.clock_skew (%s) cannot exceed %s", prefix, *policy.ClockSkew, MaxIngestClockSkew))
		}
	}

	if policy.MaxTokenTTL >= 0 && (policy.ClockSkew == nil || *policy.ClockSkew >= 0) {
		effectiveTTL := policy.EffectiveMaxTokenTTL()
		effectiveSkew := policy.EffectiveClockSkew()
		if effectiveSkew > effectiveTTL {
			errs = append(errs, fmt.Errorf(
				"%s: ingest_policy.clock_skew (%s) cannot exceed ingest_policy.max_token_ttl (%s)",
				prefix, effectiveSkew, effectiveTTL,
			))
		}
	}

	if len(policy.Issuers) == 0 {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.issuers must declare at least one trusted issuer when ingest_policy.mode is %q", prefix, IngestPolicyModeSigned))
		return errs
	}

	seenIssuers := make(map[string]struct{}, len(policy.Issuers))
	for issuerIdx := range policy.Issuers {
		issuer := &policy.Issuers[issuerIdx]
		issuerPrefix := fmt.Sprintf("%s: ingest_policy.issuers[%d]", prefix, issuerIdx)
		issuerID := strings.TrimSpace(issuer.ID)
		if issuerID == "" {
			errs = append(errs, fmt.Errorf("%s.id is required", issuerPrefix))
		} else {
			if hasWhitespaceOrControl(issuerID) {
				errs = append(errs, fmt.Errorf("%s.id must not contain whitespace or control characters", issuerPrefix))
			}
			if _, exists := seenIssuers[issuerID]; exists {
				errs = append(errs, fmt.Errorf("%s: duplicate issuer id %q", issuerPrefix, issuerID))
			}
			seenIssuers[issuerID] = struct{}{}
		}

		if len(issuer.Keys) == 0 {
			errs = append(errs, fmt.Errorf("%s: at least one verification key is required", issuerPrefix))
			continue
		}

		seenKeyIDs := make(map[string]struct{}, len(issuer.Keys))
		for keyIdx := range issuer.Keys {
			key := &issuer.Keys[keyIdx]
			keyPrefix := fmt.Sprintf("%s.keys[%d]", issuerPrefix, keyIdx)

			keyID := strings.TrimSpace(key.KeyID)
			if keyID == "" {
				errs = append(errs, fmt.Errorf("%s.kid is required", keyPrefix))
			} else {
				if hasWhitespaceOrControl(keyID) {
					errs = append(errs, fmt.Errorf("%s.kid must not contain whitespace or control characters", keyPrefix))
				} else if len(keyID) > MaxIngestKeyIDLength {
					errs = append(errs, fmt.Errorf("%s.kid exceeds maximum length of %d bytes", keyPrefix, MaxIngestKeyIDLength))
				}
				if _, exists := seenKeyIDs[keyID]; exists {
					errs = append(errs, fmt.Errorf("%s: duplicate kid %q", keyPrefix, keyID))
				}
				seenKeyIDs[keyID] = struct{}{}
			}

			pubKey, keyErr := resolveIngestPublicKey(keyPrefix, key)
			if keyErr != nil {
				errs = append(errs, keyErr)
			} else {
				key.parsedPublicKey = pubKey
			}
		}
	}

	return errs
}

func resolveIngestPublicKey(prefix string, key *IngestKeyConfig) (ed25519.PublicKey, error) {
	inlineSet := key.hasInlinePublicKey || (strings.TrimSpace(key.PublicKey) != "" && strings.TrimSpace(key.PublicKeyEnv) == "")
	envSet := strings.TrimSpace(key.PublicKeyEnv) != ""
	fileSet := strings.TrimSpace(key.PublicKeyFile) != ""

	sourceCount := 0
	if inlineSet {
		sourceCount++
	}
	if envSet {
		sourceCount++
	}
	if fileSet {
		sourceCount++
	}

	switch {
	case sourceCount == 0:
		return nil, fmt.Errorf("%s: one of public_key, public_key_env, or public_key_file is required", prefix)
	case sourceCount > 1:
		return nil, fmt.Errorf("%s: only one of public_key, public_key_env, or public_key_file may be set", prefix)
	case envSet && key.unresolvedPublicKeyEnv:
		return nil, fmt.Errorf("%s.public_key_env names %s, which is unset or empty", prefix, strings.TrimSpace(key.PublicKeyEnv))
	case envSet && strings.TrimSpace(key.PublicKey) == "":
		return nil, fmt.Errorf("%s.public_key_env names %s, which is unset or empty", prefix, strings.TrimSpace(key.PublicKeyEnv))
	case fileSet:
		raw, err := readEd25519PublicKeyFile(strings.TrimSpace(key.PublicKeyFile))
		if err != nil {
			return nil, fmt.Errorf("%s.public_key_file: %w", prefix, err)
		}
		parsed, err := ParseEd25519PublicKey(raw)
		if err != nil {
			return nil, fmt.Errorf("%s.public_key_file: %w", prefix, err)
		}
		return parsed, nil
	default:
		parsed, err := ParseEd25519PublicKey(key.PublicKey)
		if err != nil {
			field := "public_key"
			if envSet {
				field = "public_key_env"
			}
			return nil, fmt.Errorf("%s.%s: %w", prefix, field, err)
		}
		return parsed, nil
	}
}

func validatePrivateIngestPolicy(
	prefix string,
	policy *IngestPolicyConfig,
	queryToken string,
	adminToken string,
	publicKeys map[string]struct{},
	uploadKeys map[string]struct{},
) []error {
	var errs []error
	if strings.TrimSpace(policy.Audience) != "" {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.audience cannot be set when ingest_policy.mode is %q", prefix, IngestPolicyModePrivate))
	}
	if policy.MaxTokenTTL != 0 {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.max_token_ttl cannot be set when ingest_policy.mode is %q", prefix, IngestPolicyModePrivate))
	}
	if policy.ClockSkew != nil {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.clock_skew cannot be set when ingest_policy.mode is %q", prefix, IngestPolicyModePrivate))
	}
	if len(policy.Issuers) > 0 {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.issuers cannot be set when ingest_policy.mode is %q", prefix, IngestPolicyModePrivate))
	}

	if policy.hasBlankPrivateKey {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys must not contain blank entries", prefix))
	}
	for envIndex, envName := range policy.PrivateKeysEnv {
		if strings.TrimSpace(envName) == "" {
			errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys_env[%d] must name a non-empty environment variable", prefix, envIndex))
		}
	}
	for _, envName := range policy.unresolvedPrivateKeyEnvs {
		errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys_env names %s, which is unset or empty", prefix, envName))
	}

	normalizedKeys := make([]string, 0, len(policy.PrivateKeys))
	for _, rawKey := range policy.PrivateKeys {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys must not contain blank entries", prefix))
			continue
		}
		if hasWhitespaceOrControl(key) {
			errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys entries must not contain whitespace or control characters", prefix))
			continue
		}
		if len(key) > MaxIngestBearerTokenBytes {
			errs = append(errs, fmt.Errorf("%s: ingest_policy.private_keys entries must not exceed %d bytes", prefix, MaxIngestBearerTokenBytes))
			continue
		}
		if !slices.Contains(normalizedKeys, key) {
			normalizedKeys = append(normalizedKeys, key)
		}
	}
	policy.PrivateKeys = normalizedKeys

	if len(policy.PrivateKeys) == 0 && len(policy.unresolvedPrivateKeyEnvs) == 0 {
		errs = append(errs, fmt.Errorf("%s: ingest_policy requires at least one private key via private_keys or private_keys_env when mode is %q", prefix, IngestPolicyModePrivate))
	}

	for _, key := range policy.PrivateKeys {
		if queryToken != "" && key == queryToken {
			errs = append(errs, fmt.Errorf("%s: ingest_policy private key must not equal server.query_token", prefix))
		}
		if adminToken != "" && key == adminToken {
			errs = append(errs, fmt.Errorf("%s: ingest_policy private key must not equal server.admin_token", prefix))
		}
		if _, exists := publicKeys[key]; exists {
			errs = append(errs, fmt.Errorf("%s: ingest_policy private key must not equal any projects[].public_keys value", prefix))
		}
		if _, exists := uploadKeys[key]; exists {
			errs = append(errs, fmt.Errorf("%s: ingest_policy private key must not equal any projects[].upload_keys value", prefix))
		}
	}

	return errs
}

func hasWhitespaceOrControl(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

func readEd25519PublicKeyFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory", path)
	}
	if info.Size() > maxEd25519PublicKeyFileBytes {
		return "", fmt.Errorf("%q exceeds %d bytes", path, maxEd25519PublicKeyFileBytes)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxEd25519PublicKeyFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %q: %w", path, err)
	}
	if len(data) > maxEd25519PublicKeyFileBytes {
		return "", fmt.Errorf("%q exceeds %d bytes", path, maxEd25519PublicKeyFileBytes)
	}
	return string(data), nil
}
