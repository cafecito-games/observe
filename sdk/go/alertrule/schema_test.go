// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrule_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
)

func TestAlertRuleEntrySchemaContract(t *testing.T) {
	t.Parallel()

	type expectedField struct {
		name    string
		typ     reflect.Type
		yamlTag string
		hasJSON bool
		jsonTag string
	}

	stringType := reflect.TypeFor[string]()
	stringPtrType := reflect.TypeFor[*string]()
	durationType := reflect.TypeFor[time.Duration]()
	durationPtrType := reflect.TypeFor[*time.Duration]()
	stringMapType := reflect.TypeFor[map[string]string]()
	stringSliceType := reflect.TypeFor[[]string]()
	float64Type := reflect.TypeFor[float64]()
	float64PtrType := reflect.TypeFor[*float64]()
	intPtrType := reflect.TypeFor[*int]()
	int64PtrType := reflect.TypeFor[*int64]()
	boolType := reflect.TypeFor[bool]()

	wantFields := []expectedField{
		{name: "ID", typ: stringType, yamlTag: "id", hasJSON: false},
		{name: "Type", typ: stringType, yamlTag: "type", hasJSON: false},
		{name: "Severity", typ: stringType, yamlTag: "severity", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Project", typ: stringType, yamlTag: "project", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Metric", typ: stringType, yamlTag: "metric", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Agg", typ: stringType, yamlTag: "agg", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Window", typ: durationType, yamlTag: "window", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Where", typ: stringMapType, yamlTag: "where", hasJSON: true, jsonTag: ",omitempty"},
		{name: "GroupBy", typ: stringSliceType, yamlTag: "group_by", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Op", typ: stringType, yamlTag: "op", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Threshold", typ: float64Type, yamlTag: "threshold", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Levels", typ: stringSliceType, yamlTag: "levels", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Service", typ: stringType, yamlTag: "service", hasJSON: true, jsonTag: ",omitempty"},
		{name: "ServerID", typ: stringType, yamlTag: "server_id", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Search", typ: stringType, yamlTag: "q", hasJSON: true, jsonTag: ",omitempty"},
		{name: "For", typ: durationType, yamlTag: "for", hasJSON: true, jsonTag: ",omitempty"},
		{name: "RepeatInterval", typ: durationType, yamlTag: "repeat_interval", hasJSON: true, jsonTag: ",omitempty"},
		{name: "NotifyResolved", typ: boolType, yamlTag: "notify_resolved", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Notify", typ: stringType, yamlTag: "notify", hasJSON: true, jsonTag: ",omitempty"},
		{name: "MentionRoleID", typ: stringType, yamlTag: "mention_role_id", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Baseline", typ: stringType, yamlTag: "baseline", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Lag", typ: durationPtrType, yamlTag: "lag", hasJSON: true, jsonTag: ",omitempty"},
		{name: "ChangePercent", typ: float64PtrType, yamlTag: "change_percent", hasJSON: true, jsonTag: ",omitempty"},
		{name: "MinSamples", typ: int64PtrType, yamlTag: "min_samples", hasJSON: true, jsonTag: ",omitempty"},
		{name: "MinBaselineSamples", typ: int64PtrType, yamlTag: "min_baseline_samples", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Floor", typ: float64PtrType, yamlTag: "floor", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Period", typ: durationPtrType, yamlTag: "period", hasJSON: true, jsonTag: ",omitempty"},
		{name: "Periods", typ: intPtrType, yamlTag: "periods", hasJSON: true, jsonTag: ",omitempty"},
		{name: "BaselineAgg", typ: stringPtrType, yamlTag: "baseline_agg", hasJSON: true, jsonTag: ",omitempty"},
		{name: "BandPercent", typ: float64PtrType, yamlTag: "band_percent", hasJSON: true, jsonTag: ",omitempty"},
		{name: "BandAbsolute", typ: float64PtrType, yamlTag: "band_absolute", hasJSON: true, jsonTag: ",omitempty"},
		{name: "MinPeriods", typ: intPtrType, yamlTag: "min_periods", hasJSON: true, jsonTag: ",omitempty"},
	}

	entryType := reflect.TypeFor[alertrule.AlertRuleEntry]()
	assert.Equal(t, "AlertRuleEntry", entryType.Name())
	require.Equal(t, len(wantFields), entryType.NumField())

	for index, want := range wantFields {
		field := entryType.Field(index)
		assert.Equal(t, want.name, field.Name, "field[%d] name", index)
		assert.Equal(t, want.typ, field.Type, "field %s type", want.name)

		yamlTag, hasYAML := field.Tag.Lookup("yaml")
		assert.True(t, hasYAML, "field %s must have yaml tag", want.name)
		assert.Equal(t, want.yamlTag, yamlTag, "field %s yaml tag", want.name)

		jsonTag, hasJSON := field.Tag.Lookup("json")
		assert.Equal(t, want.hasJSON, hasJSON, "field %s json tag presence", want.name)
		if want.hasJSON {
			assert.Equal(t, want.jsonTag, jsonTag, "field %s json tag", want.name)
		}
	}

	fileType := reflect.TypeFor[alertrule.RuleSetFile]()
	wantFileFields := []struct {
		name    string
		yamlTag string
		jsonTag string
	}{
		{name: "RuleSet", yamlTag: "ruleset", jsonTag: "ruleset"},
		{name: "Project", yamlTag: "project", jsonTag: "project,omitempty"},
		{name: "Notify", yamlTag: "notify", jsonTag: "notify,omitempty"},
		{name: "Rules", yamlTag: "rules", jsonTag: "rules"},
	}
	require.Equal(t, len(wantFileFields), fileType.NumField())
	for index, want := range wantFileFields {
		field := fileType.Field(index)
		assert.Equal(t, want.name, field.Name)
		assert.Equal(t, want.yamlTag, field.Tag.Get("yaml"))
		assert.Equal(t, want.jsonTag, field.Tag.Get("json"))
	}
}

func TestAlertRuleEntryJSONRoundTripWireShape(t *testing.T) {
	t.Parallel()

	t.Run("full rule encodes capitalized wire names and nanoseconds", func(t *testing.T) {
		t.Parallel()

		lag := 24 * time.Hour
		changePercent := 100.0
		minSamples := int64(20)
		minBaselineSamples := int64(15)
		floor := 5.5
		period := 168 * time.Hour
		periods := 4
		baselineAgg := alertrule.BaselineAggAvg
		bandPercent := 50.0
		bandAbsolute := 25.5
		minPeriods := 3
		input := alertrule.AlertRuleEntry{
			ID:                 "tick-overrun-p99",
			Type:               alertrule.TypeMetricThreshold,
			Severity:           "critical",
			Project:            "game-server",
			Metric:             "game.tick.duration_ms",
			Agg:                "p99",
			Window:             2 * time.Minute,
			Where:              map[string]string{"service": "gameserver"},
			GroupBy:            []string{"server_id"},
			Op:                 ">",
			Threshold:          45.5,
			Levels:             []string{"error", "fatal"},
			Service:            "gameserver",
			ServerID:           "node-1",
			Search:             "timeout",
			For:                3 * time.Minute,
			RepeatInterval:     30 * time.Minute,
			NotifyResolved:     true,
			Notify:             "game-alerts",
			MentionRoleID:      "123456",
			Baseline:           alertrule.BaselineLag,
			Lag:                &lag,
			ChangePercent:      &changePercent,
			MinSamples:         &minSamples,
			MinBaselineSamples: &minBaselineSamples,
			Floor:              &floor,
			Period:             &period,
			Periods:            &periods,
			BaselineAgg:        &baselineAgg,
			BandPercent:        &bandPercent,
			BandAbsolute:       &bandAbsolute,
			MinPeriods:         &minPeriods,
		}

		raw, err := json.Marshal(input)
		require.NoError(t, err)

		var wire map[string]any
		require.NoError(t, json.Unmarshal(raw, &wire))

		assert.Equal(t, "tick-overrun-p99", wire["ID"])
		assert.Equal(t, "metric_threshold", wire["Type"])
		assert.Equal(t, "critical", wire["Severity"])
		assert.Equal(t, "game-server", wire["Project"])
		assert.Equal(t, "game.tick.duration_ms", wire["Metric"])
		assert.Equal(t, "p99", wire["Agg"])
		assert.Equal(t, float64((2 * time.Minute).Nanoseconds()), wire["Window"])
		assert.Equal(t, map[string]any{"service": "gameserver"}, wire["Where"])
		assert.Equal(t, []any{"server_id"}, wire["GroupBy"])
		assert.Equal(t, ">", wire["Op"])
		assert.Equal(t, 45.5, wire["Threshold"])
		assert.Equal(t, []any{"error", "fatal"}, wire["Levels"])
		assert.Equal(t, "gameserver", wire["Service"])
		assert.Equal(t, "node-1", wire["ServerID"])
		assert.Equal(t, "timeout", wire["Search"])
		assert.Equal(t, float64((3 * time.Minute).Nanoseconds()), wire["For"])
		assert.Equal(t, float64((30 * time.Minute).Nanoseconds()), wire["RepeatInterval"])
		assert.Equal(t, true, wire["NotifyResolved"])
		assert.Equal(t, "game-alerts", wire["Notify"])
		assert.Equal(t, "123456", wire["MentionRoleID"])
		assert.Equal(t, "lag", wire["Baseline"])
		assert.Equal(t, float64((24 * time.Hour).Nanoseconds()), wire["Lag"])
		assert.Equal(t, 100.0, wire["ChangePercent"])
		assert.Equal(t, float64(20), wire["MinSamples"])
		assert.Equal(t, float64(15), wire["MinBaselineSamples"])
		assert.Equal(t, 5.5, wire["Floor"])
		assert.Equal(t, float64((168 * time.Hour).Nanoseconds()), wire["Period"])
		assert.Equal(t, float64(4), wire["Periods"])
		assert.Equal(t, "avg", wire["BaselineAgg"])
		assert.Equal(t, 50.0, wire["BandPercent"])
		assert.Equal(t, 25.5, wire["BandAbsolute"])
		assert.Equal(t, float64(3), wire["MinPeriods"])

		var decoded alertrule.AlertRuleEntry
		require.NoError(t, json.Unmarshal(raw, &decoded))
		assert.Equal(t, input, decoded)
	})

	t.Run("explicit zero pointers are preserved in JSON round-trip", func(t *testing.T) {
		t.Parallel()

		zeroDuration := time.Duration(0)
		zeroFloat := 0.0
		zeroInt := int(0)
		zeroInt64 := int64(0)
		emptyString := ""
		input := alertrule.AlertRuleEntry{
			ID:                 "zero-guards",
			Type:               alertrule.TypePercentChange,
			Baseline:           alertrule.BaselinePrevious,
			Lag:                &zeroDuration,
			ChangePercent:      &zeroFloat,
			MinSamples:         &zeroInt64,
			MinBaselineSamples: &zeroInt64,
			Floor:              &zeroFloat,
			Period:             &zeroDuration,
			Periods:            &zeroInt,
			BaselineAgg:        &emptyString,
			BandPercent:        &zeroFloat,
			BandAbsolute:       &zeroFloat,
			MinPeriods:         &zeroInt,
		}

		raw, err := json.Marshal(input)
		require.NoError(t, err)

		var wire map[string]any
		require.NoError(t, json.Unmarshal(raw, &wire))
		assert.Contains(t, wire, "Lag")
		assert.Contains(t, wire, "ChangePercent")
		assert.Contains(t, wire, "MinSamples")
		assert.Contains(t, wire, "MinBaselineSamples")
		assert.Contains(t, wire, "Floor")
		assert.Contains(t, wire, "Period")
		assert.Contains(t, wire, "Periods")
		assert.Contains(t, wire, "BaselineAgg")
		assert.Contains(t, wire, "BandPercent")
		assert.Contains(t, wire, "BandAbsolute")
		assert.Contains(t, wire, "MinPeriods")
		assert.Equal(t, float64(0), wire["Lag"])
		assert.Equal(t, float64(0), wire["ChangePercent"])
		assert.Equal(t, float64(0), wire["MinSamples"])
		assert.Equal(t, float64(0), wire["MinBaselineSamples"])
		assert.Equal(t, float64(0), wire["Floor"])
		assert.Equal(t, float64(0), wire["Period"])
		assert.Equal(t, float64(0), wire["Periods"])
		assert.Equal(t, "", wire["BaselineAgg"])
		assert.Equal(t, float64(0), wire["BandPercent"])
		assert.Equal(t, float64(0), wire["BandAbsolute"])
		assert.Equal(t, float64(0), wire["MinPeriods"])

		var decoded alertrule.AlertRuleEntry
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.NotNil(t, decoded.Lag)
		require.NotNil(t, decoded.ChangePercent)
		require.NotNil(t, decoded.MinSamples)
		require.NotNil(t, decoded.MinBaselineSamples)
		require.NotNil(t, decoded.Floor)
		require.NotNil(t, decoded.Period)
		require.NotNil(t, decoded.Periods)
		require.NotNil(t, decoded.BaselineAgg)
		require.NotNil(t, decoded.BandPercent)
		require.NotNil(t, decoded.BandAbsolute)
		require.NotNil(t, decoded.MinPeriods)
		assert.Equal(t, time.Duration(0), *decoded.Lag)
		assert.Equal(t, 0.0, *decoded.ChangePercent)
		assert.Equal(t, int64(0), *decoded.MinSamples)
		assert.Equal(t, int64(0), *decoded.MinBaselineSamples)
		assert.Equal(t, 0.0, *decoded.Floor)
		assert.Equal(t, time.Duration(0), *decoded.Period)
		assert.Equal(t, 0, *decoded.Periods)
		assert.Equal(t, "", *decoded.BaselineAgg)
		assert.Equal(t, 0.0, *decoded.BandPercent)
		assert.Equal(t, 0.0, *decoded.BandAbsolute)
		assert.Equal(t, 0, *decoded.MinPeriods)
	})

	t.Run("minimal rule omits empty optional fields but keeps ID and Type", func(t *testing.T) {
		t.Parallel()

		raw, err := json.Marshal(alertrule.AlertRuleEntry{
			ID:   "new-crash",
			Type: alertrule.TypeNewIssue,
		})
		require.NoError(t, err)

		var wire map[string]any
		require.NoError(t, json.Unmarshal(raw, &wire))
		assert.Equal(t, map[string]any{
			"ID":   "new-crash",
			"Type": "new_issue",
		}, wire)
	})
}

func TestApplyDefaultsAndIdempotency(t *testing.T) {
	t.Parallel()

	t.Run("nil pointer and nil receiver are safe", func(t *testing.T) {
		t.Parallel()

		alertrule.ApplyRuleDefaults(nil)
		var nilFile *alertrule.RuleSetFile
		nilFile.ApplyDefaults()
	})

	t.Run("defaults per rule type and idempotency", func(t *testing.T) {
		t.Parallel()

		rules := []alertrule.AlertRuleEntry{
			{ID: "metric-rule", Type: alertrule.TypeMetricThreshold, Metric: "m", Agg: "p99", Op: ">"},
			{ID: "log-rule", Type: alertrule.TypeLogRate, Op: ">="},
			{ID: "issue-rule", Type: alertrule.TypeNewIssue},
			{ID: "absence-rule", Type: alertrule.TypeAbsence, Metric: "heartbeat"},
			{
				ID:             "explicit-rule",
				Type:           alertrule.TypeMetricThreshold,
				Severity:       "critical",
				Metric:         "m",
				Agg:            "avg",
				Op:             "<",
				Window:         5 * time.Minute,
				RepeatInterval: 30 * time.Minute,
			},
			{
				ID:             "negative-durations",
				Type:           alertrule.TypeLogRate,
				Op:             ">",
				Window:         -time.Second,
				RepeatInterval: -time.Minute,
			},
			{ID: "unknown-type", Type: "future_type"},
		}

		alertrule.ApplyDefaults(rules)
		afterFirst := append([]alertrule.AlertRuleEntry(nil), rules...)

		// Verify defaults applied on the first pass.
		assert.Equal(t, alertrule.DefaultSeverity, rules[0].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, rules[0].RepeatInterval)
		assert.Equal(t, alertrule.DefaultWindow, rules[0].Window)

		assert.Equal(t, alertrule.DefaultSeverity, rules[1].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, rules[1].RepeatInterval)
		assert.Equal(t, alertrule.DefaultWindow, rules[1].Window)

		assert.Equal(t, alertrule.DefaultSeverity, rules[2].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, rules[2].RepeatInterval)
		assert.Equal(t, time.Duration(0), rules[2].Window)

		assert.Equal(t, alertrule.DefaultSeverity, rules[3].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, rules[3].RepeatInterval)
		assert.Equal(t, time.Duration(0), rules[3].Window)

		assert.Equal(t, "critical", rules[4].Severity)
		assert.Equal(t, 5*time.Minute, rules[4].Window)
		assert.Equal(t, 30*time.Minute, rules[4].RepeatInterval)

		// Negative durations must not be masked by defaults.
		assert.Equal(t, -time.Second, rules[5].Window)
		assert.Equal(t, -time.Minute, rules[5].RepeatInterval)

		// Unknown type gets severity and repeat_interval but no window default.
		assert.Equal(t, alertrule.DefaultSeverity, rules[6].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, rules[6].RepeatInterval)
		assert.Equal(t, time.Duration(0), rules[6].Window)

		// Existing rule types leave percent_change and seasonal_baseline fields unset.
		assert.Nil(t, rules[0].Lag)
		assert.Nil(t, rules[0].MinSamples)
		assert.Nil(t, rules[0].MinBaselineSamples)
		assert.Nil(t, rules[0].Floor)
		assert.Nil(t, rules[0].Period)
		assert.Nil(t, rules[0].Periods)
		assert.Nil(t, rules[0].BaselineAgg)
		assert.Nil(t, rules[0].BandPercent)
		assert.Nil(t, rules[0].BandAbsolute)
		assert.Nil(t, rules[0].MinPeriods)
		assert.Nil(t, rules[1].MinSamples)
		assert.Nil(t, rules[1].MinBaselineSamples)
		assert.Nil(t, rules[1].BaselineAgg)
		assert.Nil(t, rules[2].MinSamples)
		assert.Nil(t, rules[2].MinBaselineSamples)
		assert.Nil(t, rules[2].BaselineAgg)
		assert.Nil(t, rules[3].MinSamples)
		assert.Nil(t, rules[3].MinBaselineSamples)
		assert.Nil(t, rules[3].BaselineAgg)
		assert.Nil(t, rules[6].MinSamples)
		assert.Nil(t, rules[6].MinBaselineSamples)
		assert.Nil(t, rules[6].BaselineAgg)

		// Second pass must be a no-op.
		alertrule.ApplyDefaults(rules)
		assert.Equal(t, afterFirst, rules)
	})

	t.Run("percent_change defaults, explicit zero opt-out, negative preservation, and idempotency", func(t *testing.T) {
		t.Parallel()

		explicitLag := 24 * time.Hour
		explicitFloor := 2.5
		negFloor := -1.5
		zero := int64(0)
		negSamples := int64(-3)
		negBaselineSamples := int64(-7)
		explicitSamples := int64(25)
		explicitBaselineSamples := int64(50)
		changePct := 100.0

		rules := []alertrule.AlertRuleEntry{
			{
				ID:            "pc-defaults-a",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.duration_ms",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: &changePct,
			},
			{
				ID:            "pc-defaults-b",
				Type:          alertrule.TypePercentChange,
				Metric:        "http.duration_ms",
				Agg:           "p99",
				Baseline:      alertrule.BaselinePrevious,
				Op:            ">",
				ChangePercent: &changePct,
			},
			{
				ID:                 "pc-zero-optout",
				Type:               alertrule.TypePercentChange,
				Metric:             "http.duration_ms",
				Agg:                "p99",
				Baseline:           alertrule.BaselinePrevious,
				Op:                 ">",
				ChangePercent:      &changePct,
				MinSamples:         &zero,
				MinBaselineSamples: &zero,
			},
			{
				ID:                 "pc-explicit",
				Type:               alertrule.TypePercentChange,
				Severity:           "critical",
				Metric:             "http.duration_ms",
				Agg:                "p99",
				Window:             5 * time.Minute,
				Baseline:           alertrule.BaselineLag,
				Lag:                &explicitLag,
				Op:                 ">",
				ChangePercent:      &changePct,
				MinSamples:         &explicitSamples,
				MinBaselineSamples: &explicitBaselineSamples,
				Floor:              &explicitFloor,
				RepeatInterval:     15 * time.Minute,
			},
			{
				ID:                 "pc-negative",
				Type:               alertrule.TypePercentChange,
				Metric:             "http.duration_ms",
				Agg:                "p99",
				Window:             -time.Second,
				Baseline:           alertrule.BaselinePrevious,
				Op:                 ">",
				ChangePercent:      &changePct,
				MinSamples:         &negSamples,
				MinBaselineSamples: &negBaselineSamples,
				Floor:              &negFloor,
			},
		}

		alertrule.ApplyDefaults(rules)

		// Defaulted percent_change rule gets window and sample guard defaults.
		assert.Equal(t, alertrule.DefaultSeverity, rules[0].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, rules[0].RepeatInterval)
		assert.Equal(t, alertrule.DefaultWindow, rules[0].Window)
		require.NotNil(t, rules[0].MinSamples)
		require.NotNil(t, rules[0].MinBaselineSamples)
		assert.Equal(t, alertrule.DefaultMinSamples, *rules[0].MinSamples)
		assert.Equal(t, alertrule.DefaultMinBaselineSamples, *rules[0].MinBaselineSamples)
		assert.Nil(t, rules[0].Floor)

		// Defaulted pointers are independent across rules.
		require.NotNil(t, rules[1].MinSamples)
		require.NotNil(t, rules[1].MinBaselineSamples)
		assert.NotSame(t, rules[0].MinSamples, rules[1].MinSamples)
		assert.NotSame(t, rules[0].MinBaselineSamples, rules[1].MinBaselineSamples)

		// Explicit zero opt-out survives ApplyDefaults.
		require.NotNil(t, rules[2].MinSamples)
		require.NotNil(t, rules[2].MinBaselineSamples)
		assert.Equal(t, int64(0), *rules[2].MinSamples)
		assert.Equal(t, int64(0), *rules[2].MinBaselineSamples)
		assert.Equal(t, alertrule.DefaultWindow, rules[2].Window)

		// Explicit positive values are preserved.
		assert.Equal(t, "critical", rules[3].Severity)
		assert.Equal(t, 5*time.Minute, rules[3].Window)
		assert.Equal(t, 15*time.Minute, rules[3].RepeatInterval)
		assert.Equal(t, int64(25), *rules[3].MinSamples)
		assert.Equal(t, int64(50), *rules[3].MinBaselineSamples)
		require.NotNil(t, rules[3].Floor)
		assert.Equal(t, 2.5, *rules[3].Floor)

		// Negative values are left intact for validation to reject.
		assert.Equal(t, -time.Second, rules[4].Window)
		assert.Equal(t, int64(-3), *rules[4].MinSamples)
		assert.Equal(t, int64(-7), *rules[4].MinBaselineSamples)
		require.NotNil(t, rules[4].Floor)
		assert.Equal(t, -1.5, *rules[4].Floor)

		// Second pass must be strictly idempotent, including explicit zero opt-outs.
		alertrule.ApplyDefaults(rules)
		assert.Equal(t, alertrule.DefaultMinSamples, *rules[0].MinSamples)
		assert.Equal(t, alertrule.DefaultMinBaselineSamples, *rules[0].MinBaselineSamples)
		assert.Equal(t, int64(0), *rules[2].MinSamples)
		assert.Equal(t, int64(0), *rules[2].MinBaselineSamples)
		assert.Equal(t, int64(25), *rules[3].MinSamples)
		assert.Equal(t, int64(50), *rules[3].MinBaselineSamples)
		assert.Equal(t, int64(-3), *rules[4].MinSamples)
		assert.Equal(t, int64(-7), *rules[4].MinBaselineSamples)
	})

	t.Run("seasonal_baseline defaults, explicit zero opt-out, negative preservation, and idempotency", func(t *testing.T) {
		t.Parallel()

		weekly := 168 * time.Hour
		negPeriod := -time.Hour
		fourPeriods := 4
		negPeriods := -2
		threeMinPeriods := 3
		negMinPeriods := -1
		bandPct := 50.0
		negBandPct := -10.0
		explicitFloor := 5.0
		negFloor := -2.0
		zero := int64(0)
		negSamples := int64(-3)
		negBaselineSamples := int64(-7)
		explicitSamples := int64(25)
		explicitBaselineSamples := int64(50)

		explicitAvg := alertrule.BaselineAggAvg
		invalidAgg := "mean"
		emptyAgg := ""

		rules := []alertrule.AlertRuleEntry{
			{
				ID:          "sb-defaults-a",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      &weekly,
				Periods:     &fourPeriods,
				BandPercent: &bandPct,
			},
			{
				ID:          "sb-defaults-b",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      &weekly,
				Periods:     &fourPeriods,
				BandPercent: &bandPct,
			},
			{
				ID:                 "sb-zero-optout",
				Type:               alertrule.TypeSeasonalBaseline,
				Metric:             "http.duration_ms",
				Agg:                "p95",
				Period:             &weekly,
				Periods:            &fourPeriods,
				BandPercent:        &bandPct,
				MinSamples:         &zero,
				MinBaselineSamples: &zero,
			},
			{
				ID:                 "sb-explicit",
				Type:               alertrule.TypeSeasonalBaseline,
				Severity:           "critical",
				Metric:             "http.duration_ms",
				Agg:                "p95",
				Window:             time.Hour,
				Period:             &weekly,
				Periods:            &fourPeriods,
				BaselineAgg:        &explicitAvg,
				BandPercent:        &bandPct,
				MinPeriods:         &threeMinPeriods,
				MinSamples:         &explicitSamples,
				MinBaselineSamples: &explicitBaselineSamples,
				Floor:              &explicitFloor,
				RepeatInterval:     15 * time.Minute,
			},
			{
				ID:                 "sb-negative-and-invalid-agg",
				Type:               alertrule.TypeSeasonalBaseline,
				Metric:             "http.duration_ms",
				Agg:                "p95",
				Window:             -time.Second,
				Period:             &negPeriod,
				Periods:            &negPeriods,
				BaselineAgg:        &invalidAgg,
				BandPercent:        &negBandPct,
				MinPeriods:         &negMinPeriods,
				MinSamples:         &negSamples,
				MinBaselineSamples: &negBaselineSamples,
				Floor:              &negFloor,
			},
			{
				ID:          "sb-explicit-empty-agg",
				Type:        alertrule.TypeSeasonalBaseline,
				Metric:      "http.duration_ms",
				Agg:         "p95",
				Period:      &weekly,
				Periods:     &fourPeriods,
				BaselineAgg: &emptyAgg,
				BandPercent: &bandPct,
			},
		}

		alertrule.ApplyDefaults(rules)

		// Defaulted seasonal_baseline rule gets window, baseline_agg, and sample guard defaults.
		assert.Equal(t, alertrule.DefaultSeverity, rules[0].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, rules[0].RepeatInterval)
		assert.Equal(t, alertrule.DefaultWindow, rules[0].Window)
		require.NotNil(t, rules[0].BaselineAgg)
		assert.Equal(t, alertrule.DefaultBaselineAgg, *rules[0].BaselineAgg)
		require.NotNil(t, rules[0].MinSamples)
		require.NotNil(t, rules[0].MinBaselineSamples)
		assert.Equal(t, alertrule.DefaultMinSamples, *rules[0].MinSamples)
		assert.Equal(t, alertrule.DefaultMinBaselineSamples, *rules[0].MinBaselineSamples)
		assert.Nil(t, rules[0].Floor)
		assert.Nil(t, rules[0].MinPeriods)

		// Defaulted pointers are independent across rules.
		require.NotNil(t, rules[1].BaselineAgg)
		require.NotNil(t, rules[1].MinSamples)
		require.NotNil(t, rules[1].MinBaselineSamples)
		assert.NotSame(t, rules[0].BaselineAgg, rules[1].BaselineAgg)
		assert.NotSame(t, rules[0].MinSamples, rules[1].MinSamples)
		assert.NotSame(t, rules[0].MinBaselineSamples, rules[1].MinBaselineSamples)

		// Explicit zero opt-out survives ApplyDefaults.
		require.NotNil(t, rules[2].BaselineAgg)
		require.NotNil(t, rules[2].MinSamples)
		require.NotNil(t, rules[2].MinBaselineSamples)
		assert.Equal(t, int64(0), *rules[2].MinSamples)
		assert.Equal(t, int64(0), *rules[2].MinBaselineSamples)
		assert.Equal(t, alertrule.DefaultBaselineAgg, *rules[2].BaselineAgg)
		assert.Equal(t, alertrule.DefaultWindow, rules[2].Window)

		// Explicit values are preserved.
		assert.Equal(t, "critical", rules[3].Severity)
		assert.Equal(t, time.Hour, rules[3].Window)
		assert.Equal(t, 15*time.Minute, rules[3].RepeatInterval)
		require.NotNil(t, rules[3].BaselineAgg)
		assert.Equal(t, alertrule.BaselineAggAvg, *rules[3].BaselineAgg)
		require.NotNil(t, rules[3].MinPeriods)
		assert.Equal(t, 3, *rules[3].MinPeriods)
		assert.Equal(t, int64(25), *rules[3].MinSamples)
		assert.Equal(t, int64(50), *rules[3].MinBaselineSamples)
		require.NotNil(t, rules[3].Floor)
		assert.Equal(t, 5.0, *rules[3].Floor)

		// Negative values, invalid baseline_agg, and explicit empty baseline_agg are left intact for validation to reject.
		assert.Equal(t, -time.Second, rules[4].Window)
		assert.Equal(t, -time.Hour, *rules[4].Period)
		assert.Equal(t, -2, *rules[4].Periods)
		require.NotNil(t, rules[4].BaselineAgg)
		assert.Equal(t, "mean", *rules[4].BaselineAgg)
		assert.Equal(t, -10.0, *rules[4].BandPercent)
		assert.Equal(t, -1, *rules[4].MinPeriods)
		assert.Equal(t, int64(-3), *rules[4].MinSamples)
		assert.Equal(t, int64(-7), *rules[4].MinBaselineSamples)
		assert.Equal(t, -2.0, *rules[4].Floor)

		require.NotNil(t, rules[5].BaselineAgg)
		assert.Equal(t, "", *rules[5].BaselineAgg)

		// Second pass must be strictly idempotent.
		alertrule.ApplyDefaults(rules)
		assert.Equal(t, alertrule.DefaultBaselineAgg, *rules[0].BaselineAgg)
		assert.Equal(t, alertrule.DefaultMinSamples, *rules[0].MinSamples)
		assert.Equal(t, alertrule.DefaultMinBaselineSamples, *rules[0].MinBaselineSamples)
		assert.Equal(t, int64(0), *rules[2].MinSamples)
		assert.Equal(t, int64(0), *rules[2].MinBaselineSamples)
		assert.Equal(t, alertrule.BaselineAggAvg, *rules[3].BaselineAgg)
		assert.Equal(t, "mean", *rules[4].BaselineAgg)
		assert.Equal(t, "", *rules[5].BaselineAgg)
	})

	t.Run("RuleSetFile.ApplyDefaults propagates top-level fields idempotently", func(t *testing.T) {
		t.Parallel()

		zero := int64(0)
		changePct := 50.0
		weekly := 168 * time.Hour
		fourPeriods := 4
		bandPct := 40.0
		file := alertrule.RuleSetFile{
			RuleSet: "game-server",
			Project: "oakhaven",
			Notify:  "game-alerts",
			Rules: []alertrule.AlertRuleEntry{
				{ID: "inherits-both", Type: alertrule.TypeNewIssue},
				{ID: "overrides-both", Type: alertrule.TypeLogRate, Project: "worker", Notify: "infra", Op: ">"},
				{
					ID:            "relative-spike",
					Type:          alertrule.TypePercentChange,
					Metric:        "game.tick.duration_ms",
					Agg:           "p99",
					Baseline:      alertrule.BaselinePrevious,
					Op:            ">",
					ChangePercent: &changePct,
					MinSamples:    &zero,
				},
				{
					ID:          "weekly-baseline",
					Type:        alertrule.TypeSeasonalBaseline,
					Metric:      "game.tick.duration_ms",
					Agg:         "p95",
					Period:      &weekly,
					Periods:     &fourPeriods,
					BandPercent: &bandPct,
					MinSamples:  &zero,
				},
			},
		}

		file.ApplyDefaults()
		assert.Equal(t, "oakhaven", file.Rules[0].Project)
		assert.Equal(t, "game-alerts", file.Rules[0].Notify)
		assert.Equal(t, alertrule.DefaultSeverity, file.Rules[0].Severity)
		assert.Equal(t, alertrule.DefaultRepeatInterval, file.Rules[0].RepeatInterval)

		assert.Equal(t, "worker", file.Rules[1].Project)
		assert.Equal(t, "infra", file.Rules[1].Notify)
		assert.Equal(t, alertrule.DefaultWindow, file.Rules[1].Window)

		assert.Equal(t, "oakhaven", file.Rules[2].Project)
		assert.Equal(t, "game-alerts", file.Rules[2].Notify)
		assert.Equal(t, alertrule.DefaultWindow, file.Rules[2].Window)
		require.NotNil(t, file.Rules[2].MinSamples)
		require.NotNil(t, file.Rules[2].MinBaselineSamples)
		assert.Equal(t, int64(0), *file.Rules[2].MinSamples)
		assert.Equal(t, alertrule.DefaultMinBaselineSamples, *file.Rules[2].MinBaselineSamples)

		assert.Equal(t, "oakhaven", file.Rules[3].Project)
		assert.Equal(t, "game-alerts", file.Rules[3].Notify)
		assert.Equal(t, alertrule.DefaultWindow, file.Rules[3].Window)
		require.NotNil(t, file.Rules[3].BaselineAgg)
		assert.Equal(t, alertrule.DefaultBaselineAgg, *file.Rules[3].BaselineAgg)
		require.NotNil(t, file.Rules[3].MinSamples)
		require.NotNil(t, file.Rules[3].MinBaselineSamples)
		assert.Equal(t, int64(0), *file.Rules[3].MinSamples)
		assert.Equal(t, alertrule.DefaultMinBaselineSamples, *file.Rules[3].MinBaselineSamples)

		snapshot := append([]alertrule.AlertRuleEntry(nil), file.Rules...)
		file.ApplyDefaults()
		assert.Equal(t, snapshot, file.Rules)
	})
}
