// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	githubStateByteLength = 32
	githubSecretKeyBytes  = 32
	githubSecretKeyFile   = "github.key"
	githubCipherPrefix    = "enc:v1:"
)

var (
	// ErrGitHubStateNotFound is returned when a GitHub OAuth or manifest state token does not exist.
	ErrGitHubStateNotFound = fmt.Errorf("github oauth state %w", ErrNotFound)

	// ErrGitHubStateExpired is returned when a GitHub OAuth or manifest state token has expired.
	ErrGitHubStateExpired = errors.New("github oauth state expired")

	// ErrGitHubStateConsumed is returned when a GitHub OAuth or manifest state token was already used.
	ErrGitHubStateConsumed = errors.New("github oauth state already consumed")

	// ErrInvalidGitHubState is returned when a GitHub state creation or lookup argument is invalid.
	ErrInvalidGitHubState = errors.New("github oauth state is invalid")

	// ErrIssueGitHubLinkExists is returned when creating a GitHub issue link for a group that already has one and allow_duplicate is false.
	ErrIssueGitHubLinkExists = errors.New("issue already has a linked github issue")
)

// IssueGitHubLinkExistsError wraps ErrIssueGitHubLinkExists with the existing linked GitHub issue metadata.
type IssueGitHubLinkExistsError struct {
	Existing model.IssueGitHubLink
}

// Error implements the error interface.
func (e *IssueGitHubLinkExistsError) Error() string {
	return fmt.Sprintf("issue %s already linked to %s#%d (%s)", e.Existing.GroupID, e.Existing.Repo, e.Existing.IssueNumber, e.Existing.HTMLURL)
}

// Unwrap allows errors.Is matching against ErrIssueGitHubLinkExists.
func (e *IssueGitHubLinkExistsError) Unwrap() error {
	return ErrIssueGitHubLinkExists
}

// GetGitHubAppConfig returns the persisted GitHub App credentials from meta.db, if configured.
func (s *Store) GetGitHubAppConfig(ctx context.Context) (model.GitHubAppConfig, bool, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return model.GitHubAppConfig{}, false, nil
	}

	row, err := metadb.New(s.metaReadDB).GetGitHubAppConfig(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return model.GitHubAppConfig{}, false, nil
	}
	if err != nil {
		return model.GitHubAppConfig{}, false, fmt.Errorf("get github_app_config: %w", err)
	}

	clientSecret, err := s.decryptGitHubSecret(row.ClientSecret)
	if err != nil {
		return model.GitHubAppConfig{}, false, fmt.Errorf("decrypt github client_secret: %w", err)
	}
	privateKeyPEM, err := s.decryptGitHubSecret(row.PrivateKeyPem)
	if err != nil {
		return model.GitHubAppConfig{}, false, fmt.Errorf("decrypt github private_key_pem: %w", err)
	}

	cfg := model.GitHubAppConfig{AppID: row.AppID, Slug: row.Slug, Name: row.Name, ClientID: row.ClientID, HTMLURL: row.HtmlUrl}
	cfg.ClientSecret = clientSecret

	cfg.PrivateKeyPEM = privateKeyPEM
	cfg.CreatedAt = time.Unix(0, row.CreatedAt).UTC()
	cfg.UpdatedAt = time.Unix(0, row.UpdatedAt).UTC()

	return cfg, true, nil
}

// SaveGitHubAppConfig persists (inserts or replaces) the singleton GitHub App configuration in meta.db
// with client_secret and private_key_pem encrypted at rest.
func (s *Store) SaveGitHubAppConfig(ctx context.Context, cfg model.GitHubAppConfig) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	if cfg.AppID <= 0 || strings.TrimSpace(cfg.Slug) == "" ||
		strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ClientSecret) == "" ||
		strings.TrimSpace(cfg.PrivateKeyPEM) == "" {
		return errors.New("github app config missing required credentials")
	}

	encSecret, err := s.encryptGitHubSecret(strings.TrimSpace(cfg.ClientSecret))
	if err != nil {
		return fmt.Errorf("encrypt github client_secret: %w", err)
	}
	encKey, err := s.encryptGitHubSecret(strings.TrimSpace(cfg.PrivateKeyPEM))
	if err != nil {
		return fmt.Errorf("encrypt github private_key_pem: %w", err)
	}

	nowNano := s.currentTime().UnixNano()
	trimmedSlug := strings.TrimSpace(cfg.Slug)
	trimmedClientID := strings.TrimSpace(cfg.ClientID)
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = trimmedSlug
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin save github_app_config tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var hadPreviousApp bool
	previous, prevErr := metadb.New(tx).GitHubAppIdentity(ctx)

	switch {
	case prevErr == nil:
		hadPreviousApp = true
	case errors.Is(prevErr, sql.ErrNoRows):
	default:
		return fmt.Errorf("inspect existing github_app_config: %w", prevErr)
	}

	if _, err := metadb.New(tx).SaveGitHubAppConfig(ctx, metadb.SaveGitHubAppConfigParams{
		AppID:         cfg.AppID,
		Slug:          trimmedSlug,
		Name:          name,
		ClientID:      trimmedClientID,
		ClientSecret:  encSecret,
		PrivateKeyPem: encKey,
		HtmlUrl:       strings.TrimSpace(cfg.HTMLURL),
		CreatedAt:     nowNano,
		UpdatedAt:     nowNano,
	}); err != nil {
		return fmt.Errorf("save github_app_config: %w", err)
	}

	if hadPreviousApp && (previous.AppID != cfg.AppID || previous.ClientID != trimmedClientID) {
		if err := reconcileGitHubAppIdentityTx(ctx, tx, cfg.AppID, trimmedClientID); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit save github_app_config tx: %w", err)
	}
	return nil
}

