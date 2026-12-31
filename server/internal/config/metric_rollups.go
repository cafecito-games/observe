// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MetricStorageKind identifies where a metric resolution stores its bucket rows.
type MetricStorageKind string

const (
	// MetricStorageDaily stores metric buckets in daily SQLite partitions under
	// partitions/YYYY-MM-DD.db.
	MetricStorageDaily MetricStorageKind = "daily"
	// MetricStorageCoarse stores metric buckets in coarse rollup SQLite
	// partitions under rollups/<tier>/.
	MetricStorageCoarse MetricStorageKind = "coarse"
)

// PartitionPeriod identifies the calendar span covered by one SQLite partition
// file for a metric resolution.
type PartitionPeriod string

const (
	// PeriodDay stores one UTC calendar day per partition file.
	PeriodDay PartitionPeriod = "day"
	// PeriodMonth stores one UTC calendar month per partition file.
	PeriodMonth PartitionPeriod = "month"
	// PeriodYear stores one UTC calendar year per partition file.
	PeriodYear PartitionPeriod = "year"
)

const (
	// DefaultHourlyRollupRetentionDays is the default retention horizon in days
	// for the 1h coarse metric rollup tier.
	DefaultHourlyRollupRetentionDays = 400
	// DefaultDailyRollupRetentionDays is the default retention horizon in days
	// for the 1d (24h) coarse metric rollup tier.
	DefaultDailyRollupRetentionDays = 1095

	// coarseBaseResolutionSeconds is the finest source resolution (1m) that the
	// first coarse rollup tier must tile evenly.
	coarseBaseResolutionSeconds = int64(60)

	// maxDurationDays bounds day-to-time.Duration conversions against int64
	// nanosecond overflow (~292 years).
	maxDurationDays = int(math.MaxInt64 / (24 * time.Hour))
)

// MetricResolution describes one compiled-in metric bucket resolution and its
// storage layout.
type MetricResolution struct {
	Name                 string
	Seconds              int64
	TableName            string
	Storage              MetricStorageKind
	PartitionPeriod      PartitionPeriod
	Coarse               bool
	DefaultRetentionDays int
}

// Duration returns the resolution's bucket width as a time.Duration.
func (r MetricResolution) Duration() time.Duration {
	return time.Duration(r.Seconds) * time.Second
}

var metricResolutionRegistry = []MetricResolution{
	{
		Name:            "10s",
		Seconds:         10,
		TableName:       "metric_buckets_10s",
		Storage:         MetricStorageDaily,
		PartitionPeriod: PeriodDay,
		Coarse:          false,
	},
	{
		Name:            "1m",
		Seconds:         60,
		TableName:       "metric_buckets_1m",
		Storage:         MetricStorageDaily,
		PartitionPeriod: PeriodDay,
		Coarse:          false,
	},
	{
		Name:                 "1h",
		Seconds:              3600,
		TableName:            "metric_buckets",
		Storage:              MetricStorageCoarse,
		PartitionPeriod:      PeriodMonth,
		Coarse:               true,
		DefaultRetentionDays: DefaultHourlyRollupRetentionDays,
	},
	{
		Name:                 "1d",
		Seconds:              86400,
		TableName:            "metric_buckets",
		Storage:              MetricStorageCoarse,
		PartitionPeriod:      PeriodYear,
		Coarse:               true,
		DefaultRetentionDays: DefaultDailyRollupRetentionDays,
	},
}

// MetricResolutions returns all compiled-in metric resolutions ordered
// finest-first. The returned slice is a copy; mutating it does not affect the
// registry.
func MetricResolutions() []MetricResolution {
	return slices.Clone(metricResolutionRegistry)
}

// SupportedCoarseResolutions returns the compiled-in coarse rollup resolutions
// ordered finest-first. The returned slice is a copy; mutating it does not
// affect the registry.
func SupportedCoarseResolutions() []MetricResolution {
	coarse := make([]MetricResolution, 0, len(metricResolutionRegistry))
	for _, res := range metricResolutionRegistry {
		if res.Coarse {
			coarse = append(coarse, res)
		}
	}
	return coarse
}

