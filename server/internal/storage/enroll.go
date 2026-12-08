// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	enrollCodeByteLength  = 24
	deviceIDByteLength    = 12
	deviceTokenByteLength = 32
	deviceIDPrefix        = "dev_"
	deviceTokenPrefix     = "obs_dev_"
)

var (
	// ErrEnrollCodeNotFound is returned when an enrollment code does not exist.
	ErrEnrollCodeNotFound = fmt.Errorf("enrollment code %w", ErrNotFound)

	// ErrEnrollCodeExpired is returned when an enrollment code has passed its expiration time.
	ErrEnrollCodeExpired = errors.New("enrollment code expired")

	// ErrEnrollCodeClaimed is returned when an enrollment code has already been redeemed.
	ErrEnrollCodeClaimed = errors.New("enrollment code already claimed")

	// ErrInvalidEnrollCode is returned when an enrollment code is empty.
	ErrInvalidEnrollCode = errors.New("enrollment code is required")

	// ErrInvalidEnrollTTL is returned when an enrollment code TTL is non-positive or overflows.
	ErrInvalidEnrollTTL = errors.New("enrollment code TTL must be positive")

	// ErrInvalidEnrollGrant is returned when an enrollment grant entry is empty.
	ErrInvalidEnrollGrant = errors.New("enrollment grant must not be empty")

	// ErrInvalidDisplayName is returned when a device display name is empty.
	ErrInvalidDisplayName = errors.New("device display name is required")

	// ErrDeviceNotFound is returned when a device does not exist or is inactive for token lookup.
	ErrDeviceNotFound = fmt.Errorf("device %w", ErrNotFound)

	// ErrInvalidPushToken is returned when an APNs push token is missing, oversized, or malformed.
	ErrInvalidPushToken = errors.New("push token is invalid")

	// ErrInvalidPushEnvironment is returned when an APNs push environment is not sandbox or production.
	ErrInvalidPushEnvironment = errors.New("push environment must be sandbox or production")
)

// CreateCode mints a cryptographically random single-use enrollment code with the given TTL,
// stores only its SHA-256 digest in meta.db, and returns the clear code alongside its metadata.
func (s *Store) CreateCode(ctx context.Context, label string, grants []string, ttl time.Duration) (model.EnrollCode, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return model.EnrollCode{}, ErrReadOnly
	}
	if ttl <= 0 {
		return model.EnrollCode{}, ErrInvalidEnrollTTL
	}

	now := s.currentTime()
	nowNano := now.UnixNano()
	if ttl > time.Duration(math.MaxInt64-nowNano) {
		return model.EnrollCode{}, ErrInvalidEnrollTTL
	}
	expiresAtNano := nowNano + int64(ttl)
	expiresAt := time.Unix(0, expiresAtNano).UTC()

	normalizedGrants, err := normalizeEnrollGrants(grants)
	if err != nil {
		return model.EnrollCode{}, err
	}
	grantsJSON, err := marshalEnrollGrants(normalizedGrants)
	if err != nil {
		return model.EnrollCode{}, err
	}

	clearCode, err := mintRandomToken("", enrollCodeByteLength)
	if err != nil {
		return model.EnrollCode{}, err
	}
	codeHash := hashEnrollSecret(clearCode)
	trimmedLabel := strings.TrimSpace(label)

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if _, err := s.metaWriteDB.ExecContext(ctx, `
		INSERT INTO enroll_codes (code_hash, label, created_at, expires_at, claimed_at, grants)
		VALUES (?, ?, ?, ?, NULL, ?)
	`, codeHash, trimmedLabel, nowNano, expiresAtNano, grantsJSON); err != nil {
		return model.EnrollCode{}, fmt.Errorf("insert enroll_code: %w", err)
	}

	return model.EnrollCode{
		Code:      clearCode,
		Label:     trimmedLabel,
		Grants:    slices.Clone(normalizedGrants),
		CreatedAt: now,
		ExpiresAt: expiresAt,
	}, nil
}

