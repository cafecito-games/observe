// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/danielgtaylor/huma/v2"
	"github.com/getsentry/sentry-go"
	"github.com/getsentry/sentry-go/attribute"
	sentryzap "github.com/getsentry/sentry-go/zap"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/yaml.v3"

	"github.com/cafecito-games/observe/internal/alerts"
	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/storage"
	"github.com/cafecito-games/observe/pkg/client"
)

const openAPIDocumentURI = "https://observe.local/openapi.json"

type openAPIDocument struct {
	OpenAPI    string                          `yaml:"openapi"`
	Paths      map[string]map[string]yaml.Node `yaml:"paths"`
	Components openAPIComponents               `yaml:"components"`
}

type openAPIComponents struct {
	Responses map[string]openAPIResponse `yaml:"responses"`
}

type openAPIOperation struct {
	OperationID string                     `yaml:"operationId"`
	Responses   map[string]openAPIResponse `yaml:"responses"`
}

type openAPIResponse struct {
	Ref         string                         `yaml:"$ref"`
	Description string                         `yaml:"description"`
	Headers     map[string]openAPIHeader       `yaml:"headers"`
	Content     map[string]openAPIMediaContent `yaml:"content"`
}

type openAPIHeader struct {
	Required bool `yaml:"required"`
}

type openAPIMediaContent struct{}

type openAPIOperationKey struct {
	Method       string
	PathTemplate string
}

func (k openAPIOperationKey) String() string {
	return k.Method + " " + k.PathTemplate
}

type openAPIContractValidator struct {
	document        openAPIDocument
	operations      map[openAPIOperationKey]openAPIOperation
	compiler        *jsonschema.Compiler
	compiledSchemas map[string]*jsonschema.Schema
}

func loadOpenAPIContract(t *testing.T, specPath string) *openAPIContractValidator {
	t.Helper()

	rawBytes, err := os.ReadFile(specPath)
	require.NoError(t, err, "read OpenAPI specification %s", specPath)

	var document openAPIDocument
	require.NoError(t, yaml.Unmarshal(rawBytes, &document), "parse typed OpenAPI document")
	require.True(t, strings.HasPrefix(document.OpenAPI, "3.1."), "expected OpenAPI 3.1.x specification, got %q", document.OpenAPI)

	var genericYAML any
	require.NoError(t, yaml.Unmarshal(rawBytes, &genericYAML), "parse generic YAML OpenAPI document")

	jsonBytes, err := json.Marshal(genericYAML)
	require.NoError(t, err, "convert OpenAPI YAML document to JSON")

	schemaResource, err := jsonschema.UnmarshalJSON(bytes.NewReader(jsonBytes))
	require.NoError(t, err, "unmarshal OpenAPI JSON document for jsonschema compiler")

	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	compiler.UseLoader(nil)
	registerOpenAPIFormats(compiler)
	require.NoError(t, compiler.AddResource(openAPIDocumentURI, schemaResource), "register OpenAPI resource in JSON Schema compiler")

	operations := make(map[openAPIOperationKey]openAPIOperation)
	for pathTemplate, pathItems := range document.Paths {
		for key, node := range pathItems {
			method := strings.ToUpper(key)
			if !isHTTPMethod(method) {
				continue
			}
			var operation openAPIOperation
			require.NoError(t, node.Decode(&operation), "decode OpenAPI operation %s %s", method, pathTemplate)
			operations[openAPIOperationKey{
				Method:       method,
				PathTemplate: pathTemplate,
			}] = operation
		}
	}
	require.NotEmpty(t, operations, "OpenAPI document must define at least one path operation")

	return &openAPIContractValidator{
		document:        document,
		operations:      operations,
		compiler:        compiler,
		compiledSchemas: make(map[string]*jsonschema.Schema),
	}
}

func registerOpenAPIFormats(compiler *jsonschema.Compiler) {
	compiler.RegisterFormat(&jsonschema.Format{
		Name: "int64",
		Validate: func(value any) error {
			numberValue, ok := value.(json.Number)
			if !ok {
				return nil
			}
			if _, err := strconv.ParseInt(numberValue.String(), 10, 64); err != nil {
				return fmt.Errorf("invalid int64 %q: %w", numberValue.String(), err)
			}
			return nil
		},
	})
	compiler.RegisterFormat(&jsonschema.Format{
		Name: "double",
		Validate: func(value any) error {
			numberValue, ok := value.(json.Number)
			if !ok {
				return nil
			}
			parsed, err := strconv.ParseFloat(numberValue.String(), 64)
			if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
				return fmt.Errorf("invalid double %q", numberValue.String())
			}
			return nil
		},
	})
	compiler.RegisterFormat(&jsonschema.Format{
		Name: "binary",
		Validate: func(_ any) error {
			return nil
		},
	})
}

func isHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet,
		http.MethodHead,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodOptions,
		http.MethodTrace:
		return true
	default:
		return false
	}
}

func (v *openAPIContractValidator) documentedOperations() []openAPIOperationKey {
	keys := make([]openAPIOperationKey, 0, len(v.operations))
	for key := range v.operations {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(left, right int) bool {
		if keys[left].PathTemplate != keys[right].PathTemplate {
			return keys[left].PathTemplate < keys[right].PathTemplate
		}
		return keys[left].Method < keys[right].Method
	})
	return keys
}

func (v *openAPIContractValidator) resolveResponse(
	method string,
	pathTemplate string,
	statusCode int,
) (openAPIResponse, string, error) {
	key := openAPIOperationKey{
		Method:       strings.ToUpper(method),
		PathTemplate: pathTemplate,
	}
	operation, exists := v.operations[key]
	if !exists {
		return openAPIResponse{}, "", fmt.Errorf("%s: operation not found in OpenAPI document", key)
	}

	statusText := strconv.Itoa(statusCode)
	responseSpec, ok := operation.Responses[statusText]
	if !ok {
		return openAPIResponse{}, "", fmt.Errorf("%s (status %d): status code is not documented in OpenAPI responses", key, statusCode)
	}

	if responseSpec.Ref != "" {
		const prefix = "#/components/responses/"
		if !strings.HasPrefix(responseSpec.Ref, prefix) {
			return openAPIResponse{}, "", fmt.Errorf("%s (status %d): unsupported response $ref %q", key, statusCode, responseSpec.Ref)
		}
		componentName := strings.TrimPrefix(responseSpec.Ref, prefix)
		resolved, found := v.document.Components.Responses[componentName]
		if !found {
			return openAPIResponse{}, "", fmt.Errorf("%s (status %d): unresolved response $ref %q", key, statusCode, responseSpec.Ref)
		}
		basePointer := "#/components/responses/" + escapeJSONPointerToken(componentName)
		return resolved, basePointer, nil
	}

	basePointer := fmt.Sprintf(
		"#/paths/%s/%s/responses/%s",
		escapeJSONPointerToken(pathTemplate),
		strings.ToLower(method),
		statusText,
	)
	return responseSpec, basePointer, nil
}

