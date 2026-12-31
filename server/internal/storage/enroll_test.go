// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock(initial time.Time) *testClock {
	return &testClock{now: initial.UTC()}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(delta time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
}

func expectedSHA256Hex(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func TestEnrollStoreCreateClaimLookupTouchListRevoke(t *testing.T) {
	store := openTestStore(t, nil)
	clock := newTestClock(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC))
	store.nowFunc = clock.Now
	ctx := context.Background()

	var enrollStore model.EnrollStore = store

	initialDevices, err := enrollStore.ListDevices(ctx)
	require.NoError(t, err)
	assert.NotNil(t, initialDevices)
	assert.Empty(t, initialDevices)

	created, err := enrollStore.CreateCode(
		ctx,
		"prod",
		[]string{"query", "issue-status", "query", "alert-push"},
		5*time.Minute,
	)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(created.Code), 32)
	assert.Equal(t, "prod", created.Label)
	assert.Equal(t, []string{"query", "issue-status", "alert-push"}, created.Grants)
	assert.Equal(t, clock.Now(), created.CreatedAt)
	assert.Equal(t, clock.Now().Add(5*time.Minute), created.ExpiresAt)

	// Assert raw SQLite row stores only the SHA-256 hash, never the clear code.
	var (
		storedCodeHash string
		storedLabel    string
		storedGrants   string
		claimedAt      sql.NullInt64
	)
	err = store.metaReadDB.QueryRowContext(ctx, `
		SELECT code_hash, label, grants, claimed_at
		FROM enroll_codes
	`).Scan(&storedCodeHash, &storedLabel, &storedGrants, &claimedAt)
	require.NoError(t, err)
	assert.Equal(t, expectedSHA256Hex(created.Code), storedCodeHash)
	assert.NotEqual(t, created.Code, storedCodeHash)
	assert.NotContains(t, storedCodeHash, created.Code)
	assert.NotContains(t, storedLabel, created.Code)
	assert.NotContains(t, storedGrants, created.Code)
	assert.Equal(t, "prod", storedLabel)
	assert.False(t, claimedAt.Valid)

	clock.Advance(30 * time.Second)
	claimed, err := enrollStore.ClaimCode(ctx, created.Code, "  Christian's iPhone  ")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(claimed.Device.ID, "dev_"))
	assert.Equal(t, "Christian's iPhone", claimed.Device.DisplayName)
	assert.Equal(t, []string{"query", "issue-status", "alert-push"}, claimed.Device.Grants)
	assert.Equal(t, clock.Now(), claimed.Device.CreatedAt)
	assert.Nil(t, claimed.Device.LastSeenAt)
	assert.Nil(t, claimed.Device.RevokedAt)
	assert.Empty(t, claimed.Device.PushToken)
	assert.Empty(t, claimed.Device.PushEnvironment)
	assert.True(t, strings.HasPrefix(claimed.Token, "obs_dev_"))
	assert.GreaterOrEqual(t, len(claimed.Token), 48)

	// Assert raw devices row stores only the SHA-256 token hash, never the clear token or code.
	var (
		rawDeviceID    string
		rawDisplayName string
		rawTokenHash   string
		rawGrants      string
		rawLastSeen    sql.NullInt64
		rawRevokedAt   sql.NullInt64
	)
	err = store.metaReadDB.QueryRowContext(ctx, `
		SELECT id, display_name, token_hash, grants, last_seen_at, revoked_at
		FROM devices
		WHERE id = ?
	`, claimed.Device.ID).Scan(&rawDeviceID, &rawDisplayName, &rawTokenHash, &rawGrants, &rawLastSeen, &rawRevokedAt)
	require.NoError(t, err)
	assert.Equal(t, expectedSHA256Hex(claimed.Token), rawTokenHash)
	assert.NotEqual(t, claimed.Token, rawTokenHash)
	assert.NotContains(t, rawTokenHash, claimed.Token)
	assert.NotContains(t, rawTokenHash, created.Code)
	assert.NotContains(t, rawDisplayName, claimed.Token)
	assert.NotContains(t, rawGrants, claimed.Token)
	assert.False(t, rawLastSeen.Valid)
	assert.False(t, rawRevokedAt.Valid)

	err = store.metaReadDB.QueryRowContext(ctx, `
		SELECT claimed_at FROM enroll_codes WHERE code_hash = ?
	`, storedCodeHash).Scan(&claimedAt)
	require.NoError(t, err)
	require.True(t, claimedAt.Valid)
	assert.Equal(t, clock.Now().UnixNano(), claimedAt.Int64)

	lookedUp, err := enrollStore.LookupDeviceByToken(ctx, claimed.Token)
	require.NoError(t, err)
	assert.Equal(t, claimed.Device, lookedUp)

	// TouchDevice updates last_seen_at for active devices.
	clock.Advance(45 * time.Second)
	require.NoError(t, enrollStore.TouchDevice(ctx, claimed.Device.ID))
	expectedLastSeen := clock.Now()

	lookedUp, err = enrollStore.LookupDeviceByToken(ctx, claimed.Token)
	require.NoError(t, err)
	require.NotNil(t, lookedUp.LastSeenAt)
	assert.Equal(t, expectedLastSeen, *lookedUp.LastSeenAt)

	// Enroll a second device to check ListDevices deterministic newest-first ordering and no hash leakage.
	clock.Advance(10 * time.Second)
	secondCode, err := enrollStore.CreateCode(ctx, "staging", nil, time.Minute)
	require.NoError(t, err)
	assert.NotNil(t, secondCode.Grants)
	assert.Empty(t, secondCode.Grants)

	secondClaimed, err := enrollStore.ClaimCode(ctx, secondCode.Code, "iPad Pro")
	require.NoError(t, err)
	assert.NotNil(t, secondClaimed.Device.Grants)
	assert.Empty(t, secondClaimed.Device.Grants)

	listed, err := enrollStore.ListDevices(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, secondClaimed.Device.ID, listed[0].ID)
	assert.Equal(t, claimed.Device.ID, listed[1].ID)

	encodedDevices, err := json.Marshal(listed)
	require.NoError(t, err)
	assert.NotContains(t, string(encodedDevices), "token_hash")
	assert.NotContains(t, string(encodedDevices), rawTokenHash)
	assert.NotContains(t, string(encodedDevices), claimed.Token)
	assert.NotContains(t, string(encodedDevices), secondClaimed.Token)

	// Revoke first device, verify idempotency, timestamp preservation, and exclusion from token lookup and touch.
	clock.Advance(20 * time.Second)
	firstRevokedAt := clock.Now()
	require.NoError(t, enrollStore.RevokeDevice(ctx, claimed.Device.ID))

	clock.Advance(time.Minute)
	require.NoError(t, enrollStore.RevokeDevice(ctx, claimed.Device.ID))

	_, err = enrollStore.LookupDeviceByToken(ctx, claimed.Token)
	require.ErrorIs(t, err, ErrDeviceNotFound)
	require.ErrorIs(t, err, ErrNotFound)

	err = enrollStore.TouchDevice(ctx, claimed.Device.ID)
	require.ErrorIs(t, err, ErrDeviceNotFound)

	// Second device remains active.
	activeSecond, err := enrollStore.LookupDeviceByToken(ctx, secondClaimed.Token)
	require.NoError(t, err)
	assert.Equal(t, secondClaimed.Device.ID, activeSecond.ID)

	listed, err = enrollStore.ListDevices(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	require.NotNil(t, listed[1].RevokedAt)
	assert.Equal(t, firstRevokedAt, *listed[1].RevokedAt)
	require.NotNil(t, listed[1].LastSeenAt)
	assert.Equal(t, expectedLastSeen, *listed[1].LastSeenAt)
}