// ReconcileGitHubAppIdentity atomically removes GitHub OAuth connections and pending OAuth states
// belonging to any GitHub App other than (appID, clientID), and clears stale app-specific
// installation IDs on project links while preserving project-to-repository mappings.
func (s *Store) ReconcileGitHubAppIdentity(ctx context.Context, appID int64, clientID string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	trimmedClientID := strings.TrimSpace(clientID)
	if appID <= 0 || trimmedClientID == "" {
		return errors.New("github app identity requires positive app_id and non-empty client_id")
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reconcile github app identity tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := reconcileGitHubAppIdentityTx(ctx, tx, appID, trimmedClientID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reconcile github app identity tx: %w", err)
	}
	return nil
}

func reconcileGitHubAppIdentityTx(ctx context.Context, tx *sql.Tx, appID int64, clientID string) error {
	if _, err := metadb.New(tx).DeleteOtherConnections(ctx, metadb.DeleteOtherConnectionsParams{
		AppID:    appID,
		ClientID: clientID,
	}); err != nil {
		return fmt.Errorf("invalidate stale github_connections: %w", err)
	}
	if _, err := metadb.New(tx).DeleteOtherOAuthStates(ctx, metadb.DeleteOtherOAuthStatesParams{
		Kind:     model.GitHubStateKindOAuth,
		AppID:    appID,
		ClientID: clientID,
	}); err != nil {
		return fmt.Errorf("invalidate stale github_oauth_states: %w", err)
	}
	if _, err := metadb.New(tx).ResetInstallations(ctx, appID); err != nil {
		return fmt.Errorf("clear stale project_github_links installation_id: %w", err)
	}
	return nil
}

// DeleteGitHubAppConfig removes the persisted GitHub App configuration from meta.db.
func (s *Store) DeleteGitHubAppConfig(ctx context.Context) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if _, err := metadb.New(s.metaWriteDB).DeleteGitHubAppConfig(ctx); err != nil {
		return fmt.Errorf("delete github_app_config: %w", err)
	}
	return nil
}

// CreateGitHubOAuthState mints a cryptographically random single-use state token, stores its
// SHA-256 digest and encrypted optional PKCE verifier in meta.db, and returns the clear token.
func (s *Store) CreateGitHubOAuthState(ctx context.Context, req model.GitHubOAuthStateCreate) (model.GitHubOAuthStateIssued, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return model.GitHubOAuthStateIssued{}, ErrReadOnly
	}
	kind := strings.TrimSpace(req.Kind)
	actorKey := strings.TrimSpace(req.ActorKey)
	if kind != model.GitHubStateKindManifest && kind != model.GitHubStateKindOAuth {
		return model.GitHubOAuthStateIssued{}, fmt.Errorf("%w: unsupported kind %q", ErrInvalidGitHubState, req.Kind)
	}
	if actorKey == "" {
		return model.GitHubOAuthStateIssued{}, fmt.Errorf("%w: actor_key is required", ErrInvalidGitHubState)
	}
	if req.TTL <= 0 {
		return model.GitHubOAuthStateIssued{}, fmt.Errorf("%w: ttl must be positive", ErrInvalidGitHubState)
	}

	now := s.currentTime()
	nowNano := now.UnixNano()
	if req.TTL > time.Duration(math.MaxInt64-nowNano) {
		return model.GitHubOAuthStateIssued{}, fmt.Errorf("%w: ttl overflow", ErrInvalidGitHubState)
	}
	expiresAtNano := nowNano + int64(req.TTL)
	expiresAt := time.Unix(0, expiresAtNano).UTC()

	clearState, err := mintRandomToken("", githubStateByteLength)
	if err != nil {
		return model.GitHubOAuthStateIssued{}, err
	}
	stateHash := hashEnrollSecret(clearState)

	encVerifier := ""
	if trimmedVerifier := strings.TrimSpace(req.CodeVerifier); trimmedVerifier != "" {
		encVerifier, err = s.encryptGitHubSecret(trimmedVerifier)
		if err != nil {
			return model.GitHubOAuthStateIssued{}, fmt.Errorf("encrypt github code_verifier: %w", err)
		}
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if _, err := metadb.New(s.metaWriteDB).CreateGitHubOAuthState(ctx, metadb.CreateGitHubOAuthStateParams{
		StateHash:    stateHash,
		Kind:         kind,
		ActorKey:     actorKey,
		AppID:        req.AppID,
		ClientID:     strings.TrimSpace(req.ClientID),
		ReturnUri:    strings.TrimSpace(req.ReturnURI),
		CodeVerifier: encVerifier,
		Mode:         strings.TrimSpace(req.Mode),
		AppName:      strings.TrimSpace(req.AppName),
		Organization: strings.TrimSpace(req.Organization),
		CreatedAt:    nowNano,
		ExpiresAt:    expiresAtNano,
	}); err != nil {
		return model.GitHubOAuthStateIssued{}, fmt.Errorf("insert github_oauth_state: %w", err)
	}

	return model.GitHubOAuthStateIssued{
		State:     clearState,
		CreatedAt: now,
		ExpiresAt: expiresAt,
	}, nil
}

