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
	"mime"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/sdk/go/alertrule"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type testAlertInput struct {
	RuleID string `path:"rule_id" minLength:"1" doc:"Alert rule identifier (bare config ID or qualified <ruleset>/<id>)."`
}

type testAlertResponse struct {
	Status string `json:"status" enum:"ok" doc:"Test notification delivery confirmation status."`
	RuleID string `json:"rule_id" doc:"Evaluated alert rule identifier."`
}

type testAlertOutput struct {
	Body testAlertResponse
}

type alertRuleSetListResponse struct {
	RuleSets []alertRuleSetSummary `json:"rulesets" doc:"Stored alert rule set summaries."`
}

type alertRuleSetListOutput struct {
	Body alertRuleSetListResponse
}

type getAlertRuleSetInput struct {
	Name string `path:"name" minLength:"1" doc:"Alert rule set name."`
}

type getAlertRuleSetOutput struct {
	Body *model.AlertRuleSet
}

type putAlertRuleSetInput struct {
	Name    string              `path:"name" minLength:"1" doc:"Alert rule set name matching ^[a-z0-9][a-z0-9_-]{0,63}$."`
	Prune   rawQueryParam[bool] `query:"prune" doc:"Delete stored rules absent from the submission (defaults to true)."`
	DryRun  rawQueryParam[bool] `query:"dry_run" doc:"Preview validation and diff without persisting changes (defaults to false)."`
	Body    putAlertRuleSetRequest
	RawBody []byte
}

func (i *putAlertRuleSetInput) Resolve(ctx huma.Context) []error {
	if len(i.RawBody) == 0 {
		return nil
	}
	contentType := strings.TrimSpace(ctx.Header("Content-Type"))
	if contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil {
			return []error{huma.Error415UnsupportedMediaType(fmt.Sprintf("unknown content type: %s", contentType))}
		}
		lowerMediaType := strings.ToLower(mediaType)
		if lowerMediaType != "application/json" && lowerMediaType != "json" {
			return []error{huma.Error415UnsupportedMediaType(fmt.Sprintf("unknown content type: %s", contentType))}
		}
	}
	var probe putAlertRuleSetRequest
	if err := json.Unmarshal(i.RawBody, &probe); err != nil {
		return []error{huma.Error400BadRequest(fmt.Sprintf("invalid json payload: %v", err))}
	}
	return nil
}

type putAlertRuleSetOutput struct {
	Body alertRuleSetPutResponse
}

type deleteAlertRuleSetInput struct {
	Name string `path:"name" minLength:"1" doc:"Alert rule set name."`
}

type deleteAlertRuleSetOutput struct {
	Body alertRuleSetDeleteResponse
}

type alertNotifierListResponse struct {
	Notifiers []alertNotifierSummary `json:"notifiers" doc:"Configured alert notification destinations (secrets redacted)."`
}

type alertNotifierListOutput struct {
	Body alertNotifierListResponse
}

type unknownNotifierProblem struct {
	huma.ErrorModel
	ValidNotifiers []string `json:"valid_notifiers" doc:"Configured notification destination names."`
}

func newUnknownNotifierProblem(detail string, validNotifiers []string) *unknownNotifierProblem {
	if validNotifiers == nil {
		validNotifiers = []string{}
	}
	return &unknownNotifierProblem{
		ErrorModel: huma.ErrorModel{
			Title:  http.StatusText(http.StatusUnprocessableEntity),
			Status: http.StatusUnprocessableEntity,
			Detail: detail,
		},
		ValidNotifiers: validNotifiers,
	}
}

