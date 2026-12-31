// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// SpanMetricReservedPrefix is the server-owned metric name prefix reserved
	// for writer-derived span metrics (span.calls, span.duration, and any
	// future derived series). User-emitted trace_metric items under this prefix
	// are rejected at HTTP ingest.
	SpanMetricReservedPrefix = "span."

	// MetricOriginDerived marks a catalogued metric whose samples are derived
	// by the server under SpanMetricReservedPrefix.
	MetricOriginDerived = "derived"

	// MetricOriginIngested marks a catalogued metric whose samples are ingested
	// directly rather than derived under SpanMetricReservedPrefix.
	MetricOriginIngested = "ingested"

	// SpanCallsMetricName is the canonical counter metric name derived from
	// decoded root transactions.
	SpanCallsMetricName = "span.calls"

	// SpanDurationMetricName is the canonical distribution metric name derived
	// from decoded root transactions.
	SpanDurationMetricName = "span.duration"

	// SpanDurationMetricUnit is the unit label on derived span.duration samples,
	// matching observe.UnitMillisecond.
	SpanDurationMetricUnit = "millisecond"

	// SpanOpAttributeKey is the series attribute carrying the normalized root
	// transaction operation name on derived span metrics.
	SpanOpAttributeKey = "span.op"

	// SpanOutcomeAttributeKey is the series attribute carrying the binary
	// outcome ("ok" or "error") on derived span.calls samples.
	SpanOutcomeAttributeKey = "span.outcome"

	// SpanOutcomeOK marks a non-error root transaction on span.calls.
	SpanOutcomeOK = "ok"

	// SpanOutcomeError marks an error root transaction on span.calls.
	SpanOutcomeError = "error"

	// SpanOpUnknown is the fallback span.op value when a transaction omits op.
	SpanOpUnknown = "unknown"

	// SpanOpInvalid is the replacement span.op value when a transaction op
	// exceeds SpanOpMaxLength bytes or contains control characters.
	SpanOpInvalid = "invalid"

	// SpanOpMaxLength bounds the byte length of a raw transaction op before it
	// is replaced with SpanOpInvalid.
	SpanOpMaxLength = 128

	// SpanRouteAttributeKey is the series attribute carrying the templated,
	// bounded route on derived span.calls and span.duration samples.
	SpanRouteAttributeKey = "span.route"

	// SpanRouteOverflowValue is the explicit overflow bucket emitted on
	// span.route once a (project, span.op) pair reaches span_metrics.max_routes.
	SpanRouteOverflowValue = "__other__"

	// DefaultSpanMetricsMaxRoutes is the default per-(project, span.op) limit
	// on distinct span.route values before collapsing into SpanRouteOverflowValue.
	DefaultSpanMetricsMaxRoutes = 100

	// SpanRouteMaxLength bounds the byte length of a candidate span.route
	// template; longer values are rejected rather than truncated.
	SpanRouteMaxLength = 256
)

// IsReservedSpanMetricName reports whether name falls within the server-owned
// SpanMetricReservedPrefix ("span.") namespace. Leading and trailing whitespace
// is trimmed before checking so padded untrusted names cannot slip past.
func IsReservedSpanMetricName(name string) bool {
	return strings.HasPrefix(strings.TrimSpace(name), SpanMetricReservedPrefix)
}

// MetricOriginForName computes the catalogue provenance ("derived" or
// "ingested") from name using SpanMetricReservedPrefix.
func MetricOriginForName(name string) string {
	if IsReservedSpanMetricName(name) {
		return MetricOriginDerived
	}
	return MetricOriginIngested
}

// SpanMetricsConfig controls writer-stage derivation of RED metric series
// (span.calls and span.duration) from decoded root transactions for a project.
type SpanMetricsConfig struct {
	// Enabled controls whether decoded root transactions derive span.calls and
	// span.duration metric series. Defaults to true when omitted.
	Enabled *bool `yaml:"enabled"`

	// IncludeServerID copies TransactionRecord.ServerID onto derived series.
	// Defaults to false so derived series cardinality scales with operations
	// rather than fleet size.
	IncludeServerID bool `yaml:"include_server_id"`

	// MaxRoutes bounds the number of distinct span.route values tracked per
	// (project, span.op) before collapsing additional routes into
	// SpanRouteOverflowValue ("__other__"). Defaults to
	// DefaultSpanMetricsMaxRoutes (100) when omitted; 0 disables the
	// span.route dimension entirely.
	MaxRoutes *int `yaml:"max_routes"`
}