// LookupGitHubOAuthState validates an active unconsumed state token without consuming it.
func (s *Store) LookupGitHubOAuthState(ctx context.Context, state, expectedKind string) (model.GitHubOAuthState, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return model.GitHubOAuthState{}, ErrGitHubStateNotFound
	}
	if strings.TrimSpace(state) == "" {
		return model.GitHubOAuthState{}, ErrInvalidGitHubState
	}

	stateHash := hashEnrollSecret(state)
	nowNano := s.currentTime().UnixNano()

	row, err := metadb.New(s.metaReadDB).LookupGitHubOAuthState(ctx, stateHash)
	if errors.Is(err, sql.ErrNoRows) {
		return model.GitHubOAuthState{}, ErrGitHubStateNotFound
	}
	if err != nil {
		return model.GitHubOAuthState{}, fmt.Errorf("lookup github_oauth_state: %w", err)
	}
	if expectedKind != "" && row.Kind != expectedKind {
		return model.GitHubOAuthState{}, ErrGitHubStateNotFound
	}
	if row.ConsumedAt.Valid {
		return model.GitHubOAuthState{}, ErrGitHubStateConsumed
	}
	if row.ExpiresAt <= nowNano {
		return model.GitHubOAuthState{}, ErrGitHubStateExpired
	}

	return s.decodeOAuthState(row)
}

// ConsumeGitHubOAuthState atomically marks a single-use state token as consumed in one SQLite
// transaction and returns its stored metadata. Replayed, expired, missing, or wrong-kind states fail closed.
func (s *Store) ConsumeGitHubOAuthState(ctx context.Context, state, expectedKind string) (model.GitHubOAuthState, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return model.GitHubOAuthState{}, ErrReadOnly
	}
	if strings.TrimSpace(state) == "" {
		return model.GitHubOAuthState{}, ErrInvalidGitHubState
	}

	stateHash := hashEnrollSecret(state)
	now := s.currentTime()
	nowNano := now.UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return model.GitHubOAuthState{}, fmt.Errorf("begin consume github_oauth_state tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := metadb.New(tx).ConsumeGitHubOAuthState(ctx, metadb.ConsumeGitHubOAuthStateParams{
		ConsumedAt: sql.NullInt64{Int64: nowNano, Valid: true},
		StateHash:  stateHash,
		Kind:       expectedKind,
		ExpiresAt:  nowNano,
	})
	if err != nil {
		return model.GitHubOAuthState{}, fmt.Errorf("consume github_oauth_state: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return model.GitHubOAuthState{}, fmt.Errorf("consume github_oauth_state rows affected: %w", err)
	}
	if affected == 0 {
		return model.GitHubOAuthState{}, classifyGitHubStateError(ctx, tx, stateHash, expectedKind, nowNano)
	}

	row, err := metadb.New(tx).LookupGitHubOAuthState(ctx, stateHash)
	if err != nil {
		return model.GitHubOAuthState{}, fmt.Errorf("load consumed github_oauth_state: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return model.GitHubOAuthState{}, fmt.Errorf("commit consume github_oauth_state tx: %w", err)
	}

	record, err := s.decodeOAuthState(row)
	if err != nil {
		return model.GitHubOAuthState{}, err
	}
	record.ConsumedAt = &now
	return record, nil
}

func (s *Store) decodeOAuthState(row metadb.LookupGitHubOAuthStateRow) (model.GitHubOAuthState, error) {
	record := model.GitHubOAuthState{
		Kind:         row.Kind,
		ActorKey:     row.ActorKey,
		AppID:        row.AppID,
		ClientID:     row.ClientID,
		ReturnURI:    row.ReturnUri,
		Mode:         row.Mode,
		AppName:      row.AppName,
		Organization: row.Organization,
		CreatedAt:    time.Unix(0, row.CreatedAt).UTC(),
		ExpiresAt:    time.Unix(0, row.ExpiresAt).UTC(),
	}
	if row.CodeVerifier != "" {
		verifier, err := s.decryptGitHubSecret(row.CodeVerifier)
		if err != nil {
			return model.GitHubOAuthState{}, fmt.Errorf("decrypt github code_verifier: %w", err)
		}
		record.CodeVerifier = verifier
	}
	return record, nil
}

func classifyGitHubStateError(ctx context.Context, tx *sql.Tx, stateHash, expectedKind string, nowNano int64) error {
	row, err := metadb.New(tx).GitHubStateStatus(ctx, stateHash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrGitHubStateNotFound
	}
	if err != nil {
		return fmt.Errorf("inspect github_oauth_state: %w", err)
	}
	if expectedKind != "" && row.Kind != expectedKind {
		return ErrGitHubStateNotFound
	}
	if row.ConsumedAt.Valid {
		return ErrGitHubStateConsumed
	}
	if row.ExpiresAt <= nowNano {
		return ErrGitHubStateExpired
	}

	return errors.New("consume github_oauth_state: unexpected zero rows affected")
}

// PruneExpiredGitHubOAuthStates deletes expired or already-consumed GitHub OAuth state rows.
func (s *Store) PruneExpiredGitHubOAuthStates(ctx context.Context) (int64, error) {
	return s.pruneExpiredGitHubOAuthStatesAt(ctx, s.currentTime())
}

func (s *Store) pruneExpiredGitHubOAuthStatesAt(ctx context.Context, now time.Time) (int64, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return 0, ErrReadOnly
	}
	if now.IsZero() {
		now = s.currentTime()
	}
	nowNano := now.UTC().UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := metadb.New(s.metaWriteDB).PruneExpiredGitHubOAuthStates(ctx, nowNano)
	if err != nil {
		return 0, fmt.Errorf("prune expired github_oauth_states: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune expired github_oauth_states rows affected: %w", err)
	}
	return affected, nil
}

