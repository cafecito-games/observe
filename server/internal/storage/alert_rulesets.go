// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const deleteAlertStatesChunkSize = 500

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// ListAlertRuleSets returns all persisted alert rule sets from meta.db ordered by name.
func (s *Store) ListAlertRuleSets(ctx context.Context) ([]model.AlertRuleSet, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.AlertRuleSet{}, nil
	}

	rows, err := s.metaReadDB.QueryContext(ctx, `
		SELECT name, revision, updated_ts, source, rules_json
		FROM alert_rulesets
		ORDER BY name ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list alert_rulesets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	ruleSets := []model.AlertRuleSet{}
	for rows.Next() {
		item, err := scanAlertRuleSet(rows)
		if err != nil {
			return nil, err
		}
		ruleSets = append(ruleSets, item)
	}
	return ruleSets, rows.Err()
}

// GetAlertRuleSet returns a single persisted alert rule set by name from meta.db.
func (s *Store) GetAlertRuleSet(ctx context.Context, name string) (model.AlertRuleSet, bool, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return model.AlertRuleSet{}, false, nil
	}

	row := s.metaReadDB.QueryRowContext(ctx, `
		SELECT name, revision, updated_ts, source, rules_json
		FROM alert_rulesets
		WHERE name = ?
	`, name)

	item, err := scanAlertRuleSet(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.AlertRuleSet{}, false, nil
	}
	if err != nil {
		return model.AlertRuleSet{}, false, fmt.Errorf("get alert_ruleset %q: %w", name, err)
	}
	return item, true, nil
}

// PutAlertRuleSet atomically inserts or replaces a named alert rule set in meta.db.
// On insert, revision starts at 1; on replace, revision increments by 1 and rules_json is replaced wholesale.
func (s *Store) PutAlertRuleSet(ctx context.Context, set model.AlertRuleSet) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}

	rules := set.Rules
	if rules == nil {
		rules = []config.AlertRuleEntry{}
	}
	rulesJSON, err := json.Marshal(rules)
	if err != nil {
		return fmt.Errorf("marshal alert_ruleset %q rules: %w", set.Name, err)
	}

	updatedTS := time.Now().UTC().Unix()

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err = s.metaWriteDB.ExecContext(ctx, `
		INSERT INTO alert_rulesets (name, revision, updated_ts, source, rules_json)
		VALUES (?, 1, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
			revision   = alert_rulesets.revision + 1,
			updated_ts = excluded.updated_ts,
			source     = excluded.source,
			rules_json = excluded.rules_json
	`, set.Name, updatedTS, set.Source, string(rulesJSON))
	if err != nil {
		return fmt.Errorf("put alert_ruleset %q: %w", set.Name, err)
	}
	return nil
}

// DeleteAlertRuleSet removes a named alert rule set from meta.db.
// Deleting an absent name is a no-op and returns nil.
func (s *Store) DeleteAlertRuleSet(ctx context.Context, name string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := s.metaWriteDB.ExecContext(ctx, `DELETE FROM alert_rulesets WHERE name = ?`, name)
	if err != nil {
		return fmt.Errorf("delete alert_ruleset %q: %w", name, err)
	}
	return nil
}

// DeleteAlertStates removes all alert_states rows for the given rule IDs from meta.db.
// alert_history is left untouched as an audit trail.
func (s *Store) DeleteAlertStates(ctx context.Context, ruleIDs []string) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}
	if len(ruleIDs) == 0 {
		return nil
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if len(ruleIDs) <= deleteAlertStatesChunkSize {
		return execDeleteAlertStatesChunk(ctx, s.metaWriteDB, ruleIDs)
	}

	tx, err := s.metaWriteDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete alert_states tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for start := 0; start < len(ruleIDs); start += deleteAlertStatesChunkSize {
		end := min(start+deleteAlertStatesChunkSize, len(ruleIDs))
		if err := execDeleteAlertStatesChunk(ctx, tx, ruleIDs[start:end]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete alert_states tx: %w", err)
	}
	return nil
}

func execDeleteAlertStatesChunk(ctx context.Context, execer sqlExecer, chunk []string) error {
	placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
	args := make([]any, len(chunk))
	for index, ruleID := range chunk {
		args[index] = ruleID
	}
	query := "DELETE FROM alert_states WHERE rule_id IN (" + placeholders + ")"
	if _, err := execer.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("delete alert_states: %w", err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAlertRuleSet(scanner rowScanner) (model.AlertRuleSet, error) {
	var (
		item      model.AlertRuleSet
		updatedTS int64
		rulesJSON string
	)
	if err := scanner.Scan(&item.Name, &item.Revision, &updatedTS, &item.Source, &rulesJSON); err != nil {
		return model.AlertRuleSet{}, err
	}
	if updatedTS > 0 {
		item.UpdatedAt = time.Unix(updatedTS, 0).UTC()
	}
	if err := json.Unmarshal([]byte(rulesJSON), &item.Rules); err != nil {
		return model.AlertRuleSet{}, fmt.Errorf("unmarshal alert_ruleset %q rules: %w", item.Name, err)
	}
	if item.Rules == nil {
		item.Rules = []config.AlertRuleEntry{}
	}
	return item, nil
}
