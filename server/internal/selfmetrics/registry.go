// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package selfmetrics provides Observe's in-process self-telemetry registry,
// Prometheus text 0.0.4 renderer, and self-ingest ticker.
package selfmetrics

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Kind mirrors model.MetricType. Counters are registered as cumulative
// process-lifetime totals; conversion to the per-bucket deltas Observe
// stores is the reader's job, not the collector's.
type Kind int

const (
	// KindCounter represents a monotonically increasing process-lifetime total.
	KindCounter Kind = iota
	// KindGauge represents an instantaneous measurement that can go up or down.
	KindGauge
	// KindDistribution represents a latency or value distribution exposed as
	// a Prometheus histogram and stored as distribution samples.
	KindDistribution
)

// String returns the canonical metric type string matching model.MetricType.
func (k Kind) String() string {
	switch k {
	case KindCounter:
		return "counter"
	case KindGauge:
		return "gauge"
	case KindDistribution:
		return "distribution"
	default:
		return "unknown"
	}
}

// prometheusType returns the Prometheus text exposition 0.0.4 # TYPE token.
func (k Kind) prometheusType() string {
	switch k {
	case KindCounter:
		return "counter"
	case KindGauge:
		return "gauge"
	case KindDistribution:
		return "histogram"
	default:
		return "untyped"
	}
}

// allowedAttributeKeys is the closed set of server-controlled attribute keys
// permitted on self-telemetry samples. Any key outside this set is dropped at
// Collect time so unbounded client-controlled labels cannot leak into storage
// or Prometheus exposition.
var allowedAttributeKeys = map[string]struct{}{
	"category":     {},
	"endpoint":     {},
	"kind":         {},
	"metric":       {},
	"notifier":     {},
	"outcome":      {},
	"partition":    {},
	"project_id":   {},
	"reason":       {},
	"rule_type":    {},
	"status_class": {},
	"tier":         {},
}

// IsAllowedAttributeKey reports whether key is in the server-controlled
// self-telemetry attribute allowlist.
func IsAllowedAttributeKey(key string) bool {
	_, ok := allowedAttributeKeys[key]
	return ok
}

// Spec describes a registered self-telemetry metric family.
type Spec struct {
	Name              string
	Kind              Kind
	Unit              string
	Help              string
	AllowedAttributes []string
}

// Sample is a single collected measurement from a registered collector.
type Sample struct {
	Name       string // dotted canonical name, e.g. observe.ingest.envelopes_accepted
	Kind       Kind
	Unit       string
	Attributes map[string]string // bounded, server-controlled
	Value      float64
	Histogram  *Histogram // non-nil for KindDistribution snapshots
}

type registration struct {
	spec         Spec
	promName     string
	allowedAttrs map[string]struct{}
	read         func() []Sample
}

// Registry holds the server's own instrumentation. Collectors register a read
// function rather than pushing values, so both the Prometheus text exporter
// and the internal self-ingest ticker observe one source of truth at their own
// cadence.
type Registry struct {
	mu         sync.RWMutex
	entries    map[string]*registration
	byPromName map[string]string
}

// NewRegistry creates an empty self-telemetry Registry.
func NewRegistry() *Registry {
	return &Registry{
		entries:    make(map[string]*registration),
		byPromName: make(map[string]string),
	}
}

// Register registers a collector for name under the observe.* namespace.
// Register panics on invalid metric names, nil read functions, or Prometheus
// sanitized-name collisions with a different canonical metric name.
func (r *Registry) Register(name string, kind Kind, unit string, read func() []Sample) {
	if err := r.TryRegister(Spec{Name: name, Kind: kind, Unit: unit}, read); err != nil {
		panic(fmt.Sprintf("selfmetrics.Register(%q): %v", name, err))
	}
}

// RegisterSpec registers a collector with full metadata and an optional
// per-metric attribute allowlist. It panics on invalid specs or name collisions.
func (r *Registry) RegisterSpec(spec Spec, read func() []Sample) {
	if err := r.TryRegister(spec, read); err != nil {
		panic(fmt.Sprintf("selfmetrics.RegisterSpec(%q): %v", spec.Name, err))
	}
}

// TryRegister validates spec and registers a collector, returning an error on
// invalid names, disallowed attribute declarations, or sanitized-name collisions.
func (r *Registry) TryRegister(spec Spec, read func() []Sample) error {
	if r == nil {
		return errors.New("registry is nil")
	}
	if read == nil {
		return errors.New("collector read function is required")
	}
	name := strings.TrimSpace(spec.Name)
	if err := validateCanonicalName(name); err != nil {
		return err
	}
	if spec.Kind != KindCounter && spec.Kind != KindGauge && spec.Kind != KindDistribution {
		return fmt.Errorf("unsupported metric kind %d", spec.Kind)
	}

	var allowed map[string]struct{}
	if len(spec.AllowedAttributes) > 0 {
		allowed = make(map[string]struct{}, len(spec.AllowedAttributes))
		for _, attrKey := range spec.AllowedAttributes {
			if !IsAllowedAttributeKey(attrKey) {
				return fmt.Errorf("attribute key %q is not in the server-controlled allowlist", attrKey)
			}
			allowed[attrKey] = struct{}{}
		}
	}

	promName := SanitizePrometheusName(name)
	if promName == "" {
		return fmt.Errorf("metric name %q cannot be sanitized for Prometheus", name)
	}

	spec.Name = name
	spec.AllowedAttributes = slices.Clone(spec.AllowedAttributes)
	slices.Sort(spec.AllowedAttributes)

	r.mu.Lock()
	defer r.mu.Unlock()

	if existingCanonical, collision := r.byPromName[promName]; collision && existingCanonical != name {
		return fmt.Errorf("prometheus name collision: %q and %q both map to %q", existingCanonical, name, promName)
	}

	r.entries[name] = &registration{
		spec:         spec,
		promName:     promName,
		allowedAttrs: allowed,
		read:         read,
	}
	r.byPromName[promName] = name
	return nil
}