// GetGitHubConnection retrieves a stored GitHub connection for actorKey from meta.db.
func (s *Store) GetGitHubConnection(ctx context.Context, actorKey string) (model.GitHubConnection, bool, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return model.GitHubConnection{}, false, nil
	}
	trimmedActor := strings.TrimSpace(actorKey)
	if trimmedActor == "" {
		return model.GitHubConnection{}, false, nil
	}

	row, err := metadb.New(s.metaReadDB).GetGitHubConnection(ctx, trimmedActor)
	if errors.Is(err, sql.ErrNoRows) {
		return model.GitHubConnection{}, false, nil
	}
	if err != nil {
		return model.GitHubConnection{}, false, fmt.Errorf("get github_connection %q: %w", trimmedActor, err)
	}
	conn := model.GitHubConnection{
		ActorKey:       row.ActorKey,
		AppID:          row.AppID,
		ClientID:       row.ClientID,
		UserID:         row.UserID,
		UserLogin:      row.UserLogin,
		InstallationID: row.InstallationID,
		AccountLogin:   row.AccountLogin,
		AccountType:    row.AccountType,
	}
	if row.AccessToken != "" {
		accessToken, decErr := s.decryptGitHubSecret(row.AccessToken)
		if decErr != nil {
			return model.GitHubConnection{}, false, fmt.Errorf("decrypt github access_token: %w", decErr)
		}
		conn.AccessToken = accessToken
	}
	if row.RefreshToken != "" {
		refreshToken, decErr := s.decryptGitHubSecret(row.RefreshToken)
		if decErr != nil {
			return model.GitHubConnection{}, false, fmt.Errorf("decrypt github refresh_token: %w", decErr)
		}
		conn.RefreshToken = refreshToken
	}
	if row.AccessTokenExpiresAt.Valid {
		ts := time.Unix(0, row.AccessTokenExpiresAt.Int64).UTC()
		conn.AccessTokenExpiresAt = &ts
	}
	if row.RefreshTokenExpiresAt.Valid {
		ts := time.Unix(0, row.RefreshTokenExpiresAt.Int64).UTC()
		conn.RefreshTokenExpiresAt = &ts
	}
	conn.CreatedAt = time.Unix(0, row.CreatedAt).UTC()
	conn.UpdatedAt = time.Unix(0, row.UpdatedAt).UTC()
	return conn, true, nil
}