// ClaimCode atomically redeems a single-use enrollment code in one SQLite transaction,
// mints a cryptographically random device bearer token, persists its SHA-256 hash in devices,
// and returns the new device record plus the one-time clear token.
func (s *Store) ClaimCode(ctx context.Context, code, displayName string) (model.ClaimedDevice, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return model.ClaimedDevice{}, ErrReadOnly
	}
	if strings.TrimSpace(code) == "" {
		return model.ClaimedDevice{}, ErrInvalidEnrollCode
	}
	trimmedName := strings.TrimSpace(displayName)
	if trimmedName == "" {
		return model.ClaimedDevice{}, ErrInvalidDisplayName
	}

	now := s.currentTime()
	nowNano := now.UnixNano()
	codeHash := hashEnrollSecret(code)

	deviceID, err := mintDeviceID()
	if err != nil {
		return model.ClaimedDevice{}, err
	}
	clearToken, err := mintRandomToken(deviceTokenPrefix, deviceTokenByteLength)
	if err != nil {
		return model.ClaimedDevice{}, err
	}
	tokenHash := hashEnrollSecret(clearToken)

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("begin claim enroll_code tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `
		UPDATE enroll_codes
		SET claimed_at = ?
		WHERE code_hash = ? AND claimed_at IS NULL AND expires_at > ?
	`, nowNano, codeHash, nowNano)
	if err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("claim enroll_code: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("claim enroll_code rows affected: %w", err)
	}
	if affected == 0 {
		return model.ClaimedDevice{}, classifyUnclaimedCodeError(ctx, tx, codeHash, nowNano)
	}

	var grantsJSON string
	if err := tx.QueryRowContext(ctx, `
		SELECT grants
		FROM enroll_codes
		WHERE code_hash = ?
	`, codeHash).Scan(&grantsJSON); err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("load claimed enroll_code grants: %w", err)
	}
	grants, err := unmarshalEnrollGrants(grantsJSON)
	if err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("unmarshal enroll_code grants: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO devices (id, display_name, token_hash, grants, created_at, last_seen_at, revoked_at, push_token, push_environment)
		VALUES (?, ?, ?, ?, ?, NULL, NULL, NULL, NULL)
	`, deviceID, trimmedName, tokenHash, grantsJSON, nowNano); err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("insert device %q: %w", deviceID, err)
	}

	if err := tx.Commit(); err != nil {
		return model.ClaimedDevice{}, fmt.Errorf("commit claim enroll_code tx: %w", err)
	}

	return model.ClaimedDevice{
		Device: model.Device{
			ID:          deviceID,
			DisplayName: trimmedName,
			Grants:      grants,
			CreatedAt:   now,
		},
		Token: clearToken,
	}, nil
}

// ListDevices returns all enrolled devices from meta.db ordered newest-first without token hashes.
func (s *Store) ListDevices(ctx context.Context) ([]model.Device, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.Device{}, nil
	}

	rows, err := s.metaReadDB.QueryContext(ctx, `
		SELECT id, display_name, grants, created_at, last_seen_at, revoked_at, push_token, push_environment
		FROM devices
		ORDER BY created_at DESC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer func() { _ = rows.Close() }()

	devices := []model.Device{}
	for rows.Next() {
		var (
			id              string
			displayName     string
			grantsJSON      string
			createdAtNano   int64
			lastSeenNano    sql.NullInt64
			revokedAtNano   sql.NullInt64
			pushToken       sql.NullString
			pushEnvironment sql.NullString
		)
		if err := rows.Scan(
			&id, &displayName, &grantsJSON,
			&createdAtNano, &lastSeenNano, &revokedAtNano, &pushToken, &pushEnvironment,
		); err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		device, err := buildDeviceFromColumns(
			id, displayName, grantsJSON, createdAtNano,
			lastSeenNano, revokedAtNano, pushToken, pushEnvironment,
		)
		if err != nil {
			return nil, err
		}
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

// RevokeDevice marks an enrolled device as revoked in meta.db.
// Revoking an already-revoked device is idempotent and preserves its original revocation timestamp.
func (s *Store) RevokeDevice(ctx context.Context, deviceID string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" {
		return ErrDeviceNotFound
	}

	nowNano := s.currentTime().UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := s.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET revoked_at = COALESCE(revoked_at, ?)
		WHERE id = ?
	`, nowNano, trimmedID)
	if err != nil {
		return fmt.Errorf("revoke device %q: %w", trimmedID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("revoke device %q rows affected: %w", trimmedID, err)
	}
	if affected == 0 {
		return ErrDeviceNotFound
	}
	return nil
}