// MetricResolutionByName resolves either a canonical resolution name ("10s",
// "1m", "1h", "1d") or any positive Go duration string that parses to the same
// whole number of seconds (for example, "24h" for "1d" or "60m" for "1h").
func MetricResolutionByName(name string) (MetricResolution, bool) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return MetricResolution{}, false
	}
	for _, res := range metricResolutionRegistry {
		if res.Name == trimmed {
			return res, true
		}
	}
	dur, err := time.ParseDuration(trimmed)
	if err != nil {
		return MetricResolution{}, false
	}
	return MetricResolutionByDuration(dur)
}

// MetricResolutionByDuration resolves a positive duration to its compiled-in
// MetricResolution when it matches an entry's exact whole-second width.
func MetricResolutionByDuration(dur time.Duration) (MetricResolution, bool) {
	if dur <= 0 || dur%time.Second != 0 {
		return MetricResolution{}, false
	}
	seconds := int64(dur / time.Second)
	for _, res := range metricResolutionRegistry {
		if res.Seconds == seconds {
			return res, true
		}
	}
	return MetricResolution{}, false
}

// MetricRollupTier configures the bucket width and retention horizon for one
// coarse metric rollup tier.
type MetricRollupTier struct {
	Resolution    time.Duration `yaml:"resolution"`
	RetentionDays int           `yaml:"retention_days"`
}

// UnmarshalYAML decodes one tier entry while accepting canonical resolution
// names (such as "1d") alongside Go duration strings (such as "24h"), honoring
// YAML merge (<<) precedence, and rejecting unknown/duplicate keys or malformed
// merge operands.
func (t *MetricRollupTier) UnmarshalYAML(value *yaml.Node) error {
	resolved := derefYAMLAlias(value)
	if resolved == nil || resolved.Kind != yaml.MappingNode {
		return errors.New("metric rollup tier must be a mapping")
	}

	var (
		parsed       MetricRollupTier
		resolvedKeys = make(map[string]struct{}, 2)
	)
	if err := decodeMetricRollupTierMapping(resolved, &parsed, resolvedKeys, make(map[*yaml.Node]struct{})); err != nil {
		return err
	}
	*t = parsed
	return nil
}