// IsEnabled reports whether span metric derivation is enabled for the project
// (default true).
func (c SpanMetricsConfig) IsEnabled() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// EffectiveMaxRoutes returns the configured per-(project, span.op) route
// budget, defaulting to DefaultSpanMetricsMaxRoutes when unset. Negative values
// fail closed during config validation and clamp to 0 if constructed directly.
func (c SpanMetricsConfig) EffectiveMaxRoutes() int {
	if c.MaxRoutes == nil {
		return DefaultSpanMetricsMaxRoutes
	}
	if *c.MaxRoutes < 0 {
		return 0
	}
	return *c.MaxRoutes
}

func (c *SpanMetricsConfig) applyDefaults() {
	if c == nil {
		return
	}
	if c.Enabled == nil {
		enabled := true
		c.Enabled = &enabled
	}
	if c.MaxRoutes == nil {
		maxRoutes := DefaultSpanMetricsMaxRoutes
		c.MaxRoutes = &maxRoutes
	}
}

func (c SpanMetricsConfig) validate(projectLabel string) []error {
	if c.MaxRoutes != nil && *c.MaxRoutes < 0 {
		return []error{fmt.Errorf("%s: span_metrics.max_routes must be >= 0 (got %d)", projectLabel, *c.MaxRoutes)}
	}
	return nil
}

// validateSpanMetricsYAML inspects the raw YAML AST for projects[].span_metrics
// before struct decoding so malformed blocks (null, non-mapping, unknown field,
// duplicate key, or non-boolean enabled/include_server_id) fail closed with an
// actionable error naming the project.
func validateSpanMetricsYAML(data []byte) error {
	var doc yaml.Node
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	if err := decoder.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("parse config yaml: %w", err)
	}

	root := derefYAMLAlias(&doc)
	if root == nil {
		return nil
	}
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil
		}
		root = derefYAMLAlias(root.Content[0])
	}
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}

	projectsNode, ok := lookupYAMLMappingValue(root, "projects", make(map[*yaml.Node]struct{}))
	if !ok {
		return nil
	}
	projectsNode = derefYAMLAlias(projectsNode)
	if projectsNode == nil || projectsNode.Kind != yaml.SequenceNode {
		return nil
	}

	var errs []error
	for projectIndex, rawProject := range projectsNode.Content {
		projectNode := derefYAMLAlias(rawProject)
		if projectNode == nil || projectNode.Kind != yaml.MappingNode {
			continue
		}

		spanMetricsNode, present := lookupYAMLMappingValue(projectNode, "span_metrics", make(map[*yaml.Node]struct{}))
		if !present {
			continue
		}

		projectLabel := formatYAMLProjectLabel(projectIndex, projectNode)
		resolved := derefYAMLAlias(spanMetricsNode)
		if resolved == nil || (resolved.Kind == yaml.ScalarNode && resolved.ShortTag() == "!!null") {
			errs = append(errs, fmt.Errorf(
				"%s: span_metrics must be a mapping, not null (omit span_metrics to use defaults)",
				projectLabel,
			))
			continue
		}
		if resolved.Kind != yaml.MappingNode {
			errs = append(errs, fmt.Errorf("%s: span_metrics must be a mapping", projectLabel))
			continue
		}

		errs = append(errs, validateSpanMetricsMappingNode(projectLabel, resolved, make(map[*yaml.Node]struct{}))...)
	}

	return errors.Join(errs...)
}