// Describe returns the registered metric specs sorted by canonical name.
func (r *Registry) Describe() []Spec {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	specs := make([]Spec, 0, len(r.entries))
	for _, entry := range r.entries {
		copied := entry.spec
		copied.AllowedAttributes = slices.Clone(entry.spec.AllowedAttributes)
		specs = append(specs, copied)
	}
	r.mu.RUnlock()

	slices.SortFunc(specs, func(left, right Spec) int {
		return cmp.Compare(left.Name, right.Name)
	})
	return specs
}

// Collect invokes every registered collector without holding the registry lock,
// normalizes and allowlists attributes, and returns all samples sorted
// deterministically by (Name, sorted attribute pairs).
func (r *Registry) Collect() []Sample {
	if r == nil {
		return nil
	}

	// Snapshot registrations under RLock so callbacks never run while the
	// registry lock is held.
	r.mu.RLock()
	snapshot := make([]*registration, 0, len(r.entries))
	for _, entry := range r.entries {
		snapshot = append(snapshot, entry)
	}
	r.mu.RUnlock()

	if len(snapshot) == 0 {
		return nil
	}

	collected := make([]Sample, 0, len(snapshot))
	for _, entry := range snapshot {
		rawSamples := entry.read()
		for _, sample := range rawSamples {
			normalized := normalizeSample(entry, sample)
			collected = append(collected, normalized)
		}
	}

	slices.SortFunc(collected, compareSamples)
	return collected
}

func normalizeSample(entry *registration, sample Sample) Sample {
	unit := sample.Unit
	if unit == "" {
		unit = entry.spec.Unit
	}

	var attrs map[string]string
	if len(sample.Attributes) > 0 {
		for key, value := range sample.Attributes {
			if key == "" || !IsAllowedAttributeKey(key) {
				continue
			}
			if entry.allowedAttrs != nil {
				if _, ok := entry.allowedAttrs[key]; !ok {
					continue
				}
			}
			if attrs == nil {
				attrs = make(map[string]string, len(sample.Attributes))
			}
			attrs[key] = value
		}
	}

	return Sample{
		Name:       entry.spec.Name,
		Kind:       entry.spec.Kind,
		Unit:       unit,
		Attributes: attrs,
		Value:      sample.Value,
		Histogram:  sample.Histogram.Clone(),
	}
}

func compareSamples(left, right Sample) int {
	if c := cmp.Compare(left.Name, right.Name); c != 0 {
		return c
	}
	return compareAttributes(left.Attributes, right.Attributes)
}

func compareAttributes(left, right map[string]string) int {
	if len(left) == 0 && len(right) == 0 {
		return 0
	}
	leftKeys := sortedKeys(left)
	rightKeys := sortedKeys(right)

	limit := min(len(leftKeys), len(rightKeys))
	for index := range limit {
		if c := cmp.Compare(leftKeys[index], rightKeys[index]); c != 0 {
			return c
		}
		if c := cmp.Compare(left[leftKeys[index]], right[rightKeys[index]]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(leftKeys), len(rightKeys))
}

func sortedKeys(attrs map[string]string) []string {
	if len(attrs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(attrs))
	for key := range attrs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func validateCanonicalName(name string) error {
	if name == "" {
		return errors.New("metric name is required")
	}
	if !strings.HasPrefix(name, "observe.") {
		return fmt.Errorf("metric name %q must start with \"observe.\"", name)
	}
	if strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return fmt.Errorf("metric name %q contains empty dot segment", name)
	}
	for index := range len(name) {
		ch := name[index]
		valid := (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '.'
		if !valid {
			return fmt.Errorf("metric name %q contains invalid character %q", name, ch)
		}
	}
	return nil
}

// SanitizePrometheusName maps a dotted canonical self-telemetry metric name
// (observe.ingest.envelopes_accepted) to a valid Prometheus 0.0.4 metric name
// (observe_ingest_envelopes_accepted).
func SanitizePrometheusName(canonical string) string {
	if canonical == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(len(canonical))
	for index := range len(canonical) {
		ch := canonical[index]
		isLetter := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isDigit := ch >= '0' && ch <= '9'
		if index == 0 {
			if isLetter || ch == '_' || ch == ':' {
				builder.WriteByte(ch)
			} else {
				builder.WriteByte('_')
			}
			continue
		}
		if isLetter || isDigit || ch == '_' || ch == ':' {
			builder.WriteByte(ch)
		} else {
			builder.WriteByte('_')
		}
	}
	return builder.String()
}

// canonicalAttrKey builds a collision-free map key for an attribute map.
func canonicalAttrKey(attrs map[string]string) string {
	if len(attrs) == 0 {
		return ""
	}
	keys := sortedKeys(attrs)
	var builder strings.Builder
	for index, key := range keys {
		if index > 0 {
			builder.WriteByte('\x00')
		}
		builder.WriteString(key)
		builder.WriteByte('\x1f')
		builder.WriteString(attrs[key])
	}
	return builder.String()
}

// cloneAttrs returns a shallow copy of attrs, or nil when empty.
func cloneAttrs(attrs map[string]string) map[string]string {
	if len(attrs) == 0 {
		return nil
	}
	return maps.Clone(attrs)
}
