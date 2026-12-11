// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	// IngestTokenMediaType is the required JWS "typ" header value for signed
	// Observe ingest sender credentials.
	IngestTokenMediaType = "observe-ingest+jwt"

	// IngestTokenAlgorithm is the only accepted JWS "alg" header value.
	IngestTokenAlgorithm = "EdDSA"

	maxIngestBearerTokenBytes = config.MaxIngestBearerTokenBytes
	maxIngestKeyIDLength      = config.MaxIngestKeyIDLength
	maxIngestSubjectLength    = 256
	maxIngestSessionIDLength  = 256

	ingestUnauthorizedMessage = "invalid or missing ingest credential"
)

type ingestIdentityContextKey struct{}

// VerifiedIngestIdentity carries the authenticated sender identity for an
// ingest request after policy verification. Downstream controls such as
// per-sender quotas and verified sender blocks consume this struct directly
// without re-parsing credentials.
type VerifiedIngestIdentity struct {
	Mode      config.IngestPolicyMode
	ProjectID string
	Issuer    string
	KeyID     string
	Subject   string
	SessionID string
	Scopes    []string // nil = unrestricted by token; non-nil = narrowed canonical categories
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// AllowsScope reports whether the verified identity permits the given canonical
// envelope category. A nil Scopes slice does not restrict categories.
func (id *VerifiedIngestIdentity) AllowsScope(category string) bool {
	if id == nil {
		return false
	}
	if id.Scopes == nil {
		return true
	}
	return slices.Contains(id.Scopes, category)
}

// ContextWithIngestIdentity attaches a verified ingest identity to ctx.
func ContextWithIngestIdentity(ctx context.Context, identity *VerifiedIngestIdentity) context.Context {
	if identity == nil {
		return ctx
	}
	return context.WithValue(ctx, ingestIdentityContextKey{}, identity)
}

// IngestIdentityFromContext retrieves the verified ingest identity from ctx, if present.
func IngestIdentityFromContext(ctx context.Context) *VerifiedIngestIdentity {
	if ctx == nil {
		return nil
	}
	identity, _ := ctx.Value(ingestIdentityContextKey{}).(*VerifiedIngestIdentity)
	return identity
}

// WithIngestAuthClock overrides the clock used for signed ingest credential
// time-boundary verification (primarily for deterministic tests).
func WithIngestAuthClock(clock func() time.Time) Option {
	return func(s *Server) {
		if clock != nil {
			s.ingestAuthClock = clock
		}
	}
}

type ingestAuthError struct {
	status          int
	message         string
	rejectReason    string
	logReason       string
	bearerChallenge bool
}

type compiledProjectIngestPolicy struct {
	mode        config.IngestPolicyMode
	audience    string
	maxTokenTTL time.Duration
	clockSkew   time.Duration
	issuers     map[string]map[string]ed25519.PublicKey
	privateKeys [][]byte
}

type ingestAuthenticator struct {
	clock    func() time.Time
	policies map[string]compiledProjectIngestPolicy
}

func newIngestAuthenticator(cfg *config.Config, clock func() time.Time) (*ingestAuthenticator, error) {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	if cfg == nil {
		return &ingestAuthenticator{
			clock:    clock,
			policies: make(map[string]compiledProjectIngestPolicy),
		}, nil
	}

	queryToken := strings.TrimSpace(cfg.Server.QueryToken)
	adminToken := strings.TrimSpace(cfg.Server.AdminToken)
	publicKeys := make(map[string]struct{})
	uploadKeys := make(map[string]struct{})
	for _, project := range cfg.Projects {
		for _, key := range project.PublicKeys {
			if trimmed := strings.TrimSpace(key); trimmed != "" {
				publicKeys[trimmed] = struct{}{}
			}
		}
		for _, key := range project.UploadKeys {
			if trimmed := strings.TrimSpace(key); trimmed != "" {
				uploadKeys[trimmed] = struct{}{}
			}
		}
	}

	var errs []error
	policies := make(map[string]compiledProjectIngestPolicy, len(cfg.Projects))
	for index := range cfg.Projects {
		project := cfg.Projects[index]
		if project.System {
			continue
		}

		policyCopy := project.IngestPolicy
		prefix := fmt.Sprintf("projects[%d] (%s)", index, project.ID)
		if validationErrs := config.ValidateIngestPolicy(
			prefix,
			&policyCopy,
			queryToken,
			adminToken,
			publicKeys,
			uploadKeys,
		); len(validationErrs) > 0 {
			errs = append(errs, validationErrs...)
			continue
		}

		compiled := compiledProjectIngestPolicy{
			mode:        policyCopy.EffectiveMode(),
			audience:    strings.TrimSpace(policyCopy.Audience),
			maxTokenTTL: policyCopy.EffectiveMaxTokenTTL(),
			clockSkew:   policyCopy.EffectiveClockSkew(),
		}

		if compiled.mode == config.IngestPolicyModeSigned {
			compiled.issuers = make(map[string]map[string]ed25519.PublicKey, len(policyCopy.Issuers))
			for _, issuer := range policyCopy.Issuers {
				keyMap := make(map[string]ed25519.PublicKey, len(issuer.Keys))
				for _, key := range issuer.Keys {
					parsed := key.ParsedPublicKey()
					if len(parsed) == 0 {
						errs = append(errs, fmt.Errorf("%s: missing resolved public key for issuer %q kid %q", prefix, issuer.ID, key.KeyID))
						continue
					}
					keyMap[strings.TrimSpace(key.KeyID)] = parsed
				}
				compiled.issuers[strings.TrimSpace(issuer.ID)] = keyMap
			}
		}

		if compiled.mode == config.IngestPolicyModePrivate {
			compiled.privateKeys = make([][]byte, 0, len(policyCopy.PrivateKeys))
			for _, key := range policyCopy.PrivateKeys {
				compiled.privateKeys = append(compiled.privateKeys, []byte(key))
			}
		}

		policies[project.ID] = compiled
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return &ingestAuthenticator{
		clock:    clock,
		policies: policies,
	}, nil
}

func (a *ingestAuthenticator) publicIdentity(project config.ProjectConfig) *VerifiedIngestIdentity {
	return &VerifiedIngestIdentity{
		Mode:      config.IngestPolicyModePublic,
		ProjectID: project.ID,
	}
}

func (a *ingestAuthenticator) authenticateHeader(project config.ProjectConfig, r *http.Request) (*VerifiedIngestIdentity, *ingestAuthError) {
	if a == nil {
		return nil, unauthorizedIngestError("authenticator_unavailable")
	}
	policy, ok := a.policies[project.ID]
	if !ok {
		return nil, unauthorizedIngestError("policy_unavailable")
	}

	switch policy.mode {
	case config.IngestPolicyModeSigned:
		return a.authenticateSigned(project, policy, r)
	case config.IngestPolicyModePrivate:
		return a.authenticatePrivate(project, policy, r)
	default:
		return a.publicIdentity(project), nil
	}
}

func (a *ingestAuthenticator) authenticatePrivate(
	project config.ProjectConfig,
	policy compiledProjectIngestPolicy,
	r *http.Request,
) (*VerifiedIngestIdentity, *ingestAuthError) {
	token, authErr := extractStrictIngestBearerToken(r)
	if authErr != nil {
		return nil, authErr
	}

	matched := false
	for _, expected := range policy.privateKeys {
		if constantTimeTokenMatch(token, expected) {
			matched = true
		}
	}
	if !matched {
		return nil, unauthorizedIngestError("invalid_private_key")
	}

	return &VerifiedIngestIdentity{
		Mode:      config.IngestPolicyModePrivate,
		ProjectID: project.ID,
	}, nil
}

type ingestTokenHeader struct {
	Alg  string   `json:"alg"`
	Typ  string   `json:"typ"`
	Kid  string   `json:"kid"`
	Crit []string `json:"crit"`
}

type ingestTokenAudience []string

func (a *ingestTokenAudience) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return errors.New("aud must be a string or array of strings")
	}
	if trimmed[0] == '"' {
		var single string
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return err
		}
		if single == "" {
			return errors.New("aud must not be empty")
		}
		*a = ingestTokenAudience{single}
		return nil
	}
	if trimmed[0] == '[' {
		var list []string
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		if len(list) == 0 {
			return errors.New("aud array must not be empty")
		}
		if slices.Contains(list, "") {
			return errors.New("aud entries must not be empty")
		}
		*a = ingestTokenAudience(list)
		return nil
	}
	return errors.New("aud must be a string or array of strings")
}