// TouchDevice updates last_seen_at for an active (non-revoked) device in meta.db.
func (s *Store) TouchDevice(ctx context.Context, deviceID string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" {
		return ErrDeviceNotFound
	}

	nowNano := s.currentTime().UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := s.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET last_seen_at = ?
		WHERE id = ? AND revoked_at IS NULL
	`, nowNano, trimmedID)
	if err != nil {
		return fmt.Errorf("touch device %q: %w", trimmedID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("touch device %q rows affected: %w", trimmedID, err)
	}
	if affected == 0 {
		return ErrDeviceNotFound
	}
	return nil
}

// LookupDeviceByToken hashes the presented bearer token, excludes revoked devices,
// and verifies the stored SHA-256 digest in constant time before returning the device.
func (s *Store) LookupDeviceByToken(ctx context.Context, token string) (model.Device, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return model.Device{}, ErrDeviceNotFound
	}
	if token == "" || strings.TrimSpace(token) == "" || strings.TrimSpace(token) != token {
		return model.Device{}, ErrDeviceNotFound
	}

	expectedHash := hashEnrollSecret(token)

	var (
		id              string
		displayName     string
		storedHash      string
		grantsJSON      string
		createdAtNano   int64
		lastSeenNano    sql.NullInt64
		revokedAtNano   sql.NullInt64
		pushToken       sql.NullString
		pushEnvironment sql.NullString
	)
	err := s.metaReadDB.QueryRowContext(ctx, `
		SELECT id, display_name, token_hash, grants, created_at, last_seen_at, revoked_at, push_token, push_environment
		FROM devices
		WHERE token_hash = ? AND revoked_at IS NULL
		LIMIT 1
	`, expectedHash).Scan(
		&id, &displayName, &storedHash, &grantsJSON,
		&createdAtNano, &lastSeenNano, &revokedAtNano, &pushToken, &pushEnvironment,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Device{}, ErrDeviceNotFound
	}
	if err != nil {
		return model.Device{}, fmt.Errorf("lookup device by token: %w", err)
	}
	if len(storedHash) != len(expectedHash) || subtle.ConstantTimeCompare([]byte(storedHash), []byte(expectedHash)) != 1 {
		return model.Device{}, ErrDeviceNotFound
	}
	if revokedAtNano.Valid {
		return model.Device{}, ErrDeviceNotFound
	}

	return buildDeviceFromColumns(
		id, displayName, grantsJSON, createdAtNano,
		lastSeenNano, revokedAtNano, pushToken, pushEnvironment,
	)
}

// SetDevicePushToken registers or updates the APNs push token and environment for an active
// (non-revoked) device in meta.db.
func (s *Store) SetDevicePushToken(ctx context.Context, deviceID, pushToken, environment string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	if err := validatePushToken(pushToken); err != nil {
		return err
	}
	if strings.TrimSpace(environment) == "" {
		return fmt.Errorf("%w: environment is required", ErrInvalidPushEnvironment)
	}
	if !model.IsValidPushEnvironment(environment) {
		return ErrInvalidPushEnvironment
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" {
		return ErrDeviceNotFound
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := s.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET push_token = ?, push_environment = ?
		WHERE id = ? AND revoked_at IS NULL
	`, pushToken, environment, trimmedID)
	if err != nil {
		return fmt.Errorf("set device %q push token: %w", trimmedID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("set device %q push token rows affected: %w", trimmedID, err)
	}
	if affected == 0 {
		return ErrDeviceNotFound
	}
	return nil
}