func TestEnrollStoreFailClosedInputsAndErrors(t *testing.T) {
	store := openTestStore(t, nil)
	clock := newTestClock(time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC))
	store.nowFunc = clock.Now
	ctx := context.Background()

	// Invalid TTLs fail closed without creating any code row.
	_, err := store.CreateCode(ctx, "prod", []string{"query"}, 0)
	require.ErrorIs(t, err, ErrInvalidEnrollTTL)

	_, err = store.CreateCode(ctx, "prod", []string{"query"}, -time.Second)
	require.ErrorIs(t, err, ErrInvalidEnrollTTL)

	_, err = store.CreateCode(ctx, "prod", []string{"query"}, time.Duration(math.MaxInt64))
	require.ErrorIs(t, err, ErrInvalidEnrollTTL)

	// Blank grant entry fails closed.
	_, err = store.CreateCode(ctx, "prod", []string{"query", "   "}, time.Minute)
	require.ErrorIs(t, err, ErrInvalidEnrollGrant)

	var codeCount int
	require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM enroll_codes`).Scan(&codeCount))
	assert.Zero(t, codeCount)

	// Empty / unknown code claims fail closed.
	_, err = store.ClaimCode(ctx, "", "Phone")
	require.ErrorIs(t, err, ErrInvalidEnrollCode)

	_, err = store.ClaimCode(ctx, "   ", "Phone")
	require.ErrorIs(t, err, ErrInvalidEnrollCode)

	_, err = store.ClaimCode(ctx, "unknown-code-value", "Phone")
	require.ErrorIs(t, err, ErrEnrollCodeNotFound)
	require.ErrorIs(t, err, ErrNotFound)

	// Empty display name fails closed BEFORE consuming the valid code.
	validCode, err := store.CreateCode(ctx, "prod", []string{"query"}, 5*time.Minute)
	require.NoError(t, err)

	_, err = store.ClaimCode(ctx, validCode.Code, "")
	require.ErrorIs(t, err, ErrInvalidDisplayName)

	_, err = store.ClaimCode(ctx, validCode.Code, "   \t\n  ")
	require.ErrorIs(t, err, ErrInvalidDisplayName)

	// Leading/trailing whitespace around code does not match.
	_, err = store.ClaimCode(ctx, " "+validCode.Code, "Phone")
	require.ErrorIs(t, err, ErrEnrollCodeNotFound)

	// Valid claim still succeeds because earlier fail-closed checks did not consume the code.
	claimed, err := store.ClaimCode(ctx, validCode.Code, "Phone")
	require.NoError(t, err)

	// Claiming an already-claimed code fails with ErrEnrollCodeClaimed.
	_, err = store.ClaimCode(ctx, validCode.Code, "Second Phone")
	require.ErrorIs(t, err, ErrEnrollCodeClaimed)

	// Even after expiration time passes, an already-claimed code still reports ErrEnrollCodeClaimed.
	clock.Advance(10 * time.Minute)
	_, err = store.ClaimCode(ctx, validCode.Code, "Third Phone")
	require.ErrorIs(t, err, ErrEnrollCodeClaimed)

	// Claiming an expired unclaimed code fails even before PruneExpiredCodes runs.
	expiringCode, err := store.CreateCode(ctx, "prod", []string{"query"}, 2*time.Minute)
	require.NoError(t, err)

	// Exact expiration boundary (now == expires_at) must fail as expired.
	clock.Advance(2 * time.Minute)
	_, err = store.ClaimCode(ctx, expiringCode.Code, "Boundary Phone")
	require.ErrorIs(t, err, ErrEnrollCodeExpired)
	require.NotErrorIs(t, err, ErrEnrollCodeNotFound)
	require.NotErrorIs(t, err, ErrEnrollCodeClaimed)

	// After advancing well past expiration, still reports ErrEnrollCodeExpired.
	clock.Advance(5 * time.Minute)
	_, err = store.ClaimCode(ctx, expiringCode.Code, "Late Phone")
	require.ErrorIs(t, err, ErrEnrollCodeExpired)

	// Unknown / empty / padded / revoked token lookups fail closed.
	_, err = store.LookupDeviceByToken(ctx, "")
	require.ErrorIs(t, err, ErrDeviceNotFound)

	_, err = store.LookupDeviceByToken(ctx, "   ")
	require.ErrorIs(t, err, ErrDeviceNotFound)

	_, err = store.LookupDeviceByToken(ctx, " "+claimed.Token)
	require.ErrorIs(t, err, ErrDeviceNotFound)

	_, err = store.LookupDeviceByToken(ctx, "obs_dev_unknown")
	require.ErrorIs(t, err, ErrDeviceNotFound)

	// Tampered stored token_hash (e.g. case mismatch) fails closed via constant-time check.
	tamperedCode, err := store.CreateCode(ctx, "prod", []string{"query"}, 5*time.Minute)
	require.NoError(t, err)
	tamperedClaimed, err := store.ClaimCode(ctx, tamperedCode.Code, "Tampered Phone")
	require.NoError(t, err)
	_, err = store.metaWriteDB.ExecContext(ctx, `
		UPDATE devices SET token_hash = UPPER(token_hash) WHERE id = ?
	`, tamperedClaimed.Device.ID)
	require.NoError(t, err)
	_, err = store.LookupDeviceByToken(ctx, tamperedClaimed.Token)
	require.ErrorIs(t, err, ErrDeviceNotFound)

	require.NoError(t, store.RevokeDevice(ctx, claimed.Device.ID))
	_, err = store.LookupDeviceByToken(ctx, claimed.Token)
	require.ErrorIs(t, err, ErrDeviceNotFound)

	// Unknown / empty IDs on RevokeDevice and TouchDevice fail closed.
	require.ErrorIs(t, store.RevokeDevice(ctx, ""), ErrDeviceNotFound)
	require.ErrorIs(t, store.RevokeDevice(ctx, "dev_does_not_exist"), ErrDeviceNotFound)
	require.ErrorIs(t, store.TouchDevice(ctx, ""), ErrDeviceNotFound)
	require.ErrorIs(t, store.TouchDevice(ctx, "dev_does_not_exist"), ErrDeviceNotFound)
}

func TestEnrollStoreConcurrentClaimRace(t *testing.T) {
	store := openTestStore(t, nil)
	ctx := context.Background()

	created, err := store.CreateCode(ctx, "prod", []string{"query", "issue-status"}, 5*time.Minute)
	require.NoError(t, err)

	const callers = 24
	start := make(chan struct{})
	type claimOutcome struct {
		claimed model.ClaimedDevice
		err     error
	}
	outcomes := make([]claimOutcome, callers)
	var waitGroup sync.WaitGroup

	for index := range callers {
		waitGroup.Add(1)
		go func(callerIndex int) {
			defer waitGroup.Done()
			<-start
			claimed, claimErr := store.ClaimCode(ctx, created.Code, fmt.Sprintf("device-%02d", callerIndex))
			outcomes[callerIndex] = claimOutcome{claimed: claimed, err: claimErr}
		}(index)
	}

	close(start)
	waitGroup.Wait()

	var (
		winners         []model.ClaimedDevice
		alreadyClaimed  int
		unexpectedError []error
	)
	for _, outcome := range outcomes {
		switch {
		case outcome.err == nil:
			winners = append(winners, outcome.claimed)
		case errors.Is(outcome.err, ErrEnrollCodeClaimed):
			alreadyClaimed++
		default:
			unexpectedError = append(unexpectedError, outcome.err)
		}
	}

	require.Empty(t, unexpectedError)
	require.Len(t, winners, 1)
	assert.Equal(t, callers-1, alreadyClaimed)

	var deviceCount int
	require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices`).Scan(&deviceCount))
	assert.Equal(t, 1, deviceCount)

	lookedUp, err := store.LookupDeviceByToken(ctx, winners[0].Token)
	require.NoError(t, err)
	assert.Equal(t, winners[0].Device.ID, lookedUp.ID)
}