func (v *openAPIContractValidator) compiledResponseSchema(
	method string,
	pathTemplate string,
	statusCode int,
	mediaType string,
) (*jsonschema.Schema, openAPIResponse, error) {
	responseSpec, basePointer, err := v.resolveResponse(method, pathTemplate, statusCode)
	if err != nil {
		return nil, openAPIResponse{}, err
	}

	if _, exists := responseSpec.Content[mediaType]; !exists {
		return nil, openAPIResponse{}, fmt.Errorf("%s %s (status %d): media type %q is not documented in OpenAPI response", strings.ToUpper(method), pathTemplate, statusCode, mediaType)
	}

	schemaPointer := openAPIDocumentURI + basePointer + "/content/" + escapeJSONPointerToken(mediaType) + "/schema"
	if compiled, cached := v.compiledSchemas[schemaPointer]; cached {
		return compiled, responseSpec, nil
	}

	compiled, err := v.compiler.Compile(schemaPointer)
	if err != nil {
		return nil, openAPIResponse{}, fmt.Errorf("%s %s (status %d): compile OpenAPI schema %q: %w", strings.ToUpper(method), pathTemplate, statusCode, schemaPointer, err)
	}
	v.compiledSchemas[schemaPointer] = compiled
	return compiled, responseSpec, nil
}

func (v *openAPIContractValidator) validateJSONResponse(
	method string,
	pathTemplate string,
	statusCode int,
	headers http.Header,
	body []byte,
) error {
	endpoint := strings.ToUpper(method) + " " + pathTemplate
	if statusCode >= http.StatusBadRequest && headers != nil &&
		strings.HasPrefix(strings.ToLower(headers.Get("Content-Type")), "application/problem+json") {
		responseSpec, _, err := v.resolveResponse(method, pathTemplate, statusCode)
		if err != nil {
			return err
		}
		for headerName, headerSpec := range responseSpec.Headers {
			if headerSpec.Required && headers.Get(headerName) == "" {
				return fmt.Errorf("%s (status %d): missing required response header %q", endpoint, statusCode, headerName)
			}
		}
		return validateProblemDetailsResponse(endpoint, statusCode, body)
	}

	compiledSchema, responseSpec, err := v.compiledResponseSchema(method, pathTemplate, statusCode, "application/json")
	if err != nil {
		return err
	}

	if headers != nil {
		contentType := headers.Get("Content-Type")
		if !strings.HasPrefix(strings.ToLower(contentType), "application/json") {
			return fmt.Errorf("%s (status %d): expected Content-Type application/json, got %q", endpoint, statusCode, contentType)
		}
		for headerName, headerSpec := range responseSpec.Headers {
			if headerSpec.Required && headers.Get(headerName) == "" {
				return fmt.Errorf("%s (status %d): missing required response header %q", endpoint, statusCode, headerName)
			}
		}
	}

	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s (status %d): JSON path $: invalid JSON response body (%v): %s", endpoint, statusCode, err, string(body))
	}

	if err := compiledSchema.Validate(instance); err != nil {
		return formatContractValidationError(endpoint, statusCode, err)
	}
	return nil
}

func validateProblemDetailsResponse(endpoint string, statusCode int, body []byte) error {
	var problem huma.ErrorModel
	if err := json.Unmarshal(body, &problem); err != nil {
		return fmt.Errorf("%s (status %d): invalid RFC 7807 problem JSON (%v): %s", endpoint, statusCode, err, string(body))
	}
	if problem.Status != statusCode {
		return fmt.Errorf("%s (status %d): problem status mismatch: got %d", endpoint, statusCode, problem.Status)
	}
	if strings.TrimSpace(problem.Title) == "" {
		return fmt.Errorf("%s (status %d): problem response missing title", endpoint, statusCode)
	}
	if strings.TrimSpace(problem.Detail) == "" && len(problem.Errors) == 0 {
		return fmt.Errorf("%s (status %d): problem response missing detail and errors", endpoint, statusCode)
	}
	return nil
}

func (v *openAPIContractValidator) validateBinaryResponse(
	method string,
	pathTemplate string,
	statusCode int,
	headers http.Header,
	body []byte,
) error {
	endpoint := strings.ToUpper(method) + " " + pathTemplate
	compiledSchema, responseSpec, err := v.compiledResponseSchema(method, pathTemplate, statusCode, "*/*")
	if err != nil {
		return err
	}

	if compiledSchema.Types == nil || !slices.Contains(compiledSchema.Types.ToStrings(), "string") || compiledSchema.Format == nil || compiledSchema.Format.Name != "binary" {
		return fmt.Errorf("%s (status %d): expected OpenAPI schema type=string format=binary for */*", endpoint, statusCode)
	}
	if headers != nil {
		for headerName, headerSpec := range responseSpec.Headers {
			if headerSpec.Required && headers.Get(headerName) == "" {
				return fmt.Errorf("%s (status %d): missing required response header %q", endpoint, statusCode, headerName)
			}
		}
	}
	if len(body) == 0 {
		return fmt.Errorf("%s (status %d): JSON path $: expected non-empty binary payload", endpoint, statusCode)
	}
	return nil
}

func formatContractValidationError(endpoint string, statusCode int, validationErr error) error {
	var schemaErr *jsonschema.ValidationError
	if !errors.As(validationErr, &schemaErr) {
		return fmt.Errorf("%s (status %d): JSON path $: %v", endpoint, statusCode, validationErr)
	}

	leaves := collectValidationLeaves(schemaErr)
	if len(leaves) == 0 {
		return fmt.Errorf("%s (status %d): JSON path $: %v", endpoint, statusCode, schemaErr)
	}

	messages := make([]string, 0, len(leaves))
	for _, leaf := range leaves {
		jsonPath := formatJSONPath(leaf.InstanceLocation)
		jsonPointer := formatJSONPointer(leaf.InstanceLocation)
		detail := ""
		basic := leaf.BasicOutput()
		if basic != nil && basic.Error != nil {
			detail = basic.Error.String()
		}
		if detail == "" {
			detail = leaf.Error()
		}
		messages = append(messages, fmt.Sprintf("JSON path %s (%s): %s", jsonPath, jsonPointer, detail))
	}
	return fmt.Errorf("%s (status %d): schema mismatch: %s", endpoint, statusCode, strings.Join(messages, "; "))
}

func collectValidationLeaves(root *jsonschema.ValidationError) []*jsonschema.ValidationError {
	if root == nil {
		return nil
	}
	if len(root.Causes) == 0 {
		return []*jsonschema.ValidationError{root}
	}
	var leaves []*jsonschema.ValidationError
	for _, cause := range root.Causes {
		leaves = append(leaves, collectValidationLeaves(cause)...)
	}
	return leaves
}

func formatJSONPointer(tokens []string) string {
	if len(tokens) == 0 {
		return "/"
	}
	var builder strings.Builder
	for _, token := range tokens {
		builder.WriteByte('/')
		builder.WriteString(escapeJSONPointerToken(token))
	}
	return builder.String()
}

func formatJSONPath(tokens []string) string {
	if len(tokens) == 0 {
		return "$"
	}
	var builder strings.Builder
	builder.WriteByte('$')
	for _, token := range tokens {
		if index, err := strconv.Atoi(token); err == nil && index >= 0 && strconv.Itoa(index) == token {
			fmt.Fprintf(&builder, "[%d]", index)
			continue
		}
		if isSimpleJSONPathIdentifier(token) {
			builder.WriteByte('.')
			builder.WriteString(token)
			continue
		}
		fmt.Fprintf(&builder, "[%q]", token)
	}
	return builder.String()
}

func isSimpleJSONPathIdentifier(token string) bool {
	if token == "" {
		return false
	}
	for index, character := range token {
		if index == 0 && unicode.IsDigit(character) {
			return false
		}
		if !unicode.IsLetter(character) && !unicode.IsDigit(character) && character != '_' {
			return false
		}
	}
	return true
}

