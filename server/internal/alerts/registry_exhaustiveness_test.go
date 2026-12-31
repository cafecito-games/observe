// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/server/internal/config"
)

func checkRegistryEvaluatorParity(registry []alertrule.RuleTypeSpec, handlers map[string]ruleEvalFunc) error {
	var errs []error

	registered := make(map[string]struct{}, len(registry))
	for _, spec := range registry {
		registered[spec.Name] = struct{}{}
		fn, ok := handlers[spec.Name]
		if !ok || fn == nil {
			errs = append(errs, fmt.Errorf("registered rule type %q has no evaluator handler", spec.Name))
		}
	}

	for name := range handlers {
		if _, ok := registered[name]; !ok {
			errs = append(errs, fmt.Errorf("evaluator handles unregistered rule type %q", name))
		}
	}

	return errors.Join(errs...)
}

func TestRuleTypeRegistryMatchesEvaluator(t *testing.T) {
	t.Parallel()

	effectiveHandlers := ruleEvaluators
	if os.Getenv("GOWORK") == "off" {
		for _, ruleType := range []string{alertrule.TypePercentChange, alertrule.TypeSeasonalBaseline} {
			if _, registered := alertrule.RuleTypeByName(ruleType); !registered {
				effectiveHandlers = maps.Clone(effectiveHandlers)
				delete(effectiveHandlers, ruleType)
			}
		}
	}

	require.NoError(t, checkRegistryEvaluatorParity(alertrule.RuleTypes(), effectiveHandlers))

	t.Run("detects registered type missing from evaluator", func(t *testing.T) {
		t.Parallel()

		withExtra := append(alertrule.RuleTypes(), alertrule.RuleTypeSpec{Name: "synthetic_missing_eval"})
		err := checkRegistryEvaluatorParity(withExtra, effectiveHandlers)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "synthetic_missing_eval")
	})

	t.Run("detects evaluator handler absent from registry", func(t *testing.T) {
		t.Parallel()

		withExtra := maps.Clone(effectiveHandlers)
		withExtra["synthetic_unregistered_eval"] = (*Evaluator).evaluateNewIssueLocked
		err := checkRegistryEvaluatorParity(alertrule.RuleTypes(), withExtra)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "synthetic_unregistered_eval")
	})

	t.Run("evaluateRuleLocked rejects unknown type", func(t *testing.T) {
		t.Parallel()

		eval := NewEvaluator(config.AlertsConfig{}, nil, nil, nil)
		err := eval.evaluateRuleLocked(context.Background(), config.AlertRuleEntry{
			ID:   "unknown-rule",
			Type: "synthetic_unregistered_eval",
		}, time.Now().UTC())
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported rule type "synthetic_unregistered_eval"`)
	})
}

func TestNormalizeRuleTypeLabelDerivedFromRegistry(t *testing.T) {
	t.Parallel()

	for _, spec := range alertrule.RuleTypes() {
		assert.Equal(t, spec.Name, normalizeRuleTypeLabel(spec.Name))
	}
	for _, unknown := range []string{"", "other", "anomaly", "METRIC_THRESHOLD", "metric_threshold "} {
		assert.Equal(t, alertrule.UnknownRuleTypeLabel, normalizeRuleTypeLabel(unknown))
		assert.Equal(t, "other", normalizeRuleTypeLabel(unknown))
	}
}

func TestCompareOpMatchesOperatorAllowlist(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		matchValue    float64
		mismatchValue float64
		threshold     float64
	}{
		">":  {matchValue: 11, mismatchValue: 10, threshold: 10},
		">=": {matchValue: 10, mismatchValue: 9, threshold: 10},
		"<":  {matchValue: 9, mismatchValue: 10, threshold: 10},
		"<=": {matchValue: 10, mismatchValue: 11, threshold: 10},
		"==": {matchValue: 10, mismatchValue: 11, threshold: 10},
	}

	for _, op := range alertrule.ComparisonOperators() {
		tc, ok := cases[op]
		require.True(t, ok, "operator %q in alertrule.ComparisonOperators() must be covered by compareOp", op)
		assert.True(t, compareOp(tc.matchValue, op, tc.threshold), "expected %v %s %v to be true", tc.matchValue, op, tc.threshold)
		assert.False(t, compareOp(tc.mismatchValue, op, tc.threshold), "expected %v %s %v to be false", tc.mismatchValue, op, tc.threshold)
	}

	for _, invalid := range []string{"", "!=", "=", "~=", "gt"} {
		assert.False(t, alertrule.IsValidComparisonOperator(invalid))
		assert.False(t, compareOp(10, invalid, 10), "invalid operator %q must return false", invalid)
	}
}
