// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"math"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultClaimRatePerSec = 10.0 / 60.0 // 10 requests per minute sustained per IP
	defaultClaimBurst      = 10.0
	defaultMaxTrackedIPs   = 10000
	defaultIPIdleExpiry    = 15 * time.Minute

	// ingestBurstSeconds sets the burst capacity of the per-second ingest
	// buckets to this many seconds of sustained rate. A batch costing more than
	// a bucket's capacity is now rejected outright instead of being admitted
	// against an empty bucket, so the capacity has to be large enough to hold a
	// realistic SDK batch.
	ingestBurstSeconds = 10.0
)

type tokenBucket struct {
	ratePerSec float64
	capacity   float64
	tokens     float64
	lastRefill time.Time
}

func newTokenBucket(ratePerSec float64, capacity float64, now time.Time) *tokenBucket {
	return &tokenBucket{
		ratePerSec: ratePerSec,
		capacity:   capacity,
		tokens:     capacity,
		lastRefill: now,
	}
}

func (b *tokenBucket) refill(now time.Time) {
	if now.After(b.lastRefill) {
		elapsed := now.Sub(b.lastRefill).Seconds()
		b.tokens = math.Min(b.capacity, b.tokens+elapsed*b.ratePerSec)
		b.lastRefill = now
	}
}

// check reports whether cost tokens can be accepted now, returning the minimum
// retry-after duration in seconds if rejected and whether the cost is larger
// than the bucket could ever hold.
//
// A cost above the bucket capacity is rejected rather than clamped: clamping
// admitted an arbitrarily large batch whenever the bucket happened to be full,
// which let a single request bypass the configured budget entirely.
func (b *tokenBucket) check(cost int64, now time.Time) (allowed bool, retryAfterSeconds int, oversize bool) {
	if cost <= 0 {
		return true, 0, false
	}
	b.refill(now)

	needed := float64(cost)
	if needed > b.capacity {
		return false, max(int(math.Ceil(b.capacity/b.ratePerSec)), 1), true
	}
	if b.tokens >= needed {
		return true, 0, false
	}

	deficit := needed - b.tokens
	return false, max(int(math.Ceil(deficit/b.ratePerSec)), 1), false
}

func (b *tokenBucket) consume(cost int64) {
	if cost <= 0 {
		return
	}
	b.tokens -= float64(cost)
}

// newBurstBucket builds a per-second bucket whose burst capacity holds
// ingestBurstSeconds of sustained rate, so a normal SDK batch fits while the
// sustained budget is still enforced.
func newBurstBucket(ratePerSec float64, now time.Time) *tokenBucket {
	return newTokenBucket(ratePerSec, ratePerSec*ingestBurstSeconds, now)
}

type projectLimiter struct {
	mu      sync.Mutex
	metrics *tokenBucket
	logs    *tokenBucket
	events  *tokenBucket
	bytes   *tokenBucket
	items   *tokenBucket
}

type rateLimitDecision struct {
	allowed       bool
	retryAfter    int
	batchOversize bool
	categories    []string
}

func (d rateLimitDecision) sentryHeader() string {
	retry := max(d.retryAfter, 1)
	return fmt.Sprintf("%d:%s:project", retry, strings.Join(d.categories, ";"))
}

type rateLimiter struct {
	clock    func() time.Time
	projects map[string]*projectLimiter
}

func newRateLimiter(projects []config.ProjectConfig, clock func() time.Time) *rateLimiter {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	now := clock()
	byProject := make(map[string]*projectLimiter, len(projects))
	for _, project := range projects {
		limits := project.RateLimits
		if !limits.Configured() {
			continue
		}
		entry := &projectLimiter{}
		if limits.MetricsPerSec > 0 {
			entry.metrics = newBurstBucket(float64(limits.MetricsPerSec), now)
		}
		if limits.LogsPerSec > 0 {
			entry.logs = newBurstBucket(float64(limits.LogsPerSec), now)
		}
		if limits.EventsPerMin > 0 {
			capacity := float64(limits.EventsPerMin)
			entry.events = newTokenBucket(capacity/60.0, capacity, now)
		}
		if limits.BytesPerSec > 0 {
			entry.bytes = newBurstBucket(float64(limits.BytesPerSec), now)
		}
		if limits.ItemsPerSec > 0 {
			entry.items = newBurstBucket(float64(limits.ItemsPerSec), now)
		}
		byProject[project.ID] = entry
	}
	return &rateLimiter{
		clock:    clock,
		projects: byProject,
	}
}