type ingestTokenClaims struct {
	Iss       string              `json:"iss"`
	Aud       ingestTokenAudience `json:"aud"`
	Sub       string              `json:"sub"`
	ProjectID string              `json:"project_id"`
	Sid       *string             `json:"sid"`
	Exp       *int64              `json:"exp"`
	Iat       *int64              `json:"iat"`
	Nbf       *int64              `json:"nbf"`
	Scopes    []string            `json:"scopes"`
}

func (a *ingestAuthenticator) authenticateSigned(
	project config.ProjectConfig,
	policy compiledProjectIngestPolicy,
	r *http.Request,
) (*VerifiedIngestIdentity, *ingestAuthError) {
	token, authErr := extractStrictIngestBearerToken(r)
	if authErr != nil {
		return nil, authErr
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, unauthorizedIngestError("malformed_token")
	}
	headerB64, payloadB64, signatureB64 := parts[0], parts[1], parts[2]

	headerBytes, err := base64.RawURLEncoding.Strict().DecodeString(headerB64)
	if err != nil {
		return nil, unauthorizedIngestError("invalid_header_encoding")
	}
	payloadBytes, err := base64.RawURLEncoding.Strict().DecodeString(payloadB64)
	if err != nil {
		return nil, unauthorizedIngestError("invalid_payload_encoding")
	}
	signatureBytes, err := base64.RawURLEncoding.Strict().DecodeString(signatureB64)
	if err != nil || len(signatureBytes) != ed25519.SignatureSize {
		return nil, unauthorizedIngestError("invalid_signature_encoding")
	}

	var header ingestTokenHeader
	if err := decodeStrictIngestTokenJSON(headerBytes, &header); err != nil {
		return nil, unauthorizedIngestError("invalid_header_json")
	}
	if header.Alg != IngestTokenAlgorithm {
		return nil, unauthorizedIngestError("unsupported_algorithm")
	}
	if header.Typ != IngestTokenMediaType {
		return nil, unauthorizedIngestError("unsupported_type")
	}
	if len(header.Crit) > 0 {
		return nil, unauthorizedIngestError("unsupported_crit")
	}
	if header.Kid == "" || len(header.Kid) > maxIngestKeyIDLength || hasInvalidClaimChars(header.Kid) {
		return nil, unauthorizedIngestError("invalid_kid")
	}

	var claims ingestTokenClaims
	if err := decodeStrictIngestTokenJSON(payloadBytes, &claims); err != nil {
		return nil, unauthorizedIngestError("invalid_payload_json")
	}
	if claims.Iss == "" || hasInvalidClaimChars(claims.Iss) {
		return nil, unauthorizedIngestError("invalid_issuer")
	}

	// Verify the Ed25519 signature against a trusted issuer key BEFORE acting
	// on authorization claims (project_id or scopes) so forged tokens always
	// fail with 401 rather than leaking 403 policy details.
	issuerKeys, issuerTrusted := policy.issuers[claims.Iss]
	if !issuerTrusted {
		return nil, unauthorizedIngestError("untrusted_issuer")
	}
	publicKey, keyFound := issuerKeys[header.Kid]
	if !keyFound {
		return nil, unauthorizedIngestError("unknown_kid")
	}

	signingInput := make([]byte, len(headerB64)+1+len(payloadB64))
	copy(signingInput, headerB64)
	signingInput[len(headerB64)] = '.'
	copy(signingInput[len(headerB64)+1:], payloadB64)
	if !ed25519.Verify(publicKey, signingInput, signatureBytes) {
		return nil, unauthorizedIngestError("invalid_signature")
	}

	if !slices.Contains(claims.Aud, policy.audience) {
		return nil, unauthorizedIngestError("invalid_audience")
	}
	if claims.Sub == "" || len(claims.Sub) > maxIngestSubjectLength || strings.TrimSpace(claims.Sub) != claims.Sub || hasControlChars(claims.Sub) {
		return nil, unauthorizedIngestError("invalid_subject")
	}

	sessionID := ""
	if claims.Sid != nil {
		sid := *claims.Sid
		if sid == "" || len(sid) > maxIngestSessionIDLength || strings.TrimSpace(sid) != sid || hasControlChars(sid) {
			return nil, unauthorizedIngestError("invalid_session")
		}
		sessionID = sid
	}
	if claims.ProjectID == "" || strings.TrimSpace(claims.ProjectID) != claims.ProjectID || hasControlChars(claims.ProjectID) {
		return nil, unauthorizedIngestError("invalid_project_claim")
	}

	if claims.Exp == nil || *claims.Exp <= 0 || claims.Iat == nil || *claims.Iat <= 0 {
		return nil, unauthorizedIngestError("missing_timestamps")
	}
	expTime := time.Unix(*claims.Exp, 0).UTC()
	iatTime := time.Unix(*claims.Iat, 0).UTC()
	now := a.clock().UTC()
	skew := policy.clockSkew
	maxTTL := policy.maxTokenTTL

	if !expTime.After(iatTime) {
		return nil, unauthorizedIngestError("invalid_lifetime")
	}
	if expTime.Sub(iatTime) > maxTTL {
		return nil, unauthorizedIngestError("ttl_exceeded")
	}
	if iatTime.After(now.Add(skew)) {
		return nil, unauthorizedIngestError("iat_in_future")
	}
	if claims.Nbf != nil {
		if *claims.Nbf <= 0 {
			return nil, unauthorizedIngestError("invalid_nbf")
		}
		nbfTime := time.Unix(*claims.Nbf, 0).UTC()
		if !expTime.After(nbfTime) {
			return nil, unauthorizedIngestError("invalid_nbf_lifetime")
		}
		if expTime.Sub(nbfTime) > maxTTL {
			return nil, unauthorizedIngestError("nbf_ttl_exceeded")
		}
		if now.Before(nbfTime.Add(-skew)) {
			return nil, unauthorizedIngestError("not_yet_valid")
		}
	}
	if now.After(expTime.Add(skew)) {
		return nil, unauthorizedIngestError("expired")
	}

	if claims.ProjectID != project.ID {
		return nil, forbiddenIngestError("ingest credential is not authorized for this project", "project_mismatch")
	}

	var tokenScopes []string
	if claims.Scopes != nil {
		for _, scope := range claims.Scopes {
			if scope == "" || !config.IsValidIngestScope(scope) {
				return nil, forbiddenIngestError("envelope category not permitted by ingest credential scopes", "invalid_scope_claim")
			}
		}
		tokenScopes = normalizeSortedScopes(claims.Scopes)
	}

	return &VerifiedIngestIdentity{
		Mode:      config.IngestPolicyModeSigned,
		ProjectID: project.ID,
		Issuer:    claims.Iss,
		KeyID:     header.Kid,
		Subject:   claims.Sub,
		SessionID: sessionID,
		Scopes:    tokenScopes,
		IssuedAt:  iatTime,
		ExpiresAt: expTime,
	}, nil
}

