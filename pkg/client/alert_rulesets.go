// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
)

// ErrAdminTokenRequired is returned when an administrative write method is called
// on a Client that has no admin token configured via WithAdminToken.
var ErrAdminTokenRequired = errors.New("observe client: admin token is required for write operations (configure WithAdminToken)")

// UnknownNotifierError is returned when the server rejects an alert rule set submission
// with HTTP 422 because one or more rules reference an unknown notification destination.
type UnknownNotifierError struct {
	Message        string
	ValidNotifiers []string
	APIError       *APIError
}

// Error implements the error interface.
func (e *UnknownNotifierError) Error() string {
	msg := e.Message
	if msg == "" && e.APIError != nil {
		msg = e.APIError.Message
	}
	if msg == "" {
		msg = http.StatusText(http.StatusUnprocessableEntity)
	}
	if len(e.ValidNotifiers) > 0 {
		return fmt.Sprintf("unknown alert notifier: %s (valid notifiers: %s)", msg, strings.Join(e.ValidNotifiers, ", "))
	}
	return fmt.Sprintf("unknown alert notifier: %s", msg)
}

// Unwrap returns the underlying APIError.
func (e *UnknownNotifierError) Unwrap() error {
	return e.APIError
}

// RuleCollisionError is returned when the server rejects an alert rule set submission
// with HTTP 409 because a submitted rule ID collides with an existing rule.
type RuleCollisionError struct {
	Message  string
	APIError *APIError
}

// Error implements the error interface.
func (e *RuleCollisionError) Error() string {
	msg := e.Message
	if msg == "" && e.APIError != nil {
		msg = e.APIError.Message
	}
	if msg == "" {
		msg = http.StatusText(http.StatusConflict)
	}
	return fmt.Sprintf("alert rule collision: %s", msg)
}

// Unwrap returns the underlying APIError.
func (e *RuleCollisionError) Unwrap() error {
	return e.APIError
}

// WritePathDisabledError is returned when the server responds with HTTP 501 because
// no admin token is configured on the server and administrative writes are disabled.
type WritePathDisabledError struct {
	Message  string
	APIError *APIError
}

// Error implements the error interface.
func (e *WritePathDisabledError) Error() string {
	msg := e.Message
	if msg == "" && e.APIError != nil {
		msg = e.APIError.Message
	}
	if msg == "" {
		msg = http.StatusText(http.StatusNotImplemented)
	}
	return fmt.Sprintf("alert write path disabled: %s", msg)
}

// Unwrap returns the underlying APIError.
func (e *WritePathDisabledError) Unwrap() error {
	return e.APIError
}

// ListAlertRuleSets lists stored alert rule set summaries from GET /v1/alerts/rulesets.
func (c *Client) ListAlertRuleSets(ctx context.Context) ([]model.AlertRuleSet, error) {
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/alerts/rulesets", nil, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[model.AlertRuleSet](body, "rulesets", "items")
}

// GetAlertRuleSet retrieves a single alert rule set and its rules from GET /v1/alerts/rulesets/{name}.
func (c *Client) GetAlertRuleSet(ctx context.Context, name string) (model.AlertRuleSet, error) {
	if strings.TrimSpace(name) == "" {
		return model.AlertRuleSet{}, errors.New("observe client: alert rule set name is required")
	}
	path := "/v1/alerts/rulesets/" + url.PathEscape(name)
	var ruleSet model.AlertRuleSet
	if err := c.getJSON(ctx, path, nil, &ruleSet); err != nil {
		return model.AlertRuleSet{}, err
	}
	return ruleSet, nil
}

// PutAlertRuleSet declaratively replaces an alert rule set via PUT /v1/alerts/rulesets/{name}
// authenticated with the configured admin token.
//
// req.Prune defaults to non-destructive behavior when nil or false (sending prune=false);
// pass a pointer to true to prune stored rules absent from req.Rules.
func (c *Client) PutAlertRuleSet(ctx context.Context, name string, req model.AlertRuleSetSubmission) (model.AlertRuleSetDiff, error) {
	if c.adminToken == "" {
		return model.AlertRuleSetDiff{}, ErrAdminTokenRequired
	}
	if strings.TrimSpace(name) == "" {
		return model.AlertRuleSetDiff{}, errors.New("observe client: alert rule set name is required")
	}

	rules := req.Rules
	if rules == nil {
		rules = []config.AlertRuleEntry{}
	}
	payload, err := json.Marshal(struct {
		Source string                  `json:"source,omitempty"`
		Rules  []config.AlertRuleEntry `json:"rules"`
	}{
		Source: req.Source,
		Rules:  rules,
	})
	if err != nil {
		return model.AlertRuleSetDiff{}, fmt.Errorf("encode alert rule set submission: %w", err)
	}

	params := url.Values{}
	prune := req.Prune != nil && *req.Prune
	params.Set("prune", strconv.FormatBool(prune))
	if req.DryRun {
		params.Set("dry_run", "true")
	}

	path := "/v1/alerts/rulesets/" + url.PathEscape(name)
	body, err := c.doAdminReadAll(ctx, http.MethodPut, path, params, bytes.NewReader(payload))
	if err != nil {
		return model.AlertRuleSetDiff{}, classifyAlertRuleSetPutError(err)
	}

	var diff model.AlertRuleSetDiff
	if err := json.Unmarshal(body, &diff); err != nil {
		return model.AlertRuleSetDiff{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return diff, nil
}

// DeleteAlertRuleSet removes an alert rule set and prunes its states via
// DELETE /v1/alerts/rulesets/{name} authenticated with the configured admin token.
func (c *Client) DeleteAlertRuleSet(ctx context.Context, name string) error {
	if c.adminToken == "" {
		return ErrAdminTokenRequired
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("observe client: alert rule set name is required")
	}
	path := "/v1/alerts/rulesets/" + url.PathEscape(name)
	_, err := c.doAdminReadAll(ctx, http.MethodDelete, path, nil, nil)
	return err
}

// ListAlertNotifiers lists configured alert notification destinations from GET /v1/alerts/notifiers.
func (c *Client) ListAlertNotifiers(ctx context.Context) ([]model.AlertNotifierInfo, error) {
	body, err := c.doReadAll(ctx, http.MethodGet, "/v1/alerts/notifiers", nil, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[model.AlertNotifierInfo](body, "notifiers", "items")
}

func classifyAlertRuleSetPutError(err error) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return err
	}

	switch apiErr.StatusCode {
	case http.StatusUnprocessableEntity:
		var detail struct {
			ValidNotifiers []string `json:"valid_notifiers"`
		}
		if apiErr.Body != "" {
			_ = json.Unmarshal([]byte(apiErr.Body), &detail)
		}
		return &UnknownNotifierError{
			Message:        apiErr.Message,
			ValidNotifiers: detail.ValidNotifiers,
			APIError:       apiErr,
		}
	case http.StatusConflict:
		return &RuleCollisionError{
			Message:  apiErr.Message,
			APIError: apiErr,
		}
	default:
		return err
	}
}
