// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/internal/alerts"
	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
)

type alertRuleSetSummary struct {
	Name      string    `json:"name"`
	Revision  int64     `json:"revision"`
	RuleCount int       `json:"rule_count"`
	UpdatedAt time.Time `json:"updated_at"`
	Source    string    `json:"source,omitempty"`
}

type alertNotifierSummary struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Mode    string `json:"mode,omitempty"`
	Default bool   `json:"default"`
}

type putAlertRuleSetRequest struct {
	RuleSet string                  `json:"ruleset,omitempty"`
	Source  string                  `json:"source,omitempty"`
	Rules   []config.AlertRuleEntry `json:"rules"`
}

type alertRuleDiff struct {
	Created   []string
	Updated   []string
	Deleted   []string
	Unchanged []string
}

type alertRuleSetPutResponse struct {
	RuleSet               string   `json:"ruleset"`
	Revision              int64    `json:"revision"`
	DryRun                bool     `json:"dry_run"`
	Created               []string `json:"created"`
	Updated               []string `json:"updated"`
	Deleted               []string `json:"deleted"`
	Unchanged             []string `json:"unchanged"`
	ResolvedNotifications []string `json:"resolved_notifications"`
}

type alertRuleSetDeleteResponse struct {
	RuleSet               string   `json:"ruleset"`
	Deleted               []string `json:"deleted"`
	ResolvedNotifications []string `json:"resolved_notifications"`
}

