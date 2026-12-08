// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/grafana"
	"github.com/cafecito-games/observe/internal/model"
)

const maxQueryPatchBodyBytes = 1 << 20 // 1 MiB

func (s *Server) queryHandler() http.Handler {
	mux := http.NewServeMux()
	s.newQueryHumaAPI(mux)

	handleQuery := func(pattern string, handler http.Handler) {
		mux.Handle(pattern, s.bearerAuthMiddleware(handler))
	}
	handleQueryFunc := func(pattern string, handler http.HandlerFunc) {
		handleQuery(pattern, handler)
	}
	handleQueryOrDeviceFunc := func(pattern, requiredGrant string, handler http.HandlerFunc) {
		mux.Handle(pattern, s.queryOrDeviceAuthMiddleware(requiredGrant, handler))
	}
	handleDeviceOnlyFunc := func(pattern, requiredGrant string, handler http.HandlerFunc) {
		mux.Handle(pattern, s.deviceOnlyAuthMiddleware(requiredGrant, handler))
	}
	handleQueryOrAdminFunc := func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, s.queryOrAdminAuthMiddleware(handler))
	}
	handleAdminFunc := func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, s.adminAuthMiddleware(handler))
	}

	handleQueryOrDeviceFunc("GET /v1/logs/tail", model.DeviceGrantQuery, s.handleTailLogs)
	handleQueryFunc("POST /v1/alerts/{rule_id}/test", s.handleTestAlert)
	handleQueryOrAdminFunc("GET /v1/alerts/rulesets", s.handleListAlertRuleSets)
	handleQueryOrAdminFunc("GET /v1/alerts/rulesets/{name}", s.handleGetAlertRuleSet)
	handleAdminFunc("PUT /v1/alerts/rulesets/{name}", s.handlePutAlertRuleSet)
	handleAdminFunc("DELETE /v1/alerts/rulesets/{name}", s.handleDeleteAlertRuleSet)
	handleQueryOrAdminFunc("GET /v1/alerts/notifiers", s.handleListAlertNotifiers)
	handleAdminFunc("POST /v1/enroll", s.handleCreateEnrollCode)
	mux.HandleFunc("POST /v1/enroll/claim", s.handleClaimEnrollCode)
	handleAdminFunc("GET /v1/devices", s.handleListDevices)
	handleAdminFunc("DELETE /v1/devices/{id}", s.handleRevokeDevice)
	handleDeviceOnlyFunc("POST /v1/devices/push", model.DeviceGrantAlertPush, s.handlePostDevicePush)
	handleDeviceOnlyFunc("DELETE /v1/devices/push", model.DeviceGrantAlertPush, s.handleDeleteDevicePush)

	grafanaHandler := grafana.NewHandler(s.store, s.store.SubscribeLogs)
	handleQuery("/prom/api/v1/", grafanaHandler)
	handleQuery("/loki/api/v1/", grafanaHandler)

	unmatchedHandler := s.bearerAuthMiddleware(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		unmatchedHandler.ServeHTTP(w, r)
	})
}

type authOutcome struct {
	updatedContext  context.Context
	status          int
	message         string
	bearerChallenge bool
}

func parseBearerToken(headerValue string) (string, bool) {
	scheme, candidate, found := strings.Cut(strings.TrimSpace(headerValue), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(candidate)
	if token == "" {
		return "", false
	}
	return token, true
}

func constantTimeTokenMatch(candidate string, expected []byte) bool {
	tokenBytes := []byte(candidate)
	return len(tokenBytes) == len(expected) && subtle.ConstantTimeCompare(tokenBytes, expected) == 1
}

func (s *Server) trimmedQueryToken() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return strings.TrimSpace(s.cfg.Server.QueryToken)
}

func (s *Server) trimmedAdminToken() string {
	if s == nil || s.cfg == nil {
		return ""
	}
	return strings.TrimSpace(s.cfg.Server.AdminToken)
}

func (s *Server) isQueryAuthNone() bool {
	if s == nil || s.cfg == nil {
		return false
	}
	return strings.TrimSpace(s.cfg.Server.QueryAuth) == config.QueryAuthNone
}