func extractStrictIngestBearerToken(r *http.Request) (string, *ingestAuthError) {
	if r == nil {
		return "", unauthorizedIngestError("missing_authorization")
	}
	authHeaders := r.Header.Values("Authorization")
	if len(authHeaders) == 0 {
		return "", unauthorizedIngestError("missing_authorization")
	}
	if len(authHeaders) > 1 {
		return "", unauthorizedIngestError("multiple_authorization_headers")
	}

	token, ok := parseBearerToken(authHeaders[0])
	if !ok || len(token) > maxIngestBearerTokenBytes || hasInvalidClaimChars(token) {
		return "", unauthorizedIngestError("malformed_bearer_token")
	}
	return token, nil
}

func decodeStrictIngestTokenJSON(raw []byte, dst any) error {
	if err := checkNoDuplicateJSONKeys(raw); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}

func checkNoDuplicateJSONKeys(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '{' {
		return errors.New("expected JSON object")
	}
	return walkJSONObjectKeys(decoder)
}

func walkJSONObjectKeys(decoder *json.Decoder) error {
	seen := make(map[string]struct{})
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return errors.New("expected JSON object key")
		}
		if _, exists := seen[key]; exists {
			return errors.New("duplicate JSON key")
		}
		seen[key] = struct{}{}

		if err := walkJSONValue(decoder); err != nil {
			return err
		}
	}
	endToken, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := endToken.(json.Delim); !ok || delim != '}' {
		return errors.New("expected end of JSON object")
	}
	return nil
}

func walkJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		return walkJSONObjectKeys(decoder)
	case '[':
		for decoder.More() {
			if err := walkJSONValue(decoder); err != nil {
				return err
			}
		}
		endToken, err := decoder.Token()
		if err != nil {
			return err
		}
		if endDelim, ok := endToken.(json.Delim); !ok || endDelim != ']' {
			return errors.New("expected end of JSON array")
		}
		return nil
	default:
		return errors.New("unexpected JSON delimiter")
	}
}

func normalizeSortedScopes(scopes []string) []string {
	if len(scopes) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		if !slices.Contains(out, scope) {
			out = append(out, scope)
		}
	}
	slices.Sort(out)
	return out
}

func (id *VerifiedIngestIdentity) checkEnvelopeScopes(decoded *model.DecodedEnvelope) *ingestAuthError {
	if id == nil || id.Scopes == nil || decoded == nil {
		return nil
	}
	if len(id.Scopes) == 0 {
		return forbiddenIngestError("envelope category not permitted by ingest credential scopes", "empty_scopes")
	}

	checks := []struct {
		present  bool
		category string
	}{
		{len(decoded.Metrics) > 0, config.IngestScopeTraceMetric},
		{len(decoded.Logs) > 0, config.IngestScopeLog},
		{len(decoded.Events) > 0, config.IngestScopeEvent},
		{len(decoded.Attachments) > 0, config.IngestScopeAttachment},
		{len(decoded.Feedback) > 0, config.IngestScopeFeedback},
		{len(decoded.Transactions) > 0, config.IngestScopeTransaction},
		{len(decoded.Sessions) > 0, config.IngestScopeSession},
		{len(decoded.ClientReports) > 0, config.IngestScopeClientReport},
	}

	for _, check := range checks {
		if check.present && !id.AllowsScope(check.category) {
			return forbiddenIngestError("envelope category not permitted by ingest credential scopes", "insufficient_scope")
		}
	}
	if decoded.UnknownItems > 0 {
		return forbiddenIngestError("envelope category not permitted by ingest credential scopes", "unknown_item_disallowed")
	}
	return nil
}