func (s *Server) registerAlertHumaOperations(api huma.API) {
	bearerAuth := huma.Middlewares{s.humaBearerAuth(api)}
	alertReadAuth := huma.Middlewares{s.humaQueryAdminOrDeviceAuth(api, model.DeviceGrantQuery)}
	alertWriteAuth := huma.Middlewares{s.humaAdminOrDeviceAuth(api, model.DeviceGrantAlertRules)}

	huma.Register(api, huma.Operation{
		OperationID:        "testAlert",
		Method:             http.MethodPost,
		Path:               "/v1/alerts/{rule_id}/test",
		Summary:            "Trigger synthetic test alert",
		Description:        "Sends a synthetic test notification for a configured or submitted alert rule.",
		Tags:               []string{"Alerts"},
		SkipValidateParams: true,
		Middlewares:        bearerAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusNotFound,
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
		},
	}, s.humaTestAlert)

	huma.Register(api, huma.Operation{
		OperationID: "listAlertRuleSets",
		Method:      http.MethodGet,
		Path:        "/v1/alerts/rulesets",
		Summary:     "List alert rule sets",
		Description: "Lists submitted alert rule set summaries from meta.db.",
		Tags:        []string{"Alerts"},
		Middlewares: alertReadAuth,
		Errors:      []int{http.StatusUnauthorized},
	}, s.humaListAlertRuleSets)

	huma.Register(api, huma.Operation{
		OperationID:        "getAlertRuleSet",
		Method:             http.MethodGet,
		Path:               "/v1/alerts/rulesets/{name}",
		Summary:            "Get alert rule set",
		Description:        "Returns a single persisted alert rule set and its rules from meta.db.",
		Tags:               []string{"Alerts"},
		SkipValidateParams: true,
		Middlewares:        alertReadAuth,
		Errors:             []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound},
	}, s.humaGetAlertRuleSet)

	huma.Register(api, huma.Operation{
		OperationID:        "putAlertRuleSet",
		Method:             http.MethodPut,
		Path:               "/v1/alerts/rulesets/{name}",
		Summary:            "Replace alert rule set",
		Description:        "Validates and declaratively replaces a named alert rule set in meta.db, returning the computed rule diff.",
		Tags:               []string{"Alerts"},
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Middlewares:        alertWriteAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusConflict,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusUnprocessableEntity,
			http.StatusNotImplemented,
		},
	}, s.humaPutAlertRuleSet)
	if pathItem := api.OpenAPI().Paths["/v1/alerts/rulesets/{name}"]; pathItem != nil && pathItem.Put != nil {
		pathItem.Put.Responses["422"] = &huma.Response{
			Description: http.StatusText(http.StatusUnprocessableEntity),
			Content: map[string]*huma.MediaType{
				"application/problem+json": {
					Schema: api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[unknownNotifierProblem](), true, ""),
				},
			},
		}
	}

	huma.Register(api, huma.Operation{
		OperationID:        "deleteAlertRuleSet",
		Method:             http.MethodDelete,
		Path:               "/v1/alerts/rulesets/{name}",
		Summary:            "Delete alert rule set",
		Description:        "Deletes a stored alert rule set and prunes its alert states from meta.db while retaining transition history.",
		Tags:               []string{"Alerts"},
		SkipValidateParams: true,
		Middlewares:        alertWriteAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusNotImplemented,
		},
	}, s.humaDeleteAlertRuleSet)

	huma.Register(api, huma.Operation{
		OperationID: "listAlertNotifiers",
		Method:      http.MethodGet,
		Path:        "/v1/alerts/notifiers",
		Summary:     "List alert notifiers",
		Description: "Lists configured alert notification destinations without exposing secrets.",
		Tags:        []string{"Alerts"},
		Middlewares: alertReadAuth,
		Errors:      []int{http.StatusUnauthorized},
	}, s.humaListAlertNotifiers)
}

func (s *Server) humaTestAlert(ctx context.Context, input *testAlertInput) (*testAlertOutput, error) {
	ruleID := strings.TrimSpace(input.RuleID)
	if ruleID == "" {
		return nil, huma.Error400BadRequest("rule_id is required")
	}
	if s == nil || s.evaluator == nil {
		return nil, huma.Error503ServiceUnavailable("alert evaluator is not configured")
	}

	if err := s.evaluator.TestRule(ctx, ruleID); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return nil, huma.Error404NotFound(err.Error())
		}
		return nil, huma.Error502BadGateway(err.Error())
	}

	return &testAlertOutput{
		Body: testAlertResponse{
			Status: "ok",
			RuleID: ruleID,
		},
	}, nil
}