func escapeJSONPointerToken(token string) string {
	replacer := strings.NewReplacer("~", "~0", "/", "~1")
	return replacer.Replace(token)
}

type populatedContractFixture struct {
	queryBaseURL      string
	queryToken        string
	groupID           string
	gameEventID       string
	godotEventID      string
	simpleEventID     string
	attachmentName    string
	attachmentBytes   []byte
	attachmentSHA256  string
	traceID           string
	windowFromRFC3339 string
	windowToRFC3339   string
	windowFromNano    string
	windowToNano      string
	expectedLogCount  int
}

func startPopulatedContractServer(t *testing.T) populatedContractFixture {
	t.Helper()

	const (
		gameKey    = "11111111111111111111111111111111"
		clientKey  = "22222222222222222222222222222222"
		queryToken = "contract-query-token"
	)

	testConfig := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{
			{
				ID:             "1",
				Slug:           "game-server",
				PublicKeys:     []string{gameKey},
				AllowedOrigins: []string{"https://example.com"},
			},
			{
				ID:         "2",
				Slug:       "game-client",
				PublicKeys: []string{clientKey},
			},
		},
		Alerts: config.AlertsConfig{
			EvalInterval: time.Hour,
			Notifier: config.NotifierConfig{
				Type: "noop",
			},
			Rules: []config.AlertRuleEntry{
				{
					ID:             "slow-tick-p99",
					Type:           "metric_threshold",
					Severity:       "critical",
					Project:        "game-server",
					Metric:         "game.tick.duration_ms",
					Agg:            "p99",
					Window:         5 * time.Minute,
					Where:          map[string]string{"service": "gameserver"},
					GroupBy:        []string{"server_id"},
					Op:             ">",
					Threshold:      40,
					For:            0,
					RepeatInterval: time.Hour,
					NotifyResolved: true,
				},
				{
					ID:             "healthy-players-ok",
					Type:           "metric_threshold",
					Severity:       "warning",
					Project:        "game-server",
					Metric:         "game.players",
					Agg:            "avg",
					Window:         5 * time.Minute,
					Op:             "<",
					Threshold:      1,
					For:            0,
					RepeatInterval: time.Hour,
				},
			},
		},
	}

	store, err := storage.Open(testConfig.Storage, testConfig.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	notifier := &recordingNotifier{}
	evaluator := alerts.NewEvaluator(testConfig.Alerts, store, store, alerts.NewSingleNotifierRegistry(notifier))

	testServer, err := New(testConfig, store, WithEvaluator(evaluator))
	require.NoError(t, err)
	ctx := t.Context()
	require.NoError(t, testServer.Start(ctx))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = testServer.Shutdown(shutdownCtx)
	})

	queryBaseURL := "http://" + testServer.QueryAddr()
	ingestBaseURL := "http://" + testServer.IngestAddr()
	apiClient := client.New(queryBaseURL, queryToken)
	httpClient := &http.Client{Timeout: 10 * time.Second}

	gameDSN := fmt.Sprintf("http://%s@%s/1", gameKey, testServer.IngestAddr())
	sentryClient, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:              gameDSN,
		Environment:      "production",
		Release:          "game-server@1.4.2",
		ServerName:       "node-1-node",
		EnableLogs:       true,
		EnableTracing:    true,
		TracesSampleRate: 1.0,
		Tags: map[string]string{
			"service":   "gameserver",
			"server_id": "node-1",
		},
	})
	require.NoError(t, err)

	scope := sentry.NewScope()
	scope.SetTag("service", "gameserver")
	scope.SetTag("server_id", "node-1")
	hub := sentry.NewHub(sentryClient, scope)
	sentryCtx := sentry.SetHubOnContext(ctx, hub)

	meter := sentry.NewMeter(sentryCtx)
	meter.SetAttributes(
		attribute.String("service", "gameserver"),
		attribute.String("server_id", "node-1"),
	)
	meter.Count("game.chat.messages", 12, sentry.WithAttributes(attribute.String("channel", "global")))
	meter.Gauge("game.players", 142, sentry.WithAttributes(attribute.String("region", "us-ord")))
	for index := 1; index <= 100; index++ {
		sampleValue := float64(index) * 0.5
		meter.Distribution(
			"game.tick.duration_ms",
			sampleValue,
			sentry.WithUnit(sentry.UnitMillisecond),
		)
	}
	meter.Distribution("game.tick.system_ms", 18.0, sentry.WithAttributes(attribute.String("system", "physics")))
	meter.Distribution("game.tick.system_ms", 9.0, sentry.WithAttributes(attribute.String("system", "ai")))
	meter.Distribution("game.tick.system_ms", 2.0, sentry.WithAttributes(attribute.String("system", "weather")))

	transaction := sentry.StartTransaction(sentryCtx, "world.tick", sentry.WithOpName("game.tick"))
	transaction.SetTag("service", "gameserver")
	transaction.SetTag("server_id", "node-1")
	transactionCtx := transaction.Context()
	traceID := transaction.TraceID.String()

	childSpan := transaction.StartChild("ecs.physics")
	time.Sleep(5 * time.Millisecond)
	childSpan.Finish()

	zapCore := sentryzap.NewSentryCore(transactionCtx, sentryzap.Option{
		Level: []zapcore.Level{zapcore.WarnLevel, zapcore.ErrorLevel},
	})
	zapLogger := zap.New(zapCore).With(
		zap.String("service", "gameserver"),
		zap.String("server_id", "node-1"),
	)
	zapLogger.Warn(
		"slow tick overrun detected",
		zap.String("env", "prod"),
		zap.String("region", "eu"),
		zap.Int("tick", 9001),
		zap.Float64("duration_ms", 51.4),
	)
	time.Sleep(2 * time.Millisecond)
	zapLogger.Error(
		"tick watchdog threshold exceeded",
		zap.String("env", "prod"),
		zap.String("region", "eu"),
		zap.Int("tick", 9002),
	)

	transactionHub := sentry.GetHubFromContext(transactionCtx)
	require.NotNil(t, transactionHub)
	var gameEventID string
	transactionHub.WithScope(func(eventScope *sentry.Scope) {
		eventScope.SetTag("service", "gameserver")
		eventScope.SetTag("server_id", "node-1")
		eventScope.AddAttachment(&sentry.Attachment{
			Filename:    "telemetry.json",
			ContentType: "application/json",
			Payload:     []byte(`{"tick":9001,"players":142}`),
		})
		id := transactionHub.CaptureException(errors.New("physics broadphase overflow"))
		require.NotNil(t, id)
		gameEventID = string(*id)
	})

	transaction.Status = sentry.SpanStatusOK
	transaction.Finish()
	require.True(t, sentryClient.Flush(5*time.Second))

	godotEventID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bugReportBytes := []byte(`{"scene":"Town Square","fps":59.8,"player":"Kael"}`)
	minidumpBytes := []byte{0x4d, 0x44, 0x4d, 0x50, 0x00, 0x0a, 0xff, 0xfe, 0x10, 0x20, '\n', 0x7f, 0x80}
	seededNow := time.Now().UTC()

	godotEnvelope := buildGodotEnvelope(t, godotEventID, seededNow, bugReportBytes, minidumpBytes)
	godotRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, ingestBaseURL+"/api/2/envelope/", bytes.NewReader(godotEnvelope))
	require.NoError(t, err)
	godotRequest.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+clientKey)
	godotResponse, err := httpClient.Do(godotRequest)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, godotResponse.StatusCode)
	_ = godotResponse.Body.Close()

	for _, status := range []string{"ok", "ok", "crashed"} {
		sessionEnvelope := buildSessionEnvelope(t, seededNow, "game-client@0.9.0", "production", status)
		sessionRequest, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, ingestBaseURL+"/api/2/envelope/", bytes.NewReader(sessionEnvelope))
		require.NoError(t, requestErr)
		sessionRequest.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+clientKey)
		sessionResponse, requestErr := httpClient.Do(sessionRequest)
		require.NoError(t, requestErr)
		assert.Equal(t, http.StatusOK, sessionResponse.StatusCode)
		_ = sessionResponse.Body.Close()
	}

	simpleEventID := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	simpleEnvelope := buildSimpleEventEnvelope(simpleEventID, "", "TypeError: Cannot read properties of undefined")
	simpleRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, ingestBaseURL+"/api/1/envelope/?sentry_key="+gameKey, bytes.NewReader(simpleEnvelope))
	require.NoError(t, err)
	simpleResponse, err := httpClient.Do(simpleRequest)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, simpleResponse.StatusCode)
	_ = simpleResponse.Body.Close()

	require.Eventually(t, func() bool {
		if flushErr := testServer.Flush(ctx); flushErr != nil {
			return false
		}
		stats, statsErr := apiClient.Stats(ctx)
		if statsErr != nil {
			return false
		}
		return stats.MetricsIngested >= 105 &&
			stats.LogsIngested >= 2 &&
			stats.EventsIngested >= 3 &&
			stats.AttachmentsStored >= 3 &&
			stats.FeedbackIngested >= 1 &&
			stats.TransactionsStored >= 1 &&
			stats.SessionsIngested >= 4
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, testServer.Flush(ctx))

	require.NoError(t, evaluator.EvaluateOnce(ctx))

	issues, err := apiClient.ListIssues(ctx, model.IssueQuery{Project: "game-server"})
	require.NoError(t, err)
	require.NotEmpty(t, issues)
	var targetGroupID string
	for _, issue := range issues {
		if issue.LastEventID == gameEventID {
			targetGroupID = issue.GroupID
			break
		}
	}
	if targetGroupID == "" {
		targetGroupID = issues[0].GroupID
	}

	digest := sha256.Sum256(minidumpBytes)
	queryNow := time.Now().UTC()

	return populatedContractFixture{
		queryBaseURL:      queryBaseURL,
		queryToken:        queryToken,
		groupID:           targetGroupID,
		gameEventID:       gameEventID,
		godotEventID:      godotEventID,
		simpleEventID:     simpleEventID,
		attachmentName:    "event.minidump",
		attachmentBytes:   minidumpBytes,
		attachmentSHA256:  hex.EncodeToString(digest[:]),
		traceID:           traceID,
		windowFromRFC3339: queryNow.Add(-15 * time.Minute).Format(time.RFC3339),
		windowToRFC3339:   queryNow.Add(5 * time.Minute).Format(time.RFC3339),
		windowFromNano:    queryNow.Add(-15 * time.Minute).Format(time.RFC3339Nano),
		windowToNano:      queryNow.Add(5 * time.Minute).Format(time.RFC3339Nano),
		expectedLogCount:  2,
	}
}

