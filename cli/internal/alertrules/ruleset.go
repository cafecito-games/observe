// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package alertrules parses and validates local alerts.yaml rule set files
// offline for the Observe CLI.
package alertrules

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/sdk/go/client"
)

const defaultRepeatInterval = 15 * time.Minute

var identifierPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// RuleSetFile is the on-disk form of a repository's alerts.yaml.
type RuleSetFile struct {
	RuleSet string                  `yaml:"ruleset"`
	Project string                  `yaml:"project"`
	Notify  string                  `yaml:"notify"`
	Rules   []client.AlertRuleEntry `yaml:"rules"`
}

// ParseRuleSet decodes and validates an alerts.yaml document, applying
// top-level project and notify defaults to rules that omit them.
// Destination existence is not checked offline; unknown destinations fail at submit time.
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

	for index := range file.Rules {
		rule := &file.Rules[index]
		if rule.Project == "" && file.Project != "" {
			rule.Project = file.Project
		}
		if rule.Notify == "" && file.Notify != "" {
			rule.Notify = file.Notify
		}
		applyDefaults(rule)
	}

	if err := file.Validate(); err != nil {
		return RuleSetFile{}, err
	}
	return file, nil
}

// Validate checks the ruleset name and all rules in the file offline.
func (f RuleSetFile) Validate() error {
	var errs []error
	if strings.TrimSpace(f.RuleSet) == "" {
		errs = append(errs, errors.New("ruleset is required"))
	} else if !identifierPattern.MatchString(f.RuleSet) {
		errs = append(errs, fmt.Errorf("invalid ruleset name %q (must match %s)", f.RuleSet, identifierPattern.String()))
	}

	seenRules := make(map[string]struct{}, len(f.Rules))
	for index, rule := range f.Rules {
		indexLabel := fmt.Sprintf("ruleset %q rules[%d]", f.RuleSet, index)
		if strings.TrimSpace(rule.ID) == "" {
			errs = append(errs, fmt.Errorf("%s: id is required", indexLabel))
			continue
		}
		if strings.Contains(rule.ID, "/") {
			errs = append(errs, fmt.Errorf("%s: rule id %q must not contain '/'", indexLabel, rule.ID))
		} else if !identifierPattern.MatchString(rule.ID) {
			errs = append(errs, fmt.Errorf("%s: invalid rule id %q (must match %s)", indexLabel, rule.ID, identifierPattern.String()))
		}
		if _, exists := seenRules[rule.ID]; exists {
			errs = append(errs, fmt.Errorf("%s: duplicate rule id %q", indexLabel, rule.ID))
		}
		seenRules[rule.ID] = struct{}{}

		label := fmt.Sprintf("alerts.rules[%s/%s]", f.RuleSet, rule.ID)
		if rule.Window < 0 {
			errs = append(errs, fmt.Errorf("%s: window must not be negative", label))
		}
		if rule.For < 0 {
			errs = append(errs, fmt.Errorf("%s: for must not be negative", label))
		}
		if rule.RepeatInterval < 0 {
			errs = append(errs, fmt.Errorf("%s: repeat_interval must not be negative", label))
		}

		switch rule.Type {
		case "metric_threshold":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("%s: metric is required", label))
			}
			if rule.Agg == "" {
				errs = append(errs, fmt.Errorf("%s: agg is required", label))
			}
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("%s: invalid op %q", label, rule.Op))
			}
		case "log_rate":
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("%s: invalid op %q", label, rule.Op))
			}
		case "new_issue":
		case "absence":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("%s: metric is required for absence rule", label))
			}
		default:
			errs = append(errs, fmt.Errorf("%s: unknown rule type %q", label, rule.Type))
		}
	}

	return errors.Join(errs...)
}

func applyDefaults(rule *client.AlertRuleEntry) {
	if rule == nil {
		return
	}
	if rule.Severity == "" {
		rule.Severity = "warning"
	}
	if rule.RepeatInterval == 0 {
		rule.RepeatInterval = defaultRepeatInterval
	}
	if rule.Window == 0 && (rule.Type == "metric_threshold" || rule.Type == "log_rate") {
		rule.Window = time.Minute
	}
}