func decodeMetricRollupTierMapping(
	mapping *yaml.Node,
	dst *MetricRollupTier,
	resolvedKeys map[string]struct{},
	visited map[*yaml.Node]struct{},
) error {
	mapping = derefYAMLAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return errors.New("metric rollup tier must be a mapping")
	}
	if _, seen := visited[mapping]; seen {
		return nil
	}
	visited[mapping] = struct{}{}

	var (
		localKeys = make(map[string]struct{}, 3)
		merges    []*yaml.Node
	)
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := derefYAMLAlias(mapping.Content[index])
		valNode := mapping.Content[index+1]
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode {
			return errors.New("metric rollup tier contains a non-scalar key")
		}
		if keyNode.Value == "<<" && keyNode.ShortTag() == "!!merge" {
			if _, dup := localKeys["<<"]; dup {
				return errors.New(`metric rollup tier: duplicate field "<<"`)
			}
			localKeys["<<"] = struct{}{}
			merges = append(merges, valNode)
			continue
		}
		var keyName string
		if err := keyNode.Decode(&keyName); err != nil {
			return fmt.Errorf("metric rollup tier key %q is invalid: %w", keyNode.Value, err)
		}
		if _, dup := localKeys[keyName]; dup {
			return fmt.Errorf("metric rollup tier: duplicate field %q", keyName)
		}
		localKeys[keyName] = struct{}{}

		if _, overridden := resolvedKeys[keyName]; overridden {
			if keyName != "resolution" && keyName != "retention_days" {
				return fmt.Errorf("metric rollup tier: unknown field %q (allowed: resolution, retention_days)", keyName)
			}
			continue
		}
		resolvedKeys[keyName] = struct{}{}

		switch keyName {
		case "resolution":
			valResolved := derefYAMLAlias(valNode)
			if valResolved == nil || valResolved.Kind != yaml.ScalarNode || valResolved.ShortTag() != "!!str" {
				return fmt.Errorf("resolution must be a duration string (supported coarse resolutions: %s)", supportedCoarseResolutionList())
			}
			var raw string
			if err := valResolved.Decode(&raw); err != nil {
				return fmt.Errorf("resolution %q is invalid: %w", valResolved.Value, err)
			}
			dur, err := parseTierResolutionDuration(raw)
			if err != nil {
				return fmt.Errorf("invalid resolution %q: %w (supported coarse resolutions: %s)", raw, err, supportedCoarseResolutionList())
			}
			dst.Resolution = dur
		case "retention_days":
			valResolved := derefYAMLAlias(valNode)
			if valResolved == nil || valResolved.Kind != yaml.ScalarNode || valResolved.ShortTag() != "!!int" {
				return errors.New("retention_days must be an integer")
			}
			var days int
			if err := valResolved.Decode(&days); err != nil {
				return fmt.Errorf("retention_days %q must be an integer: %w", valResolved.Value, err)
			}
			dst.RetentionDays = days
		default:
			return fmt.Errorf("metric rollup tier: unknown field %q (allowed: resolution, retention_days)", keyName)
		}
	}

	for _, mergeVal := range merges {
		mergeTargets, err := resolveYAMLMergeMappings("metric rollup tier.<<", mergeVal)
		if err != nil {
			return err
		}
		for _, target := range mergeTargets {
			if err := decodeMetricRollupTierMapping(target, dst, resolvedKeys, visited); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveYAMLMergeMappings validates and expands a YAML merge (<<) operand,
// accepting either a single mapping or a sequence of mappings and failing
// closed on scalars, nulls, nested sequences, or non-mapping sequence elements.
func resolveYAMLMergeMappings(fieldPath string, mergeVal *yaml.Node) ([]*yaml.Node, error) {
	resolved := derefYAMLAlias(mergeVal)
	if resolved == nil || (resolved.Kind == yaml.ScalarNode && resolved.ShortTag() == "!!null") {
		return nil, fmt.Errorf("%s: invalid merge operand (must be a mapping or sequence of mappings, not null)", fieldPath)
	}
	switch resolved.Kind {
	case yaml.MappingNode:
		return []*yaml.Node{resolved}, nil
	case yaml.SequenceNode:
		targets := make([]*yaml.Node, 0, len(resolved.Content))
		for index, rawElem := range resolved.Content {
			elem := derefYAMLAlias(rawElem)
			if elem == nil || (elem.Kind == yaml.ScalarNode && elem.ShortTag() == "!!null") {
				return nil, fmt.Errorf("%s[%d]: invalid merge operand element (must be a mapping, not null)", fieldPath, index)
			}
			if elem.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("%s[%d]: invalid merge operand element %q (must be a mapping)", fieldPath, index, elem.Value)
			}
			targets = append(targets, elem)
		}
		return targets, nil
	default:
		return nil, fmt.Errorf("%s: invalid merge operand %q (must be a mapping or sequence of mappings)", fieldPath, resolved.Value)
	}
}

func parseTierResolutionDuration(raw string) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, errors.New("empty duration")
	}
	if res, ok := MetricResolutionByName(trimmed); ok {
		return res.Duration(), nil
	}
	return time.ParseDuration(trimmed)
}

// MetricRollupsConfig configures long-horizon coarse metric rollup tiers.
type MetricRollupsConfig struct {
	// Enabled controls whether coarse metric rollup tiers are active.
	// Defaults to true when omitted; an explicit empty Tiers list (tiers: [])
	// also disables coarse rollups.
	Enabled *bool `yaml:"enabled"`

	// Tiers configures the active coarse rollup tiers in strictly increasing
	// resolution order. Omitting tiers (nil) uses DefaultMetricRollupTiers when
	// enabled; an explicit empty slice (tiers: []) disables coarse rollups.
	Tiers []MetricRollupTier `yaml:"tiers"`
}