// allow meters a decoded envelope against the project's configured budgets.
// envelopeBytes is the envelope's wire size, which is metered so that
// attachments, feedback, transactions, sessions, and client reports all consume
// a budget even though they have no dedicated per-category bucket.
func (r *rateLimiter) allow(projectID string, env *model.DecodedEnvelope, envelopeBytes int64) rateLimitDecision {
	if r == nil || env == nil {
		return rateLimitDecision{allowed: true}
	}
	entry, ok := r.projects[projectID]
	if !ok {
		return rateLimitDecision{allowed: true}
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()

	now := r.clock()
	charges := []struct {
		bucket   *tokenBucket
		cost     int64
		category string
	}{
		{entry.metrics, int64(len(env.Metrics)), "metric_bucket"},
		{entry.logs, int64(len(env.Logs)), "log_item"},
		{entry.events, int64(len(env.Events)), "error"},
		{entry.bytes, envelopeBytes, "attachment"},
		{entry.items, totalDecodedRecords(env), "transaction"},
	}

	var (
		rejected   bool
		oversize   bool
		maxRetry   int
		categories []string
	)
	for _, charge := range charges {
		if charge.bucket == nil || charge.cost <= 0 {
			continue
		}
		allowed, retry, batchOversize := charge.bucket.check(charge.cost, now)
		if allowed {
			continue
		}
		rejected = true
		oversize = oversize || batchOversize
		maxRetry = max(maxRetry, retry)
		categories = append(categories, charge.category)
	}

	if rejected {
		return rateLimitDecision{
			allowed:       false,
			retryAfter:    maxRetry,
			batchOversize: oversize,
			categories:    categories,
		}
	}

	for _, charge := range charges {
		if charge.bucket != nil {
			charge.bucket.consume(charge.cost)
		}
	}
	return rateLimitDecision{allowed: true}
}

// totalDecodedRecords counts every record a decoded envelope produced, across
// all item categories.
func totalDecodedRecords(env *model.DecodedEnvelope) int64 {
	return int64(len(env.Metrics) +
		len(env.Logs) +
		len(env.Events) +
		len(env.Attachments) +
		len(env.Feedback) +
		len(env.Transactions) +
		len(env.Sessions) +
		len(env.ClientReports))
}

type ipBucketEntry struct {
	bucket   *tokenBucket
	lastSeen time.Time
}

type ipRateLimiter struct {
	mu         sync.Mutex
	clock      func() time.Time
	ratePerSec float64
	capacity   float64
	maxEntries int
	idleExpiry time.Duration
	entries    map[string]*ipBucketEntry
}

func newIPRateLimiter(ratePerSec, capacity float64, maxEntries int, idleExpiry time.Duration, clock func() time.Time) *ipRateLimiter {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	if maxEntries <= 0 {
		maxEntries = defaultMaxTrackedIPs
	}
	if idleExpiry <= 0 {
		idleExpiry = defaultIPIdleExpiry
	}
	return &ipRateLimiter{
		clock:      clock,
		ratePerSec: ratePerSec,
		capacity:   capacity,
		maxEntries: maxEntries,
		idleExpiry: idleExpiry,
		entries:    make(map[string]*ipBucketEntry),
	}
}

func (r *ipRateLimiter) allow(clientIP string) (bool, int) {
	if r == nil {
		return false, 1
	}
	if r.ratePerSec <= 0 || r.capacity <= 0 {
		return false, 1
	}
	key := strings.TrimSpace(clientIP)
	if key == "" {
		key = "unknown"
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.clock()
	entry, exists := r.entries[key]
	if !exists {
		if len(r.entries) >= r.maxEntries {
			r.evictLocked(now)
		}
		entry = &ipBucketEntry{
			bucket:   newTokenBucket(r.ratePerSec, r.capacity, now),
			lastSeen: now,
		}
		r.entries[key] = entry
	}
	entry.lastSeen = now

	allowed, retryAfter, _ := entry.bucket.check(1, now)
	if !allowed {
		return false, max(retryAfter, 1)
	}
	entry.bucket.consume(1)
	return true, 0
}

func (r *ipRateLimiter) evictLocked(now time.Time) {
	for key, entry := range r.entries {
		if now.Sub(entry.lastSeen) >= r.idleExpiry {
			delete(r.entries, key)
		}
	}
	if len(r.entries) < r.maxEntries {
		return
	}
	var (
		oldestKey  string
		oldestSeen time.Time
		hasOldest  bool
	)
	for key, entry := range r.entries {
		if !hasOldest || entry.lastSeen.Before(oldestSeen) {
			oldestKey = key
			oldestSeen = entry.lastSeen
			hasOldest = true
		}
	}
	if hasOldest {
		delete(r.entries, oldestKey)
	}
}

func remoteIPFromAddr(remoteAddress string) string {
	raw := strings.TrimSpace(remoteAddress)
	if raw == "" {
		return "unknown"
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = strings.TrimSpace(strings.Trim(raw, "[]"))
	if parsed, err := netip.ParseAddr(raw); err == nil {
		return parsed.Unmap().String()
	}
	if raw == "" {
		return "unknown"
	}
	return raw
}
