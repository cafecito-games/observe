// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/sdk/go/client"
)

func TestClientAlertRuleSetsAndNotifiers(t *testing.T) {
	t.Parallel()

	const (
		queryToken = "query-secret-token"
		adminToken = "admin-secret-token"
	)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	mux := http.NewServeMux()
	requireQueryAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+queryToken {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"expected query token"}`))
				return
			}
			next(w, r)
		}
	}
	requireAdminAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+adminToken {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden: admin token required"}`))
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("GET /v1/alerts/rulesets", requireQueryAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.URL.RawQuery)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"rulesets": []map[string]any{
				{
					"name":       "oakhaven-server",
					"revision":   3,
					"rule_count": 2,
					"updated_at": now.Format(time.RFC3339Nano),
					"source":     "dev@host, git abc1234",
				},
			},
		})
	}))

	mux.HandleFunc("GET /v1/alerts/rulesets/{name}", requireQueryAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "oakhaven-server", r.PathValue("name"))
		assert.Empty(t, r.URL.RawQuery)
		_ = json.NewEncoder(w).Encode(client.AlertRuleSet{
			Name:      "oakhaven-server",
			Revision:  3,
			UpdatedAt: now,
			Source:    "dev@host, git abc1234",
			Rules: []client.AlertRuleEntry{
				{
					ID:        "high-error-rate",
					Type:      "log_rate",
					Severity:  "critical",
					Project:   "oakhaven",
					Levels:    []string{"error"},
					Op:        ">",
					Threshold: 20,
					Notify:    "infra-critical",
				},
			},
		})
	}))

	var lastPutQuery map[string][]string
	var lastPutBody map[string]any
	mux.HandleFunc("PUT /v1/alerts/rulesets/{name}", requireAdminAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "oakhaven-server", r.PathValue("name"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		lastPutQuery = r.URL.Query()
		lastPutBody = nil
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&lastPutBody))

		// Verify query parameters never leak into the JSON body.
		_, hasPruneInBody := lastPutBody["prune"]
		_, hasDryRunInBody := lastPutBody["dry_run"]
		assert.False(t, hasPruneInBody, "prune must not be serialized in request body")
		assert.False(t, hasDryRunInBody, "dry_run must not be serialized in request body")

		_ = json.NewEncoder(w).Encode(client.AlertRuleSetDiff{
			RuleSet:               "oakhaven-server",
			Revision:              4,
			DryRun:                r.URL.Query().Get("dry_run") == "true",
			Created:               []string{"high-error-rate"},
			Updated:               []string{"p99-latency"},
			Deleted:               []string{"old-rule"},
			Unchanged:             []string{"disk-absence"},
			ResolvedNotifications: []string{"old-rule"},
		})
	}))

	mux.HandleFunc("DELETE /v1/alerts/rulesets/{name}", requireAdminAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "oakhaven-server", r.PathValue("name"))
		assert.Empty(t, r.URL.RawQuery)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ruleset":                "oakhaven-server",
			"deleted":                []string{"high-error-rate"},
			"resolved_notifications": []string{},
		})
	}))

	mux.HandleFunc("GET /v1/alerts/notifiers", requireQueryAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.URL.RawQuery)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"notifiers": []client.AlertNotifierInfo{
				{Name: "game-alerts", Type: "vox", Mode: "webhook", Default: true},
				{Name: "infra-critical", Type: "vox", Mode: "bot", Default: false},
			},
		})
	}))

	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := client.New(srv.URL, queryToken, client.WithAdminToken(adminToken))
	ctx := context.Background()

	ruleSets, err := c.ListAlertRuleSets(ctx)
	require.NoError(t, err)
	require.Len(t, ruleSets, 1)
	assert.Equal(t, "oakhaven-server", ruleSets[0].Name)
	assert.Equal(t, int64(3), ruleSets[0].Revision)
	assert.Equal(t, 2, ruleSets[0].RuleCount)
	assert.Equal(t, "dev@host, git abc1234", ruleSets[0].Source)
	assert.True(t, now.Equal(ruleSets[0].UpdatedAt))

	ruleSet, err := c.GetAlertRuleSet(ctx, "oakhaven-server")
	require.NoError(t, err)
	assert.Equal(t, "oakhaven-server", ruleSet.Name)
	assert.Equal(t, int64(3), ruleSet.Revision)
	require.Len(t, ruleSet.Rules, 1)
	assert.Equal(t, "high-error-rate", ruleSet.Rules[0].ID)
	assert.Equal(t, "infra-critical", ruleSet.Rules[0].Notify)

	// Incomplete struct literal (Prune == nil) must default to non-destructive prune=false.
	diff, err := c.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{
		Source: "ci@github",
		Rules: []client.AlertRuleEntry{
			{ID: "high-error-rate", Type: "log_rate", Op: ">", Threshold: 20},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "false", lastPutQuery["prune"][0])
	assert.NotContains(t, lastPutQuery, "dry_run")
	assert.Equal(t, "ci@github", lastPutBody["source"])
	assert.Equal(t, "oakhaven-server", diff.RuleSet)
	assert.Equal(t, int64(4), diff.Revision)
	assert.False(t, diff.DryRun)
	assert.Equal(t, []string{"high-error-rate"}, diff.Created)
	assert.Equal(t, []string{"p99-latency"}, diff.Updated)
	assert.Equal(t, []string{"old-rule"}, diff.Deleted)
	assert.Equal(t, []string{"disk-absence"}, diff.Unchanged)
	assert.Equal(t, []string{"old-rule"}, diff.ResolvedNotifications)

	// Explicit Prune=false sends prune=false.
	_, err = c.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{
		Prune: new(false),
	})
	require.NoError(t, err)
	assert.Equal(t, "false", lastPutQuery["prune"][0])
	assert.NotContains(t, lastPutQuery, "dry_run")
	// Nil Rules should serialize as an empty JSON array, not null.
	assert.Equal(t, []any{}, lastPutBody["rules"])

	// Explicit Prune=true and DryRun=true send prune=true&dry_run=true.
	dryDiff, err := c.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{
		Source: "dev@host",
		Prune:  new(true),
		DryRun: true,
		Rules:  []client.AlertRuleEntry{},
	})
	require.NoError(t, err)
	assert.Equal(t, "true", lastPutQuery["prune"][0])
	assert.Equal(t, "true", lastPutQuery["dry_run"][0])
	assert.True(t, dryDiff.DryRun)

	require.NoError(t, c.DeleteAlertRuleSet(ctx, "oakhaven-server"))

	notifiers, err := c.ListAlertNotifiers(ctx)
	require.NoError(t, err)
	require.Len(t, notifiers, 2)
	assert.Equal(t, client.AlertNotifierInfo{Name: "game-alerts", Type: "vox", Mode: "webhook", Default: true}, notifiers[0])
	assert.Equal(t, client.AlertNotifierInfo{Name: "infra-critical", Type: "vox", Mode: "bot", Default: false}, notifiers[1])
}

