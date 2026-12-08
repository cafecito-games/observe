// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

// LoadAlertStates reads all persisted alert rule states from meta.db.
func (s *Store) LoadAlertStates(ctx context.Context) ([]model.AlertState, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.AlertState{}, nil
	}

	rows, err := s.metaReadDB.QueryContext(ctx, `
		SELECT rule_id, group_key, state, severity, since_ts, last_eval_ts, last_notified_ts, last_value, last_message
		FROM alert_states
		ORDER BY rule_id ASC, group_key ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("load alert_states: %w", err)
	}
	defer func() { _ = rows.Close() }()

	states := []model.AlertState{}
	for rows.Next() {
		var (
			item           model.AlertState
			stateStr       string
			sinceTS        int64
			lastEvalTS     int64
			lastNotifiedTS int64
			lastValue      sql.NullFloat64
		)
		if err := rows.Scan(
			&item.RuleID, &item.GroupKey, &stateStr, &item.Severity,
			&sinceTS, &lastEvalTS, &lastNotifiedTS, &lastValue, &item.LastMessage,
		); err != nil {
			return nil, fmt.Errorf("scan alert_state: %w", err)
		}
		item.State = model.AlertStatus(stateStr)
		if sinceTS > 0 {
			item.Since = time.Unix(sinceTS, 0).UTC()
		}
		if lastEvalTS > 0 {
			item.LastEval = time.Unix(lastEvalTS, 0).UTC()
		}
		if lastNotifiedTS > 0 {
			item.LastNotified = time.Unix(lastNotifiedTS, 0).UTC()
		}
		if lastValue.Valid {
			val := lastValue.Float64
			item.LastValue = &val
		}
		states = append(states, item)
	}
	return states, rows.Err()
}

// SaveAlertState upserts the live evaluation state for a (rule_id, group_key) pair in meta.db.
func (s *Store) SaveAlertState(ctx context.Context, state model.AlertState) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}

	var (
		sinceTS        int64
		lastEvalTS     int64
		lastNotifiedTS int64
		lastValue      any
	)
	if !state.Since.IsZero() {
		sinceTS = state.Since.UTC().Unix()
	}
	if !state.LastEval.IsZero() {
		lastEvalTS = state.LastEval.UTC().Unix()
	}
	if !state.LastNotified.IsZero() {
		lastNotifiedTS = state.LastNotified.UTC().Unix()
	}
	if state.LastValue != nil {
		lastValue = *state.LastValue
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := s.metaWriteDB.ExecContext(ctx, `
		INSERT INTO alert_states (rule_id, group_key, state, severity, since_ts, last_eval_ts, last_notified_ts, last_value, last_message)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(rule_id, group_key) DO UPDATE SET
			state            = excluded.state,
			severity         = excluded.severity,
			since_ts         = excluded.since_ts,
			last_eval_ts     = excluded.last_eval_ts,
			last_notified_ts = excluded.last_notified_ts,
			last_value       = excluded.last_value,
			last_message     = excluded.last_message
	`, state.RuleID, state.GroupKey, string(state.State), state.Severity,
		sinceTS, lastEvalTS, lastNotifiedTS, lastValue, state.LastMessage)
	if err != nil {
		return fmt.Errorf("save alert_state %q: %w", state.RuleID, err)
	}
	return nil
}

// AppendAlertTransition appends an alert state transition record to alert_history in meta.db.
func (s *Store) AppendAlertTransition(ctx context.Context, transition model.AlertTransition) error {
	if s.readOnly || s.metaWriteDB == nil {
		return ErrReadOnly
	}

	transitionTS := transition.TransitionAt.UTC().Unix()
	if transition.TransitionAt.IsZero() {
		transitionTS = time.Now().UTC().Unix()
	}
	var value any
	if transition.Value != nil {
		value = *transition.Value
	}
	notified := 0
	if transition.Notified {
		notified = 1
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := s.metaWriteDB.ExecContext(ctx, `
		INSERT INTO alert_history (rule_id, group_key, transition_ts, from_state, to_state, value, summary, notified, notify_error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, transition.RuleID, transition.GroupKey, transitionTS,
		string(transition.FromState), string(transition.ToState),
		value, transition.Summary, notified, transition.NotifyError)
	if err != nil {
		return fmt.Errorf("append alert_history %q: %w", transition.RuleID, err)
	}
	return nil
}

// ListAlertHistory returns the most recent alert state transitions from meta.db.
func (s *Store) ListAlertHistory(ctx context.Context, limit int) ([]model.AlertTransition, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.AlertTransition{}, nil
	}
	if limit <= 0 {
		limit = 50
	}

	rows, err := s.metaReadDB.QueryContext(ctx, `
		SELECT id, rule_id, group_key, transition_ts, from_state, to_state, value, summary, notified, notify_error
		FROM alert_history
		ORDER BY transition_ts DESC, id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("list alert_history: %w", err)
	}
	defer func() { _ = rows.Close() }()

	history := []model.AlertTransition{}
	for rows.Next() {
		var (
			item         model.AlertTransition
			transitionTS int64
			fromState    string
			toState      string
			val          sql.NullFloat64
			notified     int
		)
		if err := rows.Scan(
			&item.ID, &item.RuleID, &item.GroupKey, &transitionTS,
			&fromState, &toState, &val, &item.Summary, &notified, &item.NotifyError,
		); err != nil {
			return nil, fmt.Errorf("scan alert_history: %w", err)
		}
		item.TransitionAt = time.Unix(transitionTS, 0).UTC()
		item.FromState = model.AlertStatus(fromState)
		item.ToState = model.AlertStatus(toState)
		if val.Valid {
			v := val.Float64
			item.Value = &v
		}
		item.Notified = notified != 0
		history = append(history, item)
	}
	return history, rows.Err()
}

// GetAlerts returns a combined snapshot of current alert rule states and recent history.
func (s *Store) GetAlerts(ctx context.Context, historyLimit int) (*model.AlertsSnapshot, error) {
	states, err := s.LoadAlertStates(ctx)
	if err != nil {
		return nil, err
	}
	history, err := s.ListAlertHistory(ctx, historyLimit)
	if err != nil {
		return nil, err
	}
	return &model.AlertsSnapshot{
		States:  states,
		History: history,
	}, nil
}