// IsEnabled reports whether coarse metric rollups are enabled.
func (c MetricRollupsConfig) IsEnabled() bool {
	if c.Enabled != nil && !*c.Enabled {
		return false
	}
	if c.Tiers != nil && len(c.Tiers) == 0 {
		return false
	}
	return true
}

// DefaultMetricRollupTiers returns the standard coarse rollup tier list derived
// from the compiled-in registry (1h for 400 days, 1d/24h for 1095 days).
func DefaultMetricRollupTiers() []MetricRollupTier {
	coarse := SupportedCoarseResolutions()
	tiers := make([]MetricRollupTier, 0, len(coarse))
	for _, res := range coarse {
		tiers = append(tiers, MetricRollupTier{
			Resolution:    res.Duration(),
			RetentionDays: res.DefaultRetentionDays,
		})
	}
	return tiers
}

func defaultMetricRollupTiersForRetention(dailyRetentionDays int) []MetricRollupTier {
	if dailyRetentionDays <= 0 {
		dailyRetentionDays = DefaultRetentionDays
	}
	tiers := DefaultMetricRollupTiers()
	prev := dailyRetentionDays
	for index := range tiers {
		if tiers[index].RetentionDays < prev {
			tiers[index].RetentionDays = prev
		}
		prev = tiers[index].RetentionDays
	}
	return tiers
}

func (c *MetricRollupsConfig) applyDefaults(dailyRetentionDays int) {
	if c == nil {
		return
	}
	if c.Enabled == nil {
		enabled := c.Tiers == nil || len(c.Tiers) > 0
		c.Enabled = &enabled
	}
	if c.IsEnabled() && c.Tiers == nil {
		c.Tiers = defaultMetricRollupTiersForRetention(dailyRetentionDays)
	}
}

// ResolvedMetricTier pairs a compiled-in coarse MetricResolution with its
// effective retention horizon in days.
type ResolvedMetricTier struct {
	Resolution    MetricResolution
	RetentionDays int
}

func (c StorageConfig) effectiveRetentionDays() int {
	if c.RetentionDays <= 0 {
		return DefaultRetentionDays
	}
	return c.RetentionDays
}

// EffectiveMetricRollupTiers returns the active coarse metric rollup tiers with
// their resolved registry entries and retention horizons. Returns nil when
// coarse rollups are disabled or configured with an empty tier list.
func (c StorageConfig) EffectiveMetricRollupTiers() []ResolvedMetricTier {
	if !c.MetricRollups.IsEnabled() {
		return nil
	}
	configured := c.MetricRollups.Tiers
	if configured == nil {
		configured = defaultMetricRollupTiersForRetention(c.effectiveRetentionDays())
	}
	resolved := make([]ResolvedMetricTier, 0, len(configured))
	for _, tier := range configured {
		res, ok := MetricResolutionByDuration(tier.Resolution)
		if !ok || !res.Coarse {
			continue
		}
		resolved = append(resolved, ResolvedMetricTier{
			Resolution:    res,
			RetentionDays: tier.RetentionDays,
		})
	}
	return resolved
}

// RetentionDaysForResolution returns the authoritative retention horizon in
// days for the named resolution (accepting canonical names and equivalent
// duration strings). Daily resolutions (10s, 1m) return storage.retention_days;
// coarse resolutions return their configured tier retention when active, or 0
// when rollups are disabled or the tier is not configured.
func (c StorageConfig) RetentionDaysForResolution(name string) int {
	res, ok := MetricResolutionByName(name)
	if !ok {
		return 0
	}
	if !res.Coarse {
		return c.effectiveRetentionDays()
	}
	for _, tier := range c.EffectiveMetricRollupTiers() {
		if tier.Resolution.Name == res.Name {
			return tier.RetentionDays
		}
	}
	return 0
}

