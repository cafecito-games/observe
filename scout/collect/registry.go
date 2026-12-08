// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

var (
	// ErrUnknownCollector is returned when a registry build requests a
	// collector name that is not part of the known collector set.
	ErrUnknownCollector = errors.New("collect: unknown collector")

	// ErrDuplicateCollector is returned when a collector name is registered or
	// requested more than once.
	ErrDuplicateCollector = errors.New("collect: duplicate collector")
)

// canonicalCollectorNames is the single authoritative definition of supported
// built-in host metric collector names.
var canonicalCollectorNames = []string{
	"cpu",
	"memory",
	"load",
	"disk",
	"network",
	"host",
}

// ValidCollectorNames returns a fresh copy of the canonical set of supported
// host metric collector names.
func ValidCollectorNames() []string {
	return slices.Clone(canonicalCollectorNames)
}

// IsValidCollectorName reports whether name is in the canonical collector set.
func IsValidCollectorName(name string) bool {
	return slices.Contains(canonicalCollectorNames, strings.TrimSpace(name))
}

// Registry holds concrete Collector implementations indexed by name and builds
// ordered collector slices from configuration.
type Registry struct {
	mu         sync.RWMutex
	collectors map[string]Collector
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{
		collectors: make(map[string]Collector),
	}
}

// DefaultRegistry returns a Registry pre-populated with any built-in host
// collectors available in this release.
func DefaultRegistry() *Registry {
	registry := NewRegistry()
	for _, collector := range []Collector{
		NewCPUCollector(),
		NewMemoryCollector(),
		NewLoadCollector(),
		NewHostCollector(),
	} {
		_ = registry.Register(collector)
	}
	return registry
}

// Register adds a concrete Collector to the registry under its Name().
// Registering a nil collector, an empty name, or a duplicate name returns an
// error.
func (r *Registry) Register(collector Collector) error {
	if collector == nil {
		return errors.New("collect: collector must not be nil")
	}
	name := strings.TrimSpace(collector.Name())
	if name == "" {
		return errors.New("collect: collector name must not be empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.collectors[name]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateCollector, name)
	}
	r.collectors[name] = collector
	return nil
}

// Build resolves the requested collector names in order.
//
// Any name that is neither in ValidCollectorNames nor explicitly registered
// returns an ErrUnknownCollector-wrapping error. Duplicate names in the request
// return an ErrDuplicateCollector-wrapping error. A valid canonical name without
// a registered implementation yet is accepted and omitted from the returned
// slice.
func (r *Registry) Build(names []string) ([]Collector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	seen := make(map[string]struct{}, len(names))
	built := make([]Collector, 0, len(names))

	for _, rawName := range names {
		name := strings.TrimSpace(rawName)
		if name == "" {
			return nil, fmt.Errorf("%w: %q (valid: %s)", ErrUnknownCollector, rawName, strings.Join(canonicalCollectorNames, ", "))
		}
		if _, dup := seen[name]; dup {
			return nil, fmt.Errorf("%w: %q", ErrDuplicateCollector, name)
		}
		seen[name] = struct{}{}

		if collector, registered := r.collectors[name]; registered {
			built = append(built, collector)
			continue
		}
		if !slices.Contains(canonicalCollectorNames, name) {
			return nil, fmt.Errorf("%w: %q (valid: %s)", ErrUnknownCollector, rawName, strings.Join(canonicalCollectorNames, ", "))
		}
	}

	return built, nil
}