// SaveGitHubConnection upserts a GitHub connection for conn.ActorKey in meta.db with tokens encrypted at rest.
func (s *Store) SaveGitHubConnection(ctx context.Context, conn model.GitHubConnection) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	actorKey := strings.TrimSpace(conn.ActorKey)
	if actorKey == "" {
		return errors.New("github connection actor_key is required")
	}

	var (
		encAccess  string
		encRefresh string
		err        error
	)
	if trimmed := strings.TrimSpace(conn.AccessToken); trimmed != "" {
		encAccess, err = s.encryptGitHubSecret(trimmed)
		if err != nil {
			return fmt.Errorf("encrypt github access_token: %w", err)
		}
	}
	if trimmed := strings.TrimSpace(conn.RefreshToken); trimmed != "" {
		encRefresh, err = s.encryptGitHubSecret(trimmed)
		if err != nil {
			return fmt.Errorf("encrypt github refresh_token: %w", err)
		}
	}

	var accessExpires sql.NullInt64
	if conn.AccessTokenExpiresAt != nil && !conn.AccessTokenExpiresAt.IsZero() {
		accessExpires = sql.NullInt64{Int64: conn.AccessTokenExpiresAt.UTC().UnixNano(), Valid: true}
	}
	var refreshExpires sql.NullInt64
	if conn.RefreshTokenExpiresAt != nil && !conn.RefreshTokenExpiresAt.IsZero() {
		refreshExpires = sql.NullInt64{Int64: conn.RefreshTokenExpiresAt.UTC().UnixNano(), Valid: true}
	}
	nowNano := s.currentTime().UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if _, err := metadb.New(s.metaWriteDB).SaveGitHubConnection(ctx, metadb.SaveGitHubConnectionParams{
		ActorKey:              actorKey,
		AppID:                 conn.AppID,
		ClientID:              strings.TrimSpace(conn.ClientID),
		UserID:                conn.UserID,
		UserLogin:             strings.TrimSpace(conn.UserLogin),
		InstallationID:        conn.InstallationID,
		AccountLogin:          strings.TrimSpace(conn.AccountLogin),
		AccountType:           strings.TrimSpace(conn.AccountType),
		AccessToken:           encAccess,
		AccessTokenExpiresAt:  accessExpires,
		RefreshToken:          encRefresh,
		RefreshTokenExpiresAt: refreshExpires,
		CreatedAt:             nowNano,
		UpdatedAt:             nowNano,
	}); err != nil {
		return fmt.Errorf("save github_connection %q: %w", actorKey, err)
	}
	return nil
}

// UpdateGitHubConnectionTokens updates refreshed OAuth tokens only if a matching connection
// row for (actor_key, app_id, client_id) still exists, preventing a concurrent refresh from
// resurrecting a disconnected or cross-app invalidated connection.
func (s *Store) UpdateGitHubConnectionTokens(ctx context.Context, conn model.GitHubConnection) (bool, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return false, ErrReadOnly
	}
	actorKey := strings.TrimSpace(conn.ActorKey)
	if actorKey == "" {
		return false, errors.New("github connection actor_key is required")
	}

	var (
		encAccess  string
		encRefresh string
		err        error
	)
	if trimmed := strings.TrimSpace(conn.AccessToken); trimmed != "" {
		encAccess, err = s.encryptGitHubSecret(trimmed)
		if err != nil {
			return false, fmt.Errorf("encrypt github access_token: %w", err)
		}
	}
	if trimmed := strings.TrimSpace(conn.RefreshToken); trimmed != "" {
		encRefresh, err = s.encryptGitHubSecret(trimmed)
		if err != nil {
			return false, fmt.Errorf("encrypt github refresh_token: %w", err)
		}
	}

	var accessExpires sql.NullInt64
	if conn.AccessTokenExpiresAt != nil && !conn.AccessTokenExpiresAt.IsZero() {
		accessExpires = sql.NullInt64{Int64: conn.AccessTokenExpiresAt.UTC().UnixNano(), Valid: true}
	}
	var refreshExpires sql.NullInt64
	if conn.RefreshTokenExpiresAt != nil && !conn.RefreshTokenExpiresAt.IsZero() {
		refreshExpires = sql.NullInt64{Int64: conn.RefreshTokenExpiresAt.UTC().UnixNano(), Valid: true}
	}
	nowNano := s.currentTime().UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := metadb.New(s.metaWriteDB).UpdateGitHubConnectionTokens(ctx, metadb.UpdateGitHubConnectionTokensParams{
		AccessToken:           encAccess,
		AccessTokenExpiresAt:  accessExpires,
		RefreshToken:          encRefresh,
		RefreshTokenExpiresAt: refreshExpires,
		UpdatedAt:             nowNano,
		ActorKey:              actorKey,
		AppID:                 conn.AppID,
		ClientID:              strings.TrimSpace(conn.ClientID),
	})
	if err != nil {
		return false, fmt.Errorf("update github_connection tokens %q: %w", actorKey, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("update github_connection tokens %q rows affected: %w", actorKey, err)
	}
	return affected > 0, nil
}

