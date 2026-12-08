// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestDiffAlertRules(t *testing.T) {
	baseRule := func(id string, threshold float64) config.AlertRuleEntry {
		return config.AlertRuleEntry{
			ID:             id,
			Type:           "log_rate",
			Severity:       "warning",
			Project:        "oakhaven",
			Window:         5 * time.Minute,
			Op:             ">",
			Threshold:      threshold,
			RepeatInterval: time.Hour,
		}
	}

	t.Run("fresh create marks all submitted rules as created", func(t *testing.T) {
		submitted := []config.AlertRuleEntry{
			baseRule("zeta", 10),
			baseRule("alpha", 5),
		}
		merged, diff := diffAlertRules(nil, submitted, true)
		assert.Equal(t, submitted, merged)
		assert.Equal(t, []string{"alpha", "zeta"}, diff.Created)
		assert.Empty(t, diff.Updated)
		assert.Empty(t, diff.Deleted)
		assert.Empty(t, diff.Unchanged)
	})

	t.Run("second submit classifies created updated deleted and unchanged", func(t *testing.T) {
		stored := []config.AlertRuleEntry{
			baseRule("p99-latency", 100),
			baseRule("old-rule", 20),
			baseRule("disk-absence", 1),
		}
		submitted := []config.AlertRuleEntry{
			baseRule("high-error-rate", 25),
			baseRule("p99-latency", 200), // updated threshold
			baseRule("disk-absence", 1),  // unchanged
		}
		merged, diff := diffAlertRules(stored, submitted, true)
		assert.Equal(t, submitted, merged)
		assert.Equal(t, []string{"high-error-rate"}, diff.Created)
		assert.Equal(t, []string{"p99-latency"}, diff.Updated)
		assert.Equal(t, []string{"old-rule"}, diff.Deleted)
		assert.Equal(t, []string{"disk-absence"}, diff.Unchanged)
	})

	t.Run("prune false retains omitted stored rules and reports nothing deleted", func(t *testing.T) {
		stored := []config.AlertRuleEntry{
			baseRule("keep-omitted", 10),
			baseRule("update-me", 20),
		}
		submitted := []config.AlertRuleEntry{
			baseRule("update-me", 30),
			baseRule("new-rule", 5),
		}
		merged, diff := diffAlertRules(stored, submitted, false)
		assert.Len(t, merged, 3)
		assert.Equal(t, []string{"new-rule"}, diff.Created)
		assert.Equal(t, []string{"update-me"}, diff.Updated)
		assert.Empty(t, diff.Deleted)
		assert.Equal(t, []string{"keep-omitted"}, diff.Unchanged)

		mergedIDs := make([]string, 0, len(merged))
		for _, rule := range merged {
			mergedIDs = append(mergedIDs, rule.ID)
		}
		assert.Contains(t, mergedIDs, "keep-omitted")
		assert.Contains(t, mergedIDs, "update-me")
		assert.Contains(t, mergedIDs, "new-rule")
	})

	t.Run("nil and empty slices or maps are treated as unchanged", func(t *testing.T) {
		storedRule := baseRule("stable", 10)
		storedRule.Where = nil
		storedRule.GroupBy = nil
		storedRule.Levels = nil

		submittedRule := baseRule("stable", 10)
		submittedRule.Where = map[string]string{}
		submittedRule.GroupBy = []string{}
		submittedRule.Levels = []string{}

		_, diff := diffAlertRules([]config.AlertRuleEntry{storedRule}, []config.AlertRuleEntry{submittedRule}, true)
		assert.Empty(t, diff.Created)
		assert.Empty(t, diff.Updated)
		assert.Empty(t, diff.Deleted)
		assert.Equal(t, []string{"stable"}, diff.Unchanged)
	})

	t.Run("empty submission with prune true deletes all stored rules", func(t *testing.T) {
		stored := []config.AlertRuleEntry{
			baseRule("r1", 10),
			baseRule("r2", 20),
		}
		merged, diff := diffAlertRules(stored, []config.AlertRuleEntry{}, true)
		assert.Empty(t, merged)
		assert.Empty(t, diff.Created)
		assert.Empty(t, diff.Updated)
		assert.Equal(t, []string{"r1", "r2"}, diff.Deleted)
		assert.Empty(t, diff.Unchanged)
	})
}