// EffectiveMaxQueryWindow returns MaxQueryWindow when explicitly set, or the
// default query window: max(DefaultMaxQueryWindow, longest active coarse tier
// retention + 1 day) when coarse rollups are enabled, or DefaultMaxQueryWindow
// otherwise.
func (c StorageConfig) EffectiveMaxQueryWindow() time.Duration {
	if c.MaxQueryWindow > 0 {
		return c.MaxQueryWindow
	}
	window := DefaultMaxQueryWindow
	for _, tier := range c.EffectiveMetricRollupTiers() {
		if tier.RetentionDays <= 0 {
			continue
		}
		var candidate time.Duration
		if tier.RetentionDays >= maxDurationDays-1 {
			candidate = math.MaxInt64
		} else {
			candidate = time.Duration(tier.RetentionDays+1) * 24 * time.Hour
		}
		if candidate > window {
			window = candidate
		}
	}
	return window
}

func supportedCoarseResolutionList() string {
	coarse := SupportedCoarseResolutions()
	parts := make([]string, 0, len(coarse))
	for _, res := range coarse {
		if res.Name == "1d" {
			parts = append(parts, "1d (24h)")
		} else {
			parts = append(parts, res.Name)
		}
	}
	return strings.Join(parts, ", ")
}

func coarseResolutionsBySeconds() map[int64]MetricResolution {
	coarse := SupportedCoarseResolutions()
	bySeconds := make(map[int64]MetricResolution, len(coarse))
	for _, res := range coarse {
		bySeconds[res.Seconds] = res
	}
	return bySeconds
}

func (c MetricRollupsConfig) validate(dailyRetentionDays int) []error {
	tiers := c.Tiers
	if tiers == nil && c.IsEnabled() {
		tiers = defaultMetricRollupTiersForRetention(dailyRetentionDays)
	}
	if len(tiers) == 0 {
		return nil
	}
	return validateMetricRollupTiers(tiers, dailyRetentionDays, coarseResolutionsBySeconds(), supportedCoarseResolutionList())
}

func validateMetricRollupTiers(
	tiers []MetricRollupTier,
	dailyRetentionDays int,
	coarseBySeconds map[int64]MetricResolution,
	supportedList string,
) []error {
	var (
		errs               []error
		seenResolutions    = make(map[string]struct{}, len(tiers))
		hasPrev            bool
		prevRes            MetricResolution
		prevRetentionDays  int
		prevTilingSeconds  = coarseBaseResolutionSeconds
		prevTilingLabel    = "1m (60s)"
		checkedDailyBridge bool
	)

	for index, tier := range tiers {
		resKey := fmt.Sprintf("storage.metric_rollups.tiers[%d].resolution", index)
		retKey := fmt.Sprintf("storage.metric_rollups.tiers[%d].retention_days", index)

		var (
			res   MetricResolution
			hasOK bool
		)
		switch {
		case tier.Resolution <= 0:
			errs = append(errs, fmt.Errorf("%s is required and must be positive (supported coarse resolutions: %s)", resKey, supportedList))
		case tier.Resolution%time.Second != 0:
			errs = append(errs, fmt.Errorf("%s: unsupported resolution %q (supported coarse resolutions: %s)", resKey, tier.Resolution.String(), supportedList))
		default:
			candidate, ok := coarseBySeconds[int64(tier.Resolution/time.Second)]
			if !ok {
				errs = append(errs, fmt.Errorf("%s: unsupported resolution %q (supported coarse resolutions: %s)", resKey, tier.Resolution.String(), supportedList))
			} else {
				res = candidate
				hasOK = true
			}
		}

		if hasOK {
			if _, duplicate := seenResolutions[res.Name]; duplicate {
				errs = append(errs, fmt.Errorf("%s: duplicate resolution %q", resKey, res.Name))
			} else {
				seenResolutions[res.Name] = struct{}{}
				if hasPrev && res.Seconds <= prevRes.Seconds {
					errs = append(errs, fmt.Errorf(
						"%s (%s) must be in strictly increasing resolution order after %q",
						resKey, res.Name, prevRes.Name,
					))
				} else {
					if res.Seconds%prevTilingSeconds != 0 {
						errs = append(errs, fmt.Errorf(
							"%s (%s) must be an exact multiple of %s",
							resKey, res.Name, prevTilingLabel,
						))
					}
					prevTilingSeconds = res.Seconds
					prevTilingLabel = fmt.Sprintf("%s (%ds)", res.Name, res.Seconds)
				}
			}
		}

		if tier.RetentionDays <= 0 {
			errs = append(errs, fmt.Errorf("%s must be > 0 (got %d)", retKey, tier.RetentionDays))
		} else {
			if !checkedDailyBridge {
				checkedDailyBridge = true
				if tier.RetentionDays < dailyRetentionDays {
					errs = append(errs, fmt.Errorf(
						"%s (%d) must be >= storage.retention_days (%d)",
						retKey, tier.RetentionDays, dailyRetentionDays,
					))
				}
			}
			if hasPrev && prevRetentionDays > 0 && tier.RetentionDays < prevRetentionDays {
				errs = append(errs, fmt.Errorf(
					"%s (%d) must be >= previous tier %q retention_days (%d)",
					retKey, tier.RetentionDays, prevRes.Name, prevRetentionDays,
				))
			}
		}

		if hasOK {
			hasPrev = true
			prevRes = res
		}
		if tier.RetentionDays > 0 {
			prevRetentionDays = tier.RetentionDays
		}
	}

	return errs
}