func TestEnrollStorePruneAndMaintenanceRetention(t *testing.T) {
	store := openTestStore(t, nil)
	clock := newTestClock(time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC))
	store.nowFunc = clock.Now
	ctx := context.Background()

	// Code 1: expires in 1 minute.
	expiredSoon, err := store.CreateCode(ctx, "soon", []string{"query"}, time.Minute)
	require.NoError(t, err)

	// Code 2: expires in 3 minutes (boundary check).
	expiredBoundary, err := store.CreateCode(ctx, "boundary", []string{"query"}, 3*time.Minute)
	require.NoError(t, err)

	// Code 3: long TTL, claimed immediately.
	claimedCode, err := store.CreateCode(ctx, "claimed", []string{"query"}, time.Hour)
	require.NoError(t, err)
	claimedDevice, err := store.ClaimCode(ctx, claimedCode.Code, "Claimed Device")
	require.NoError(t, err)

	// Code 4: stays valid and unclaimed past the first prune.
	stillActive, err := store.CreateCode(ctx, "active", []string{"query"}, 10*time.Minute)
	require.NoError(t, err)

	// Advance 3 minutes: expiredSoon (1m), expiredBoundary (exact 3m), and claimedCode should be pruned.
	clock.Advance(3 * time.Minute)
	pruned, err := store.PruneExpiredCodes(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(3), pruned)

	var remaining int
	require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM enroll_codes`).Scan(&remaining))
	assert.Equal(t, 1, remaining)

	// Pruned expired/claimed codes are gone; active code can still be claimed.
	_, err = store.ClaimCode(ctx, expiredSoon.Code, "Too Late")
	require.ErrorIs(t, err, ErrEnrollCodeNotFound)
	_, err = store.ClaimCode(ctx, expiredBoundary.Code, "Too Late")
	require.ErrorIs(t, err, ErrEnrollCodeNotFound)
	_, err = store.ClaimCode(ctx, claimedCode.Code, "Too Late")
	require.ErrorIs(t, err, ErrEnrollCodeNotFound)

	// Create one more code that expires at +5m, claim stillActive, and verify RunMaintenance prunes both.
	anotherExpiring, err := store.CreateCode(ctx, "maint", []string{"query"}, 2*time.Minute)
	require.NoError(t, err)
	_, err = store.ClaimCode(ctx, stillActive.Code, "Active Device")
	require.NoError(t, err)

	maintenanceTime := clock.Now().Add(5 * time.Minute)
	require.NoError(t, store.RunMaintenance(ctx, maintenanceTime, nil))

	require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM enroll_codes`).Scan(&remaining))
	assert.Zero(t, remaining)
	_, err = store.ClaimCode(ctx, anotherExpiring.Code, "Too Late")
	require.ErrorIs(t, err, ErrEnrollCodeNotFound)

	// Pruning enroll_codes must never remove enrolled devices.
	lookedUp, err := store.LookupDeviceByToken(ctx, claimedDevice.Token)
	require.NoError(t, err)
	assert.Equal(t, claimedDevice.Device.ID, lookedUp.ID)
}