func (s *Server) authorizeBearer(authHeader string) authOutcome {
	expectedToken := s.trimmedQueryToken()
	if expectedToken == "" && s.isQueryAuthNone() {
		return authOutcome{}
	}
	if expectedToken == "" {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok || !constantTimeTokenMatch(token, []byte(expectedToken)) {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}
	return authOutcome{}
}

func (s *Server) authorizeAdmin(authHeader string) authOutcome {
	expectedToken := s.trimmedAdminToken()
	if expectedToken == "" {
		return authOutcome{
			status:  http.StatusNotImplemented,
			message: "write path is disabled: configure server.admin_token or server.admin_token_env",
		}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}
	if !constantTimeTokenMatch(token, []byte(expectedToken)) {
		return authOutcome{
			status:  http.StatusForbidden,
			message: "forbidden: admin token required",
		}
	}
	return authOutcome{}
}

func (s *Server) authorizeQueryOrAdmin(authHeader string) authOutcome {
	queryToken := s.trimmedQueryToken()
	if queryToken == "" && s.isQueryAuthNone() {
		return authOutcome{}
	}

	adminToken := s.trimmedAdminToken()
	if queryToken == "" && adminToken == "" {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	token, ok := parseBearerToken(authHeader)
	if !ok {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}

	queryMatch := queryToken != "" && constantTimeTokenMatch(token, []byte(queryToken))
	adminMatch := adminToken != "" && constantTimeTokenMatch(token, []byte(adminToken))
	if !queryMatch && !adminMatch {
		return authOutcome{
			status:          http.StatusUnauthorized,
			message:         "unauthorized",
			bearerChallenge: true,
		}
	}
	return authOutcome{}
}

func serveHTTPAuth(
	w http.ResponseWriter,
	r *http.Request,
	next http.Handler,
	authorize func(context.Context, string) authOutcome,
) {
	outcome := authorize(r.Context(), r.Header.Get("Authorization"))
	if outcome.status != 0 {
		if outcome.bearerChallenge {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		writeJSONError(w, outcome.status, outcome.message)
		return
	}
	if outcome.updatedContext != nil {
		r = r.WithContext(outcome.updatedContext)
	}
	next.ServeHTTP(w, r)
}

func (s *Server) bearerAuthMiddleware(next http.Handler) http.Handler {
	if s.trimmedQueryToken() == "" && s.isQueryAuthNone() {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/healthz" || r.URL.Path == "/v1/readyz" {
			next.ServeHTTP(w, r)
			return
		}
		serveHTTPAuth(w, r, next, func(_ context.Context, authHeader string) authOutcome {
			return s.authorizeBearer(authHeader)
		})
	})
}

func (s *Server) adminAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveHTTPAuth(w, r, next, func(_ context.Context, authHeader string) authOutcome {
			return s.authorizeAdmin(authHeader)
		})
	})
}

func (s *Server) queryOrAdminAuthMiddleware(next http.Handler) http.Handler {
	if s.trimmedQueryToken() == "" && s.isQueryAuthNone() {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveHTTPAuth(w, r, next, func(_ context.Context, authHeader string) authOutcome {
			return s.authorizeQueryOrAdmin(authHeader)
		})
	})
}

func (s *Server) handleTailLogs(w http.ResponseWriter, r *http.Request) {
	query, err := parseLogQuery(r.URL.Query())
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	projectID := s.cfg.ResolveProjectID(query.Project)
	records, unsubscribe := s.store.SubscribeLogs()
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	keepaliveInterval := s.sseKeepaliveInterval
	if keepaliveInterval <= 0 {
		keepaliveInterval = defaultSSEKeepaliveInterval
	}
	keepalive := time.NewTicker(keepaliveInterval)
	defer keepalive.Stop()

	shutdownCh := s.getShutdownCh()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-shutdownCh:
			return
		case <-keepalive.C:
			if _, writeErr := w.Write([]byte(": keepalive\n\n")); writeErr != nil {
				return
			}
			flusher.Flush()
		case record, open := <-records:
			if !open {
				return
			}
			if !matchesLogQuery(record, query, projectID) {
				continue
			}
			payload, marshalErr := json.Marshal(record)
			if marshalErr != nil {
				continue
			}
			if _, writeErr := fmt.Fprintf(w, "data: %s\n\n", payload); writeErr != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleTestAlert(w http.ResponseWriter, r *http.Request) {
	ruleID := strings.TrimSpace(r.PathValue("rule_id"))
	if ruleID == "" {
		writeJSONError(w, http.StatusBadRequest, "rule_id is required")
		return
	}
	if s.evaluator == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "alert evaluator is not configured")
		return
	}

	if err := s.evaluator.TestRule(r.Context(), ruleID); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"rule_id": ruleID,
	})
}