// DeleteGitHubConnection atomically removes the stored GitHub connection and cancels any
// pending OAuth states for actorKey in meta.db.
func (s *Store) DeleteGitHubConnection(ctx context.Context, actorKey string) (bool, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return false, ErrReadOnly
	}
	trimmedActor := strings.TrimSpace(actorKey)
	if trimmedActor == "" {
		return false, nil
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin delete github_connection %q tx: %w", trimmedActor, err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := metadb.New(tx).DeleteGitHubConnection(ctx, trimmedActor)
	if err != nil {
		return false, fmt.Errorf("delete github_connection %q: %w", trimmedActor, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete github_connection %q rows affected: %w", trimmedActor, err)
	}
	if _, err := metadb.New(tx).DeleteActorStates(ctx, metadb.DeleteActorStatesParams{
		Kind:     model.GitHubStateKindOAuth,
		ActorKey: trimmedActor,
	}); err != nil {
		return false, fmt.Errorf("delete pending github_oauth_states for %q: %w", trimmedActor, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit delete github_connection %q tx: %w", trimmedActor, err)
	}
	return affected > 0, nil
}

// GetProjectGitHubLink returns the linked GitHub repository metadata for a project ID or slug.
func (s *Store) GetProjectGitHubLink(ctx context.Context, projectID string) (model.ProjectGitHubLink, bool, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return model.ProjectGitHubLink{}, false, nil
	}
	canonicalProjectID := s.resolveProjectID(projectID)
	if canonicalProjectID == "" {
		return model.ProjectGitHubLink{}, false, nil
	}

	row, err := metadb.New(s.metaReadDB).GetProjectGitHubLink(ctx, canonicalProjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ProjectGitHubLink{}, false, nil
	}
	if err != nil {
		return model.ProjectGitHubLink{}, false, fmt.Errorf("get project_github_link %q: %w", canonicalProjectID, err)
	}

	link, err := projectLinkFromRow(row)
	return link, err == nil, err
}

func projectLinkFromRow(row metadb.ProjectGithubLink) (model.ProjectGitHubLink, error) {
	link := model.ProjectGitHubLink{
		ProjectID:      row.ProjectID,
		Repo:           row.RepoFullName,
		AppID:          row.AppID,
		InstallationID: row.InstallationID,
		UpdatedAt:      time.Unix(0, row.UpdatedAt).UTC(),
	}
	labels, err := unmarshalStringSliceJSON(row.DefaultLabelsJson)
	if err != nil {
		return model.ProjectGitHubLink{}, fmt.Errorf("unmarshal default_labels for project %q: %w", row.ProjectID, err)
	}
	assignees, err := unmarshalStringSliceJSON(row.DefaultAssigneesJson)
	if err != nil {
		return model.ProjectGitHubLink{}, fmt.Errorf("unmarshal default_assignees for project %q: %w", row.ProjectID, err)
	}
	link.DefaultLabels = labels
	link.DefaultAssignees = assignees
	return link, nil
}

// ListProjectGitHubLinks returns all stored project-to-GitHub repository links ordered by project_id.
func (s *Store) ListProjectGitHubLinks(ctx context.Context) ([]model.ProjectGitHubLink, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.ProjectGitHubLink{}, nil
	}

	rows, err := metadb.New(s.metaReadDB).ListProjectGitHubLinks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list project_github_links: %w", err)
	}
	links := make([]model.ProjectGitHubLink, 0, len(rows))
	for _, row := range rows {
		link, err := projectLinkFromRow(row)
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, nil
}

// PutProjectGitHubLink upserts the GitHub repository link for a project in meta.db.
func (s *Store) PutProjectGitHubLink(ctx context.Context, link model.ProjectGitHubLink) (model.ProjectGitHubLink, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return model.ProjectGitHubLink{}, ErrReadOnly
	}
	canonicalProjectID := s.resolveProjectID(link.ProjectID)
	if canonicalProjectID == "" {
		return model.ProjectGitHubLink{}, errors.New("project_id is required")
	}
	repo := strings.TrimSpace(link.Repo)
	if repo == "" {
		return model.ProjectGitHubLink{}, errors.New("repo is required")
	}

	labels := slices.Clone(link.DefaultLabels)
	if labels == nil {
		labels = []string{}
	}
	assignees := slices.Clone(link.DefaultAssignees)
	if assignees == nil {
		assignees = []string{}
	}

	labelsJSON, err := json.Marshal(labels)
	if err != nil {
		return model.ProjectGitHubLink{}, fmt.Errorf("marshal default_labels: %w", err)
	}
	assigneesJSON, err := json.Marshal(assignees)
	if err != nil {
		return model.ProjectGitHubLink{}, fmt.Errorf("marshal default_assignees: %w", err)
	}

	now := s.currentTime()
	nowNano := now.UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if _, err := metadb.New(s.metaWriteDB).PutProjectGitHubLink(ctx, metadb.PutProjectGitHubLinkParams{
		ProjectID:            canonicalProjectID,
		RepoFullName:         repo,
		AppID:                link.AppID,
		InstallationID:       link.InstallationID,
		DefaultLabelsJson:    string(labelsJSON),
		DefaultAssigneesJson: string(assigneesJSON),
		UpdatedAt:            nowNano,
	}); err != nil {
		return model.ProjectGitHubLink{}, fmt.Errorf("put project_github_link %q: %w", canonicalProjectID, err)
	}

	return model.ProjectGitHubLink{
		ProjectID:        canonicalProjectID,
		Repo:             repo,
		AppID:            link.AppID,
		InstallationID:   link.InstallationID,
		DefaultLabels:    labels,
		DefaultAssignees: assignees,
		UpdatedAt:        now,
	}, nil
}