func unauthorizedIngestError(logReason string) *ingestAuthError {
	return &ingestAuthError{
		status:          http.StatusUnauthorized,
		message:         ingestUnauthorizedMessage,
		rejectReason:    rejectReasonUnauthorized,
		logReason:       logReason,
		bearerChallenge: true,
	}
}

func forbiddenIngestError(message, logReason string) *ingestAuthError {
	return &ingestAuthError{
		status:       http.StatusForbidden,
		message:      message,
		rejectReason: rejectReasonIngestPolicyForbidden,
		logReason:    logReason,
	}
}

func (s *Server) writeIngestAuthError(w http.ResponseWriter, projectID string, mode config.IngestPolicyMode, rejectedBytes int64, authErr *ingestAuthError) {
	if authErr == nil {
		return
	}
	s.recordIngestRejection(projectID, authErr.rejectReason, rejectedBytes)
	// Never log credentials, headers, query parameters, or client IP addresses.
	if s.logger != nil {
		s.logger.Debug(
			"rejected ingest request by policy",
			"project_id", projectID,
			"policy_mode", string(mode),
			"reason", authErr.logReason,
			"status", authErr.status,
		)
	}
	if authErr.bearerChallenge {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	writeJSONError(w, authErr.status, authErr.message)
}

func hasInvalidClaimChars(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

func hasControlChars(value string) bool {
	return strings.ContainsFunc(value, unicode.IsControl)
}
