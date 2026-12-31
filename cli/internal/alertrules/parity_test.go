// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alertrules_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/cli/internal/alertrules"
	"github.com/cafecito-games/observe/sdk/go/alertrule"
)

type parityExpectation struct {
	WantError        string `json:"want_error"`
	RequiresRuleType string `json:"requires_rule_type"`
}

func TestAlertRuleValidationParityCorpus(t *testing.T) {
	t.Parallel()

	corpusDir := filepath.Join("..", "..", "..", "sdk", "go", "alertrule", "testdata", "parity")
	rawExpected, err := os.ReadFile(filepath.Join(corpusDir, "expected.json"))
	require.NoError(t, err)

	var expected map[string]parityExpectation
	require.NoError(t, json.Unmarshal(rawExpected, &expected))
	require.GreaterOrEqual(t, len(expected), 12, "parity corpus must contain at least 12 documents")

	entries, err := os.ReadDir(corpusDir)
	require.NoError(t, err)

	var yamlFiles []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".yaml") {
			yamlFiles = append(yamlFiles, entry.Name())
		}
	}
	slices.Sort(yamlFiles)
	require.Len(t, yamlFiles, len(expected), "every .yaml file in parity corpus must have an expected.json entry")

	for _, fileName := range yamlFiles {
		tc, ok := expected[fileName]
		require.True(t, ok, "missing expected.json entry for %s", fileName)

		t.Run(fileName, func(t *testing.T) {
			t.Parallel()

			if tc.RequiresRuleType != "" && os.Getenv("GOWORK") == "off" {
				if _, registered := alertrule.RuleTypeByName(tc.RequiresRuleType); !registered {
					t.Skipf("rule type %q is not registered in the pinned sdk/go module during GOWORK=off", tc.RequiresRuleType)
				}
			}

			data, readErr := os.ReadFile(filepath.Join(corpusDir, fileName))
			require.NoError(t, readErr)

			parsed, parseErr := alertrules.ParseRuleSet(data)
			if tc.WantError == "" {
				require.NoError(t, parseErr)
				require.NoError(t, parsed.Validate())
			} else {
				require.Error(t, parseErr)
				assert.Equal(t, tc.WantError, parseErr.Error())
			}
		})
	}
}

func TestParseRuleSetDefaultsMatchSDK(t *testing.T) {
	t.Parallel()

	corpusFile := filepath.Join("..", "..", "..", "sdk", "go", "alertrule", "testdata", "parity", "01_valid_all_types.yaml")
	data, err := os.ReadFile(corpusFile)
	require.NoError(t, err)

	parsed, err := alertrules.ParseRuleSet(data)
	require.NoError(t, err)
	require.Len(t, parsed.Rules, 4)

	// metric_threshold inherits project, notify, severity, repeat_interval (1h), and window (1m).
	assert.Equal(t, "oakhaven", parsed.Rules[0].Project)
	assert.Equal(t, "game-alerts", parsed.Rules[0].Notify)
	assert.Equal(t, alertrule.DefaultSeverity, parsed.Rules[0].Severity)
	assert.Equal(t, alertrule.DefaultRepeatInterval, parsed.Rules[0].RepeatInterval)
	assert.Equal(t, alertrule.DefaultWindow, parsed.Rules[0].Window)

	// log_rate uses explicit overrides.
	assert.Equal(t, "infra-critical", parsed.Rules[1].Notify)
	assert.Equal(t, 5*time.Minute, parsed.Rules[1].Window)
	assert.Equal(t, 30*time.Minute, parsed.Rules[1].RepeatInterval)

	// absence leaves window 0 when omitted.
	assert.Equal(t, time.Duration(0), parsed.Rules[3].Window)
	assert.Equal(t, alertrule.DefaultRepeatInterval, parsed.Rules[3].RepeatInterval)
}

func TestParseExampleAlertsYAMLAndJSONRoundTrip(t *testing.T) {
	t.Parallel()

	if os.Getenv("GOWORK") == "off" {
		for _, ruleType := range []string{alertrule.TypePercentChange, alertrule.TypeSeasonalBaseline} {
			if _, registered := alertrule.RuleTypeByName(ruleType); !registered {
				t.Skipf("%s rule type is not registered in the pinned sdk/go module during GOWORK=off", ruleType)
			}
		}
	}

	exampleBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "server", "configs", "alerts.example.yaml"))
	require.NoError(t, err)

	ruleSet, err := alertrules.ParseRuleSet(exampleBytes)
	require.NoError(t, err)
	assert.Equal(t, "game-server", ruleSet.RuleSet)
	assert.Len(t, ruleSet.Rules, 14)

	// Verify rules round-trip through JSON with capitalized wire field names.
	encoded, err := json.Marshal(ruleSet.Rules)
	require.NoError(t, err)

	var raw []map[string]any
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	require.NoError(t, dec.Decode(&raw))
	require.Len(t, raw, 14)
	assert.Equal(t, "tick-overrun-p99", raw[0]["ID"])
	assert.Equal(t, "metric_threshold", raw[0]["Type"])
	assert.Equal(t, "p99", raw[0]["Agg"])
	assert.Equal(t, json.Number(strconv.FormatInt(time.Minute.Nanoseconds(), 10)), raw[0]["Window"])

	var decoded []alertrule.AlertRuleEntry
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	assert.Equal(t, ruleSet.Rules, decoded)
}
