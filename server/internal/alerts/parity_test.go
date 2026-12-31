// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/server/internal/alerts"
)

type parityExpectation struct {
	WantError           string `json:"want_error"`
	CheckDirectValidate bool   `json:"check_direct_validate"`
	CheckRulesOnly      bool   `json:"check_rules_only"`
	RequiresRuleType    string `json:"requires_rule_type"`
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

			_, parseErr := alerts.ParseRuleSet(data)
			if tc.WantError == "" {
				require.NoError(t, parseErr)
			} else {
				require.Error(t, parseErr)
				assert.Equal(t, tc.WantError, parseErr.Error())
			}

			if tc.CheckDirectValidate {
				var decoded alerts.RuleSetFile
				decoder := yaml.NewDecoder(bytes.NewReader(data))
				decoder.KnownFields(true)
				require.NoError(t, decoder.Decode(&decoded))
				decoded.ApplyDefaults()

				valErr := decoded.Validate(nil)
				if tc.WantError == "" {
					require.NoError(t, valErr)
				} else {
					require.Error(t, valErr)
					assert.Equal(t, tc.WantError, valErr.Error())
				}

				if tc.CheckRulesOnly {
					rulesErr := alerts.ValidateRules(decoded.Rules, nil, decoded.RuleSet)
					if tc.WantError == "" {
						require.NoError(t, rulesErr)
					} else {
						require.Error(t, rulesErr)
						assert.Equal(t, tc.WantError, rulesErr.Error())
					}
				}
			}
		})
	}
}