func TestEnrollStoreAdditiveMigrationOnExistingMetaDB(t *testing.T) {
	dataDir := t.TempDir()
	require.NoError(t, createDirectoryAndLegacyMetaDB(t, dataDir))

	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)

	ctx := context.Background()

	// Verify pre-existing rows in meta.db survived intact.
	issues, err := store.ListIssues(ctx, model.IssueQuery{Project: "1"})
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, "legacy-group-1", issues[0].GroupID)

	ruleSet, found, err := store.GetAlertRuleSet(ctx, "legacy-rules")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(3), ruleSet.Revision)

	// Verify both new tables are now present and functional.
	created, err := store.CreateCode(ctx, "migrated", []string{"query", "alert-push"}, 5*time.Minute)
	require.NoError(t, err)
	claimed, err := store.ClaimCode(ctx, created.Code, "Migrated Phone")
	require.NoError(t, err)

	require.NoError(t, store.Close())

	// Reopen and verify enrolled device persists cleanly across restarts.
	reopened, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)
	defer func() { require.NoError(t, reopened.Close()) }()

	lookedUp, err := reopened.LookupDeviceByToken(ctx, claimed.Token)
	require.NoError(t, err)
	assert.Equal(t, claimed.Device.ID, lookedUp.ID)
	assert.Equal(t, []string{"query", "alert-push"}, lookedUp.Grants)
}

