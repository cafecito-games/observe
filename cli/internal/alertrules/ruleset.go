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

	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/sdk/go/client"
)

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
	var raw alertrule.RuleSetFile
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&raw); err != nil {
		return RuleSetFile{}, fmt.Errorf("parse alerts ruleset yaml: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return RuleSetFile{}, fmt.Errorf("parse alerts ruleset yaml: %w", err)
		}
		return RuleSetFile{}, errors.New("parse alerts ruleset yaml: multiple YAML documents are not supported")
	}

	raw.ApplyDefaults()
	file := RuleSetFile{
		RuleSet: raw.RuleSet,
		Project: raw.Project,
		Notify:  raw.Notify,
		Rules:   raw.Rules,
	}
	if err := file.Validate(); err != nil {
		return RuleSetFile{}, err
	}
	return file, nil
}

// Validate checks the ruleset name and all rules in the file offline.
func (f RuleSetFile) Validate() error {
	return alertrule.RuleSetFile{
		RuleSet: f.RuleSet,
		Project: f.Project,
		Notify:  f.Notify,
		Rules:   f.Rules,
	}.Validate(nil)
}