func validateSpanMetricsMappingNode(projectLabel string, mapping *yaml.Node, visited map[*yaml.Node]struct{}) []error {
	mapping = derefYAMLAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	if _, seen := visited[mapping]; seen {
		return nil
	}
	visited[mapping] = struct{}{}

	var (
		errs     []error
		seenKeys = make(map[string]struct{}, 2)
		merges   []*yaml.Node
	)

	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := derefYAMLAlias(mapping.Content[index])
		valueNode := mapping.Content[index+1]
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode {
			errs = append(errs, fmt.Errorf("%s: span_metrics contains a non-scalar key", projectLabel))
			continue
		}
		if keyNode.Value == "<<" && keyNode.ShortTag() == "!!merge" {
			merges = append(merges, valueNode)
			continue
		}
		if keyNode.ShortTag() != "!!str" {
			errs = append(errs, fmt.Errorf("%s: span_metrics key %q must be a string", projectLabel, keyNode.Value))
			continue
		}

		var keyName string
		if err := keyNode.Decode(&keyName); err != nil {
			errs = append(errs, fmt.Errorf("%s: span_metrics key %q is invalid: %w", projectLabel, keyNode.Value, err))
			continue
		}
		if _, duplicate := seenKeys[keyName]; duplicate {
			errs = append(errs, fmt.Errorf("%s: span_metrics: duplicate field %q", projectLabel, keyName))
			continue
		}
		seenKeys[keyName] = struct{}{}

		errs = append(errs, validateSpanMetricsFieldNode(projectLabel, keyName, valueNode)...)
	}

	for _, mergeValue := range merges {
		resolved := derefYAMLAlias(mergeValue)
		if resolved == nil {
			continue
		}
		switch resolved.Kind {
		case yaml.MappingNode:
			errs = append(errs, validateSpanMetricsMappingNode(projectLabel, resolved, visited)...)
		case yaml.SequenceNode:
			for _, element := range resolved.Content {
				errs = append(errs, validateSpanMetricsMappingNode(projectLabel, element, visited)...)
			}
		}
	}

	return errs
}

func validateSpanMetricsFieldNode(projectLabel, fieldName string, rawValue *yaml.Node) []error {
	switch fieldName {
	case "enabled", "include_server_id":
		valueNode := derefYAMLAlias(rawValue)
		if valueNode == nil || valueNode.Kind != yaml.ScalarNode || valueNode.ShortTag() != "!!bool" {
			return []error{fmt.Errorf("%s: span_metrics.%s must be a boolean", projectLabel, fieldName)}
		}
		return nil
	case "max_routes":
		valueNode := derefYAMLAlias(rawValue)
		if valueNode == nil || valueNode.Kind != yaml.ScalarNode || valueNode.ShortTag() != "!!int" {
			return []error{fmt.Errorf("%s: span_metrics.max_routes must be a non-negative integer", projectLabel)}
		}
		var parsed int
		if err := valueNode.Decode(&parsed); err != nil {
			return []error{fmt.Errorf("%s: span_metrics.max_routes must be a non-negative integer: %w", projectLabel, err)}
		}
		if parsed < 0 {
			return []error{fmt.Errorf("%s: span_metrics.max_routes must be >= 0 (got %d)", projectLabel, parsed)}
		}
		return nil
	default:
		return []error{fmt.Errorf(
			"%s: span_metrics: unknown field %q (allowed: enabled, include_server_id, max_routes)",
			projectLabel, fieldName,
		)}
	}
}

func formatYAMLProjectLabel(projectIndex int, projectNode *yaml.Node) string {
	var id, slug string
	if idNode, ok := lookupYAMLMappingValue(projectNode, "id", make(map[*yaml.Node]struct{})); ok {
		if resolved := derefYAMLAlias(idNode); resolved != nil && resolved.Kind == yaml.ScalarNode && resolved.ShortTag() != "!!null" {
			id = strings.TrimSpace(resolved.Value)
		}
	}
	if slugNode, ok := lookupYAMLMappingValue(projectNode, "slug", make(map[*yaml.Node]struct{})); ok {
		if resolved := derefYAMLAlias(slugNode); resolved != nil && resolved.Kind == yaml.ScalarNode && resolved.ShortTag() != "!!null" {
			slug = strings.TrimSpace(resolved.Value)
		}
	}
	switch {
	case id != "" && slug != "" && slug != id:
		return fmt.Sprintf("projects[%d] (%s / %s)", projectIndex, id, slug)
	case id != "":
		return fmt.Sprintf("projects[%d] (%s)", projectIndex, id)
	case slug != "":
		return fmt.Sprintf("projects[%d] (%s)", projectIndex, slug)
	default:
		return fmt.Sprintf("projects[%d]", projectIndex)
	}
}