func createDirectoryAndLegacyMetaDB(t *testing.T, dataDir string) error {
	t.Helper()
	metaPath := filepath.Join(dataDir, "meta.db")
	db, err := openWriterDB(metaPath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	legacySchema := `
CREATE TABLE IF NOT EXISTS metric_series (
    series_id       INTEGER PRIMARY KEY,
    project_id      TEXT NOT NULL,
    name            TEXT NOT NULL,
    metric_type     TEXT NOT NULL,
    unit            TEXT NOT NULL DEFAULT '',
    service         TEXT NOT NULL DEFAULT '',
    server_id       TEXT NOT NULL DEFAULT '',
    environment     TEXT NOT NULL DEFAULT '',
    release         TEXT NOT NULL DEFAULT '',
    attrs_canonical TEXT NOT NULL,
    attrs_hash      BLOB NOT NULL,
    first_seen_ts   INTEGER NOT NULL,
    last_seen_ts    INTEGER NOT NULL,
    UNIQUE(project_id, name, metric_type, unit, attrs_hash)
);
CREATE TABLE IF NOT EXISTS issue_groups (
    group_id        TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'unresolved',
    level           TEXT NOT NULL,
    title           TEXT NOT NULL,
    culprit         TEXT NOT NULL DEFAULT '',
    service         TEXT NOT NULL DEFAULT '',
    first_seen_ns   INTEGER NOT NULL,
    last_seen_ns    INTEGER NOT NULL,
    event_count     INTEGER NOT NULL DEFAULT 1,
    last_event_id   TEXT NOT NULL,
    last_release    TEXT NOT NULL DEFAULT '',
    last_env        TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS alert_states (
    rule_id          TEXT NOT NULL,
    group_key        TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL,
    severity         TEXT NOT NULL DEFAULT '',
    since_ts         INTEGER NOT NULL,
    last_eval_ts     INTEGER NOT NULL,
    last_notified_ts INTEGER NOT NULL DEFAULT 0,
    last_value       REAL,
    last_message     TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (rule_id, group_key)
);
CREATE TABLE IF NOT EXISTS alert_history (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    rule_id         TEXT NOT NULL,
    group_key       TEXT NOT NULL DEFAULT '',
    transition_ts   INTEGER NOT NULL,
    from_state      TEXT NOT NULL,
    to_state        TEXT NOT NULL,
    value           REAL,
    summary         TEXT NOT NULL,
    notified        INTEGER NOT NULL DEFAULT 0,
    notify_error    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS alert_rulesets (
    name       TEXT PRIMARY KEY,
    revision   INTEGER NOT NULL DEFAULT 1,
    updated_ts INTEGER NOT NULL,
    source     TEXT NOT NULL DEFAULT '',
    rules_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS archive_manifest (
    day                  TEXT PRIMARY KEY,
    sealed_at            INTEGER NOT NULL DEFAULT 0,
    partition_uploaded   INTEGER NOT NULL DEFAULT 0,
    attachments_uploaded INTEGER NOT NULL DEFAULT 0,
    uploaded_at          INTEGER NOT NULL DEFAULT 0
);`
	if _, err := db.Exec(legacySchema); err != nil {
		return err
	}
	if _, err := db.Exec(`
		INSERT INTO issue_groups (group_id, project_id, status, level, title, first_seen_ns, last_seen_ns, event_count, last_event_id)
		VALUES ('legacy-group-1', '1', 'unresolved', 'error', 'legacy error', 1000, 2000, 4, 'evt-1')
	`); err != nil {
		return err
	}
	if _, err := db.Exec(`
		INSERT INTO alert_rulesets (name, revision, updated_ts, source, rules_json)
		VALUES ('legacy-rules', 3, 1700000000, 'seed', '[]')
	`); err != nil {
		return err
	}

	var tableCount int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('enroll_codes', 'devices')
	`).Scan(&tableCount); err != nil {
		return err
	}
	require.Zero(t, tableCount)
	return db.Close()
}

func TestEnrollStoreDevicePushColumnsAndReadOnlyArchiveMode(t *testing.T) {
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, nil, fixedClock(time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	ctx := context.Background()

	created, err := store.CreateCode(ctx, "prod", []string{"alert-push"}, 5*time.Minute)
	require.NoError(t, err)
	claimed, err := store.ClaimCode(ctx, created.Code, "Push Phone")
	require.NoError(t, err)

	// Verify additive push_token, push_environment, and push_platform nullable columns round-trip cleanly.
	_, err = store.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET push_token = ?, push_environment = ?, push_platform = ?
		WHERE id = ?
	`, "apns-device-hex-token", "production", "macos", claimed.Device.ID)
	require.NoError(t, err)

	lookedUp, err := store.LookupDeviceByToken(ctx, claimed.Token)
	require.NoError(t, err)
	assert.Equal(t, "apns-device-hex-token", lookedUp.PushToken)
	assert.Equal(t, "production", lookedUp.PushEnvironment)
	assert.Equal(t, "macos", lookedUp.PushPlatform)

	devices, err := store.ListDevices(ctx)
	require.NoError(t, err)
	require.Len(t, devices, 1)
	assert.Equal(t, "apns-device-hex-token", devices[0].PushToken)
	assert.Equal(t, "production", devices[0].PushEnvironment)
	assert.Equal(t, "macos", devices[0].PushPlatform)

	// Write a partition so we can verify archive read-only behavior.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{{
			Timestamp: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			Body:      "archive check",
		}},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.Close())

	archiveStore, err := OpenArchive(filepath.Join(dataDir, "partitions", "2026-12-08.db"))
	require.NoError(t, err)
	defer func() { require.NoError(t, archiveStore.Close()) }()

	listed, err := archiveStore.ListDevices(ctx)
	require.NoError(t, err)
	assert.Empty(t, listed)

	_, err = archiveStore.LookupDeviceByToken(ctx, claimed.Token)
	require.ErrorIs(t, err, ErrDeviceNotFound)

	_, err = archiveStore.CreateCode(ctx, "prod", nil, time.Minute)
	require.ErrorIs(t, err, ErrReadOnly)

	_, err = archiveStore.ClaimCode(ctx, created.Code, "Phone")
	require.ErrorIs(t, err, ErrReadOnly)

	require.ErrorIs(t, archiveStore.RevokeDevice(ctx, claimed.Device.ID), ErrReadOnly)
	require.ErrorIs(t, archiveStore.TouchDevice(ctx, claimed.Device.ID), ErrReadOnly)
	require.ErrorIs(t, archiveStore.SetDevicePushToken(ctx, claimed.Device.ID, "tok", model.PushEnvironmentProduction, model.PushPlatformIOS), ErrReadOnly)
	require.ErrorIs(t, archiveStore.ClearDevicePushToken(ctx, claimed.Device.ID), ErrReadOnly)
	require.ErrorIs(t, archiveStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "tok", model.PushEnvironmentProduction, model.PushPlatformIOS), ErrReadOnly)

	archiveTargets, err := archiveStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Empty(t, archiveTargets)

	_, err = archiveStore.PruneExpiredCodes(ctx)
	require.ErrorIs(t, err, ErrReadOnly)
}