func parseLogQuery(values url.Values) (model.LogQuery, error) {
	env := strings.TrimSpace(values.Get("env"))
	if env == "" {
		env = strings.TrimSpace(values.Get("environment"))
	}
	query := model.LogQuery{
		Project:     strings.TrimSpace(values.Get("project")),
		Search:      strings.TrimSpace(values.Get("q")),
		Levels:      parseCSVParams(values["level"]),
		Service:     strings.TrimSpace(values.Get("service")),
		ServerID:    strings.TrimSpace(values.Get("server_id")),
		Environment: env,
		Release:     strings.TrimSpace(values.Get("release")),
		TraceID:     strings.TrimSpace(values.Get("trace_id")),
	}

	fromTime, toTime, err := parseQueryWindow(values.Get("from"), values.Get("to"))
	if err != nil {
		return model.LogQuery{}, err
	}
	query.From = fromTime
	query.To = toTime

	limit, limitErr := parseOptionalNonNegativeInt(values.Get("limit"), "limit")
	if limitErr != nil {
		return model.LogQuery{}, limitErr
	}
	query.Limit = limit

	if rawCursor := strings.TrimSpace(values.Get("cursor")); rawCursor != "" {
		cursor, cursorErr := strconv.ParseInt(rawCursor, 10, 64)
		if cursorErr != nil || cursor < 0 {
			return model.LogQuery{}, fmt.Errorf("invalid 'cursor': %q", rawCursor)
		}
		query.Cursor = cursor
	}

	attributes, err := parseLogAttributes(values)
	if err != nil {
		return model.LogQuery{}, err
	}
	query.Attributes = attributes
	return query, nil
}

func parseLogAttributes(values url.Values) (map[string]string, error) {
	var legacyKeys []string
	for key := range values {
		if strings.HasPrefix(key, "attr.") {
			legacyKeys = append(legacyKeys, key)
		}
	}
	if len(legacyKeys) > 0 {
		slices.Sort(legacyKeys)
		return nil, fmt.Errorf("unsupported legacy attribute parameter %q; use attr=key=value", legacyKeys[0])
	}

	return parseKeyValueFilters(values["attr"], "attr")
}

func parseKeyValueFilters(rawValues []string, paramName string) (map[string]string, error) {
	if len(rawValues) == 0 {
		return nil, nil
	}

	filters := make(map[string]string, len(rawValues))
	for _, raw := range rawValues {
		filterKey, filterValue, found := strings.Cut(raw, "=")
		filterKey = strings.TrimSpace(filterKey)
		if !found || filterKey == "" {
			return nil, fmt.Errorf("invalid '%s' filter %q; expected key=value", paramName, raw)
		}
		filters[filterKey] = filterValue
	}
	return filters, nil
}

func matchesLogQuery(record model.LogRecord, query model.LogQuery, resolvedProjectID string) bool {
	if resolvedProjectID != "" && record.ProjectID != resolvedProjectID {
		return false
	}
	if !query.From.IsZero() && record.Timestamp.Before(query.From) {
		return false
	}
	if !query.To.IsZero() && record.Timestamp.After(query.To) {
		return false
	}
	if len(query.Levels) > 0 {
		matched := false
		for _, level := range query.Levels {
			if strings.EqualFold(record.Level, level) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if query.Service != "" && record.Service != query.Service {
		return false
	}
	if query.ServerID != "" && record.ServerID != query.ServerID {
		return false
	}
	if query.Environment != "" && record.Environment != query.Environment {
		return false
	}
	if query.Release != "" && record.Release != query.Release {
		return false
	}
	if query.TraceID != "" && record.TraceID != query.TraceID {
		return false
	}
	for attrKey, expected := range query.Attributes {
		val, ok := record.Attributes[attrKey]
		if !ok || formatAttrValue(val) != expected {
			return false
		}
	}
	if query.Search != "" {
		needle := strings.ToLower(query.Search)
		inBody := strings.Contains(strings.ToLower(record.Body), needle)
		if !inBody {
			attrsJSON, _ := json.Marshal(record.Attributes)
			if !strings.Contains(strings.ToLower(string(attrsJSON)), needle) {
				return false
			}
		}
	}
	return true
}

func formatAttrValue(val any) string {
	switch typed := val.(type) {
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case json.Number:
		return typed.String()
	default:
		return fmt.Sprint(typed)
	}
}

func parseCSVParams(rawValues []string) []string {
	var result []string
	for _, raw := range rawValues {
		for part := range strings.SplitSeq(raw, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed != "" {
				result = append(result, trimmed)
			}
		}
	}
	return result
}

func parseQueryTime(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, nil
	}
	if ts, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return ts.UTC(), nil
	}
	if ts, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return ts.UTC(), nil
	}
	secFloat, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(secFloat) || math.IsInf(secFloat, 0) {
		return time.Time{}, fmt.Errorf("invalid timestamp %q", raw)
	}
	sec, frac := math.Modf(secFloat)
	return time.Unix(int64(sec), int64(math.Round(frac*1e9))).UTC(), nil
}

func parseQueryDuration(raw string) (time.Duration, error) {
	if duration, err := time.ParseDuration(raw); err == nil {
		if duration <= 0 {
			return 0, fmt.Errorf("duration must be positive: %q", raw)
		}
		return duration, nil
	}
	secFloat, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(secFloat) || math.IsInf(secFloat, 0) || secFloat <= 0 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	return time.Duration(math.Round(secFloat * float64(time.Second))), nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
