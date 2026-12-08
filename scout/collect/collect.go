// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package collect defines the Collector and Sink interfaces along with
// pure-Go Linux host metric collectors (CPU, memory, load, disk, network,
// host, and always-on scout self-observability) and a panic-isolated runner.
package collect

import (
	"context"
	"errors"
	"strings"
)

// ErrReservedAttribute indicates a metric sample attempted to set a semantic
// attribute reserved for client-level configuration (service, server_id,
// environment, or release).
var ErrReservedAttribute = errors.New("collect: reserved semantic attribute")

// Collector gathers one family of host or service metrics and emits samples to
// a Sink. Implementations must not import sdk/go or perform network delivery
// directly.
type Collector interface {
	Name() string
	Collect(ctx context.Context, sink Sink) error
}

// Sink receives metric samples emitted by collectors.
//
// Sink methods return no error by design: metrics follow drop-newest semantics
// under backpressure, so collectors cannot act on delivery failures. Production
// sinks record queue-full drops and validation failures internally.
type Sink interface {
	Gauge(name string, value float64, unit string, attributes map[string]string)
	Counter(name string, delta int64, attributes map[string]string)
}

var reservedSemanticAttributes = []string{
	"service",
	"server_id",
	"environment",
	"release",
}

// ReservedSemanticAttributes returns the canonical list of attribute keys
// managed exclusively by Observe client configuration. Collectors must never
// set these keys per sample because per-record attributes override client
// configuration.
func ReservedSemanticAttributes() []string {
	out := make([]string, len(reservedSemanticAttributes))
	copy(out, reservedSemanticAttributes)
	return out
}

// IsReservedSemanticAttribute reports whether key names a semantic field
// reserved for Observe client configuration.
func IsReservedSemanticAttribute(key string) bool {
	switch strings.TrimSpace(key) {
	case "service", "server_id", "environment", "release":
		return true
	default:
		return false
	}
}