// DeleteProjectGitHubLink removes the GitHub repository link for a project from meta.db.
func (s *Store) DeleteProjectGitHubLink(ctx context.Context, projectID string) (bool, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return false, ErrReadOnly
	}
	canonicalProjectID := s.resolveProjectID(projectID)
	if canonicalProjectID == "" {
		return false, nil
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := metadb.New(s.metaWriteDB).DeleteProjectGitHubLink(ctx, canonicalProjectID)
	if err != nil {
		return false, fmt.Errorf("delete project_github_link %q: %w", canonicalProjectID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete project_github_link %q rows affected: %w", canonicalProjectID, err)
	}
	return affected > 0, nil
}

// CreateIssueGitHubLink persists a link between an Observe issue group and a GitHub issue in meta.db.
// When allowDuplicate is false, the duplicate check and insert execute atomically under the meta.db
// writer lock and transaction, returning IssueGitHubLinkExistsError if a link already exists.
func (s *Store) CreateIssueGitHubLink(
	ctx context.Context,
	link model.IssueGitHubLink,
	allowDuplicate bool,
) (model.IssueGitHubLink, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return model.IssueGitHubLink{}, ErrReadOnly
	}
	groupID := strings.TrimSpace(link.GroupID)
	if groupID == "" {
		return model.IssueGitHubLink{}, errors.New("group_id is required")
	}
	repo := strings.TrimSpace(link.Repo)
	if repo == "" {
		return model.IssueGitHubLink{}, errors.New("repo is required")
	}
	if link.IssueNumber <= 0 {
		return model.IssueGitHubLink{}, errors.New("issue_number must be positive")
	}
	htmlURL := strings.TrimSpace(link.HTMLURL)
	if htmlURL == "" {
		return model.IssueGitHubLink{}, errors.New("html_url is required")
	}
	title := strings.TrimSpace(link.Title)
	if title == "" {
		return model.IssueGitHubLink{}, errors.New("title is required")
	}
	createdByLogin := strings.TrimSpace(link.CreatedByLogin)
	createdAt := link.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = s.currentTime()
	}
	createdAtNano := createdAt.UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return model.IssueGitHubLink{}, fmt.Errorf("begin create issue_github_link tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := metadb.New(tx).IssueExists(ctx, groupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.IssueGitHubLink{}, ErrNotFound
		}
		return model.IssueGitHubLink{}, fmt.Errorf("verify issue_group %q: %w", groupID, err)
	}

	if !allowDuplicate {
		existing, found, err := scanFirstIssueGitHubLinkTx(ctx, tx, groupID)
		if err != nil {
			return model.IssueGitHubLink{}, err
		}
		if found {
			return model.IssueGitHubLink{}, &IssueGitHubLinkExistsError{Existing: existing}
		}
	}

	result, err := metadb.New(tx).CreateIssueGitHubLink(ctx, metadb.CreateIssueGitHubLinkParams{
		GroupID:        groupID,
		Repo:           repo,
		IssueNumber:    link.IssueNumber,
		HtmlUrl:        htmlURL,
		Title:          title,
		CreatedByLogin: createdByLogin,
		CreatedAt:      createdAtNano,
	})
	if err != nil {
		return model.IssueGitHubLink{}, fmt.Errorf("insert issue_github_link for %q: %w", groupID, err)
	}
	insertedID, err := result.LastInsertId()
	if err != nil {
		return model.IssueGitHubLink{}, fmt.Errorf("insert issue_github_link last insert id: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return model.IssueGitHubLink{}, fmt.Errorf("commit create issue_github_link tx: %w", err)
	}

	return model.IssueGitHubLink{
		ID:             insertedID,
		GroupID:        groupID,
		Repo:           repo,
		IssueNumber:    link.IssueNumber,
		HTMLURL:        htmlURL,
		Title:          title,
		CreatedByLogin: createdByLogin,
		CreatedAt:      time.Unix(0, createdAtNano).UTC(),
	}, nil
}

func scanFirstIssueGitHubLinkTx(ctx context.Context, tx *sql.Tx, groupID string) (model.IssueGitHubLink, bool, error) {
	row, err := metadb.New(tx).FirstIssueGitHubLink(ctx, groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.IssueGitHubLink{}, false, nil
	}
	if err != nil {
		return model.IssueGitHubLink{}, false, fmt.Errorf("check existing issue_github_link for %q: %w", groupID, err)
	}
	return issueLinkFromRow(row), true, nil
}

// ListIssueGitHubLinks returns all persisted GitHub issue links for groupID ordered chronologically.
func (s *Store) ListIssueGitHubLinks(ctx context.Context, groupID string) ([]model.IssueGitHubLink, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.IssueGitHubLink{}, nil
	}
	trimmedGroupID := strings.TrimSpace(groupID)
	if trimmedGroupID == "" {
		return []model.IssueGitHubLink{}, nil
	}

	rows, err := metadb.New(s.metaReadDB).ListIssueGitHubLinks(ctx, trimmedGroupID)
	if err != nil {
		return nil, fmt.Errorf("list issue_github_links for %q: %w", trimmedGroupID, err)
	}
	links := make([]model.IssueGitHubLink, 0, len(rows))
	for _, row := range rows {
		links = append(links, issueLinkFromRow(row))
	}
	return links, nil
}

