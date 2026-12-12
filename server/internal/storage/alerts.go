// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
)

// LoadAlertStates reads all persisted alert rule states from meta.db.
func (s *Store) LoadAlertStates(ctx context.Context) ([]model.AlertState, error) {
	if s.archiveMode || s.metaReadDB == nil {
		return []model.AlertState{}, nil
	}

	rows, err := metadb.New(s.metaReadDB).LoadAlertStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("load alert_states: %w", err)
	}
	states := make([]model.AlertState, 0, len(rows))
	for _, row := range rows {
		item := model.AlertState{
			RuleID: row.RuleID, GroupKey: row.GroupKey, State: model.AlertStatus(row.State),
			Severity: row.Severity, LastMessage: row.LastMessage,
		}

		if row.SinceTs > 0 {
			item.Since = time.Unix(row.SinceTs, 0).UTC()
		}
		if row.LastEvalTs > 0 {
			item.LastEval = time.Unix(row.LastEvalTs, 0).UTC()
		}
		if row.LastNotifiedTs > 0 {
			item.LastNotified = time.Unix(row.LastNotifiedTs, 0).UTC()
		}
		if row.LastValue.Valid {
			val := row.LastValue.Float64
			item.LastValue = &val
		}

		states = append(states, item)
	}
	return states, nil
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
		lastValue      sql.NullFloat64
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
		lastValue = sql.NullFloat64{Float64: *state.LastValue, Valid: true}
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := metadb.New(s.metaWriteDB).SaveAlertState(ctx, metadb.SaveAlertStateParams{
		RuleID:         state.RuleID,
		GroupKey:       state.GroupKey,
		State:          string(state.State),
		Severity:       state.Severity,
		SinceTs:        sinceTS,
		LastEvalTs:     lastEvalTS,
		LastNotifiedTs: lastNotifiedTS,
		LastValue:      lastValue,
		LastMessage:    state.LastMessage,
	})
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
	var value sql.NullFloat64
	if transition.Value != nil {
		value = sql.NullFloat64{Float64: *transition.Value, Valid: true}
	}
	var notified int64
	if transition.Notified {
		notified = 1
	}

	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := metadb.New(s.metaWriteDB).AppendAlertTransition(ctx, metadb.AppendAlertTransitionParams{
		RuleID:       transition.RuleID,
		GroupKey:     transition.GroupKey,
		TransitionTs: transitionTS,
		FromState:    string(transition.FromState),
		ToState:      string(transition.ToState),
		Value:        value,
		Summary:      transition.Summary,
		Notified:     notified,
		NotifyError:  transition.NotifyError,
	})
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

	rows, err := metadb.New(s.metaReadDB).ListAlertHistory(ctx, int64(limit))
	if err != nil {
		return nil, fmt.Errorf("list alert_history: %w", err)
	}
	history := make([]model.AlertTransition, 0, len(rows))
	for _, row := range rows {
		item := model.AlertTransition{
			ID: row.ID, RuleID: row.RuleID, GroupKey: row.GroupKey,
			TransitionAt: time.Unix(row.TransitionTs, 0).UTC(),
			FromState:    model.AlertStatus(row.FromState), ToState: model.AlertStatus(row.ToState),
			Summary: row.Summary, Notified: row.Notified != 0, NotifyError: row.NotifyError,
		}
		if row.Value.Valid {
			v := row.Value.Float64
			item.Value = &v
		}

		history = append(history, item)
	}
	return history, nil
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