// validateMetricRollupsYAML inspects the raw YAML AST for storage.metric_rollups
// before struct decoding so null blocks, unknown fields, duplicate keys,
// non-boolean flags, non-integer retention_days, and invalid/unsupported
// resolution strings fail closed with messages naming the exact key path and
// raw YAML value.
func validateMetricRollupsYAML(data []byte) error {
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

	storageNode, ok := lookupYAMLMappingValue(root, "storage", make(map[*yaml.Node]struct{}))
	if !ok {
		return nil
	}
	storageNode = derefYAMLAlias(storageNode)
	if storageNode == nil || storageNode.Kind != yaml.MappingNode {
		return nil
	}

	rollupsNode, present := lookupYAMLMappingValue(storageNode, "metric_rollups", make(map[*yaml.Node]struct{}))
	if !present {
		return nil
	}
	resolved := derefYAMLAlias(rollupsNode)
	if resolved == nil || (resolved.Kind == yaml.ScalarNode && resolved.ShortTag() == "!!null") {
		return errors.New("storage.metric_rollups must be a mapping, not null (omit storage.metric_rollups to use defaults)")
	}
	if resolved.Kind != yaml.MappingNode {
		return errors.New("storage.metric_rollups must be a mapping")
	}

	return errors.Join(validateMetricRollupsMappingNode(resolved, make(map[string]struct{}, 2), make(map[*yaml.Node]struct{}))...)
}

