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

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/grafana"
	"github.com/cafecito-games/observe/server/internal/logpredicate"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const maxQueryPatchBodyBytes = 1 << 20 // 1 MiB

func (s *Server) queryHandler() http.Handler {
	mux := http.NewServeMux()
	s.newQueryHumaAPI(mux)

	handleQuery := func(pattern string, handler http.Handler) {
		mux.Handle(pattern, s.bearerAuthMiddleware(handler))
	}
	handleQueryOrDeviceFunc := func(pattern, requiredGrant string, handler http.HandlerFunc) {
		mux.Handle(pattern, s.queryOrDeviceAuthMiddleware(requiredGrant, handler))
	}

	handleQueryOrDeviceFunc("GET /v1/logs/tail", model.DeviceGrantQuery, s.handleTailLogs)

	mux.HandleFunc("GET /v1/integrations/github/manifest/form", s.handleGitHubManifestForm)
	mux.HandleFunc("GET /v1/integrations/github/manifest/callback", s.handleGitHubManifestCallback)
	mux.HandleFunc("GET /v1/integrations/github/callback", s.handleGitHubOAuthCallback)

	grafanaHandler := grafana.NewHandler(s.store, s.store.SubscribeLogs, s.queryTailOriginPatterns())
	handleQuery("/prom/api/v1/", grafanaHandler)
	handleQuery("/loki/api/v1/", grafanaHandler)
	handleQuery("GET /metrics", http.HandlerFunc(s.handleSelfMetrics))

	unmatchedHandler := s.queryOrDeviceAuthMiddleware(model.DeviceGrantQuery, mux)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		unmatchedHandler.ServeHTTP(w, r)
	})
	return gzipResponseMiddleware(handler)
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