func (s *Server) humaListAlertRuleSets(ctx context.Context, _ *struct{}) (*alertRuleSetListOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	ruleSets, err := s.store.ListAlertRuleSets(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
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
	return &alertRuleSetListOutput{
		Body: alertRuleSetListResponse{RuleSets: summaries},
	}, nil
}

func (s *Server) humaGetAlertRuleSet(ctx context.Context, input *getAlertRuleSetInput) (*getAlertRuleSetOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	name := input.Name
	if strings.TrimSpace(name) == "" {
		return nil, huma.Error400BadRequest("ruleset name is required")
	}

	ruleSet, found, err := s.store.GetAlertRuleSet(ctx, name)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if !found {
		return nil, huma.Error404NotFound("ruleset not found")
	}
	if ruleSet.Rules == nil {
		ruleSet.Rules = []config.AlertRuleEntry{}
	}
	return &getAlertRuleSetOutput{Body: &ruleSet}, nil
}

func (s *Server) humaListAlertNotifiers(_ context.Context, _ *struct{}) (*alertNotifierListOutput, error) {
	if s == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("server configuration is unavailable")
	}

	notifiers := configuredNotifiers(s.cfg.Alerts)
	names := make([]string, 0, len(notifiers))
	for name := range notifiers {
		names = append(names, name)
	}
	slices.Sort(names)

	summaries := make([]alertNotifierSummary, 0, len(names))
	for _, name := range names {
		notifierConfig := notifiers[name]
		notifierType := strings.TrimSpace(notifierConfig.Type)
		mode := strings.TrimSpace(notifierConfig.Mode)
		if notifierType == "vox" && mode == "" {
			mode = "webhook"
		}
		summaries = append(summaries, alertNotifierSummary{
			Name:    name,
			Type:    notifierType,
			Mode:    mode,
			Default: notifierConfig.Default,
		})
	}
	return &alertNotifierListOutput{
		Body: alertNotifierListResponse{Notifiers: summaries},
	}, nil
}