func TestClientAlertRuleSetWritesRequireAdminTokenLocally(t *testing.T) {
	t.Parallel()

	var requestCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestCount.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name   string
		client *client.Client
	}{
		{
			name:   "no admin token option",
			client: client.New(srv.URL, "query-token"),
		},
		{
			name:   "blank admin token",
			client: client.New(srv.URL, "query-token", client.WithAdminToken("   ")),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()

			_, err := tc.client.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{})
			require.ErrorIs(t, err, client.ErrAdminTokenRequired)

			err = tc.client.DeleteAlertRuleSet(ctx, "oakhaven-server")
			require.ErrorIs(t, err, client.ErrAdminTokenRequired)
		})
	}

	assert.Equal(t, int32(0), requestCount.Load(), "writes without an admin token must not issue any HTTP requests")
}

func TestClientAlertRuleSetEmptyNameFailsLocally(t *testing.T) {
	t.Parallel()

	var requestCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestCount.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := client.New(srv.URL, "query-token", client.WithAdminToken("admin-token"))
	ctx := context.Background()

	_, err := c.GetAlertRuleSet(ctx, " ")
	require.Error(t, err)

	_, err = c.PutAlertRuleSet(ctx, "", client.AlertRuleSetSubmission{})
	require.Error(t, err)

	err = c.DeleteAlertRuleSet(ctx, "  ")
	require.Error(t, err)

	assert.Equal(t, int32(0), requestCount.Load(), "empty ruleset names must fail before issuing any HTTP requests")
}

func TestClientAlertRuleSetTypedErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("422 unknown notifier", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":           `rule "oakhaven-server/high-error-rate": unknown notifier "pagerduty"`,
				"valid_notifiers": []string{"game-alerts", "infra-critical"},
			})
		}))
		defer srv.Close()

		c := client.New(srv.URL, "query-token", client.WithAdminToken("admin-token"))
		_, err := c.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{})
		require.Error(t, err)

		var notifierErr *client.UnknownNotifierError
		require.ErrorAs(t, err, &notifierErr)
		assert.Equal(t, `rule "oakhaven-server/high-error-rate": unknown notifier "pagerduty"`, notifierErr.Message)
		assert.Equal(t, []string{"game-alerts", "infra-critical"}, notifierErr.ValidNotifiers)
		assert.Contains(t, notifierErr.Error(), "game-alerts")
		assert.Contains(t, notifierErr.Error(), "infra-critical")

		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
	})

	t.Run("409 rule collision", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": `rule id "oakhaven-server/high-error-rate" collides with an existing rule`,
			})
		}))
		defer srv.Close()

		c := client.New(srv.URL, "query-token", client.WithAdminToken("admin-token"))
		_, err := c.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{})
		require.Error(t, err)

		var collisionErr *client.RuleCollisionError
		require.ErrorAs(t, err, &collisionErr)
		assert.Equal(t, `rule id "oakhaven-server/high-error-rate" collides with an existing rule`, collisionErr.Message)
		assert.Contains(t, collisionErr.Error(), "collides with an existing rule")

		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusConflict, apiErr.StatusCode)
	})

	t.Run("501 write path disabled on put and delete", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotImplemented)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": "write path is disabled: configure server.admin_token or server.admin_token_env",
			})
		}))
		defer srv.Close()

		c := client.New(srv.URL, "query-token", client.WithAdminToken("admin-token"))

		_, putErr := c.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{})
		require.Error(t, putErr)
		var putDisabledErr *client.WritePathDisabledError
		require.ErrorAs(t, putErr, &putDisabledErr)
		assert.Contains(t, putDisabledErr.Message, "write path is disabled")
		assert.Contains(t, putDisabledErr.Error(), "write path is disabled")
		var putAPIErr *client.APIError
		require.ErrorAs(t, putErr, &putAPIErr)
		assert.Equal(t, http.StatusNotImplemented, putAPIErr.StatusCode)

		delErr := c.DeleteAlertRuleSet(ctx, "oakhaven-server")
		require.Error(t, delErr)
		var delDisabledErr *client.WritePathDisabledError
		require.ErrorAs(t, delErr, &delDisabledErr)
		assert.Contains(t, delDisabledErr.Message, "write path is disabled")
		var delAPIErr *client.APIError
		require.ErrorAs(t, delErr, &delAPIErr)
		assert.Equal(t, http.StatusNotImplemented, delAPIErr.StatusCode)
	})

	t.Run("403 forbidden stays APIError", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": "forbidden: admin token required",
			})
		}))
		defer srv.Close()

		c := client.New(srv.URL, "query-token", client.WithAdminToken("wrong-token"))
		_, err := c.PutAlertRuleSet(ctx, "oakhaven-server", client.AlertRuleSetSubmission{})
		require.Error(t, err)

		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
		assert.Equal(t, "forbidden: admin token required", apiErr.Message)
	})
}

func TestAlertRuleEntryAlias(t *testing.T) {
	t.Parallel()

	assert.Equal(t, reflect.TypeFor[alertrule.AlertRuleEntry](), reflect.TypeFor[client.AlertRuleEntry]())
}