// queryTailOriginPatterns returns the browser origins allowed to open the Loki
// live tail. Nil means same-host only.
func (s *Server) queryTailOriginPatterns() []string {
	if s.cfg == nil {
		return nil
	}
	return s.cfg.Server.QueryTailOriginPatterns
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

func (s *Server) handleTailLogs(w http.ResponseWriter, r *http.Request) {
	query, compiled, err := parseLogQuery(r.URL.Query())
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
			if !matchesLogQuery(record, query, compiled, projectID) {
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

func parseLogQuery(values url.Values) (model.LogQuery, *logpredicate.CompiledSet, error) {
	compiled, err := logpredicate.ParseURLValues(values)
	if err != nil {
		return model.LogQuery{}, nil, err
	}

	query := model.LogQuery{
		Project:    strings.TrimSpace(values.Get("project")),
		Search:     strings.TrimSpace(values.Get("q")),
		Levels:     parseCSVParams(values["level"]),
		Predicates: compiled.Predicates(),
	}

	fromTime, toTime, err := parseQueryWindow(values.Get("from"), values.Get("to"))
	if err != nil {
		return model.LogQuery{}, nil, err
	}
	query.From = fromTime
	query.To = toTime

	limit, limitErr := parseOptionalNonNegativeInt(values.Get("limit"), "limit")
	if limitErr != nil {
		return model.LogQuery{}, nil, limitErr
	}
	query.Limit = limit

	rawCursor, cursorSet, cursorParamErr := singleOptionalTraceParam(values, "cursor", false)
	if cursorParamErr != nil {
		return model.LogQuery{}, nil, cursorParamErr
	}
	if cursorSet {
		if _, cursorErr := model.DecodeLogCursor(rawCursor); cursorErr != nil {
			return model.LogQuery{}, nil, fmt.Errorf("invalid 'cursor': %w", cursorErr)
		}
		query.Cursor = rawCursor
	}

	return query, compiled, nil
}

func parseLogFacetQuery(values url.Values) (model.LogFacetQuery, error) {
	compiled, err := logpredicate.ParseURLValues(values)
	if err != nil {
		return model.LogFacetQuery{}, err
	}

	fromTime, toTime, err := parseQueryWindow(values.Get("from"), values.Get("to"))
	if err != nil {
		return model.LogFacetQuery{}, err
	}

	fieldLimit, err := parseOptionalNonNegativeInt(values.Get("field_limit"), "field_limit")
	if err != nil {
		return model.LogFacetQuery{}, err
	}
	if fieldLimit > storage.MaxLogFacetFieldLimit {
		return model.LogFacetQuery{}, fmt.Errorf(
			"invalid 'field_limit': %d exceeds maximum of %d",
			fieldLimit, storage.MaxLogFacetFieldLimit,
		)
	}

	valueLimit, err := parseOptionalNonNegativeInt(values.Get("value_limit"), "value_limit")
	if err != nil {
		return model.LogFacetQuery{}, err
	}
	if valueLimit > storage.MaxLogFacetValueLimit {
		return model.LogFacetQuery{}, fmt.Errorf(
			"invalid 'value_limit': %d exceeds maximum of %d",
			valueLimit, storage.MaxLogFacetValueLimit,
		)
	}

	return model.LogFacetQuery{
		Project:    strings.TrimSpace(values.Get("project")),
		From:       fromTime,
		To:         toTime,
		Search:     strings.TrimSpace(values.Get("q")),
		Levels:     parseCSVParams(values["level"]),
		Predicates: compiled.Predicates(),
		FieldLimit: fieldLimit,
		ValueLimit: valueLimit,
	}, nil
}

type parsedTraceFilters struct {
	Project       string
	From          time.Time
	To            time.Time
	Search        string
	Services      []string
	Environment   string
	Release       string
	Ops           []string
	ServerID      string
	ErrorsOnly    bool
	MinDurationMs *float64
	MaxDurationMs *float64
	Tags          []model.TraceTagFilter
	AllowPartial  bool
}

func parseTraceSummaryQuery(values url.Values) (model.TraceSummaryQuery, error) {
	filters, err := parseTraceFilterParams(values)
	if err != nil {
		return model.TraceSummaryQuery{}, err
	}

	var limit int
	rawLimit, limitSet, err := singleOptionalTraceParam(values, "limit", false)
	if err != nil {
		return model.TraceSummaryQuery{}, err
	}
	if limitSet {
		limit, err = parseOptionalNonNegativeInt(rawLimit, "limit")
		if err != nil {
			return model.TraceSummaryQuery{}, err
		}
		if limit > storage.MaxTraceSummaryLimit {
			return model.TraceSummaryQuery{}, fmt.Errorf(
				"invalid 'limit': %d exceeds maximum of %d",
				limit, storage.MaxTraceSummaryLimit,
			)
		}
	}

	rawCursor, cursorSet, err := singleOptionalTraceParam(values, "cursor", false)
	if err != nil {
		return model.TraceSummaryQuery{}, err
	}
	if cursorSet {
		decodedCursor, cursorErr := model.DecodeTraceCursor(rawCursor)
		if cursorErr != nil {
			return model.TraceSummaryQuery{}, cursorErr
		}
		if filters.AllowPartial {
			if decodedCursor.Version != model.TraceCursorVersionCoverage {
				return model.TraceSummaryQuery{}, fmt.Errorf(
					"invalid 'cursor': version %d cursor is incompatible with allow_partial=true",
					decodedCursor.Version,
				)
			}
		} else if decodedCursor.Version != model.TraceCursorVersionCurrent {
			return model.TraceSummaryQuery{}, fmt.Errorf(
				"invalid 'cursor': version %d cursor requires allow_partial=true",
				decodedCursor.Version,
			)
		}
	}

	return model.TraceSummaryQuery{
		Project:       filters.Project,
		From:          filters.From,
		To:            filters.To,
		Search:        filters.Search,
		Services:      filters.Services,
		Environment:   filters.Environment,
		Release:       filters.Release,
		Ops:           filters.Ops,
		ServerID:      filters.ServerID,
		ErrorsOnly:    filters.ErrorsOnly,
		MinDurationMs: filters.MinDurationMs,
		MaxDurationMs: filters.MaxDurationMs,
		Tags:          filters.Tags,
		Limit:         limit,
		Cursor:        rawCursor,
		AllowPartial:  filters.AllowPartial,
	}, nil
}

func parseTraceFacetQuery(values url.Values) (model.TraceFacetQuery, error) {
	filters, err := parseTraceFilterParams(values)
	if err != nil {
		return model.TraceFacetQuery{}, err
	}

	var fieldLimit int
	rawFieldLimit, fieldLimitSet, err := singleOptionalTraceParam(values, "field_limit", false)
	if err != nil {
		return model.TraceFacetQuery{}, err
	}
	if fieldLimitSet {
		fieldLimit, err = parseOptionalNonNegativeInt(rawFieldLimit, "field_limit")
		if err != nil {
			return model.TraceFacetQuery{}, err
		}
		if fieldLimit > storage.MaxTraceFacetFieldLimit {
			return model.TraceFacetQuery{}, fmt.Errorf(
				"invalid 'field_limit': %d exceeds maximum of %d",
				fieldLimit, storage.MaxTraceFacetFieldLimit,
			)
		}
	}

	var valueLimit int
	rawValueLimit, valueLimitSet, err := singleOptionalTraceParam(values, "value_limit", false)
	if err != nil {
		return model.TraceFacetQuery{}, err
	}
	if valueLimitSet {
		valueLimit, err = parseOptionalNonNegativeInt(rawValueLimit, "value_limit")
		if err != nil {
			return model.TraceFacetQuery{}, err
		}
		if valueLimit > storage.MaxTraceFacetValueLimit {
			return model.TraceFacetQuery{}, fmt.Errorf(
				"invalid 'value_limit': %d exceeds maximum of %d",
				valueLimit, storage.MaxTraceFacetValueLimit,
			)
		}
	}

	return model.TraceFacetQuery{
		Project:       filters.Project,
		From:          filters.From,
		To:            filters.To,
		Search:        filters.Search,
		Services:      filters.Services,
		Environment:   filters.Environment,
		Release:       filters.Release,
		Ops:           filters.Ops,
		ServerID:      filters.ServerID,
		ErrorsOnly:    filters.ErrorsOnly,
		MinDurationMs: filters.MinDurationMs,
		MaxDurationMs: filters.MaxDurationMs,
		Tags:          filters.Tags,
		FieldLimit:    fieldLimit,
		ValueLimit:    valueLimit,
		AllowPartial:  filters.AllowPartial,
	}, nil
}

func parseTraceFilterParams(values url.Values) (parsedTraceFilters, error) {
	rawProject, projectSet, err := singleOptionalTraceParam(values, "project", true)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	if projectSet && rawProject != "" && strings.TrimSpace(rawProject) == "" {
		return parsedTraceFilters{}, fmt.Errorf("invalid 'project': must not be whitespace-only")
	}

	rawFrom, _, err := singleOptionalTraceParam(values, "from", true)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	rawTo, _, err := singleOptionalTraceParam(values, "to", true)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	fromTime, toTime, err := parseQueryWindow(rawFrom, rawTo)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	if !fromTime.IsZero() && !toTime.IsZero() && toTime.Before(fromTime) {
		return parsedTraceFilters{}, fmt.Errorf(
			"invalid query window: 'from' (%s) must not be after 'to' (%s)",
			fromTime.Format(time.RFC3339Nano),
			toTime.Format(time.RFC3339Nano),
		)
	}

	rawSearch, _, err := singleOptionalTraceParam(values, "q", true)
	if err != nil {
		return parsedTraceFilters{}, err
	}

	services, err := parseRepeatedTraceValues(values["service"], "service")
	if err != nil {
		return parsedTraceFilters{}, err
	}
	ops, err := parseRepeatedTraceValues(values["op"], "op")
	if err != nil {
		return parsedTraceFilters{}, err
	}

	rawEnv, envSet, err := singleOptionalTraceParam(values, "env", false)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	rawEnvironment, environmentSet, err := singleOptionalTraceParam(values, "environment", false)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	envVal := strings.TrimSpace(rawEnv)
	environmentVal := strings.TrimSpace(rawEnvironment)
	if envSet && environmentSet && envVal != environmentVal {
		return parsedTraceFilters{}, fmt.Errorf(
			"conflicting 'env' and 'environment' parameters: %q and %q",
			envVal, environmentVal,
		)
	}
	environment := envVal
	if !envSet && environmentSet {
		environment = environmentVal
	}

	rawRelease, _, err := singleOptionalTraceParam(values, "release", false)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	rawServerID, _, err := singleOptionalTraceParam(values, "server_id", false)
	if err != nil {
		return parsedTraceFilters{}, err
	}

	var errorsOnly bool
	rawErrorsOnly, errorsOnlySet, err := singleOptionalTraceParam(values, "errors_only", false)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	if errorsOnlySet {
		parsedBool, boolErr := strconv.ParseBool(strings.TrimSpace(rawErrorsOnly))
		if boolErr != nil {
			return parsedTraceFilters{}, fmt.Errorf("invalid 'errors_only': %q", strings.TrimSpace(rawErrorsOnly))
		}
		errorsOnly = parsedBool
	}

	minDurationMs, err := parseOptionalTraceDurationParam(values, "min_ms")
	if err != nil {
		return parsedTraceFilters{}, err
	}
	maxDurationMs, err := parseOptionalTraceDurationParam(values, "max_ms")
	if err != nil {
		return parsedTraceFilters{}, err
	}
	if minDurationMs != nil && maxDurationMs != nil && *minDurationMs > *maxDurationMs {
		return parsedTraceFilters{}, fmt.Errorf(
			"invalid duration range: 'min_ms' (%g) must not exceed 'max_ms' (%g)",
			*minDurationMs, *maxDurationMs,
		)
	}

	tags, err := model.ParseTraceTagFilters(values["tag"])
	if err != nil {
		return parsedTraceFilters{}, err
	}

	var allowPartial bool
	rawAllowPartial, allowPartialSet, err := singleOptionalTraceParam(values, "allow_partial", false)
	if err != nil {
		return parsedTraceFilters{}, err
	}
	if allowPartialSet {
		switch rawAllowPartial {
		case "true":
			allowPartial = true
		case "false":
			allowPartial = false
		default:
			return parsedTraceFilters{}, fmt.Errorf("invalid 'allow_partial': %q (expected true or false)", rawAllowPartial)
		}
	}

	return parsedTraceFilters{
		Project:       strings.TrimSpace(rawProject),
		From:          fromTime,
		To:            toTime,
		Search:        strings.TrimSpace(rawSearch),
		Services:      services,
		Environment:   environment,
		Release:       strings.TrimSpace(rawRelease),
		Ops:           ops,
		ServerID:      strings.TrimSpace(rawServerID),
		ErrorsOnly:    errorsOnly,
		MinDurationMs: minDurationMs,
		MaxDurationMs: maxDurationMs,
		Tags:          tags,
		AllowPartial:  allowPartial,
	}, nil
}

func singleOptionalTraceParam(values url.Values, name string, allowEmpty bool) (string, bool, error) {
	rawList, exists := values[name]
	if !exists {
		return "", false, nil
	}
	if len(rawList) > 1 {
		return "", false, fmt.Errorf("duplicate '%s' query parameter is not allowed", name)
	}
	if len(rawList) == 0 {
		if allowEmpty {
			return "", true, nil
		}
		return "", false, fmt.Errorf("query parameter '%s' must not be empty", name)
	}
	if !allowEmpty && strings.TrimSpace(rawList[0]) == "" {
		return "", false, fmt.Errorf("query parameter '%s' must not be empty", name)
	}
	return rawList[0], true, nil
}

func parseRepeatedTraceValues(rawValues []string, paramName string) ([]string, error) {
	if len(rawValues) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(rawValues))
	normalized := make([]string, 0, len(rawValues))
	for _, raw := range rawValues {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, fmt.Errorf("invalid '%s': filter value must not be empty", paramName)
		}
		if _, exists := seen[trimmed]; !exists {
			seen[trimmed] = struct{}{}
			normalized = append(normalized, trimmed)
		}
	}
	slices.Sort(normalized)
	return normalized, nil
}

func parseOptionalTraceDurationParam(values url.Values, paramName string) (*float64, error) {
	raw, set, err := singleOptionalTraceParam(values, paramName, false)
	if err != nil {
		return nil, err
	}
	if !set {
		return nil, nil
	}
	trimmed := strings.TrimSpace(raw)
	value, parseErr := strconv.ParseFloat(trimmed, 64)
	if parseErr != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return nil, fmt.Errorf("invalid '%s': %q", paramName, trimmed)
	}
	return &value, nil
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

func matchesLogQuery(
	record model.LogRecord,
	query model.LogQuery,
	compiled *logpredicate.CompiledSet,
	resolvedProjectID string,
) bool {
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
	if !compiled.MatchRecord(record) {
		return false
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
