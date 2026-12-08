// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
)

const (
	defaultClaimRatePerSec = 10.0 / 60.0 // 10 requests per minute sustained per IP
	defaultClaimBurst      = 10.0
	defaultMaxTrackedIPs   = 10000
	defaultIPIdleExpiry    = 15 * time.Minute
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

// check reports whether cost tokens can be accepted now and returns the minimum
// retry-after duration in seconds if rejected.
func (b *tokenBucket) check(cost int, now time.Time) (bool, int) {
	if cost <= 0 {
		return true, 0
	}
	b.refill(now)

	needed := float64(cost)
	required := needed
	if required > b.capacity {
		required = b.capacity
	}
	if b.tokens >= required {
		return true, 0
	}

	deficit := required - b.tokens
	waitSec := max(int(math.Ceil(deficit/b.ratePerSec)), 1)
	return false, waitSec
}

func (b *tokenBucket) consume(cost int) {
	if cost <= 0 {
		return
	}
	b.tokens -= float64(cost)
}

type projectLimiter struct {
	mu      sync.Mutex
	metrics *tokenBucket
	logs    *tokenBucket
	events  *tokenBucket
}

type rateLimitDecision struct {
	allowed    bool
	retryAfter int
	categories []string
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
		if limits.MetricsPerSec <= 0 && limits.LogsPerSec <= 0 && limits.EventsPerMin <= 0 {
			continue
		}
		entry := &projectLimiter{}
		if limits.MetricsPerSec > 0 {
			rate := float64(limits.MetricsPerSec)
			entry.metrics = newTokenBucket(rate, rate, now)
		}
		if limits.LogsPerSec > 0 {
			rate := float64(limits.LogsPerSec)
			entry.logs = newTokenBucket(rate, rate, now)
		}
		if limits.EventsPerMin > 0 {
			capacity := float64(limits.EventsPerMin)
			entry.events = newTokenBucket(capacity/60.0, capacity, now)
		}
		byProject[project.ID] = entry
	}
	return &rateLimiter{
		clock:    clock,
		projects: byProject,
	}
}

func (r *rateLimiter) allow(projectID string, env *model.DecodedEnvelope) rateLimitDecision {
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
	metricCount := len(env.Metrics)
	logCount := len(env.Logs)
	eventCount := len(env.Events)

	var (
		rejected   bool
		maxRetry   int
		categories []string
	)

	if entry.metrics != nil && metricCount > 0 {
		if ok, retry := entry.metrics.check(metricCount, now); !ok {
			rejected = true
			if retry > maxRetry {
				maxRetry = retry
			}
			categories = append(categories, "metric_bucket")
		}
	}
	if entry.logs != nil && logCount > 0 {
		if ok, retry := entry.logs.check(logCount, now); !ok {
			rejected = true
			if retry > maxRetry {
				maxRetry = retry
			}
			categories = append(categories, "log_item")
		}
	}
	if entry.events != nil && eventCount > 0 {
		if ok, retry := entry.events.check(eventCount, now); !ok {
			rejected = true
			if retry > maxRetry {
				maxRetry = retry
			}
			categories = append(categories, "error")
		}
	}

	if rejected {
		return rateLimitDecision{
			allowed:    false,
			retryAfter: maxRetry,
			categories: categories,
		}
	}

	if entry.metrics != nil {
		entry.metrics.consume(metricCount)
	}
	if entry.logs != nil {
		entry.logs.consume(logCount)
	}
	if entry.events != nil {
		entry.events.consume(eventCount)
	}
	return rateLimitDecision{allowed: true}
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

	allowed, retryAfter := entry.bucket.check(1, now)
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

func remoteIP(request *http.Request) string {
	if request == nil {
		return "unknown"
	}
	raw := strings.TrimSpace(request.RemoteAddr)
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