func newRuleSetTestServer(t *testing.T, mutate func(*config.Config)) (*Server, *storage.Store, http.Handler) {
	t.Helper()
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "secret-admin-token"
	cfg.Alerts.Notifiers = map[string]config.NotifierConfig{
		"game-alerts": {
			Type:          "vox",
			Mode:          "webhook",
			WebhookURL:    "https://discord.com/api/webhooks/999/super-secret-webhook",
			WebhookURLEnv: "DISCORD_GAME_ALERTS_WEBHOOK",
			Default:       true,
		},
		"infra-critical": {
			Type:        "vox",
			Mode:        "bot",
			BotToken:    "super-secret-bot-token",
			BotTokenEnv: "DISCORD_INFRA_BOT_TOKEN",
			ChannelID:   "123456789012345678",
			VoxBin:      "/usr/local/bin/custom-vox",
		},
	}
	if mutate != nil {
		mutate(cfg)
	}
	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.NoError(t, err)
	return srv, store, srv.queryHandler()
}

func doJSONRequest(t *testing.T, handler http.Handler, method, target, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		switch typed := body.(type) {
		case string:
			reader = bytes.NewReader([]byte(typed))
		case []byte:
			reader = bytes.NewReader(typed)
		default:
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			reader = bytes.NewReader(raw)
		}
	} else {
		reader = bytes.NewReader(nil)
	}

	req := httptest.NewRequest(method, target, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func sampleLogRateRule(id string, threshold float64, notify string) config.AlertRuleEntry {
	return config.AlertRuleEntry{
		ID:             id,
		Type:           "log_rate",
		Severity:       "critical",
		Project:        "1",
		Levels:         []string{"error", "fatal"},
		Window:         5 * time.Minute,
		Op:             ">",
		Threshold:      threshold,
		For:            2 * time.Minute,
		RepeatInterval: 30 * time.Minute,
		NotifyResolved: true,
		Notify:         notify,
	}
}

func TestAlertRuleSetsAuthMatrix(t *testing.T) {
	t.Run("read endpoints accept query or admin token and reject missing or wrong token", func(t *testing.T) {
		_, _, handler := newRuleSetTestServer(t, nil)

		for _, path := range []string{"/v1/alerts/rulesets", "/v1/alerts/notifiers"} {
			rec := doJSONRequest(t, handler, http.MethodGet, path, "", nil)
			assert.Equal(t, http.StatusUnauthorized, rec.Code, "path=%s no token", path)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

			rec = doJSONRequest(t, handler, http.MethodGet, path, "wrong-token", nil)
			assert.Equal(t, http.StatusUnauthorized, rec.Code, "path=%s wrong token", path)
			assert.Equal(t, "Bearer", rec.Header().Get("WWW-Authenticate"))

			rec = doJSONRequest(t, handler, http.MethodGet, path, "secret-query-token", nil)
			assert.Equal(t, http.StatusOK, rec.Code, "path=%s query token", path)

			rec = doJSONRequest(t, handler, http.MethodGet, path, "secret-admin-token", nil)
			assert.Equal(t, http.StatusOK, rec.Code, "path=%s admin token", path)
		}

		// GET single ruleset also accepts query or admin token (404 when absent).
		rec := doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/rulesets/oakhaven-server", "secret-query-token", nil)
		assert.Equal(t, http.StatusNotFound, rec.Code)

		rec = doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", nil)
		assert.Equal(t, http.StatusNotFound, rec.Code)

		rec = doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/rulesets/oakhaven-server", "", nil)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("write endpoints enforce admin token", func(t *testing.T) {
		_, _, handler := newRuleSetTestServer(t, nil)
		payload := map[string]any{
			"rules": []config.AlertRuleEntry{sampleLogRateRule("high-errors", 10, "")},
		}

		// Missing token -> 401.
		rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "", payload)
		assert.Equal(t, http.StatusUnauthorized, rec.Code)

		// Query token -> 403.
		rec = doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-query-token", payload)
		assert.Equal(t, http.StatusForbidden, rec.Code)

		rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/alerts/rulesets/oakhaven-server", "secret-query-token", nil)
		assert.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("write endpoints return 501 when admin token is unconfigured", func(t *testing.T) {
		_, _, handler := newRuleSetTestServer(t, func(cfg *config.Config) {
			cfg.Server.AdminToken = ""
		})
		payload := map[string]any{
			"rules": []config.AlertRuleEntry{sampleLogRateRule("high-errors", 10, "")},
		}

		rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-query-token", payload)
		assert.Equal(t, http.StatusNotImplemented, rec.Code)

		rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/alerts/rulesets/oakhaven-server", "secret-query-token", nil)
		assert.Equal(t, http.StatusNotImplemented, rec.Code)

		// Read endpoints still work with query token.
		rec = doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/rulesets", "secret-query-token", nil)
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("query_auth none allows unauthenticated reads but still enforces admin writes", func(t *testing.T) {
		_, _, handler := newRuleSetTestServer(t, func(cfg *config.Config) {
			cfg.Server.QueryToken = ""
			cfg.Server.QueryAuth = config.QueryAuthNone
		})

		rec := doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/rulesets", "", nil)
		assert.Equal(t, http.StatusOK, rec.Code)

		rec = doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/notifiers", "", nil)
		assert.Equal(t, http.StatusOK, rec.Code)

		rec = doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "", map[string]any{"rules": []any{}})
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}

func TestAlertRuleSetsCRUDAndDeclarativeReplace(t *testing.T) {
	_, store, handler := newRuleSetTestServer(t, nil)
	ctx := context.Background()

	// 1. PUT creates a set and returns revision: 1 with every rule in created.
	initialPayload := map[string]any{
		"source": "dev@workstation, git aaa1111",
		"rules": []config.AlertRuleEntry{
			sampleLogRateRule("p99-latency", 100, "game-alerts"),
			sampleLogRateRule("old-rule", 20, "infra-critical"),
			sampleLogRateRule("disk-absence", 5, ""),
		},
	}
	rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", initialPayload)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var putResp alertRuleSetPutResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &putResp))
	assert.Equal(t, "oakhaven-server", putResp.RuleSet)
	assert.Equal(t, int64(1), putResp.Revision)
	assert.False(t, putResp.DryRun)
	assert.Equal(t, []string{"disk-absence", "old-rule", "p99-latency"}, putResp.Created)
	assert.Empty(t, putResp.Updated)
	assert.Empty(t, putResp.Deleted)
	assert.Empty(t, putResp.Unchanged)
	assert.Empty(t, putResp.ResolvedNotifications)

	// Verify GET /v1/alerts/rulesets lists the summary.
	rec = doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/rulesets", "secret-query-token", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var listResp struct {
		RuleSets []alertRuleSetSummary `json:"rulesets"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.Len(t, listResp.RuleSets, 1)
	assert.Equal(t, "oakhaven-server", listResp.RuleSets[0].Name)
	assert.Equal(t, int64(1), listResp.RuleSets[0].Revision)
	assert.Equal(t, 3, listResp.RuleSets[0].RuleCount)
	assert.Equal(t, "dev@workstation, git aaa1111", listResp.RuleSets[0].Source)
	assert.False(t, listResp.RuleSets[0].UpdatedAt.IsZero())

	// Verify GET /v1/alerts/rulesets/{name} returns full stored set.
	rec = doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/rulesets/oakhaven-server", "secret-query-token", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var gotSet model.AlertRuleSet
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &gotSet))
	assert.Equal(t, "oakhaven-server", gotSet.Name)
	assert.Equal(t, int64(1), gotSet.Revision)
	assert.Len(t, gotSet.Rules, 3)

	// Seed alert_states: old-rule is firing, disk-absence is firing, p99-latency is ok.
	now := time.Now().UTC()
	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:   alerts.QualifyRuleID("oakhaven-server", "old-rule"),
		GroupKey: "server=1",
		State:    model.AlertStatusFiring,
		Since:    now,
		LastEval: now,
	}))
	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:   alerts.QualifyRuleID("oakhaven-server", "disk-absence"),
		GroupKey: "",
		State:    model.AlertStatusFiring,
		Since:    now,
		LastEval: now,
	}))
	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:   alerts.QualifyRuleID("oakhaven-server", "p99-latency"),
		GroupKey: "",
		State:    model.AlertStatusOK,
		Since:    now,
		LastEval: now,
	}))

	// 2. dry_run=1 computes the diff and leaves store and alert_states untouched.
	secondPayload := map[string]any{
		"source": "ci@runner, git bbb2222",
		"rules": []config.AlertRuleEntry{
			sampleLogRateRule("high-error-rate", 25, "game-alerts"), // created
			sampleLogRateRule("p99-latency", 250, "game-alerts"),    // updated
			sampleLogRateRule("disk-absence", 5, ""),                // unchanged
		},
	}
	rec = doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server?dry_run=1", "secret-admin-token", secondPayload)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var dryResp alertRuleSetPutResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &dryResp))
	assert.Equal(t, "oakhaven-server", dryResp.RuleSet)
	assert.Equal(t, int64(2), dryResp.Revision)
	assert.True(t, dryResp.DryRun)
	assert.Equal(t, []string{"high-error-rate"}, dryResp.Created)
	assert.Equal(t, []string{"p99-latency"}, dryResp.Updated)
	assert.Equal(t, []string{"old-rule"}, dryResp.Deleted)
	assert.Equal(t, []string{"disk-absence"}, dryResp.Unchanged)
	assert.Equal(t, []string{"old-rule"}, dryResp.ResolvedNotifications)

	// Confirm nothing changed in storage or alert_states.
	storedAfterDry, found, err := store.GetAlertRuleSet(ctx, "oakhaven-server")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(1), storedAfterDry.Revision)
	assert.Equal(t, "dev@workstation, git aaa1111", storedAfterDry.Source)

	statesAfterDry, err := store.LoadAlertStates(ctx)
	require.NoError(t, err)
	assert.Len(t, statesAfterDry, 3)

	// 3. Second real PUT applies diff, increments revision to 2, and prunes old-rule state.
	rec = doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", secondPayload)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var secondResp alertRuleSetPutResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &secondResp))
	assert.Equal(t, "oakhaven-server", secondResp.RuleSet)
	assert.Equal(t, int64(2), secondResp.Revision)
	assert.False(t, secondResp.DryRun)
	assert.Equal(t, []string{"high-error-rate"}, secondResp.Created)
	assert.Equal(t, []string{"p99-latency"}, secondResp.Updated)
	assert.Equal(t, []string{"old-rule"}, secondResp.Deleted)
	assert.Equal(t, []string{"disk-absence"}, secondResp.Unchanged)
	assert.Equal(t, []string{"old-rule"}, secondResp.ResolvedNotifications)

	statesAfterPut, err := store.LoadAlertStates(ctx)
	require.NoError(t, err)
	stateRuleIDs := make([]string, 0, len(statesAfterPut))
	for _, st := range statesAfterPut {
		stateRuleIDs = append(stateRuleIDs, st.RuleID)
	}
	assert.NotContains(t, stateRuleIDs, alerts.QualifyRuleID("oakhaven-server", "old-rule"))
	assert.Contains(t, stateRuleIDs, alerts.QualifyRuleID("oakhaven-server", "disk-absence"))
	assert.Contains(t, stateRuleIDs, alerts.QualifyRuleID("oakhaven-server", "p99-latency"))

	// 4. prune=false keeps omitted rules and reports nothing in deleted.
	noPrunePayload := map[string]any{
		"source": "dev@workstation, git ccc3333",
		"rules": []config.AlertRuleEntry{
			sampleLogRateRule("extra-rule", 15, "game-alerts"),
		},
	}
	rec = doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server?prune=false", "secret-admin-token", noPrunePayload)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var noPruneResp alertRuleSetPutResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &noPruneResp))
	assert.Equal(t, int64(3), noPruneResp.Revision)
	assert.Equal(t, []string{"extra-rule"}, noPruneResp.Created)
	assert.Empty(t, noPruneResp.Updated)
	assert.Empty(t, noPruneResp.Deleted)
	assert.Equal(t, []string{"disk-absence", "high-error-rate", "p99-latency"}, noPruneResp.Unchanged)
	assert.Empty(t, noPruneResp.ResolvedNotifications)

	storedAfterNoPrune, found, err := store.GetAlertRuleSet(ctx, "oakhaven-server")
	require.NoError(t, err)
	require.True(t, found)
	assert.Len(t, storedAfterNoPrune.Rules, 4)

	// 5. DELETE removes the set and all its alert_states rows, leaving other sets untouched.
	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:   "other-set/keep-me",
		GroupKey: "",
		State:    model.AlertStatusFiring,
		Since:    now,
		LastEval: now,
	}))
	require.NoError(t, store.AppendAlertTransition(ctx, model.AlertTransition{
		RuleID:       alerts.QualifyRuleID("oakhaven-server", "disk-absence"),
		TransitionAt: now,
		FromState:    model.AlertStatusOK,
		ToState:      model.AlertStatusFiring,
		Summary:      "firing",
	}))

	rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var deleteResp alertRuleSetDeleteResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &deleteResp))
	assert.Equal(t, "oakhaven-server", deleteResp.RuleSet)
	assert.Equal(t, []string{"disk-absence", "extra-rule", "high-error-rate", "p99-latency"}, deleteResp.Deleted)
	assert.Equal(t, []string{"disk-absence"}, deleteResp.ResolvedNotifications)

	_, found, err = store.GetAlertRuleSet(ctx, "oakhaven-server")
	require.NoError(t, err)
	assert.False(t, found)

	remainingStates, err := store.LoadAlertStates(ctx)
	require.NoError(t, err)
	require.Len(t, remainingStates, 1)
	assert.Equal(t, "other-set/keep-me", remainingStates[0].RuleID)

	// alert_history is preserved as audit trail.
	history, err := store.ListAlertHistory(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, history, 1)

	// Deleting again returns 404.
	rec = doJSONRequest(t, handler, http.MethodDelete, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestAlertRuleSetsValidationAndStatusCodes(t *testing.T) {
	t.Run("400 on malformed json, unknown field, invalid ruleset name, body mismatch, bad rule, slash in id, duplicate id", func(t *testing.T) {
		_, store, handler := newRuleSetTestServer(t, nil)
		ctx := context.Background()

		cases := []struct {
			name   string
			path   string
			body   any
			expect int
		}{
			{
				name:   "malformed json",
				path:   "/v1/alerts/rulesets/oakhaven-server",
				body:   `{"rules": [`,
				expect: http.StatusBadRequest,
			},
			{
				name:   "unknown json field",
				path:   "/v1/alerts/rulesets/oakhaven-server",
				body:   `{"rules": [], "bogus": true}`,
				expect: http.StatusBadRequest,
			},
			{
				name:   "invalid path ruleset name",
				path:   "/v1/alerts/rulesets/Bad_Name",
				body:   map[string]any{"rules": []any{}},
				expect: http.StatusBadRequest,
			},
			{
				name: "body ruleset mismatches path",
				path: "/v1/alerts/rulesets/oakhaven-server",
				body: map[string]any{
					"ruleset": "other-server",
					"rules":   []config.AlertRuleEntry{sampleLogRateRule("r1", 10, "")},
				},
				expect: http.StatusBadRequest,
			},
			{
				name:   "invalid prune query param",
				path:   "/v1/alerts/rulesets/oakhaven-server?prune=maybe",
				body:   map[string]any{"rules": []any{}},
				expect: http.StatusBadRequest,
			},
			{
				name:   "invalid dry_run query param",
				path:   "/v1/alerts/rulesets/oakhaven-server?dry_run=nope",
				body:   map[string]any{"rules": []any{}},
				expect: http.StatusBadRequest,
			},
			{
				name: "invalid rule type",
				path: "/v1/alerts/rulesets/oakhaven-server",
				body: map[string]any{
					"rules": []config.AlertRuleEntry{
						sampleLogRateRule("valid-rule", 10, ""),
						{ID: "bad-type", Type: "nonexistent"},
					},
				},
				expect: http.StatusBadRequest,
			},
			{
				name: "rule id containing slash",
				path: "/v1/alerts/rulesets/oakhaven-server",
				body: map[string]any{
					"rules": []config.AlertRuleEntry{sampleLogRateRule("nested/rule", 10, "")},
				},
				expect: http.StatusBadRequest,
			},
			{
				name: "duplicate rule id in submission",
				path: "/v1/alerts/rulesets/oakhaven-server",
				body: map[string]any{
					"rules": []config.AlertRuleEntry{
						sampleLogRateRule("dup-rule", 10, ""),
						sampleLogRateRule("dup-rule", 20, ""),
					},
				},
				expect: http.StatusBadRequest,
			},
		}

		for _, tc := range cases {
			rec := doJSONRequest(t, handler, http.MethodPut, tc.path, "secret-admin-token", tc.body)
			assert.Equal(t, tc.expect, rec.Code, "case=%s body=%s", tc.name, rec.Body.String())
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"), "case=%s", tc.name)
			var problem huma.ErrorModel
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem), "case=%s", tc.name)
			assert.Equal(t, tc.expect, problem.Status, "case=%s", tc.name)
		}

		// All-or-nothing: nothing was written to storage.
		sets, err := store.ListAlertRuleSets(ctx)
		require.NoError(t, err)
		assert.Empty(t, sets)

		// Matching body ruleset is accepted.
		rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", map[string]any{
			"ruleset": "oakhaven-server",
			"rules":   []config.AlertRuleEntry{sampleLogRateRule("r1", 10, "")},
		})
		assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	})

	t.Run("413 on body larger than maxQueryPatchBodyBytes", func(t *testing.T) {
		_, _, handler := newRuleSetTestServer(t, nil)
		oversized := strings.Repeat("a", maxQueryPatchBodyBytes+16)
		rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", oversized)
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	})

	t.Run("422 on unknown notify destination lists valid destination names", func(t *testing.T) {
		_, store, handler := newRuleSetTestServer(t, nil)
		ctx := context.Background()

		rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", map[string]any{
			"rules": []config.AlertRuleEntry{
				sampleLogRateRule("r1", 10, "unknown-dest"),
			},
		})
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

		var errResp struct {
			huma.ErrorModel
			ValidNotifiers []string `json:"valid_notifiers"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
		assert.Equal(t, http.StatusUnprocessableEntity, errResp.Status)
		assert.Equal(t, http.StatusText(http.StatusUnprocessableEntity), errResp.Title)
		assert.Contains(t, errResp.Detail, "unknown-dest")
		assert.Contains(t, errResp.Detail, "game-alerts")
		assert.Contains(t, errResp.Detail, "infra-critical")
		assert.Equal(t, []string{"game-alerts", "infra-critical"}, errResp.ValidNotifiers)

		sets, err := store.ListAlertRuleSets(ctx)
		require.NoError(t, err)
		assert.Empty(t, sets)
	})

	t.Run("409 on collision with observe.yaml rule", func(t *testing.T) {
		_, store, handler := newRuleSetTestServer(t, func(cfg *config.Config) {
			cfg.Alerts.Rules = []config.AlertRuleEntry{
				{
					ID:        "oakhaven-server/legacy-collision",
					Type:      "log_rate",
					Severity:  "warning",
					Window:    time.Minute,
					Op:        ">",
					Threshold: 1,
				},
			}
		})
		ctx := context.Background()

		rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", map[string]any{
			"rules": []config.AlertRuleEntry{
				sampleLogRateRule("legacy-collision", 10, ""),
			},
		})
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "oakhaven-server/legacy-collision")

		_, found, err := store.GetAlertRuleSet(ctx, "oakhaven-server")
		require.NoError(t, err)
		assert.False(t, found)
	})

	t.Run("error precedence: 400 before 422 before 409", func(t *testing.T) {
		_, _, handler := newRuleSetTestServer(t, func(cfg *config.Config) {
			cfg.Alerts.Rules = []config.AlertRuleEntry{
				{
					ID:       "oakhaven-server/collide-me",
					Type:     "new_issue",
					Severity: "warning",
				},
			}
		})

		// Both bad rule (400) and unknown notify (422) and collision (409) -> 400 wins.
		rec := doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", map[string]any{
			"rules": []config.AlertRuleEntry{
				{ID: "collide-me", Type: "invalid_type", Notify: "missing-dest"},
			},
		})
		assert.Equal(t, http.StatusBadRequest, rec.Code)

		// Valid rule shape, unknown notify (422), and collision (409) -> 422 wins.
		rec = doJSONRequest(t, handler, http.MethodPut, "/v1/alerts/rulesets/oakhaven-server", "secret-admin-token", map[string]any{
			"rules": []config.AlertRuleEntry{
				sampleLogRateRule("collide-me", 10, "missing-dest"),
			},
		})
		assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	})
}