func validateMetricRollupsMappingNode(
	mapping *yaml.Node,
	resolvedKeys map[string]struct{},
	visited map[*yaml.Node]struct{},
) []error {
	mapping = derefYAMLAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	if _, seen := visited[mapping]; seen {
		return nil
	}
	visited[mapping] = struct{}{}

	var (
		errs      []error
		localKeys = make(map[string]struct{}, 3)
		merges    []*yaml.Node
	)

	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := derefYAMLAlias(mapping.Content[index])
		valNode := mapping.Content[index+1]
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode {
			errs = append(errs, errors.New("storage.metric_rollups contains a non-scalar key"))
			continue
		}
		if keyNode.Value == "<<" && keyNode.ShortTag() == "!!merge" {
			if _, dup := localKeys["<<"]; dup {
				errs = append(errs, errors.New(`storage.metric_rollups: duplicate field "<<"`))
				continue
			}
			localKeys["<<"] = struct{}{}
			merges = append(merges, valNode)
			continue
		}
		if keyNode.ShortTag() != "!!str" {
			errs = append(errs, fmt.Errorf("storage.metric_rollups key %q must be a string", keyNode.Value))
			continue
		}

		var keyName string
		if err := keyNode.Decode(&keyName); err != nil {
			errs = append(errs, fmt.Errorf("storage.metric_rollups key %q is invalid: %w", keyNode.Value, err))
			continue
		}
		if _, dup := localKeys[keyName]; dup {
			errs = append(errs, fmt.Errorf("storage.metric_rollups: duplicate field %q", keyName))
			continue
		}
		localKeys[keyName] = struct{}{}

		if _, overridden := resolvedKeys[keyName]; overridden {
			if keyName != "enabled" && keyName != "tiers" {
				errs = append(errs, fmt.Errorf("storage.metric_rollups: unknown field %q (allowed: enabled, tiers)", keyName))
			}
			continue
		}
		resolvedKeys[keyName] = struct{}{}

		switch keyName {
		case "enabled":
			resolved := derefYAMLAlias(valNode)
			if resolved == nil || resolved.Kind != yaml.ScalarNode || resolved.ShortTag() != "!!bool" {
				errs = append(errs, errors.New("storage.metric_rollups.enabled must be a boolean"))
			}
		case "tiers":
			errs = append(errs, validateMetricRollupTiersYAMLNode(valNode)...)
		default:
			errs = append(errs, fmt.Errorf("storage.metric_rollups: unknown field %q (allowed: enabled, tiers)", keyName))
		}
	}

	for _, mergeVal := range merges {
		mergeTargets, err := resolveYAMLMergeMappings("storage.metric_rollups.<<", mergeVal)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, target := range mergeTargets {
			errs = append(errs, validateMetricRollupsMappingNode(target, resolvedKeys, visited)...)
		}
	}

	return errs
}

func validateMetricRollupTiersYAMLNode(rawTiers *yaml.Node) []error {
	tiersNode := derefYAMLAlias(rawTiers)
	if tiersNode == nil || (tiersNode.Kind == yaml.ScalarNode && tiersNode.ShortTag() == "!!null") {
		return []error{errors.New("storage.metric_rollups.tiers must be a list, not null (omit tiers to use defaults or use [] to disable coarse rollups)")}
	}
	if tiersNode.Kind != yaml.SequenceNode {
		return []error{errors.New("storage.metric_rollups.tiers must be a list")}
	}

	var errs []error
	for index, rawTier := range tiersNode.Content {
		tierPath := fmt.Sprintf("storage.metric_rollups.tiers[%d]", index)
		tierNode := derefYAMLAlias(rawTier)
		if tierNode == nil || (tierNode.Kind == yaml.ScalarNode && tierNode.ShortTag() == "!!null") {
			errs = append(errs, fmt.Errorf("%s must be a mapping, not null", tierPath))
			continue
		}
		if tierNode.Kind != yaml.MappingNode {
			errs = append(errs, fmt.Errorf("%s must be a mapping", tierPath))
			continue
		}
		resolvedKeys := make(map[string]struct{}, 2)
		tierErrs := validateMetricRollupTierYAMLMapping(tierPath, tierNode, resolvedKeys, make(map[*yaml.Node]struct{}))
		errs = append(errs, tierErrs...)
		if _, hasResolution := resolvedKeys["resolution"]; !hasResolution && len(tierErrs) == 0 {
			errs = append(errs, fmt.Errorf("%s.resolution is required (supported coarse resolutions: %s)", tierPath, supportedCoarseResolutionList()))
		}
	}
	return errs
}