// ListIssueGitHubLinksByGroupIDs batch-loads persisted GitHub issue links for a set of issue group IDs,
// preserving chronological order per group and avoiding N+1 queries.
func (s *Store) ListIssueGitHubLinksByGroupIDs(ctx context.Context, groupIDs []string) (map[string][]model.IssueGitHubLink, error) {
	result := make(map[string][]model.IssueGitHubLink)
	if s.archiveMode || s.metaReadDB == nil || len(groupIDs) == 0 {
		return result, nil
	}

	uniqueIDs := make([]string, 0, len(groupIDs))
	seen := make(map[string]struct{}, len(groupIDs))
	for _, groupID := range groupIDs {
		trimmed := strings.TrimSpace(groupID)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		uniqueIDs = append(uniqueIDs, trimmed)
	}
	if len(uniqueIDs) == 0 {
		return result, nil
	}

	const batchSize = 500
	for start := 0; start < len(uniqueIDs); start += batchSize {
		end := min(start+batchSize, len(uniqueIDs))
		batch := uniqueIDs[start:end]

		links, err := metadb.New(s.metaReadDB).BatchIssueLinks(ctx, batch)
		if err != nil {
			return nil, fmt.Errorf("batch list issue_github_links: %w", err)
		}
		for _, row := range links {
			link := issueLinkFromRow(row)
			result[link.GroupID] = append(result[link.GroupID], link)
		}
	}
	return result, nil
}

func unmarshalStringSliceJSON(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return []string{}, nil
	}
	var values []string
	if err := json.Unmarshal([]byte(trimmed), &values); err != nil {
		return nil, err
	}
	if values == nil {
		return []string{}, nil
	}
	return values, nil
}

func (s *Store) ensureGitHubSecretKey() ([]byte, error) {
	s.secretKeyMu.Lock()
	defer s.secretKeyMu.Unlock()

	if len(s.secretKey) == githubSecretKeyBytes {
		return s.secretKey, nil
	}

	keyPath := filepath.Join(s.cfg.DataDir, githubSecretKeyFile)
	existing, err := os.ReadFile(keyPath)
	if err == nil {
		if len(existing) != githubSecretKeyBytes {
			return nil, fmt.Errorf("invalid github secret key length in %q", keyPath)
		}
		if chmodErr := os.Chmod(keyPath, 0o600); chmodErr != nil {
			return nil, fmt.Errorf("restrict github secret key permissions: %w", chmodErr)
		}
		s.secretKey = existing
		return s.secretKey, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read github secret key: %w", err)
	}

	newKey := make([]byte, githubSecretKeyBytes)
	if _, randErr := rand.Read(newKey); randErr != nil {
		return nil, fmt.Errorf("generate github secret key: %w", randErr)
	}

	file, openErr := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if openErr != nil {
		if errors.Is(openErr, os.ErrExist) {
			loaded, readErr := os.ReadFile(keyPath)
			if readErr != nil || len(loaded) != githubSecretKeyBytes {
				return nil, fmt.Errorf("read existing github secret key: %w", readErr)
			}
			s.secretKey = loaded
			return s.secretKey, nil
		}
		return nil, fmt.Errorf("create github secret key: %w", openErr)
	}
	if _, writeErr := file.Write(newKey); writeErr != nil {
		_ = file.Close()
		_ = os.Remove(keyPath)
		return nil, fmt.Errorf("write github secret key: %w", writeErr)
	}
	if syncErr := file.Sync(); syncErr != nil {
		_ = file.Close()
		_ = os.Remove(keyPath)
		return nil, fmt.Errorf("sync github secret key: %w", syncErr)
	}
	if closeErr := file.Close(); closeErr != nil {
		return nil, fmt.Errorf("close github secret key: %w", closeErr)
	}

	s.secretKey = newKey
	return s.secretKey, nil
}

func (s *Store) encryptGitHubSecret(plaintext string) (string, error) {
	key, err := s.ensureGitHubSecretKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create aes-gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate aes-gcm nonce: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return githubCipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (s *Store) decryptGitHubSecret(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if !strings.HasPrefix(encoded, githubCipherPrefix) {
		return "", errors.New("stored github secret has unexpected encoding")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, githubCipherPrefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted github secret: %w", err)
	}

	key, err := s.ensureGitHubSecretKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create aes-gcm: %w", err)
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("encrypted github secret payload is truncated")
	}
	plaintext, err := gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return "", errors.New("failed to authenticate encrypted github secret")
	}
	return string(plaintext), nil
}

func issueLinkFromRow(r metadb.IssueGithubLink) model.IssueGitHubLink {
	return model.IssueGitHubLink{
		ID:             r.ID,
		GroupID:        r.GroupID,
		Repo:           r.Repo,
		IssueNumber:    r.IssueNumber,
		HTMLURL:        r.HtmlUrl,
		Title:          r.Title,
		CreatedByLogin: r.CreatedByLogin,
		CreatedAt:      time.Unix(0, r.CreatedAt).UTC(),
	}
}
