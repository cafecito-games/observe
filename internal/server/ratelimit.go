// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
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
