// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/server/internal/config"
)

// RuleSetFile is the on-disk form of a repository's alerts.yaml.
type RuleSetFile = alertrule.RuleSetFile

// IsValidRuleSetName reports whether name matches the allowed ruleset name pattern.
func IsValidRuleSetName(name string) bool {
	return alertrule.IsValidIdentifier(name)
}

// ParseRuleSet decodes and validates an alerts.yaml document, applying
// top-level project and notify defaults to rules that omit them.
// Destination existence is not checked because offline callers do not know
// the server's configured notifiers; unknown destinations fail at submit time.
func ParseRuleSet(data []byte) (RuleSetFile, error) {
	var file RuleSetFile
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		return RuleSetFile{}, fmt.Errorf("parse alerts ruleset yaml: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return RuleSetFile{}, fmt.Errorf("parse alerts ruleset yaml: %w", err)
		}
		return RuleSetFile{}, errors.New("parse alerts ruleset yaml: multiple YAML documents are not supported")
	}

	file.ApplyDefaults()

	if err := file.Validate(nil); err != nil {
		return RuleSetFile{}, err
	}
	return file, nil
}

// ValidateRules checks a rule slice. destinations, when non-nil, is the set
// of valid notify targets; passing nil skips only the destination check so the
// CLI can validate alerts.yaml offline without knowing the server's configured
// destinations (an unknown destination is therefore a submit-time error, never
// a local one). qualify is the ruleset name for error messages.
func ValidateRules(rules []config.AlertRuleEntry, destinations []string, qualify string) error {
	return alertrule.ValidateRules(rules, destinations, qualify, true)
}

// QualifyRuleID returns the evaluator's effective ID for a submitted rule.
func QualifyRuleID(ruleSet, ruleID string) string {
	return alertrule.QualifyRuleID(ruleSet, ruleID)
}