func startEmptyContractServer(t *testing.T) (string, string) {
	t.Helper()

	const queryToken = "empty-contract-query-token"
	testConfig := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          64,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 1000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: nil,
	}

	testServer, _ := startTestServer(t, testConfig)
	return "http://" + testServer.QueryAddr(), queryToken
}

func executeHTTPRequest(
	t *testing.T,
	httpClient *http.Client,
	method string,
	targetURL string,
	token string,
	requestBody []byte,
) (int, http.Header, []byte) {
	t.Helper()

	var bodyReader io.Reader
	if requestBody != nil {
		bodyReader = bytes.NewReader(requestBody)
	}

	request, err := http.NewRequestWithContext(t.Context(), method, targetURL, bodyReader)
	require.NoError(t, err, "build HTTP request %s %s", method, targetURL)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if requestBody != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := httpClient.Do(request)
	require.NoError(t, err, "execute HTTP request %s %s", method, targetURL)
	defer func() { _ = response.Body.Close() }()

	responseBody, err := io.ReadAll(response.Body)
	require.NoError(t, err, "read HTTP response body %s %s", method, targetURL)
	return response.StatusCode, response.Header.Clone(), responseBody
}

func TestOpenAPIContractLiveResponses(t *testing.T) {
	t.Parallel()

	validator := loadOpenAPIContract(t, filepath.Join("..", "..", "docs", "api", "openapi.yaml"))
	populated := startPopulatedContractServer(t)
	emptyBaseURL, emptyToken := startEmptyContractServer(t)
	httpClient := &http.Client{Timeout: 10 * time.Second}

	type coverageRecord struct {
		populated bool
		empty     bool
	}
	covered := make(map[openAPIOperationKey]*coverageRecord)
	markCovered := func(method, pathTemplate, shape string) {
		key := openAPIOperationKey{
			Method:       method,
			PathTemplate: pathTemplate,
		}
		entry, ok := covered[key]
		if !ok {
			entry = &coverageRecord{}
			covered[key] = entry
		}
		switch shape {
		case "populated":
			entry.populated = true
		case "empty":
			entry.empty = true
		}
	}

	assertJSONContract := func(
		t *testing.T,
		shape string,
		method string,
		pathTemplate string,
		baseURL string,
		requestPathAndQuery string,
		token string,
		requestBody []byte,
		expectedStatus int,
	) []byte {
		t.Helper()

		statusCode, headers, body := executeHTTPRequest(
			t,
			httpClient,
			method,
			baseURL+requestPathAndQuery,
			token,
			requestBody,
		)
		require.Equal(
			t,
			expectedStatus,
			statusCode,
			"%s %s (%s): unexpected HTTP status %d (body: %s)",
			method,
			pathTemplate,
			shape,
			statusCode,
			string(body),
		)
		require.NoError(
			t,
			validator.validateJSONResponse(method, pathTemplate, statusCode, headers, body),
			"%s %s (%s) failed OpenAPI response validation",
			method,
			pathTemplate,
			shape,
		)
		if shape == "populated" || shape == "empty" {
			markCovered(method, pathTemplate, shape)
		}
		return body
	}

	t.Run("GET /v1/healthz", func(t *testing.T) {
		assertJSONContract(t, "populated", http.MethodGet, "/v1/healthz", populated.queryBaseURL, "/v1/healthz", "", nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodGet, "/v1/healthz", emptyBaseURL, "/v1/healthz", "", nil, http.StatusOK)
	})

	t.Run("GET /v1/readyz", func(t *testing.T) {
		assertJSONContract(t, "populated", http.MethodGet, "/v1/readyz", populated.queryBaseURL, "/v1/readyz", "", nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodGet, "/v1/readyz", emptyBaseURL, "/v1/readyz", "", nil, http.StatusOK)

		unstartedConfig := newTestConfig(t)
		unstartedStore, err := storage.Open(unstartedConfig.Storage, unstartedConfig.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = unstartedStore.Close() })
		unstartedServer, err := New(unstartedConfig, unstartedStore)
		require.NoError(t, err)

		unstartedHandler := unstartedServer.queryHandler()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/readyz", nil)
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		unstartedHandler.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		require.NoError(
			t,
			validator.validateJSONResponse(http.MethodGet, "/v1/readyz", recorder.Code, recorder.Header(), recorder.Body.Bytes()),
		)
	})

	t.Run("GET /v1/stats", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/stats", populated.queryBaseURL, "/v1/stats", populated.queryToken, nil, http.StatusOK)
		var stats model.ServerStats
		require.NoError(t, json.Unmarshal(populatedBody, &stats))
		assert.NotEmpty(t, stats.Partitions)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/stats", emptyBaseURL, "/v1/stats", emptyToken, nil, http.StatusOK)
		var emptyStats model.ServerStats
		require.NoError(t, json.Unmarshal(emptyBody, &emptyStats))
		assert.Empty(t, emptyStats.Partitions)

		unauthorizedStatus, unauthorizedHeaders, unauthorizedBody := executeHTTPRequest(t, httpClient, http.MethodGet, populated.queryBaseURL+"/v1/stats", "", nil)
		require.Equal(t, http.StatusUnauthorized, unauthorizedStatus)
		assert.Equal(t, "Bearer", unauthorizedHeaders.Get("WWW-Authenticate"))
		require.NoError(t, validator.validateJSONResponse(http.MethodGet, "/v1/stats", unauthorizedStatus, unauthorizedHeaders, unauthorizedBody))
	})

	t.Run("GET /v1/projects", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/projects", populated.queryBaseURL, "/v1/projects", populated.queryToken, nil, http.StatusOK)
		var projectList struct {
			Projects []model.ProjectSummary `json:"projects"`
		}
		require.NoError(t, json.Unmarshal(populatedBody, &projectList))
		require.Len(t, projectList.Projects, 2)
		assert.Equal(t, []string{"https://example.com"}, projectList.Projects[0].AllowedOrigins)
		assert.Empty(t, projectList.Projects[1].AllowedOrigins)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/projects", emptyBaseURL, "/v1/projects", emptyToken, nil, http.StatusOK)
		var emptyProjects struct {
			Projects []model.ProjectSummary `json:"projects"`
		}
		require.NoError(t, json.Unmarshal(emptyBody, &emptyProjects))
		assert.Empty(t, emptyProjects.Projects)

		assertJSONContract(t, "error-401", http.MethodGet, "/v1/projects", populated.queryBaseURL, "/v1/projects", "wrong-token", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/metrics/names", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/metrics/names", populated.queryBaseURL, "/v1/metrics/names?project=game-server", populated.queryToken, nil, http.StatusOK)
		var nameList struct {
			Metrics []model.MetricNameInfo `json:"metrics"`
		}
		require.NoError(t, json.Unmarshal(populatedBody, &nameList))
		require.NotEmpty(t, nameList.Metrics)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/metrics/names", emptyBaseURL, "/v1/metrics/names", emptyToken, nil, http.StatusOK)
		var emptyNames struct {
			Metrics []model.MetricNameInfo `json:"metrics"`
		}
		require.NoError(t, json.Unmarshal(emptyBody, &emptyNames))
		assert.Empty(t, emptyNames.Metrics)

		assertJSONContract(t, "error-401", http.MethodGet, "/v1/metrics/names", populated.queryBaseURL, "/v1/metrics/names", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/metrics/query", func(t *testing.T) {
		whereQuery := "/v1/metrics/query?project=game-server&name=game.tick.duration_ms" +
			"&from=" + url.QueryEscape(populated.windowFromRFC3339) +
			"&to=" + url.QueryEscape(populated.windowToRFC3339) +
			"&step=1m0s" +
			"&agg=p50,p95,p99" +
			"&where=" + url.QueryEscape("service=gameserver") +
			"&where=" + url.QueryEscape("server_id=node-1")

		whereBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/metrics/query", populated.queryBaseURL, whereQuery, populated.queryToken, nil, http.StatusOK)
		var whereResult model.MetricQueryResult
		require.NoError(t, json.Unmarshal(whereBody, &whereResult))
		require.Len(t, whereResult.Series, 1)
		assert.Equal(t, time.Minute, whereResult.Step)
		assert.Contains(t, whereResult.Series[0].Summary, "p50")
		assert.Contains(t, whereResult.Series[0].Summary, "p95")
		assert.Contains(t, whereResult.Series[0].Summary, "p99")
		require.NotEmpty(t, whereResult.Series[0].Points)
		assert.Contains(t, whereResult.Series[0].Points[0].Values, "p50")
		assert.Contains(t, whereResult.Series[0].Points[0].Values, "p95")
		assert.Contains(t, whereResult.Series[0].Points[0].Values, "p99")

		groupByQuery := "/v1/metrics/query?project=game-server&name=game.tick.system_ms" +
			"&from=" + url.QueryEscape(populated.windowFromNano) +
			"&to=" + url.QueryEscape(populated.windowToNano) +
			"&step=1m0s" +
			"&agg=p99,count" +
			"&group_by=service,system" +
			"&top=2"

		groupByBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/metrics/query", populated.queryBaseURL, groupByQuery, populated.queryToken, nil, http.StatusOK)
		var groupByResult model.MetricQueryResult
		require.NoError(t, json.Unmarshal(groupByBody, &groupByResult))
		require.Len(t, groupByResult.Series, 2)
		assert.Equal(t, "gameserver", groupByResult.Series[0].Labels["service"])
		assert.Equal(t, "physics", groupByResult.Series[0].Labels["system"])
		assert.Equal(t, "gameserver", groupByResult.Series[1].Labels["service"])
		assert.Equal(t, "ai", groupByResult.Series[1].Labels["system"])

		filteredEmptyBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/metrics/query", populated.queryBaseURL, "/v1/metrics/query?name=game.tick.duration_ms&where=service%3Dmissing", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyResult model.MetricQueryResult
		require.NoError(t, json.Unmarshal(filteredEmptyBody, &filteredEmptyResult))
		assert.Empty(t, filteredEmptyResult.Series)

		emptyQuery := "/v1/metrics/query?name=game.tick.duration_ms&from=" + url.QueryEscape(populated.windowFromRFC3339) + "&to=" + url.QueryEscape(populated.windowToRFC3339) + "&step=1m0s"
		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/metrics/query", emptyBaseURL, emptyQuery, emptyToken, nil, http.StatusOK)
		var emptyResult model.MetricQueryResult
		require.NoError(t, json.Unmarshal(emptyBody, &emptyResult))
		assert.Empty(t, emptyResult.Series)

		assertJSONContract(t, "error-400-missing-name", http.MethodGet, "/v1/metrics/query", populated.queryBaseURL, "/v1/metrics/query", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-where", http.MethodGet, "/v1/metrics/query", populated.queryBaseURL, "/v1/metrics/query?name=game.players&where=missingequals", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-step", http.MethodGet, "/v1/metrics/query", populated.queryBaseURL, "/v1/metrics/query?name=game.players&step=-1s", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/metrics/query", populated.queryBaseURL, "/v1/metrics/query?name=game.players", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/logs", func(t *testing.T) {
		logsQuery := "/v1/logs?project=game-server" +
			"&from=" + url.QueryEscape(populated.windowFromRFC3339) +
			"&to=" + url.QueryEscape(populated.windowToRFC3339) +
			"&level=warn,error" +
			"&attr=" + url.QueryEscape("env=prod") +
			"&attr=" + url.QueryEscape("region=eu")

		logsBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/logs", populated.queryBaseURL, logsQuery, populated.queryToken, nil, http.StatusOK)
		var logPage model.LogPage
		require.NoError(t, json.Unmarshal(logsBody, &logPage))
		require.Len(t, logPage.Logs, populated.expectedLogCount)
		assert.False(t, logPage.HasMore)

		pagedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/logs", populated.queryBaseURL, logsQuery+"&limit=1", populated.queryToken, nil, http.StatusOK)
		var firstPage model.LogPage
		require.NoError(t, json.Unmarshal(pagedBody, &firstPage))
		require.Len(t, firstPage.Logs, 1)
		assert.True(t, firstPage.HasMore)
		assert.Positive(t, firstPage.NextCursor)

		cursorQuery := fmt.Sprintf("%s&limit=1&cursor=%d", logsQuery, firstPage.NextCursor)
		assertJSONContract(t, "populated", http.MethodGet, "/v1/logs", populated.queryBaseURL, cursorQuery, populated.queryToken, nil, http.StatusOK)

		filteredEmptyLogsBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/logs", populated.queryBaseURL, "/v1/logs?project=game-server&attr=env%3Dmissing", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyPage model.LogPage
		require.NoError(t, json.Unmarshal(filteredEmptyLogsBody, &filteredEmptyPage))
		assert.Empty(t, filteredEmptyPage.Logs)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/logs", emptyBaseURL, "/v1/logs?from="+url.QueryEscape(populated.windowFromNano)+"&to="+url.QueryEscape(populated.windowToNano), emptyToken, nil, http.StatusOK)
		var emptyPage model.LogPage
		require.NoError(t, json.Unmarshal(emptyBody, &emptyPage))
		assert.Empty(t, emptyPage.Logs)
		assert.False(t, emptyPage.HasMore)

		assertJSONContract(t, "error-400-bad-attr", http.MethodGet, "/v1/logs", populated.queryBaseURL, "/v1/logs?attr=missingequals", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-legacy-attr", http.MethodGet, "/v1/logs", populated.queryBaseURL, "/v1/logs?attr.env=prod", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-from", http.MethodGet, "/v1/logs", populated.queryBaseURL, "/v1/logs?from=not-a-timestamp", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/logs", populated.queryBaseURL, "/v1/logs", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/issues", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/issues", populated.queryBaseURL, "/v1/issues?project=game-server&status=unresolved&level=error&service=gameserver&limit=10", populated.queryToken, nil, http.StatusOK)
		var issuesResponse struct {
			Issues []model.IssueGroup `json:"issues"`
		}
		require.NoError(t, json.Unmarshal(populatedBody, &issuesResponse))
		require.NotEmpty(t, issuesResponse.Issues)

		filteredEmptyIssuesBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/issues", populated.queryBaseURL, "/v1/issues?status=ignored", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyIssues struct {
			Issues []model.IssueGroup `json:"issues"`
		}
		require.NoError(t, json.Unmarshal(filteredEmptyIssuesBody, &filteredEmptyIssues))
		assert.Empty(t, filteredEmptyIssues.Issues)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/issues", emptyBaseURL, "/v1/issues", emptyToken, nil, http.StatusOK)
		var emptyIssues struct {
			Issues []model.IssueGroup `json:"issues"`
		}
		require.NoError(t, json.Unmarshal(emptyBody, &emptyIssues))
		assert.Empty(t, emptyIssues.Issues)

		assertJSONContract(t, "error-400-bad-limit", http.MethodGet, "/v1/issues", populated.queryBaseURL, "/v1/issues?limit=-1", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/issues", populated.queryBaseURL, "/v1/issues", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/issues/{group_id}", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID)+"?limit=10", populated.queryToken, nil, http.StatusOK)
		var issueDetail model.IssueDetail
		require.NoError(t, json.Unmarshal(populatedBody, &issueDetail))
		assert.Equal(t, populated.groupID, issueDetail.Issue.GroupID)
		require.NotEmpty(t, issueDetail.Events)

		assertJSONContract(t, "empty", http.MethodGet, "/v1/issues/{group_id}", emptyBaseURL, "/v1/issues/nonexistent-group", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-400-bad-limit", http.MethodGet, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID)+"?limit=-1", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-404", http.MethodGet, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/does-not-exist", populated.queryToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), "", nil, http.StatusUnauthorized)
	})

	t.Run("PATCH /v1/issues/{group_id}", func(t *testing.T) {
		resolvedBody := assertJSONContract(t, "populated", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), populated.queryToken, []byte(`{"status":"resolved"}`), http.StatusOK)
		var updatedIssue model.IssueGroup
		require.NoError(t, json.Unmarshal(resolvedBody, &updatedIssue))
		assert.Equal(t, model.IssueStatusResolved, updatedIssue.Status)

		reopenedBody := assertJSONContract(t, "populated", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), populated.queryToken, []byte(`{"status":"unresolved"}`), http.StatusOK)
		var reopenedIssue model.IssueGroup
		require.NoError(t, json.Unmarshal(reopenedBody, &reopenedIssue))
		assert.Equal(t, model.IssueStatusUnresolved, reopenedIssue.Status)

		assertJSONContract(t, "empty", http.MethodPatch, "/v1/issues/{group_id}", emptyBaseURL, "/v1/issues/nonexistent-group", emptyToken, []byte(`{"status":"resolved"}`), http.StatusNotFound)
		assertJSONContract(t, "error-400-invalid-status", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), populated.queryToken, []byte(`{"status":"bogus"}`), http.StatusBadRequest)
		assertJSONContract(t, "error-400-invalid-json", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), populated.queryToken, []byte(`{not-json`), http.StatusBadRequest)
		assertJSONContract(t, "error-404", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/does-not-exist", populated.queryToken, []byte(`{"status":"ignored"}`), http.StatusNotFound)
		assertJSONContract(t, "error-401", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), "", []byte(`{"status":"resolved"}`), http.StatusUnauthorized)

		oversizedBody := bytes.Repeat([]byte("a"), maxQueryPatchBodyBytes+1)
		assertJSONContract(t, "error-413", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), populated.queryToken, oversizedBody, http.StatusRequestEntityTooLarge)
	})

	t.Run("GET /v1/events/{event_id}", func(t *testing.T) {
		godotBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/events/{event_id}", populated.queryBaseURL, "/v1/events/"+url.PathEscape(populated.godotEventID), populated.queryToken, nil, http.StatusOK)
		var godotEvent model.EventRecord
		require.NoError(t, json.Unmarshal(godotBody, &godotEvent))
		require.Len(t, godotEvent.Attachments, 2)

		simpleBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/events/{event_id}", populated.queryBaseURL, "/v1/events/"+url.PathEscape(populated.simpleEventID), populated.queryToken, nil, http.StatusOK)
		var simpleEvent model.EventRecord
		require.NoError(t, json.Unmarshal(simpleBody, &simpleEvent))
		assert.Empty(t, simpleEvent.Attachments)

		assertJSONContract(t, "empty", http.MethodGet, "/v1/events/{event_id}", emptyBaseURL, "/v1/events/nonexistent-event", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-404", http.MethodGet, "/v1/events/{event_id}", populated.queryBaseURL, "/v1/events/does-not-exist", populated.queryToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/events/{event_id}", populated.queryBaseURL, "/v1/events/"+url.PathEscape(populated.gameEventID), "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/events/{event_id}/attachments/{name}", func(t *testing.T) {
		attachmentPath := "/v1/events/" + url.PathEscape(populated.godotEventID) + "/attachments/" + url.PathEscape(populated.attachmentName)
		statusCode, headers, body := executeHTTPRequest(
			t,
			httpClient,
			http.MethodGet,
			populated.queryBaseURL+attachmentPath,
			populated.queryToken,
			nil,
		)
		require.Equal(t, http.StatusOK, statusCode)
		require.NoError(
			t,
			validator.validateBinaryResponse(http.MethodGet, "/v1/events/{event_id}/attachments/{name}", statusCode, headers, body),
		)
		assert.Equal(t, populated.attachmentBytes, body)
		assert.Equal(t, populated.attachmentSHA256, headers.Get("X-Observe-SHA256"))
		assert.Equal(t, populated.attachmentSHA256, headers.Get("X-Attachment-SHA256"))
		assert.Equal(t, "event.minidump", headers.Get("X-Attachment-Type"))
		assert.Contains(t, headers.Get("Content-Disposition"), populated.attachmentName)
		markCovered(http.MethodGet, "/v1/events/{event_id}/attachments/{name}", "populated")

		assertJSONContract(t, "empty", http.MethodGet, "/v1/events/{event_id}/attachments/{name}", emptyBaseURL, "/v1/events/nonexistent-event/attachments/missing.bin", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-404", http.MethodGet, "/v1/events/{event_id}/attachments/{name}", populated.queryBaseURL, "/v1/events/"+url.PathEscape(populated.godotEventID)+"/attachments/missing.bin", populated.queryToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/events/{event_id}/attachments/{name}", populated.queryBaseURL, attachmentPath, "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/feedback", func(t *testing.T) {
		feedbackQuery := "/v1/feedback?project=game-client&from=" + url.QueryEscape(populated.windowFromRFC3339) + "&to=" + url.QueryEscape(populated.windowToRFC3339) + "&q=fountain&limit=10"
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/feedback", populated.queryBaseURL, feedbackQuery, populated.queryToken, nil, http.StatusOK)
		var feedbackList struct {
			Feedback []model.FeedbackRecord `json:"feedback"`
		}
		require.NoError(t, json.Unmarshal(populatedBody, &feedbackList))
		require.Len(t, feedbackList.Feedback, 1)

		filteredEmptyFeedbackBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/feedback", populated.queryBaseURL, "/v1/feedback?q=no-such-feedback", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyFeedback struct {
			Feedback []model.FeedbackRecord `json:"feedback"`
		}
		require.NoError(t, json.Unmarshal(filteredEmptyFeedbackBody, &filteredEmptyFeedback))
		assert.Empty(t, filteredEmptyFeedback.Feedback)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/feedback", emptyBaseURL, "/v1/feedback", emptyToken, nil, http.StatusOK)
		var emptyFeedback struct {
			Feedback []model.FeedbackRecord `json:"feedback"`
		}
		require.NoError(t, json.Unmarshal(emptyBody, &emptyFeedback))
		assert.Empty(t, emptyFeedback.Feedback)

		assertJSONContract(t, "error-400-bad-from", http.MethodGet, "/v1/feedback", populated.queryBaseURL, "/v1/feedback?from=bad", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/feedback", populated.queryBaseURL, "/v1/feedback", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/transactions", func(t *testing.T) {
		transactionsQuery := "/v1/transactions?project=game-server&from=" + url.QueryEscape(populated.windowFromRFC3339) + "&to=" + url.QueryEscape(populated.windowToRFC3339) + "&op=game.tick&service=gameserver&server_id=node-1&min_ms=0&limit=10"
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/transactions", populated.queryBaseURL, transactionsQuery, populated.queryToken, nil, http.StatusOK)
		var transactionList struct {
			Transactions []model.TransactionRecord `json:"transactions"`
		}
		require.NoError(t, json.Unmarshal(populatedBody, &transactionList))
		require.Len(t, transactionList.Transactions, 1)
		assert.Positive(t, transactionList.Transactions[0].SpanCount)

		filteredEmptyTransactionsBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/transactions", populated.queryBaseURL, "/v1/transactions?op=nonexistent.op", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyTransactions struct {
			Transactions []model.TransactionRecord `json:"transactions"`
		}
		require.NoError(t, json.Unmarshal(filteredEmptyTransactionsBody, &filteredEmptyTransactions))
		assert.Empty(t, filteredEmptyTransactions.Transactions)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/transactions", emptyBaseURL, "/v1/transactions", emptyToken, nil, http.StatusOK)
		var emptyTransactions struct {
			Transactions []model.TransactionRecord `json:"transactions"`
		}
		require.NoError(t, json.Unmarshal(emptyBody, &emptyTransactions))
		assert.Empty(t, emptyTransactions.Transactions)

		assertJSONContract(t, "error-400-bad-min-ms", http.MethodGet, "/v1/transactions", populated.queryBaseURL, "/v1/transactions?min_ms=-1", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/transactions", populated.queryBaseURL, "/v1/transactions", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/traces/{trace_id}", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/traces/{trace_id}", populated.queryBaseURL, "/v1/traces/"+url.PathEscape(populated.traceID), populated.queryToken, nil, http.StatusOK)
		var bundle model.TraceBundle
		require.NoError(t, json.Unmarshal(populatedBody, &bundle))
		assert.NotEmpty(t, bundle.Transactions)
		assert.NotEmpty(t, bundle.Logs)
		assert.NotEmpty(t, bundle.Events)

		filteredEmptyBundleBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/traces/{trace_id}", populated.queryBaseURL, "/v1/traces/ffffffffffffffffffffffffffffffff", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyBundle model.TraceBundle
		require.NoError(t, json.Unmarshal(filteredEmptyBundleBody, &filteredEmptyBundle))
		assert.Empty(t, filteredEmptyBundle.Transactions)
		assert.Empty(t, filteredEmptyBundle.Logs)
		assert.Empty(t, filteredEmptyBundle.Events)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/traces/{trace_id}", emptyBaseURL, "/v1/traces/00000000000000000000000000000000", emptyToken, nil, http.StatusOK)
		var emptyBundle model.TraceBundle
		require.NoError(t, json.Unmarshal(emptyBody, &emptyBundle))
		assert.Empty(t, emptyBundle.Transactions)
		assert.Empty(t, emptyBundle.Logs)
		assert.Empty(t, emptyBundle.Events)

		assertJSONContract(t, "error-401", http.MethodGet, "/v1/traces/{trace_id}", populated.queryBaseURL, "/v1/traces/"+url.PathEscape(populated.traceID), "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/sessions", func(t *testing.T) {
		sessionsQuery := "/v1/sessions?project=game-client&from=" + url.QueryEscape(populated.windowFromRFC3339) + "&to=" + url.QueryEscape(populated.windowToRFC3339) + "&release=game-client@0.9.0&env=production"
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/sessions", populated.queryBaseURL, sessionsQuery, populated.queryToken, nil, http.StatusOK)
		var sessionsResponse struct {
			Sessions []model.SessionRollup `json:"sessions"`
		}
		require.NoError(t, json.Unmarshal(populatedBody, &sessionsResponse))
		require.Len(t, sessionsResponse.Sessions, 1)
		assert.Equal(t, int64(4), sessionsResponse.Sessions[0].Total)

		filteredEmptySessionsBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/sessions", populated.queryBaseURL, "/v1/sessions?release=nonexistent@0.0.0", populated.queryToken, nil, http.StatusOK)
		var filteredEmptySessions struct {
			Sessions []model.SessionRollup `json:"sessions"`
		}
		require.NoError(t, json.Unmarshal(filteredEmptySessionsBody, &filteredEmptySessions))
		assert.Empty(t, filteredEmptySessions.Sessions)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/sessions", emptyBaseURL, "/v1/sessions", emptyToken, nil, http.StatusOK)
		var emptySessions struct {
			Sessions []model.SessionRollup `json:"sessions"`
		}
		require.NoError(t, json.Unmarshal(emptyBody, &emptySessions))
		assert.Empty(t, emptySessions.Sessions)

		assertJSONContract(t, "error-400-bad-from", http.MethodGet, "/v1/sessions", populated.queryBaseURL, "/v1/sessions?from=bad", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/sessions", populated.queryBaseURL, "/v1/sessions", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/alerts", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/alerts", populated.queryBaseURL, "/v1/alerts?limit=10", populated.queryToken, nil, http.StatusOK)
		var snapshot model.AlertsSnapshot
		require.NoError(t, json.Unmarshal(populatedBody, &snapshot))
		require.Len(t, snapshot.States, 2)
		require.NotEmpty(t, snapshot.History)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/alerts", emptyBaseURL, "/v1/alerts", emptyToken, nil, http.StatusOK)
		var emptySnapshot model.AlertsSnapshot
		require.NoError(t, json.Unmarshal(emptyBody, &emptySnapshot))
		assert.Empty(t, emptySnapshot.States)
		assert.Empty(t, emptySnapshot.History)

		assertJSONContract(t, "error-400-bad-limit", http.MethodGet, "/v1/alerts", populated.queryBaseURL, "/v1/alerts?limit=-1", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/alerts", populated.queryBaseURL, "/v1/alerts", "", nil, http.StatusUnauthorized)
	})

	t.Run("every documented OpenAPI operation was validated in both populated and empty shapes", func(t *testing.T) {
		for _, operation := range validator.documentedOperations() {
			record, exists := covered[operation]
			require.True(t, exists, "OpenAPI operation %s was not exercised by contract tests", operation)
			assert.True(t, record.populated, "OpenAPI operation %s was not validated with populated state", operation)
			assert.True(t, record.empty, "OpenAPI operation %s was not validated with empty state", operation)
		}
		for operation := range covered {
			_, exists := validator.operations[operation]
			assert.True(t, exists, "Contract test covers operation %s which is missing from OpenAPI document", operation)
		}
	})
}

func TestOpenAPIContractValidationFailureFormatting(t *testing.T) {
	t.Parallel()

	validator := loadOpenAPIContract(t, filepath.Join("..", "..", "docs", "api", "openapi.yaml"))
	populated := startPopulatedContractServer(t)
	httpClient := &http.Client{Timeout: 10 * time.Second}

	captureJSONMap := func(t *testing.T, pathAndQuery string) (http.Header, map[string]any) {
		t.Helper()
		statusCode, headers, body := executeHTTPRequest(
			t,
			httpClient,
			http.MethodGet,
			populated.queryBaseURL+pathAndQuery,
			populated.queryToken,
			nil,
		)
		require.Equal(t, http.StatusOK, statusCode)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded))
		return headers, decoded
	}

	t.Run("missing required field names endpoint, status, JSON path, and missing property", func(t *testing.T) {
		headers, payload := captureJSONMap(t, "/v1/issues")
		issues := payload["issues"].([]any)
		firstIssue := issues[0].(map[string]any)
		delete(firstIssue, "title")

		corrupted, err := json.Marshal(payload)
		require.NoError(t, err)

		validationErr := validator.validateJSONResponse(http.MethodGet, "/v1/issues", http.StatusOK, headers, corrupted)
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "GET /v1/issues")
		assert.Contains(t, message, "status 200")
		assert.Contains(t, message, "$.issues[0]")
		assert.Contains(t, message, "title")
	})

	t.Run("corrupted field type names endpoint, status, and exact nested JSON path", func(t *testing.T) {
		headers, payload := captureJSONMap(t, "/v1/logs?project=game-server")
		logs := payload["logs"].([]any)
		firstLog := logs[0].(map[string]any)
		firstLog["timestamp"] = 12345

		corrupted, err := json.Marshal(payload)
		require.NoError(t, err)

		validationErr := validator.validateJSONResponse(http.MethodGet, "/v1/logs", http.StatusOK, headers, corrupted)
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "GET /v1/logs")
		assert.Contains(t, message, "status 200")
		assert.Contains(t, message, "$.logs[0].timestamp")
		assert.Contains(t, message, "want string")
	})

	t.Run("invalid RFC3339 date-time format fails with exact JSON path", func(t *testing.T) {
		headers, payload := captureJSONMap(t, "/v1/logs?project=game-server")
		logs := payload["logs"].([]any)
		firstLog := logs[0].(map[string]any)
		firstLog["timestamp"] = "not-an-rfc3339-timestamp"

		corrupted, err := json.Marshal(payload)
		require.NoError(t, err)

		validationErr := validator.validateJSONResponse(http.MethodGet, "/v1/logs", http.StatusOK, headers, corrupted)
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "GET /v1/logs")
		assert.Contains(t, message, "status 200")
		assert.Contains(t, message, "$.logs[0].timestamp")
		assert.Contains(t, message, "date-time")
	})

	t.Run("null array instead of empty slice fails with JSON path", func(t *testing.T) {
		headers, payload := captureJSONMap(t, "/v1/logs?project=game-server")
		payload["logs"] = nil

		corrupted, err := json.Marshal(payload)
		require.NoError(t, err)

		validationErr := validator.validateJSONResponse(http.MethodGet, "/v1/logs", http.StatusOK, headers, corrupted)
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "GET /v1/logs")
		assert.Contains(t, message, "status 200")
		assert.Contains(t, message, "$.logs")
		assert.Contains(t, message, "want array")
	})

	t.Run("undocumented extra property fails additionalProperties check with JSON path", func(t *testing.T) {
		headers, payload := captureJSONMap(t, "/v1/metrics/query?name=game.tick.duration_ms&step=1m0s")
		series := payload["series"].([]any)
		firstSeries := series[0].(map[string]any)
		firstSeries["undocumented_field"] = "unexpected"

		corrupted, err := json.Marshal(payload)
		require.NoError(t, err)

		validationErr := validator.validateJSONResponse(http.MethodGet, "/v1/metrics/query", http.StatusOK, headers, corrupted)
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "GET /v1/metrics/query")
		assert.Contains(t, message, "status 200")
		assert.Contains(t, message, "$.series[0]")
		assert.Contains(t, message, "undocumented_field")
	})

	t.Run("undocumented HTTP status code fails with endpoint and status code", func(t *testing.T) {
		validationErr := validator.validateJSONResponse(http.MethodGet, "/v1/healthz", http.StatusTeapot, nil, []byte(`{"status":"ok"}`))
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "GET /v1/healthz")
		assert.Contains(t, message, "status 418")
	})

	t.Run("invalid enum value fails with exact JSON path", func(t *testing.T) {
		headers, payload := captureJSONMap(t, "/v1/issues")
		issues := payload["issues"].([]any)
		firstIssue := issues[0].(map[string]any)
		firstIssue["status"] = "archived"

		corrupted, err := json.Marshal(payload)
		require.NoError(t, err)

		validationErr := validator.validateJSONResponse(http.MethodGet, "/v1/issues", http.StatusOK, headers, corrupted)
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "GET /v1/issues")
		assert.Contains(t, message, "status 200")
		assert.Contains(t, message, "$.issues[0].status")
	})
}
