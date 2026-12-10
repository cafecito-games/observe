// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const (
	defaultDeviceAuthCacheTTL   = 30 * time.Second
	defaultDeviceTouchInterval  = time.Minute
	maxCachedDeviceEntriesLimit = 1024
)

type deviceContextKey struct{}

type deviceAuthStore interface {
	LookupDeviceByToken(ctx context.Context, token string) (model.Device, error)
	TouchDevice(ctx context.Context, deviceID string) error
}

type cachedDeviceEntry struct {
	tokenDigest [sha256.Size]byte
	device      model.Device
	expiresAt   time.Time
}

type deviceAuthCache struct {
	store         deviceAuthStore
	ttl           time.Duration
	touchInterval time.Duration
	clock         func() time.Time

	mu          sync.Mutex
	generation  uint64
	byDigest    map[[sha256.Size]byte]cachedDeviceEntry
	byDeviceID  map[string][sha256.Size]byte
	lastTouched map[string]time.Time
}

func newDeviceAuthCache(
	store deviceAuthStore,
	ttl time.Duration,
	touchInterval time.Duration,
	clock func() time.Time,
) *deviceAuthCache {
	if ttl <= 0 {
		ttl = defaultDeviceAuthCacheTTL
	}
	if touchInterval <= 0 {
		touchInterval = defaultDeviceTouchInterval
	}
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	return &deviceAuthCache{
		store:         store,
		ttl:           ttl,
		touchInterval: touchInterval,
		clock:         clock,
		byDigest:      make(map[[sha256.Size]byte]cachedDeviceEntry),
		byDeviceID:    make(map[string][sha256.Size]byte),
		lastTouched:   make(map[string]time.Time),
	}
}

func (c *deviceAuthCache) lookup(ctx context.Context, token string) (model.Device, error) {
	if c == nil || c.store == nil {
		return model.Device{}, storage.ErrDeviceNotFound
	}
	if token == "" || strings.TrimSpace(token) == "" || strings.TrimSpace(token) != token {
		return model.Device{}, storage.ErrDeviceNotFound
	}

	digest := sha256.Sum256([]byte(token))

	c.mu.Lock()
	now := c.clock()
	ttl := c.ttl
	if entry, ok := c.byDigest[digest]; ok {
		if !now.Before(entry.expiresAt) {
			c.deleteDigestLocked(digest, entry.device.ID)
		} else if subtle.ConstantTimeCompare(entry.tokenDigest[:], digest[:]) == 1 {
			device := cloneDevice(entry.device)
			c.mu.Unlock()
			return device, nil
		}
	}
	lookupGeneration := c.generation
	c.mu.Unlock()

	device, err := c.store.LookupDeviceByToken(ctx, token)
	if err != nil {
		return model.Device{}, err
	}

	cloned := cloneDevice(device)
	c.mu.Lock()
	if c.generation == lookupGeneration && ttl > 0 {
		insertTime := c.clock()
		if len(c.byDigest) >= maxCachedDeviceEntriesLimit {
			c.pruneExpiredLocked(insertTime)
		}
		if previousDigest, existed := c.byDeviceID[cloned.ID]; existed && previousDigest != digest {
			delete(c.byDigest, previousDigest)
		}
		c.byDigest[digest] = cachedDeviceEntry{
			tokenDigest: digest,
			device:      cloneDevice(cloned),
			expiresAt:   insertTime.Add(ttl),
		}
		c.byDeviceID[cloned.ID] = digest
	}
	c.mu.Unlock()

	return cloned, nil
}

func (c *deviceAuthCache) touchIfNeeded(ctx context.Context, deviceID string) error {
	if c == nil || c.store == nil {
		return nil
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" {
		return nil
	}

	c.mu.Lock()
	now := c.clock()
	previousTouchAt, hadPreviousTouch := c.lastTouched[trimmedID]
	if hadPreviousTouch && now.Sub(previousTouchAt) < c.touchInterval {
		c.mu.Unlock()
		return nil
	}
	c.lastTouched[trimmedID] = now
	c.mu.Unlock()

	if err := c.store.TouchDevice(ctx, trimmedID); err != nil {
		c.mu.Lock()
		if recorded, ok := c.lastTouched[trimmedID]; ok && recorded.Equal(now) {
			if hadPreviousTouch {
				c.lastTouched[trimmedID] = previousTouchAt
			} else {
				delete(c.lastTouched, trimmedID)
			}
		}
		c.mu.Unlock()
		return err
	}
	return nil
}

func (c *deviceAuthCache) invalidate(deviceID string) {
	if c == nil {
		return
	}
	trimmedID := strings.TrimSpace(deviceID)
	if trimmedID == "" {
		return
	}

	c.mu.Lock()
	c.generation++
	if digest, ok := c.byDeviceID[trimmedID]; ok {
		delete(c.byDigest, digest)
		delete(c.byDeviceID, trimmedID)
	}
	delete(c.lastTouched, trimmedID)
	c.mu.Unlock()
}

func (c *deviceAuthCache) deleteDigestLocked(digest [sha256.Size]byte, deviceID string) {
	delete(c.byDigest, digest)
	if mappedDigest, ok := c.byDeviceID[deviceID]; ok && mappedDigest == digest {
		delete(c.byDeviceID, deviceID)
	}
}