func (s *Server) handleListAlertRuleSets(w http.ResponseWriter, r *http.Request) {
	ruleSets, err := s.store.ListAlertRuleSets(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	summaries := make([]alertRuleSetSummary, 0, len(ruleSets))
	for _, set := range ruleSets {
		summaries = append(summaries, alertRuleSetSummary{
			Name:      set.Name,
			Revision:  set.Revision,
			RuleCount: len(set.Rules),
			UpdatedAt: set.UpdatedAt,
			Source:    set.Source,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rulesets": summaries})
}

func (s *Server) handleGetAlertRuleSet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if strings.TrimSpace(name) == "" {
		writeJSONError(w, http.StatusBadRequest, "ruleset name is required")
		return
	}

	ruleSet, found, err := s.store.GetAlertRuleSet(r.Context(), name)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeJSONError(w, http.StatusNotFound, "ruleset not found")
		return
	}
	writeJSON(w, http.StatusOK, ruleSet)
}

func (s *Server) handleListAlertNotifiers(w http.ResponseWriter, _ *http.Request) {
	notifiers := configuredNotifiers(s.cfg.Alerts)
	names := make([]string, 0, len(notifiers))
	for name := range notifiers {
		names = append(names, name)
	}
	slices.Sort(names)

	summaries := make([]alertNotifierSummary, 0, len(names))
	for _, name := range names {
		cfg := notifiers[name]
		notifierType := strings.TrimSpace(cfg.Type)
		mode := strings.TrimSpace(cfg.Mode)
		if notifierType == "vox" && mode == "" {
			mode = "webhook"
		}
		summaries = append(summaries, alertNotifierSummary{
			Name:    name,
			Type:    notifierType,
			Mode:    mode,
			Default: cfg.Default,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifiers": summaries})
}

func (s *Server) handlePutAlertRuleSet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !alerts.IsValidRuleSetName(name) {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid ruleset name %q (must match ^[a-z0-9][a-z0-9_-]{0,63}$)", name))
		return
	}

	prune := true
	if rawPrune := strings.TrimSpace(r.URL.Query().Get("prune")); rawPrune != "" {
		parsed, err := strconv.ParseBool(rawPrune)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid 'prune': %q", rawPrune))
			return
		}
		prune = parsed
	}

	dryRun := false
	if rawDryRun := strings.TrimSpace(r.URL.Query().Get("dry_run")); rawDryRun != "" {
		parsed, err := strconv.ParseBool(rawDryRun)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid 'dry_run': %q", rawDryRun))
			return
		}
		dryRun = parsed
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxQueryPatchBodyBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if len(body) > maxQueryPatchBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}

	var payload putAlertRuleSetRequest
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid json payload: %v", err))
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "invalid json payload: unexpected trailing data")
		return
	}

	if payload.RuleSet != "" && payload.RuleSet != name {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("body ruleset %q does not match path ruleset %q", payload.RuleSet, name))
		return
	}

	submitted := payload.Rules
	if submitted == nil {
		submitted = []config.AlertRuleEntry{}
	}
	for index := range submitted {
		config.ApplyAlertRuleDefaults(&submitted[index])
	}

	// Order of checks: shape and names (400) before destinations (422) before collisions (409).
	if err := alerts.ValidateRules(submitted, nil, name); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	validDestinations := configuredNotifierNames(s.cfg.Alerts)
	if err := alerts.ValidateRules(submitted, validDestinations, name); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":           err.Error(),
			"valid_notifiers": validDestinations,
		})
		return
	}

	s.ruleSetMu.Lock()
	defer s.ruleSetMu.Unlock()

	allSets, err := s.store.ListAlertRuleSets(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	existingIDs := make(map[string]struct{}, len(s.cfg.Alerts.Rules))
	for _, rule := range s.cfg.Alerts.Rules {
		existingIDs[rule.ID] = struct{}{}
	}

	var storedSet model.AlertRuleSet
	for _, set := range allSets {
		if set.Name == name {
			storedSet = set
			continue
		}
		for _, rule := range set.Rules {
			existingIDs[alerts.QualifyRuleID(set.Name, rule.ID)] = struct{}{}
		}
	}

	for _, rule := range submitted {
		qualifiedID := alerts.QualifyRuleID(name, rule.ID)
		if _, collides := existingIDs[qualifiedID]; collides {
			writeJSONError(w, http.StatusConflict, fmt.Sprintf("rule id %q collides with an existing rule", qualifiedID))
			return
		}
	}

	merged, diff := diffAlertRules(storedSet.Rules, submitted, prune)
	resolvedNotifications, err := findFiringDeletedRules(r.Context(), s.store, name, diff.Deleted)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	revision := storedSet.Revision + 1
	if !dryRun {
		if err := s.store.PutAlertRuleSet(r.Context(), model.AlertRuleSet{
			Name:   name,
			Source: payload.Source,
			Rules:  merged,
		}); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}

		if len(diff.Deleted) > 0 {
			qualifiedDeleted := make([]string, 0, len(diff.Deleted))
			for _, ruleID := range diff.Deleted {
				qualifiedDeleted = append(qualifiedDeleted, alerts.QualifyRuleID(name, ruleID))
			}
			if err := s.store.DeleteAlertStates(r.Context(), qualifiedDeleted); err != nil {
				writeJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}

		persisted, found, err := s.store.GetAlertRuleSet(r.Context(), name)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if found {
			revision = persisted.Revision
		}
	}

	writeJSON(w, http.StatusOK, alertRuleSetPutResponse{
		RuleSet:               name,
		Revision:              revision,
		DryRun:                dryRun,
		Created:               diff.Created,
		Updated:               diff.Updated,
		Deleted:               diff.Deleted,
		Unchanged:             diff.Unchanged,
		ResolvedNotifications: resolvedNotifications,
	})
}

func (s *Server) handleDeleteAlertRuleSet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !alerts.IsValidRuleSetName(name) {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid ruleset name %q (must match ^[a-z0-9][a-z0-9_-]{0,63}$)", name))
		return
	}

	s.ruleSetMu.Lock()
	defer s.ruleSetMu.Unlock()

	existing, found, err := s.store.GetAlertRuleSet(r.Context(), name)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeJSONError(w, http.StatusNotFound, "ruleset not found")
		return
	}

	deleted := make([]string, 0, len(existing.Rules))
	qualified := make([]string, 0, len(existing.Rules))
	for _, rule := range existing.Rules {
		deleted = append(deleted, rule.ID)
		qualified = append(qualified, alerts.QualifyRuleID(name, rule.ID))
	}
	slices.Sort(deleted)

	resolvedNotifications, err := findFiringDeletedRules(r.Context(), s.store, name, deleted)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if err := s.store.DeleteAlertRuleSet(r.Context(), name); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.DeleteAlertStates(r.Context(), qualified); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, alertRuleSetDeleteResponse{
		RuleSet:               name,
		Deleted:               deleted,
		ResolvedNotifications: resolvedNotifications,
	})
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