func (s *Server) humaPutAlertRuleSet(ctx context.Context, input *putAlertRuleSetInput) (*putAlertRuleSetOutput, error) {
	if s == nil || s.store == nil || s.cfg == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	name := input.Name
	if !alerts.IsValidRuleSetName(name) {
		return nil, huma.Error400BadRequest(fmt.Sprintf("invalid ruleset name %q (must match %s)", name, alertrule.IdentifierPattern))
	}

	prune := true
	if rawPrune := strings.TrimSpace(input.Prune.Raw); rawPrune != "" {
		parsed, err := strconv.ParseBool(rawPrune)
		if err != nil {
			return nil, huma.Error400BadRequest(fmt.Sprintf("invalid 'prune': %q", rawPrune))
		}
		prune = parsed
	}

	dryRun := false
	if rawDryRun := strings.TrimSpace(input.DryRun.Raw); rawDryRun != "" {
		parsed, err := strconv.ParseBool(rawDryRun)
		if err != nil {
			return nil, huma.Error400BadRequest(fmt.Sprintf("invalid 'dry_run': %q", rawDryRun))
		}
		dryRun = parsed
	}

	payload, err := decodePutAlertRuleSetPayload(input.RawBody)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	if payload.RuleSet != "" && payload.RuleSet != name {
		return nil, huma.Error400BadRequest(fmt.Sprintf("body ruleset %q does not match path ruleset %q", payload.RuleSet, name))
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
		return nil, huma.Error400BadRequest(err.Error())
	}

	validDestinations := configuredNotifierNames(s.cfg.Alerts)
	if err := alerts.ValidateRules(submitted, validDestinations, name); err != nil {
		return nil, newUnknownNotifierProblem(err.Error(), validDestinations)
	}

	s.ruleSetMu.Lock()
	defer s.ruleSetMu.Unlock()

	allSets, err := s.store.ListAlertRuleSets(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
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
			return nil, huma.Error409Conflict(fmt.Sprintf("rule id %q collides with an existing rule", qualifiedID))
		}
	}

	merged, diff := diffAlertRules(storedSet.Rules, submitted, prune)
	resolvedNotifications, err := findFiringDeletedRules(ctx, s.store, name, diff.Deleted)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	revision := storedSet.Revision + 1
	if !dryRun {
		if err := s.store.PutAlertRuleSet(ctx, model.AlertRuleSet{
			Name:   name,
			Source: payload.Source,
			Rules:  merged,
		}); err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}

		if len(diff.Deleted) > 0 {
			qualifiedDeleted := make([]string, 0, len(diff.Deleted))
			for _, ruleID := range diff.Deleted {
				qualifiedDeleted = append(qualifiedDeleted, alerts.QualifyRuleID(name, ruleID))
			}
			if err := s.store.DeleteAlertStates(ctx, qualifiedDeleted); err != nil {
				return nil, huma.Error500InternalServerError(err.Error())
			}
		}

		persisted, found, err := s.store.GetAlertRuleSet(ctx, name)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		if found {
			revision = persisted.Revision
		}
	}

	metricRetention := s.store.EffectiveMetricRetention()
	logRetention := s.store.EffectiveLogRetention()
	for _, rule := range submitted {
		lookback, effectiveRetention, source, exceeds := alerts.CheckLookbackExceedsRetention(rule, metricRetention, logRetention)
		if !exceeds {
			continue
		}
		if s.logger != nil {
			s.logger.Warn("submitted alert rule lookback exceeds store retention; rule may be structurally inert",
				"rule_id", alerts.QualifyRuleID(name, rule.ID),
				"rule_type", rule.Type,
				"source", source,
				"lookback", lookback.String(),
				"effective_retention", effectiveRetention.String(),
				"dry_run", dryRun,
			)
		}
		if !dryRun && s.alertSubmitWarnings != nil {
			s.alertSubmitWarnings.Inc(map[string]string{
				"rule_type": alertrule.NormalizeRuleTypeLabel(rule.Type),
				"reason":    "retention_exceeded",
			})
		}
	}

	return &putAlertRuleSetOutput{
		Body: alertRuleSetPutResponse{
			RuleSet:               name,
			Revision:              revision,
			DryRun:                dryRun,
			Created:               diff.Created,
			Updated:               diff.Updated,
			Deleted:               diff.Deleted,
			Unchanged:             diff.Unchanged,
			ResolvedNotifications: resolvedNotifications,
		},
	}, nil
}

func (s *Server) humaDeleteAlertRuleSet(ctx context.Context, input *deleteAlertRuleSetInput) (*deleteAlertRuleSetOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	name := input.Name
	if !alerts.IsValidRuleSetName(name) {
		return nil, huma.Error400BadRequest(fmt.Sprintf("invalid ruleset name %q (must match %s)", name, alertrule.IdentifierPattern))
	}

	s.ruleSetMu.Lock()
	defer s.ruleSetMu.Unlock()

	existing, found, err := s.store.GetAlertRuleSet(ctx, name)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if !found {
		return nil, huma.Error404NotFound("ruleset not found")
	}

	deleted := make([]string, 0, len(existing.Rules))
	qualified := make([]string, 0, len(existing.Rules))
	for _, rule := range existing.Rules {
		deleted = append(deleted, rule.ID)
		qualified = append(qualified, alerts.QualifyRuleID(name, rule.ID))
	}
	slices.Sort(deleted)

	resolvedNotifications, err := findFiringDeletedRules(ctx, s.store, name, deleted)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	if err := s.store.DeleteAlertRuleSet(ctx, name); err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	if err := s.store.DeleteAlertStates(ctx, qualified); err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &deleteAlertRuleSetOutput{
		Body: alertRuleSetDeleteResponse{
			RuleSet:               name,
			Deleted:               deleted,
			ResolvedNotifications: resolvedNotifications,
		},
	}, nil
}

func decodePutAlertRuleSetPayload(rawBody []byte) (putAlertRuleSetRequest, error) {
	var payload putAlertRuleSetRequest
	decoder := json.NewDecoder(bytes.NewReader(rawBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return putAlertRuleSetRequest{}, fmt.Errorf("invalid json payload: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return putAlertRuleSetRequest{}, errors.New("invalid json payload: unexpected trailing data")
	}
	return payload, nil
}