func validateMetricRollupTierYAMLMapping(
	tierPath string,
	mapping *yaml.Node,
	resolvedKeys map[string]struct{},
	visited map[*yaml.Node]struct{},
) []error {
	mapping = derefYAMLAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	if _, seen := visited[mapping]; seen {
		return nil
	}
	visited[mapping] = struct{}{}

	var (
		errs      []error
		localKeys = make(map[string]struct{}, 3)
		merges    []*yaml.Node
	)

	for index := 0; index+1 < len(mapping.Content); index += 2 {
		keyNode := derefYAMLAlias(mapping.Content[index])
		valNode := mapping.Content[index+1]
		if keyNode == nil || keyNode.Kind != yaml.ScalarNode {
			errs = append(errs, fmt.Errorf("%s contains a non-scalar key", tierPath))
			continue
		}
		if keyNode.Value == "<<" && keyNode.ShortTag() == "!!merge" {
			if _, dup := localKeys["<<"]; dup {
				errs = append(errs, fmt.Errorf(`%s: duplicate field "<<"`, tierPath))
				continue
			}
			localKeys["<<"] = struct{}{}
			merges = append(merges, valNode)
			continue
		}
		if keyNode.ShortTag() != "!!str" {
			errs = append(errs, fmt.Errorf("%s key %q must be a string", tierPath, keyNode.Value))
			continue
		}

		var keyName string
		if err := keyNode.Decode(&keyName); err != nil {
			errs = append(errs, fmt.Errorf("%s key %q is invalid: %w", tierPath, keyNode.Value, err))
			continue
		}
		if _, dup := localKeys[keyName]; dup {
			errs = append(errs, fmt.Errorf("%s: duplicate field %q", tierPath, keyName))
			continue
		}
		localKeys[keyName] = struct{}{}

		if _, overridden := resolvedKeys[keyName]; overridden {
			if keyName != "resolution" && keyName != "retention_days" {
				errs = append(errs, fmt.Errorf("%s: unknown field %q (allowed: resolution, retention_days)", tierPath, keyName))
			}
			continue
		}
		resolvedKeys[keyName] = struct{}{}

		switch keyName {
		case "resolution":
			errs = append(errs, validateTierResolutionYAMLNode(tierPath+".resolution", valNode)...)
		case "retention_days":
			resolved := derefYAMLAlias(valNode)
			if resolved == nil || resolved.Kind != yaml.ScalarNode || resolved.ShortTag() != "!!int" {
				rawVal := ""
				if resolved != nil {
					rawVal = resolved.Value
				}
				errs = append(errs, fmt.Errorf("%s.retention_days must be a positive integer (got %q)", tierPath, rawVal))
			}
		default:
			errs = append(errs, fmt.Errorf("%s: unknown field %q (allowed: resolution, retention_days)", tierPath, keyName))
		}
	}

	for _, mergeVal := range merges {
		mergeTargets, err := resolveYAMLMergeMappings(tierPath+".<<", mergeVal)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, target := range mergeTargets {
			errs = append(errs, validateMetricRollupTierYAMLMapping(tierPath, target, resolvedKeys, visited)...)
		}
	}

	return errs
}

func validateTierResolutionYAMLNode(fieldPath string, rawValue *yaml.Node) []error {
	supported := supportedCoarseResolutionList()
	resolved := derefYAMLAlias(rawValue)
	if resolved == nil || (resolved.Kind == yaml.ScalarNode && resolved.ShortTag() == "!!null") {
		return []error{fmt.Errorf("%s is required (supported coarse resolutions: %s)", fieldPath, supported)}
	}
	if resolved.Kind != yaml.ScalarNode || resolved.ShortTag() != "!!str" {
		return []error{fmt.Errorf("%s: invalid resolution %q (must be a duration string; supported coarse resolutions: %s)", fieldPath, resolved.Value, supported)}
	}

	var raw string
	if err := resolved.Decode(&raw); err != nil {
		return []error{fmt.Errorf("%s: invalid resolution %q: %w (supported coarse resolutions: %s)", fieldPath, resolved.Value, err, supported)}
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []error{fmt.Errorf("%s: invalid resolution %q (must be a duration string; supported coarse resolutions: %s)", fieldPath, raw, supported)}
	}

	if res, ok := MetricResolutionByName(trimmed); ok {
		if !res.Coarse {
			return []error{fmt.Errorf("%s: unsupported resolution %q (supported coarse resolutions: %s)", fieldPath, raw, supported)}
		}
		return nil
	}

	if _, err := time.ParseDuration(trimmed); err != nil {
		return []error{fmt.Errorf("%s: invalid resolution duration %q: %w (supported coarse resolutions: %s)", fieldPath, raw, err, supported)}
	}
	return []error{fmt.Errorf("%s: unsupported resolution %q (supported coarse resolutions: %s)", fieldPath, raw, supported)}
}
