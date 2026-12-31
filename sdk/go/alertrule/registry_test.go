// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
)

func TestRegistryContentsAndFieldMetadata(t *testing.T) {
	t.Parallel()

	wantNames := []string{
		alertrule.TypeMetricThreshold,
		alertrule.TypeLogRate,
		alertrule.TypeNewIssue,
		alertrule.TypeAbsence,
		alertrule.TypePercentChange,
	}
	assert.Equal(t, wantNames, alertrule.RuleTypeNames())

	specs := alertrule.RuleTypes()
	require.Len(t, specs, len(wantNames))

	// Build the authoritative set of YAML field tags on AlertRuleEntry.
	entryType := reflect.TypeFor[alertrule.AlertRuleEntry]()
	validYAMLFields := make(map[string]struct{}, entryType.NumField())
	for field := range entryType.Fields() {
		yamlTag, ok := field.Tag.Lookup("yaml")
		require.True(t, ok, "AlertRuleEntry.%s missing yaml tag", field.Name)
		yamlName := strings.Split(yamlTag, ",")[0]
		validYAMLFields[yamlName] = struct{}{}
	}

	for index, spec := range specs {
		assert.Equal(t, wantNames[index], spec.Name)
		assert.NotNil(t, spec.Validate, "spec %s must have a Validate function", spec.Name)

		seen := make(map[string]struct{})
		for _, field := range spec.RequiredFields {
			assert.Contains(t, validYAMLFields, field, "spec %s required field %q not on AlertRuleEntry", spec.Name, field)
			assert.NotContains(t, seen, field, "spec %s duplicate field %q", spec.Name, field)
			seen[field] = struct{}{}
		}
		for _, field := range spec.OptionalFields {
			assert.Contains(t, validYAMLFields, field, "spec %s optional field %q not on AlertRuleEntry", spec.Name, field)
			assert.NotContains(t, seen, field, "spec %s field %q listed in both required and optional", spec.Name, field)
			seen[field] = struct{}{}
		}

		lookedUp, ok := alertrule.RuleTypeByName(spec.Name)
		require.True(t, ok)
		assert.Equal(t, spec.Name, lookedUp.Name)
		assert.Equal(t, spec.RequiredFields, lookedUp.RequiredFields)
		assert.Equal(t, spec.OptionalFields, lookedUp.OptionalFields)
		assert.Equal(t, spec.DefaultWindow, lookedUp.DefaultWindow)
	}

	_, ok := alertrule.RuleTypeByName("nonexistent")
	assert.False(t, ok)

	// TypeSeasonalBaseline is exported for Part 1 schema/validation preparation
	// and is not registered in RuleTypes until evaluator wiring lands in Part 2.
	assert.Equal(t, "seasonal_baseline", alertrule.TypeSeasonalBaseline)
	_, ok = alertrule.RuleTypeByName(alertrule.TypeSeasonalBaseline)
	assert.False(t, ok)

	// Verify expected default windows on registered rule types.
	mt, _ := alertrule.RuleTypeByName(alertrule.TypeMetricThreshold)
	assert.Equal(t, time.Minute, mt.DefaultWindow)
	lr, _ := alertrule.RuleTypeByName(alertrule.TypeLogRate)
	assert.Equal(t, time.Minute, lr.DefaultWindow)
	ni, _ := alertrule.RuleTypeByName(alertrule.TypeNewIssue)
	assert.Equal(t, time.Duration(0), ni.DefaultWindow)
	ab, _ := alertrule.RuleTypeByName(alertrule.TypeAbsence)
	assert.Equal(t, time.Duration(0), ab.DefaultWindow)
	pc, ok := alertrule.RuleTypeByName(alertrule.TypePercentChange)
	require.True(t, ok)
	assert.Equal(t, time.Minute, pc.DefaultWindow)
}