// ClearDevicePushToken clears a device's APNs push token and environment in meta.db.
// Clearing is idempotent and applies to revoked devices as well so APNs feedback handlers
// can purge unregistered tokens even after concurrent revocation.
func (s *Store) ClearDevicePushToken(ctx context.Context, deviceID string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" {
		return ErrDeviceNotFound
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := s.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET push_token = NULL, push_environment = NULL
		WHERE id = ?
	`, trimmedID)
	if err != nil {
		return fmt.Errorf("clear device %q push token: %w", trimmedID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("clear device %q push token rows affected: %w", trimmedID, err)
	}
	if affected == 0 {
		return ErrDeviceNotFound
	}
	return nil
}

// ClearDevicePushTokenIfMatch atomically clears a device's APNs push token and environment
// in meta.db only when both match the currently stored values, preventing stale APNs
// feedback responses from deleting a newer concurrently registered token.
func (s *Store) ClearDevicePushTokenIfMatch(ctx context.Context, deviceID, pushToken, environment string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" || pushToken == "" || !model.IsValidPushEnvironment(environment) {
		return nil
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if _, err := s.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET push_token = NULL, push_environment = NULL
		WHERE id = ? AND push_token = ? AND push_environment = ?
	`, trimmedID, pushToken, environment); err != nil {
		return fmt.Errorf("clear matching device %q push token: %w", trimmedID, err)
	}
	return nil
}