func TestEnrollStoreDevicePushLifecycleAndRevocation(t *testing.T) {
	store := openTestStore(t, nil)
	clock := newTestClock(time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC))
	store.nowFunc = clock.Now
	ctx := context.Background()

	var enrollStore model.EnrollStore = store

	initialTargets, err := enrollStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.NotNil(t, initialTargets)
	assert.Empty(t, initialTargets)

	firstCode, err := enrollStore.CreateCode(ctx, "oncall", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	firstDevice, err := enrollStore.ClaimCode(ctx, firstCode.Code, "Primary Phone")
	require.NoError(t, err)

	clock.Advance(5 * time.Second)
	secondCode, err := enrollStore.CreateCode(ctx, "backup", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	secondDevice, err := enrollStore.ClaimCode(ctx, secondCode.Code, "Backup iPad")
	require.NoError(t, err)

	clock.Advance(5 * time.Second)
	thirdCode, err := enrollStore.CreateCode(ctx, "no-push", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	thirdDevice, err := enrollStore.ClaimCode(ctx, thirdCode.Code, "Unregistered Phone")
	require.NoError(t, err)

	// Register push tokens in both environments and platforms.
	require.NoError(t, enrollStore.SetDevicePushToken(ctx, firstDevice.Device.ID, "apns-first-sandbox", model.PushEnvironmentSandbox, model.PushPlatformIOS))
	require.NoError(t, enrollStore.SetDevicePushToken(ctx, secondDevice.Device.ID, "apns-second-prod", model.PushEnvironmentProduction, model.PushPlatformMacOS))

	// Idempotent re-registration with identical token, environment, and platform succeeds.
	require.NoError(t, enrollStore.SetDevicePushToken(ctx, firstDevice.Device.ID, "apns-first-sandbox", model.PushEnvironmentSandbox, model.PushPlatformIOS))

	// Updating replaces token, environment, and platform.
	require.NoError(t, enrollStore.SetDevicePushToken(ctx, firstDevice.Device.ID, "apns-first-prod", model.PushEnvironmentProduction, model.PushPlatformIOS))

	targets, err := enrollStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []model.PushTarget{
		{
			DeviceID:        secondDevice.Device.ID,
			PushToken:       "apns-second-prod",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformMacOS,
		},
		{
			DeviceID:        firstDevice.Device.ID,
			PushToken:       "apns-first-prod",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformIOS,
		},
	}, targets)

	// LookupDeviceByToken reflects the updated push fields and excludes the unregistered device from push targets.
	lookedUpFirst, err := enrollStore.LookupDeviceByToken(ctx, firstDevice.Token)
	require.NoError(t, err)
	assert.Equal(t, "apns-first-prod", lookedUpFirst.PushToken)
	assert.Equal(t, model.PushEnvironmentProduction, lookedUpFirst.PushEnvironment)
	assert.Equal(t, model.PushPlatformIOS, lookedUpFirst.PushPlatform)

	lookedUpThird, err := enrollStore.LookupDeviceByToken(ctx, thirdDevice.Token)
	require.NoError(t, err)
	assert.Empty(t, lookedUpThird.PushToken)
	assert.Empty(t, lookedUpThird.PushEnvironment)
	assert.Empty(t, lookedUpThird.PushPlatform)

	// Revoking a device MUST immediately exclude its push token from ListActivePushTargets
	// and forbid subsequent SetDevicePushToken updates.
	require.NoError(t, enrollStore.RevokeDevice(ctx, secondDevice.Device.ID))
	targets, err = enrollStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []model.PushTarget{
		{
			DeviceID:        firstDevice.Device.ID,
			PushToken:       "apns-first-prod",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformIOS,
		},
	}, targets)

	err = enrollStore.SetDevicePushToken(ctx, secondDevice.Device.ID, "apns-revoked-attempt", model.PushEnvironmentSandbox, model.PushPlatformMacOS)
	require.ErrorIs(t, err, ErrDeviceNotFound)

	// ClearDevicePushToken works on revoked devices (for APNs unregistered feedback cleanup) and is idempotent.
	require.NoError(t, enrollStore.ClearDevicePushToken(ctx, secondDevice.Device.ID))
	require.NoError(t, enrollStore.ClearDevicePushToken(ctx, secondDevice.Device.ID))

	// ClearDevicePushToken on an active device sets all three push columns to SQL NULL and is idempotent.
	require.NoError(t, enrollStore.ClearDevicePushToken(ctx, firstDevice.Device.ID))
	require.NoError(t, enrollStore.ClearDevicePushToken(ctx, firstDevice.Device.ID))

	var storedToken, storedEnvironment, storedPlatform sql.NullString
	require.NoError(t, store.metaReadDB.QueryRowContext(ctx, `
		SELECT push_token, push_environment, push_platform
		FROM devices
		WHERE id = ?
	`, firstDevice.Device.ID).Scan(&storedToken, &storedEnvironment, &storedPlatform))
	assert.False(t, storedToken.Valid)
	assert.False(t, storedEnvironment.Valid)
	assert.False(t, storedPlatform.Valid)

	targets, err = enrollStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Empty(t, targets)

	// Fail-closed input validation.
	require.ErrorIs(t, enrollStore.SetDevicePushToken(ctx, "", "apns-tok", model.PushEnvironmentSandbox, model.PushPlatformIOS), ErrDeviceNotFound)
	require.ErrorIs(t, enrollStore.SetDevicePushToken(ctx, "dev_does_not_exist", "apns-tok", model.PushEnvironmentSandbox, model.PushPlatformIOS), ErrDeviceNotFound)
	require.ErrorIs(t, enrollStore.ClearDevicePushToken(ctx, ""), ErrDeviceNotFound)
	require.ErrorIs(t, enrollStore.ClearDevicePushToken(ctx, "dev_does_not_exist"), ErrDeviceNotFound)

	for _, invalidToken := range []string{
		"",
		"   ",
		" leading",
		"trailing ",
		"middle space",
		"line\nbreak",
		strings.Repeat("a", model.MaxPushTokenLength+1),
	} {
		err = enrollStore.SetDevicePushToken(ctx, firstDevice.Device.ID, invalidToken, model.PushEnvironmentSandbox, model.PushPlatformIOS)
		require.ErrorIs(t, err, ErrInvalidPushToken, "token=%q", invalidToken)
	}

	for _, invalidEnvironment := range []string{"", " ", "dev", "staging", "SANDBOX", "PRODUCTION", " sandbox "} {
		err = enrollStore.SetDevicePushToken(ctx, firstDevice.Device.ID, "valid-apns-token", invalidEnvironment, model.PushPlatformIOS)
		require.ErrorIs(t, err, ErrInvalidPushEnvironment, "environment=%q", invalidEnvironment)
	}

	for _, invalidPlatform := range []string{"", " ", "android", "watchos", "tvos", "IOS", "MACOS", " ios "} {
		err = enrollStore.SetDevicePushToken(ctx, firstDevice.Device.ID, "valid-apns-token", model.PushEnvironmentProduction, invalidPlatform)
		require.ErrorIs(t, err, ErrInvalidPushPlatform, "platform=%q", invalidPlatform)
	}

	// Legacy or malformed database rows with empty token or invalid environment are excluded from push targets.
	_, err = store.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET push_token = '', push_environment = 'production'
		WHERE id = ?
	`, firstDevice.Device.ID)
	require.NoError(t, err)
	_, err = store.metaWriteDB.ExecContext(ctx, `
		UPDATE devices
		SET push_token = 'legacy-token', push_environment = 'invalid-env'
		WHERE id = ?
	`, thirdDevice.Device.ID)
	require.NoError(t, err)

	targets, err = enrollStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Empty(t, targets)
}

func TestEnrollStoreClearDevicePushTokenIfMatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, nil)
	var enrollStore model.EnrollStore = store

	code, err := enrollStore.CreateCode(ctx, "phone", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	claimed, err := enrollStore.ClaimCode(ctx, code.Code, "On-Call iPhone")
	require.NoError(t, err)

	siblingCode, err := enrollStore.CreateCode(ctx, "mac", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	sibling, err := enrollStore.ClaimCode(ctx, siblingCode.Code, "On-Call Mac")
	require.NoError(t, err)

	require.NoError(t, enrollStore.SetDevicePushToken(ctx, claimed.Device.ID, "token-v1", model.PushEnvironmentProduction, model.PushPlatformIOS))
	require.NoError(t, enrollStore.SetDevicePushToken(ctx, sibling.Device.ID, "token-v1", model.PushEnvironmentProduction, model.PushPlatformMacOS))

	// Mismatched token leaves token-v1 intact and returns nil.
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-stale", model.PushEnvironmentProduction, model.PushPlatformIOS))
	// Mismatched environment leaves token-v1 intact and returns nil.
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v1", model.PushEnvironmentSandbox, model.PushPlatformIOS))
	// Mismatched platform leaves token-v1 intact and returns nil.
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v1", model.PushEnvironmentProduction, model.PushPlatformMacOS))
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v1", model.PushEnvironmentProduction, ""))

	targets, err := enrollStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, []model.PushTarget{
		{
			DeviceID:        claimed.Device.ID,
			PushToken:       "token-v1",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformIOS,
		},
		{
			DeviceID:        sibling.Device.ID,
			PushToken:       "token-v1",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformMacOS,
		},
	}, targets)

	// Empty or unknown device ID / invalid inputs are harmless no-ops.
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, "", "token-v1", model.PushEnvironmentProduction, model.PushPlatformIOS))
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, "dev_missing", "token-v1", model.PushEnvironmentProduction, model.PushPlatformIOS))
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "", model.PushEnvironmentProduction, model.PushPlatformIOS))
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v1", "invalid", model.PushPlatformIOS))
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v1", model.PushEnvironmentProduction, "android"))

	// Rotate to token-v2, then attempt stale clear for token-v1: token-v2 must survive.
	require.NoError(t, enrollStore.SetDevicePushToken(ctx, claimed.Device.ID, "token-v2", model.PushEnvironmentSandbox, model.PushPlatformIOS))
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v1", model.PushEnvironmentProduction, model.PushPlatformIOS))

	lookedUp, err := enrollStore.LookupDeviceByToken(ctx, claimed.Token)
	require.NoError(t, err)
	assert.Equal(t, "token-v2", lookedUp.PushToken)
	assert.Equal(t, model.PushEnvironmentSandbox, lookedUp.PushEnvironment)
	assert.Equal(t, model.PushPlatformIOS, lookedUp.PushPlatform)

	// Matching (deviceID, token-v2, sandbox, ios) clears only that device's columns atomically and leaves sibling intact.
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v2", model.PushEnvironmentSandbox, model.PushPlatformIOS))
	require.NoError(t, enrollStore.ClearDevicePushTokenIfMatch(ctx, claimed.Device.ID, "token-v2", model.PushEnvironmentSandbox, model.PushPlatformIOS))

	lookedUp, err = enrollStore.LookupDeviceByToken(ctx, claimed.Token)
	require.NoError(t, err)
	assert.Empty(t, lookedUp.PushToken)
	assert.Empty(t, lookedUp.PushEnvironment)
	assert.Empty(t, lookedUp.PushPlatform)

	// Sibling Mac device MUST remain untouched.
	targets, err = enrollStore.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []model.PushTarget{{
		DeviceID:        sibling.Device.ID,
		PushToken:       "token-v1",
		PushEnvironment: model.PushEnvironmentProduction,
		PushPlatform:    model.PushPlatformMacOS,
	}}, targets)
}

func TestEnrollStorePreUpgradeDevicesTableMigrationAndReplay(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	metaPath := filepath.Join(dataDir, "meta.db")

	// Seed a pre-upgrade meta.db whose devices table predates the push_platform column.
	legacyDB, err := openWriterDB(metaPath)
	require.NoError(t, err)

	_, err = legacyDB.Exec(`
CREATE TABLE devices (
    id               TEXT PRIMARY KEY,
    display_name     TEXT NOT NULL,
    token_hash       TEXT NOT NULL UNIQUE,
    grants           TEXT NOT NULL DEFAULT '[]',
    created_at       INTEGER NOT NULL,
    last_seen_at     INTEGER,
    revoked_at       INTEGER,
    push_token       TEXT,
    push_environment TEXT
);`)
	require.NoError(t, err)

	legacyToken := "obs_dev_pre_upgrade_token_1234567890"
	legacyHash := hashEnrollSecret(legacyToken)
	_, err = legacyDB.Exec(`
		INSERT INTO devices (id, display_name, token_hash, grants, created_at, push_token, push_environment)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, "dev_legacy_ios", "Legacy iPhone", legacyHash, `["query","alert-push"]`, time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC).UnixNano(), "legacy-ios-push-token", model.PushEnvironmentProduction)
	require.NoError(t, err)

	// Confirm pre-upgrade devices table has no push_platform column.
	preCols, err := deviceTableColumns(legacyDB)
	require.NoError(t, err)
	assert.False(t, preCols["push_platform"])
	require.NoError(t, legacyDB.Close())

	// Opening storage.Store must additively migrate devices in one transaction while preserving existing rows.
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)

	ctx := context.Background()
	postCols, err := deviceTableColumns(store.metaWriteDB)
	require.NoError(t, err)
	assert.True(t, postCols["push_platform"])

	// Replaying ensureDevicePushColumns directly is a clean idempotent no-op.
	migratedAgain, err := ensureDevicePushColumns(store.metaWriteDB)
	require.NoError(t, err)
	assert.False(t, migratedAgain)

	// Pre-upgrade device row survived intact with empty PushPlatform (NULL in SQLite).
	legacyDevice, err := store.LookupDeviceByToken(ctx, legacyToken)
	require.NoError(t, err)
	assert.Equal(t, "dev_legacy_ios", legacyDevice.ID)
	assert.Equal(t, "legacy-ios-push-token", legacyDevice.PushToken)
	assert.Equal(t, model.PushEnvironmentProduction, legacyDevice.PushEnvironment)
	assert.Empty(t, legacyDevice.PushPlatform)

	targets, err := store.ListActivePushTargets(ctx)
	require.NoError(t, err)
	require.Equal(t, []model.PushTarget{{
		DeviceID:        "dev_legacy_ios",
		PushToken:       "legacy-ios-push-token",
		PushEnvironment: model.PushEnvironmentProduction,
		PushPlatform:    "",
	}}, targets)

	// Enroll a new macOS device alongside the migrated legacy iOS device.
	macCode, err := store.CreateCode(ctx, "mac", model.DefaultDeviceGrants(), 5*time.Minute)
	require.NoError(t, err)
	macClaimed, err := store.ClaimCode(ctx, macCode.Code, "Studio Mac")
	require.NoError(t, err)
	require.NoError(t, store.SetDevicePushToken(ctx, macClaimed.Device.ID, "mac-push-token", model.PushEnvironmentProduction, model.PushPlatformMacOS))

	// ClearDevicePushTokenIfMatch with empty platform clears a legacy NULL push_platform row only when matched,
	// without disturbing the sibling Mac row.
	require.NoError(t, store.ClearDevicePushTokenIfMatch(ctx, "dev_legacy_ios", "legacy-ios-push-token", model.PushEnvironmentProduction, model.PushPlatformIOS))
	stillLegacy, err := store.LookupDeviceByToken(ctx, legacyToken)
	require.NoError(t, err)
	assert.Equal(t, "legacy-ios-push-token", stillLegacy.PushToken, "mismatched non-empty platform must not clear legacy NULL platform row")

	require.NoError(t, store.Close())

	// Reopening storage.Open converges cleanly and preserves both rows.
	reopened, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)
	defer func() { require.NoError(t, reopened.Close()) }()

	reopenedTargets, err := reopened.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []model.PushTarget{
		{
			DeviceID:        "dev_legacy_ios",
			PushToken:       "legacy-ios-push-token",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    "",
		},
		{
			DeviceID:        macClaimed.Device.ID,
			PushToken:       "mac-push-token",
			PushEnvironment: model.PushEnvironmentProduction,
			PushPlatform:    model.PushPlatformMacOS,
		},
	}, reopenedTargets)

	// Clearing the legacy row with platform="" succeeds and leaves the Mac row untouched.
	require.NoError(t, reopened.ClearDevicePushTokenIfMatch(ctx, "dev_legacy_ios", "legacy-ios-push-token", model.PushEnvironmentProduction, ""))
	afterClearTargets, err := reopened.ListActivePushTargets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []model.PushTarget{{
		DeviceID:        macClaimed.Device.ID,
		PushToken:       "mac-push-token",
		PushEnvironment: model.PushEnvironmentProduction,
		PushPlatform:    model.PushPlatformMacOS,
	}}, afterClearTargets)
}