func (c *deviceAuthCache) pruneExpiredLocked(now time.Time) {
	for digest, entry := range c.byDigest {
		if !now.Before(entry.expiresAt) {
			c.deleteDigestLocked(digest, entry.device.ID)
		}
	}
	for deviceID, touchedAt := range c.lastTouched {
		if now.Sub(touchedAt) >= c.touchInterval {
			delete(c.lastTouched, deviceID)
		}
	}
}

func cloneDevice(device model.Device) model.Device {
	cloned := device
	cloned.Grants = slices.Clone(device.Grants)
	if device.LastSeenAt != nil {
		lastSeen := *device.LastSeenAt
		cloned.LastSeenAt = &lastSeen
	}
	if device.RevokedAt != nil {
		revokedAt := *device.RevokedAt
		cloned.RevokedAt = &revokedAt
	}
	return cloned
}

func deviceHasGrant(device model.Device, requiredGrant string) bool {
	if requiredGrant == "" {
		return false
	}
	return slices.Contains(device.Grants, requiredGrant)
}

func contextWithDevice(ctx context.Context, device *model.Device) context.Context {
	if device == nil {
		return ctx
	}
	return context.WithValue(ctx, deviceContextKey{}, device)
}

func deviceFromContext(ctx context.Context) *model.Device {
	if ctx == nil {
		return nil
	}
	device, _ := ctx.Value(deviceContextKey{}).(*model.Device)
	return device
}

func (s *Server) invalidateDeviceAuthCache(deviceID string) {
	if s.deviceAuth != nil {
		s.deviceAuth.invalidate(deviceID)
	}
}

func (s *Server) queryOrDeviceAuthMiddleware(requiredGrant string, next http.Handler) http.Handler {
	if s.trimmedQueryToken() == "" && s.isQueryAuthNone() {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveHTTPAuth(w, r, next, func(ctx context.Context, authHeader string) authOutcome {
			return s.authorizeQueryOrDevice(ctx, authHeader, requiredGrant)
		})
	})
}

func (s *Server) authorizeQueryOrDevice(ctx context.Context, authHeader, requiredGrant string) authOutcome {
	expectedToken := s.trimmedQueryToken()
	if expectedToken == "" && s.isQueryAuthNone() {
		return authOutcome{}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	if expectedToken != "" && constantTimeTokenMatch(token, []byte(expectedToken)) {
		return authOutcome{}
	}

	return s.authorizeDeviceToken(ctx, token, requiredGrant)
}

func (s *Server) authorizeQueryAdminOrDevice(
	ctx context.Context,
	authHeader string,
	requiredGrant string,
) authOutcome {
	if s.trimmedQueryToken() == "" && s.isQueryAuthNone() {
		return authOutcome{}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	queryToken := s.trimmedQueryToken()
	if queryToken != "" && constantTimeTokenMatch(token, []byte(queryToken)) {
		return authOutcome{}
	}
	adminToken := s.trimmedAdminToken()
	if adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken)) {
		return authOutcome{}
	}
	return s.authorizeDeviceToken(ctx, token, requiredGrant)
}

func (s *Server) authorizeAdminOrDevice(
	ctx context.Context,
	authHeader string,
	requiredGrant string,
) authOutcome {
	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	adminToken := s.trimmedAdminToken()
	if adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken)) {
		return authOutcome{}
	}

	deviceOutcome := s.authorizeDeviceToken(ctx, token, requiredGrant)
	if deviceOutcome.status == 0 || deviceOutcome.status == http.StatusForbidden || deviceOutcome.status >= 500 {
		return deviceOutcome
	}
	if adminToken == "" {
		return authOutcome{
			status:  http.StatusNotImplemented,
			message: "write path is disabled: configure server.admin_token or server.admin_token_env",
		}
	}
	return authOutcome{
		status:  http.StatusForbidden,
		message: "forbidden: admin token or alert-rules device grant required",
	}
}

func (s *Server) authorizeDeviceOnly(ctx context.Context, authHeader, requiredGrant string) authOutcome {
	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	return s.authorizeDeviceToken(ctx, token, requiredGrant)
}

func (s *Server) authorizeDeviceToken(ctx context.Context, token, requiredGrant string) authOutcome {
	if s == nil || s.deviceAuth == nil {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	device, err := s.deviceAuth.lookup(ctx, token)
	if err != nil {
		if errors.Is(err, storage.ErrDeviceNotFound) {
			return authOutcome{
				status:          http.StatusUnauthorized,
				message:         "unauthorized",
				bearerChallenge: true,
			}
		}
		if s.logger != nil {
			s.logger.Error("device token lookup failed", "error", err)
		}
		return authOutcome{
			status:  http.StatusInternalServerError,
			message: "failed to verify device credentials",
		}
	}

	if !deviceHasGrant(device, requiredGrant) {
		return authOutcome{
			status:  http.StatusForbidden,
			message: "forbidden: missing required device grant",
		}
	}

	if touchErr := s.deviceAuth.touchIfNeeded(ctx, device.ID); touchErr != nil {
		if errors.Is(touchErr, storage.ErrDeviceNotFound) {
			s.deviceAuth.invalidate(device.ID)
			return authOutcome{
				status:          http.StatusUnauthorized,
				message:         "unauthorized",
				bearerChallenge: true,
			}
		}
		if !errors.Is(touchErr, context.Canceled) && s.logger != nil {
			s.logger.Warn("failed to update device last_seen_at", "device_id", device.ID, "error", touchErr)
		}
	}

	return authOutcome{
		updatedContext: contextWithDevice(ctx, &device),
	}
}