// ListActivePushTargets returns all active (non-revoked) devices with a registered APNs push
// token and valid environment, ordered newest-first.
func (s *Store) ListActivePushTargets(ctx context.Context) ([]model.PushTarget, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.PushTarget{}, nil
	}

	rows, err := s.metaReadDB.QueryContext(ctx, `
		SELECT id, push_token, push_environment
		FROM devices
		WHERE revoked_at IS NULL
			AND push_token IS NOT NULL
			AND push_token != ''
			AND push_environment IN (?, ?)
		ORDER BY created_at DESC, id ASC
	`, model.PushEnvironmentSandbox, model.PushEnvironmentProduction)
	if err != nil {
		return nil, fmt.Errorf("list active push targets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	targets := []model.PushTarget{}
	for rows.Next() {
		var target model.PushTarget
		if err := rows.Scan(&target.DeviceID, &target.PushToken, &target.PushEnvironment); err != nil {
			return nil, fmt.Errorf("scan active push target: %w", err)
		}
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

func validatePushToken(pushToken string) error {
	if pushToken == "" {
		return fmt.Errorf("%w: push_token is required", ErrInvalidPushToken)
	}
	if strings.ContainsFunc(pushToken, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return fmt.Errorf("%w: must not contain whitespace or control characters", ErrInvalidPushToken)
	}
	if len(pushToken) > model.MaxPushTokenLength {
		return fmt.Errorf("%w: exceeds %d bytes", ErrInvalidPushToken, model.MaxPushTokenLength)
	}
	return nil
}

// PruneExpiredCodes removes all expired or already-claimed enrollment codes from meta.db.
func (s *Store) PruneExpiredCodes(ctx context.Context) (int64, error) {
	return s.pruneExpiredCodesAt(ctx, s.currentTime())
}

func (s *Store) pruneExpiredCodesAt(ctx context.Context, now time.Time) (int64, error) {
	if s.readOnly || s.metaWriteDB == nil {
		return 0, ErrReadOnly
	}
	if now.IsZero() {
		now = s.currentTime()
	}
	nowNano := now.UTC().UnixNano()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	result, err := s.metaWriteDB.ExecContext(ctx, `
		DELETE FROM enroll_codes
		WHERE expires_at <= ? OR claimed_at IS NOT NULL
	`, nowNano)
	if err != nil {
		return 0, fmt.Errorf("prune expired enroll_codes: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune expired enroll_codes rows affected: %w", err)
	}
	return affected, nil
}

func (s *Store) currentTime() time.Time {
	var current time.Time
	if s.nowFunc != nil {
		current = s.nowFunc()
	} else {
		current = time.Now()
	}
	return time.Unix(0, current.UTC().UnixNano()).UTC()
}

func classifyUnclaimedCodeError(ctx context.Context, tx *sql.Tx, codeHash string, nowNano int64) error {
	var (
		expiresAtNano int64
		claimedAtNano sql.NullInt64
	)
	err := tx.QueryRowContext(ctx, `
		SELECT expires_at, claimed_at
		FROM enroll_codes
		WHERE code_hash = ?
	`, codeHash).Scan(&expiresAtNano, &claimedAtNano)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrEnrollCodeNotFound
	}
	if err != nil {
		return fmt.Errorf("inspect enroll_code status: %w", err)
	}
	if claimedAtNano.Valid {
		return ErrEnrollCodeClaimed
	}
	if expiresAtNano <= nowNano {
		return ErrEnrollCodeExpired
	}
	return errors.New("claim enroll_code: unexpected zero rows affected")
}

func hashEnrollSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func mintRandomToken(prefix string, byteLength int) (string, error) {
	buffer := make([]byte, byteLength)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate random secret: %w", err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buffer), nil
}

func mintDeviceID() (string, error) {
	buffer := make([]byte, deviceIDByteLength)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate device id: %w", err)
	}
	return deviceIDPrefix + hex.EncodeToString(buffer), nil
}

func normalizeEnrollGrants(grants []string) ([]string, error) {
	if len(grants) == 0 {
		return []string{}, nil
	}
	normalized := make([]string, 0, len(grants))
	seen := make(map[string]struct{}, len(grants))
	for _, grant := range grants {
		trimmed := strings.TrimSpace(grant)
		if trimmed == "" {
			return nil, ErrInvalidEnrollGrant
		}
		if _, duplicate := seen[trimmed]; duplicate {
			continue
		}
		seen[trimmed] = struct{}{}
		normalized = append(normalized, trimmed)
	}
	return normalized, nil
}

func marshalEnrollGrants(grants []string) (string, error) {
	if grants == nil {
		grants = []string{}
	}
	encoded, err := json.Marshal(grants)
	if err != nil {
		return "", fmt.Errorf("marshal enroll grants: %w", err)
	}
	return string(encoded), nil
}

func unmarshalEnrollGrants(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return []string{}, nil
	}
	var grants []string
	if err := json.Unmarshal([]byte(trimmed), &grants); err != nil {
		return nil, err
	}
	if grants == nil {
		return []string{}, nil
	}
	return grants, nil
}

func buildDeviceFromColumns(
	id string,
	displayName string,
	grantsJSON string,
	createdAtNano int64,
	lastSeenNano sql.NullInt64,
	revokedAtNano sql.NullInt64,
	pushToken sql.NullString,
	pushEnvironment sql.NullString,
) (model.Device, error) {
	grants, err := unmarshalEnrollGrants(grantsJSON)
	if err != nil {
		return model.Device{}, fmt.Errorf("unmarshal device %q grants: %w", id, err)
	}
	device := model.Device{
		ID:              id,
		DisplayName:     displayName,
		Grants:          grants,
		CreatedAt:       time.Unix(0, createdAtNano).UTC(),
		PushToken:       pushToken.String,
		PushEnvironment: pushEnvironment.String,
	}
	if lastSeenNano.Valid {
		lastSeen := time.Unix(0, lastSeenNano.Int64).UTC()
		device.LastSeenAt = &lastSeen
	}
	if revokedAtNano.Valid {
		revokedAt := time.Unix(0, revokedAtNano.Int64).UTC()
		device.RevokedAt = &revokedAt
	}
	return device, nil
}