func TestRegistryAccessorsReturnImmutableCopies(t *testing.T) {
	t.Parallel()

	specs := alertrule.RuleTypes()
	specs[0].Name = "mutated"
	specs[0].RequiredFields[0] = "mutated"
	specs[0].OptionalFields[0] = "mutated"

	names := alertrule.RuleTypeNames()
	names[0] = "mutated"

	byName, ok := alertrule.RuleTypeByName(alertrule.TypeMetricThreshold)
	require.True(t, ok)
	byName.RequiredFields[0] = "mutated"
	byName.OptionalFields[0] = "mutated"

	ops := alertrule.ComparisonOperators()
	ops[0] = "mutated"

	baselines := alertrule.Baselines()
	baselines[0] = "mutated"

	baselineAggs := alertrule.BaselineAggs()
	baselineAggs[0] = "mutated"

	// Subsequent reads must be completely unaffected.
	freshSpecs := alertrule.RuleTypes()
	assert.Equal(t, alertrule.TypeMetricThreshold, freshSpecs[0].Name)
	assert.Equal(t, "id", freshSpecs[0].RequiredFields[0])
	assert.Equal(t, "severity", freshSpecs[0].OptionalFields[0])

	assert.Equal(t, alertrule.TypeMetricThreshold, alertrule.RuleTypeNames()[0])

	freshByName, ok := alertrule.RuleTypeByName(alertrule.TypeMetricThreshold)
	require.True(t, ok)
	assert.Equal(t, "id", freshByName.RequiredFields[0])
	assert.Equal(t, "severity", freshByName.OptionalFields[0])

	assert.Equal(t, []string{">", ">=", "<", "<=", "=="}, alertrule.ComparisonOperators())
	assert.Equal(t, []string{alertrule.BaselinePrevious, alertrule.BaselineLag}, alertrule.Baselines())
	assert.Equal(t, []string{alertrule.BaselineAggMedian, alertrule.BaselineAggAvg}, alertrule.BaselineAggs())
}

func TestNormalizeRuleTypeLabel(t *testing.T) {
	t.Parallel()

	for _, name := range alertrule.RuleTypeNames() {
		assert.Equal(t, name, alertrule.NormalizeRuleTypeLabel(name))
	}
	for _, unknown := range []string{"", "other", "anomaly", "METRIC_THRESHOLD", "metric_threshold "} {
		assert.Equal(t, alertrule.UnknownRuleTypeLabel, alertrule.NormalizeRuleTypeLabel(unknown))
		assert.Equal(t, "other", alertrule.NormalizeRuleTypeLabel(unknown))
	}
}

func TestComparisonOperators(t *testing.T) {
	t.Parallel()

	for _, op := range []string{">", ">=", "<", "<=", "=="} {
		assert.True(t, alertrule.IsValidComparisonOperator(op), "operator %q should be valid", op)
	}
	for _, op := range []string{"", "=", "!=", "~=", "gt", "> ", " >"} {
		assert.False(t, alertrule.IsValidComparisonOperator(op), "operator %q should be invalid", op)
	}
}

func TestBaselines(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"previous", "lag"}, alertrule.Baselines())
	for _, baseline := range []string{alertrule.BaselinePrevious, alertrule.BaselineLag} {
		assert.True(t, alertrule.IsValidBaseline(baseline), "baseline %q should be valid", baseline)
	}
	for _, baseline := range []string{"", "PREVIOUS", "LAG", "previous ", " lag", "seasonal"} {
		assert.False(t, alertrule.IsValidBaseline(baseline), "baseline %q should be invalid", baseline)
	}
}

func TestBaselineAggs(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"median", "avg"}, alertrule.BaselineAggs())
	for _, agg := range []string{alertrule.BaselineAggMedian, alertrule.BaselineAggAvg} {
		assert.True(t, alertrule.IsValidBaselineAgg(agg), "baseline_agg %q should be valid", agg)
	}
	for _, agg := range []string{"", "MEDIAN", "AVG", "median ", " avg", "mean", "p95"} {
		assert.False(t, alertrule.IsValidBaselineAgg(agg), "baseline_agg %q should be invalid", agg)
	}
}

func TestIdentifiersAndQualifyRuleID(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "oakhaven-server/high-error-rate", alertrule.QualifyRuleID("oakhaven-server", "high-error-rate"))

	validIDs := []string{
		"a",
		"0",
		"game-server",
		"game_server_1",
		"a" + strings.Repeat("b", 63),
	}
	for _, id := range validIDs {
		assert.True(t, alertrule.IsValidIdentifier(id), "identifier %q should be valid", id)
	}

	invalidIDs := []string{
		"",
		" ",
		"UpperCase",
		"-leading-hyphen",
		"_leading_underscore",
		"has/slash",
		"has.dot",
		"has space",
		"a" + strings.Repeat("b", 64),
	}
	for _, id := range invalidIDs {
		assert.False(t, alertrule.IsValidIdentifier(id), "identifier %q should be invalid", id)
	}
}