func TestAlertNotifiersEndpointRedactsSecrets(t *testing.T) {
	_, _, handler := newRuleSetTestServer(t, nil)

	rec := doJSONRequest(t, handler, http.MethodGet, "/v1/alerts/notifiers", "secret-query-token", nil)
	require.Equal(t, http.StatusOK, rec.Code)

	rawBody := rec.Body.String()
	// Assert no secrets, env var names, channel IDs, or vox_bin paths appear in the response.
	forbidden := []string{
		"https://discord.com/api/webhooks/999/super-secret-webhook",
		"super-secret-webhook",
		"DISCORD_GAME_ALERTS_WEBHOOK",
		"super-secret-bot-token",
		"DISCORD_INFRA_BOT_TOKEN",
		"123456789012345678",
		"/usr/local/bin/custom-vox",
		"webhook_url",
		"bot_token",
		"channel_id",
		"vox_bin",
	}
	for _, needle := range forbidden {
		assert.NotContains(t, rawBody, needle, "response leaked %q", needle)
	}

	var resp struct {
		Notifiers []alertNotifierSummary `json:"notifiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, []alertNotifierSummary{
		{
			Name:    "game-alerts",
			Type:    "vox",
			Mode:    "webhook",
			Default: true,
		},
		{
			Name:    "infra-critical",
			Type:    "vox",
			Mode:    "bot",
			Default: false,
		},
	}, resp.Notifiers)

	t.Run("singular alerts.notifier fallback", func(t *testing.T) {
		_, _, singularHandler := newRuleSetTestServer(t, func(cfg *config.Config) {
			cfg.Alerts.Notifiers = nil
			cfg.Alerts.Notifier = config.NotifierConfig{
				Type:          "vox",
				WebhookURL:    "https://discord.com/api/webhooks/111/singular-secret",
				WebhookURLEnv: "DISCORD_SINGULAR_WEBHOOK",
			}
		})

		rec := doJSONRequest(t, singularHandler, http.MethodGet, "/v1/alerts/notifiers", "secret-query-token", nil)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.NotContains(t, rec.Body.String(), "singular-secret")
		assert.NotContains(t, rec.Body.String(), "DISCORD_SINGULAR_WEBHOOK")

		var singularResp struct {
			Notifiers []alertNotifierSummary `json:"notifiers"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &singularResp))
		assert.Equal(t, []alertNotifierSummary{
			{
				Name:    config.DefaultNotifierName,
				Type:    "vox",
				Mode:    "webhook",
				Default: true,
			},
		}, singularResp.Notifiers)
	})
}
