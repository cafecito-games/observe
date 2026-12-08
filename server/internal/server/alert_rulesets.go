// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type alertRuleSetSummary struct {
	Name      string    `json:"name" doc:"Alert rule set name."`
	Revision  int64     `json:"revision" doc:"Monotonic rule set revision number."`
	RuleCount int       `json:"rule_count" doc:"Number of rules stored in the rule set."`
	UpdatedAt time.Time `json:"updated_at" doc:"Timestamp when the rule set was last updated."`
	Source    string    `json:"source,omitempty" doc:"Advisory provenance string submitted with the rule set."`
}

type alertNotifierSummary struct {
	Name    string `json:"name" doc:"Configured notifier destination name."`
	Type    string `json:"type" doc:"Notifier implementation type."`
	Mode    string `json:"mode,omitempty" doc:"Notifier delivery mode (e.g. webhook or bot)."`
	Default bool   `json:"default" doc:"Whether this destination is the server default."`
}

type putAlertRuleSetRequest struct {
	RuleSet string                  `json:"ruleset,omitempty" doc:"Optional rule set name; when provided, must match the path parameter."`
	Source  string                  `json:"source,omitempty" doc:"Advisory provenance string recorded with the rule set."`
	Rules   []config.AlertRuleEntry `json:"rules" doc:"Declarative list of alert rules for the rule set."`
}

type alertRuleDiff struct {
	Created   []string
	Updated   []string
	Deleted   []string
	Unchanged []string
}

type alertRuleSetPutResponse struct {
	RuleSet               string   `json:"ruleset" doc:"Alert rule set name."`
	Revision              int64    `json:"revision" doc:"Persisted (or projected on dry run) rule set revision."`
	DryRun                bool     `json:"dry_run" doc:"Whether this request was evaluated without persisting changes."`
	Created               []string `json:"created" doc:"Unqualified IDs of rules added by this submission."`
	Updated               []string `json:"updated" doc:"Unqualified IDs of rules modified by this submission."`
	Deleted               []string `json:"deleted" doc:"Unqualified IDs of rules pruned by this submission."`
	Unchanged             []string `json:"unchanged" doc:"Unqualified IDs of rules left unchanged."`
	ResolvedNotifications []string `json:"resolved_notifications" doc:"Unqualified IDs of currently firing rules pruned by this submission."`
}

type alertRuleSetDeleteResponse struct {
	RuleSet               string   `json:"ruleset" doc:"Deleted alert rule set name."`
	Deleted               []string `json:"deleted" doc:"Unqualified IDs of rules deleted with the rule set."`
	ResolvedNotifications []string `json:"resolved_notifications" doc:"Unqualified IDs of firing rules pruned with the rule set."`
}

func diffAlertRules(stored, submitted []config.AlertRuleEntry, prune bool) ([]config.AlertRuleEntry, alertRuleDiff) {
	diff := alertRuleDiff{
		Created:   []string{},
		Updated:   []string{},
		Deleted:   []string{},
		Unchanged: []string{},
	}

	storedByID := make(map[string]config.AlertRuleEntry, len(stored))
	for _, rule := range stored {
		storedByID[rule.ID] = rule
	}

	submittedIDs := make(map[string]struct{}, len(submitted))
	merged := make([]config.AlertRuleEntry, 0, len(submitted))
	for _, rule := range submitted {
		submittedIDs[rule.ID] = struct{}{}
		merged = append(merged, rule)

		prev, existed := storedByID[rule.ID]
		if !existed {
			diff.Created = append(diff.Created, rule.ID)
		} else if alertRulesEqual(prev, rule) {
			diff.Unchanged = append(diff.Unchanged, rule.ID)
		} else {
			diff.Updated = append(diff.Updated, rule.ID)
		}
	}

	for _, rule := range stored {
		if _, present := submittedIDs[rule.ID]; present {
			continue
		}
		if prune {
			diff.Deleted = append(diff.Deleted, rule.ID)
		} else {
			merged = append(merged, rule)
			diff.Unchanged = append(diff.Unchanged, rule.ID)
		}
	}

	slices.Sort(diff.Created)
	slices.Sort(diff.Updated)
	slices.Sort(diff.Deleted)
	slices.Sort(diff.Unchanged)

	return merged, diff
}

func alertRulesEqual(left, right config.AlertRuleEntry) bool {
	if left.ID != right.ID ||
		left.Type != right.Type ||
		left.Severity != right.Severity ||
		left.Project != right.Project ||
		left.Metric != right.Metric ||
		left.Agg != right.Agg ||
		left.Window != right.Window ||
		left.Op != right.Op ||
		left.Threshold != right.Threshold ||
		left.Service != right.Service ||
		left.ServerID != right.ServerID ||
		left.Search != right.Search ||
		left.For != right.For ||
		left.RepeatInterval != right.RepeatInterval ||
		left.NotifyResolved != right.NotifyResolved ||
		left.Notify != right.Notify ||
		left.MentionRoleID != right.MentionRoleID {
		return false
	}
	if !slices.Equal(left.GroupBy, right.GroupBy) {
		return false
	}
	if !slices.Equal(left.Levels, right.Levels) {
		return false
	}
	if len(left.Where) == 0 && len(right.Where) == 0 {
		return true
	}
	return maps.Equal(left.Where, right.Where)
}

func configuredNotifiers(cfg config.AlertsConfig) map[string]config.NotifierConfig {
	result := make(map[string]config.NotifierConfig, len(cfg.Notifiers)+1)
	maps.Copy(result, cfg.Notifiers)
	if cfg.Notifier != (config.NotifierConfig{}) {
		if _, exists := result[config.DefaultNotifierName]; !exists {
			singular := cfg.Notifier
			singular.Default = true
			result[config.DefaultNotifierName] = singular
		}
	}
	return result
}

func configuredNotifierNames(cfg config.AlertsConfig) []string {
	notifiers := configuredNotifiers(cfg)
	names := make([]string, 0, len(notifiers))
	for name := range notifiers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func findFiringDeletedRules(ctx context.Context, store model.AlertStore, ruleSetName string, deleted []string) ([]string, error) {
	if len(deleted) == 0 {
		return []string{}, nil
	}
	deletedByQualified := make(map[string]string, len(deleted))
	for _, ruleID := range deleted {
		deletedByQualified[alerts.QualifyRuleID(ruleSetName, ruleID)] = ruleID
	}

	states, err := store.LoadAlertStates(ctx)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})
	resolved := make([]string, 0)
	for _, state := range states {
		if state.State != model.AlertStatusFiring {
			continue
		}
		unqualified, ok := deletedByQualified[state.RuleID]
		if !ok {
			continue
		}
		if _, dup := seen[unqualified]; dup {
			continue
		}
		seen[unqualified] = struct{}{}
		resolved = append(resolved, unqualified)
	}
	slices.Sort(resolved)
	return resolved, nil
}
