// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"log/slog"
	"time"
)

// startupPhaseLogger logs each pre-bind startup phase on entry and on exit, so
// the last line printed always names the work currently in progress. Without
// it, a slow phase is indistinguishable from a hung process.
type startupPhaseLogger struct {
	logger    *slog.Logger
	startedAt time.Time
	phase     string
	phaseAt   time.Time
}

func newStartupPhaseLogger(logger *slog.Logger) *startupPhaseLogger {
	return &startupPhaseLogger{logger: logger, startedAt: time.Now()}
}

// begin records entry into a phase and logs it before any of its work runs.
func (p *startupPhaseLogger) begin(phase string, attrs ...any) {
	p.phase = phase
	p.phaseAt = time.Now()
	if p.logger == nil {
		return
	}
	p.logger.Info("startup phase started", append([]any{"phase", phase}, attrs...)...)
}

// end records a phase completing, reporting how long it took.
func (p *startupPhaseLogger) end(attrs ...any) {
	if p.logger == nil {
		return
	}
	p.logger.Info("startup phase finished",
		append([]any{"phase", p.phase, "duration", time.Since(p.phaseAt).String()}, attrs...)...,
	)
}

// fail records a phase aborting startup. The error is also returned to the
// caller, but logging it here keeps the failing phase named in the log.
func (p *startupPhaseLogger) fail(err error) {
	if p.logger == nil {
		return
	}
	p.logger.Error("startup phase failed",
		"phase", p.phase,
		"duration", time.Since(p.phaseAt).String(),
		"error", err,
	)
}

// total reports how long startup has taken across all phases so far.
func (p *startupPhaseLogger) total() time.Duration {
	return time.Since(p.startedAt)
}
