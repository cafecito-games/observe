// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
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

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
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
		compiledSchema, responseSpec, err := v.compiledResponseSchema(method, pathTemplate, statusCode, "application/problem+json")
		if err != nil {
			return err
		}
		for headerName, headerSpec := range responseSpec.Headers {
			if headerSpec.Required && headers.Get(headerName) == "" {
				return fmt.Errorf("%s (status %d): missing required response header %q", endpoint, statusCode, headerName)
			}
		}
		instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("%s (status %d): JSON path $: invalid JSON response body (%v): %s", endpoint, statusCode, err, string(body))
		}
		if err := compiledSchema.Validate(instance); err != nil {
			return formatContractValidationError(endpoint, statusCode, err)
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

func (v *openAPIContractValidator) validateJSONRequestBody(
	method string,
	pathTemplate string,
	body []byte,
) error {
	endpoint := strings.ToUpper(method) + " " + pathTemplate
	schemaPointer := fmt.Sprintf(
		"%s#/paths/%s/%s/requestBody/content/%s/schema",
		openAPIDocumentURI,
		escapeJSONPointerToken(pathTemplate),
		strings.ToLower(method),
		escapeJSONPointerToken("application/json"),
	)
	compiled, cached := v.compiledSchemas[schemaPointer]
	if !cached {
		var err error
		compiled, err = v.compiler.Compile(schemaPointer)
		if err != nil {
			return fmt.Errorf("%s (request): compile OpenAPI schema %q: %w", endpoint, schemaPointer, err)
		}
		v.compiledSchemas[schemaPointer] = compiled
	}

	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s (request): JSON path $: invalid JSON request body (%v): %s", endpoint, err, string(body))
	}
	if err := compiled.Validate(instance); err != nil {
		return formatContractValidationError(endpoint, 0, err)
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
	queryBaseURL         string
	queryToken           string
	adminToken           string
	queryOnlyDeviceToken string
	pushOnlyDeviceToken  string
	groupID              string
	gameEventID          string
	godotEventID         string
	simpleEventID        string
	attachmentName       string
	attachmentBytes      []byte
	attachmentSHA256     string
	traceID              string
	windowFromRFC3339    string
	windowToRFC3339      string
	windowFromNano       string
	windowToNano         string
	expectedLogCount     int
}

func startPopulatedContractServer(t *testing.T) populatedContractFixture {
	t.Helper()

	const (
		gameKey            = "11111111111111111111111111111111"
		clientKey          = "22222222222222222222222222222222"
		queryToken         = "contract-query-token"
		adminToken         = "contract-admin-token"
		advertisedURL      = "https://observe.contract.example:8443"
		certFingerprintHex = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	)

	testConfig := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			AdminToken:         adminToken,
			AdvertiseURL:       advertisedURL,
			TLSCertFingerprint: certFingerprintHex,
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
				Type: "apns",
				Topics: map[string]string{
					config.PushPlatformIOS:   "com.cafecito.observe",
					config.PushPlatformMacOS: "com.cafecito.observe.mac",
				},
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

	fakeGitHub, _ := newFakeGitHubServer(t)
	testConfig.GitHub.APIBaseURL = fakeGitHub.URL
	testConfig.GitHub.WebBaseURL = fakeGitHub.URL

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
	childSpan.SetData("service", "physics")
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

	issues, err := apiClient.ListIssues(ctx, client.IssueQuery{Project: "game-server"})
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

	queryOnlyDevice := enrollDeviceWithGrants(t, store, "contract-query-only", []string{model.DeviceGrantQuery})
	pushOnlyDevice := enrollDeviceWithGrants(t, store, "contract-push-only", []string{model.DeviceGrantAlertPush})

	digest := sha256.Sum256(minidumpBytes)
	queryNow := time.Now().UTC()

	_, err = store.StoreQuarantineSample(ctx, model.QuarantineSample{
		ProjectID:     "2",
		DetectedAt:    queryNow,
		ExpiresAt:     queryNow.Add(time.Hour),
		RuleKind:      model.QuarantineRuleKindDistribution,
		RuleTarget:    "client.fps",
		Reason:        `metric "client.fps" value 999 exceeds baseline mean 60 * max ratio 3`,
		RecordCount:   1,
		EnvelopeBytes: 256,
		Payload:       json.RawMessage(`{"record_counts":{"trace_metric":1}}`),
	}, config.DefaultMaxQuarantineBytes, queryNow)
	require.NoError(t, err)

	return populatedContractFixture{
		queryBaseURL:         queryBaseURL,
		queryToken:           queryToken,
		adminToken:           adminToken,
		queryOnlyDeviceToken: queryOnlyDevice.Token,
		pushOnlyDeviceToken:  pushOnlyDevice.Token,
		groupID:              targetGroupID,
		gameEventID:          gameEventID,
		godotEventID:         godotEventID,
		simpleEventID:        simpleEventID,
		attachmentName:       "event.minidump",
		attachmentBytes:      minidumpBytes,
		attachmentSHA256:     hex.EncodeToString(digest[:]),
		traceID:              traceID,
		windowFromRFC3339:    queryNow.Add(-15 * time.Minute).Format(time.RFC3339),
		windowToRFC3339:      queryNow.Add(5 * time.Minute).Format(time.RFC3339),
		windowFromNano:       queryNow.Add(-15 * time.Minute).Format(time.RFC3339Nano),
		windowToNano:         queryNow.Add(5 * time.Minute).Format(time.RFC3339Nano),
		expectedLogCount:     2,
	}
}

func startEmptyContractServer(t *testing.T) (string, string, string) {
	t.Helper()

	const (
		queryToken = "empty-contract-query-token"
		adminToken = "empty-contract-admin-token"
	)
	testConfig := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			AdminToken:         adminToken,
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
	return "http://" + testServer.QueryAddr(), queryToken, adminToken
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

	contentType := ""
	if requestBody != nil {
		contentType = "application/json"
	}
	return executeHTTPRequestWithContentType(t, httpClient, method, targetURL, token, contentType, requestBody)
}

func executeHTTPRequestWithContentType(
	t *testing.T,
	httpClient *http.Client,
	method string,
	targetURL string,
	token string,
	contentType string,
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
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := httpClient.Do(request)
	require.NoError(t, err, "execute HTTP request %s %s", method, targetURL)
	defer func() { _ = response.Body.Close() }()

	responseBody, err := io.ReadAll(response.Body)
	require.NoError(t, err, "read HTTP response body %s %s", method, targetURL)
	return response.StatusCode, response.Header.Clone(), responseBody
}

func TestOpenAPISpecUpToDate(t *testing.T) {
	t.Parallel()

	specPath := filepath.Join("..", "..", "..", "api", "openapi.yaml")
	diskBytes, err := os.ReadFile(specPath)
	require.NoError(t, err, "read checked-in OpenAPI specification %s", specPath)

	generatedFirst, err := QueryOpenAPIYAML()
	require.NoError(t, err, "generate OpenAPI YAML (first pass)")
	generatedSecond, err := QueryOpenAPIYAML()
	require.NoError(t, err, "generate OpenAPI YAML (second pass)")

	assert.Equal(t, generatedFirst, generatedSecond, "QueryOpenAPIYAML() must be byte-for-byte deterministic")
	// The checked-in spec reflects the workspace dashboard schema. Release-order tests use the pinned SDK.
	if os.Getenv("GOWORK") != "off" {
		assert.Equal(t, string(generatedFirst), string(diskBytes), "api/openapi.yaml has drifted from Huma v2 handlers; run `task openapi`")
	}

	assert.True(t, strings.HasPrefix(string(diskBytes), openAPIGeneratedHeader), "missing generated-file header comment")
	assert.True(t, strings.HasSuffix(string(diskBytes), "\n"), "OpenAPI YAML must end with a newline")
	assert.False(t, strings.HasSuffix(string(diskBytes), "\n\n"), "OpenAPI YAML must end with a single trailing newline")

	var parsedDocument map[string]any
	require.NoError(t, yaml.Unmarshal(diskBytes, &parsedDocument))
	assert.Equal(t, "3.1.0", parsedDocument["openapi"])

	components, ok := parsedDocument["components"].(map[string]any)
	require.True(t, ok, "missing components section")
	securitySchemes, ok := components["securitySchemes"].(map[string]any)
	require.True(t, ok, "missing securitySchemes")
	bearerAuth, ok := securitySchemes["bearerAuth"].(map[string]any)
	require.True(t, ok, "missing bearerAuth security scheme")
	assert.Equal(t, "http", bearerAuth["type"])
	assert.Equal(t, "bearer", bearerAuth["scheme"])

	infoObj, ok := parsedDocument["info"].(map[string]any)
	require.True(t, ok, "missing top-level info object")
	apiDescription, _ := infoObj["description"].(string)
	assert.Contains(t, apiDescription, "GET /v1/logs/tail", "API description must document /v1/logs/tail")
	assert.Contains(t, apiDescription, "attr=key=value", "API description must document /v1/logs/tail attr predicate contract")
	assert.Contains(t, apiDescription, "not=field=value", "API description must document /v1/logs/tail not predicate contract")
	assert.Contains(t, apiDescription, "exists=field", "API description must document /v1/logs/tail exists predicate contract")

	topSecurity, ok := parsedDocument["security"].([]any)
	require.True(t, ok, "missing top-level security requirement")
	require.Len(t, topSecurity, 1)

	paths, ok := parsedDocument["paths"].(map[string]any)
	require.True(t, ok, "missing paths object")

	expectedPublicOperations := map[string]bool{
		"GET /v1/healthz":       true,
		"GET /v1/readyz":        true,
		"POST /v1/enroll/claim": true,
	}
	operationIDs := make(map[string]string)
	for pathTemplate, rawPathItem := range paths {
		assert.False(t, strings.HasPrefix(pathTemplate, "/prom/"), "unexpected Prometheus path %s", pathTemplate)
		assert.False(t, strings.HasPrefix(pathTemplate, "/loki/"), "unexpected Loki path %s", pathTemplate)
		assert.NotEqual(t, "/v1/logs/tail", pathTemplate, "unexpected SSE tail path")

		pathItem, isMap := rawPathItem.(map[string]any)
		require.True(t, isMap, "path item %s must be an object", pathTemplate)
		for methodKey, rawOperation := range pathItem {
			upperMethod := strings.ToUpper(methodKey)
			if !isHTTPMethod(upperMethod) {
				continue
			}
			operation, isOpMap := rawOperation.(map[string]any)
			require.True(t, isOpMap, "operation %s %s must be an object", upperMethod, pathTemplate)

			operationID, _ := operation["operationId"].(string)
			require.NotEmpty(t, operationID, "operation %s %s missing operationId", upperMethod, pathTemplate)
			if previousEndpoint, duplicate := operationIDs[operationID]; duplicate {
				require.Failf(t, "duplicate operationId", "operationId %q used by both %s and %s %s", operationID, previousEndpoint, upperMethod, pathTemplate)
			}
			operationIDs[operationID] = upperMethod + " " + pathTemplate

			endpointKey := upperMethod + " " + pathTemplate
			securityValue, hasSecurityOverride := operation["security"]
			if expectedPublicOperations[endpointKey] {
				require.True(t, hasSecurityOverride, "public operation %s must set security: []", endpointKey)
				assert.Empty(t, securityValue, "public operation %s must have empty security array", endpointKey)
			} else {
				assert.False(t, hasSecurityOverride, "protected operation %s should inherit top-level bearerAuth", endpointKey)
			}
		}
	}
	assert.Len(t, operationIDs, 61, "expected all 61 Huma Query API operations in api/openapi.yaml")

	verifyAllRefsResolve(t, parsedDocument, parsedDocument, "$")
}

func verifyAllRefsResolve(t *testing.T, root map[string]any, current any, path string) {
	t.Helper()

	switch typed := current.(type) {
	case map[string]any:
		if rawRef, ok := typed["$ref"]; ok {
			refString, isString := rawRef.(string)
			require.True(t, isString, "non-string $ref at %s", path)
			require.True(t, strings.HasPrefix(refString, "#/"), "unsupported non-local $ref %q at %s", refString, path)
			target := any(root)
			for token := range strings.SplitSeq(strings.TrimPrefix(refString, "#/"), "/") {
				unescaped := strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
				targetMap, isMap := target.(map[string]any)
				require.True(t, isMap, "cannot traverse $ref %q at %s", refString, path)
				next, exists := targetMap[unescaped]
				require.True(t, exists, "unresolved $ref %q at %s", refString, path)
				target = next
			}
		}
		for key, child := range typed {
			verifyAllRefsResolve(t, root, child, path+"."+key)
		}
	case []any:
		for index, child := range typed {
			verifyAllRefsResolve(t, root, child, fmt.Sprintf("%s[%d]", path, index))
		}
	}
}

func TestOpenAPIContractLiveResponses(t *testing.T) {
	t.Parallel()

	validator := loadOpenAPIContract(t, filepath.Join("..", "..", "..", "api", "openapi.yaml"))
	populated := startPopulatedContractServer(t)
	emptyBaseURL, emptyToken, emptyAdminToken := startEmptyContractServer(t)
	httpClient := &http.Client{Timeout: 10 * time.Second}

	disabledAdminCfg := newTestConfig(t)
	disabledAdminCfg.Server.AdminToken = ""
	disabledAdminServer, _ := startTestServer(t, disabledAdminCfg)
	disabledAdminBaseURL := "http://" + disabledAdminServer.QueryAddr()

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

	t.Run("GET /v1/metrics/distribution", func(t *testing.T) {
		whereQuery := "/v1/metrics/distribution?project=game-server&name=game.tick.duration_ms" +
			"&from=" + url.QueryEscape(populated.windowFromRFC3339) +
			"&to=" + url.QueryEscape(populated.windowToRFC3339) +
			"&where=" + url.QueryEscape("service=gameserver") +
			"&where=" + url.QueryEscape("server_id=node-1")

		whereBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, whereQuery, populated.queryToken, nil, http.StatusOK)
		slicedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, whereQuery+"&step=1m", populated.queryToken, nil, http.StatusOK)
		var sliced model.MetricDistributionResult
		require.NoError(t, json.Unmarshal(slicedBody, &sliced))
		require.Equal(t, int64(60), sliced.StepSeconds)
		require.Len(t, sliced.Series, 1)
		require.NotEmpty(t, sliced.Boundaries)
		require.NotEmpty(t, sliced.Series[0].Slices)
		assertJSONContract(t, "empty", http.MethodGet, "/v1/metrics/distribution", emptyBaseURL, whereQuery+"&step=1m", emptyToken, nil, http.StatusOK)
		assertJSONContract(t, "error-400-step", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, whereQuery+"&step=1s", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401-step", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, whereQuery+"&step=1m", "", nil, http.StatusUnauthorized)
		var whereResult model.MetricDistributionResult
		require.NoError(t, json.Unmarshal(whereBody, &whereResult))
		assert.Equal(t, "game.tick.duration_ms", whereResult.Name)
		require.Len(t, whereResult.Series, 1)
		assert.Equal(t, model.MetricTypeDistribution, whereResult.Series[0].Type)
		assert.Equal(t, "millisecond", whereResult.Series[0].Unit)
		assert.Equal(t, int64(100), whereResult.Series[0].Count)
		assertDistributionSeriesValid(t, whereResult.Series[0])

		groupByQuery := "/v1/metrics/distribution?project=game-server&name=game.tick.system_ms" +
			"&from=" + url.QueryEscape(populated.windowFromNano) +
			"&to=" + url.QueryEscape(populated.windowToNano) +
			"&group_by=service,system" +
			"&top=2"

		groupByBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, groupByQuery, populated.queryToken, nil, http.StatusOK)
		var groupByResult model.MetricDistributionResult
		require.NoError(t, json.Unmarshal(groupByBody, &groupByResult))
		require.Len(t, groupByResult.Series, 2)
		assert.Equal(t, "gameserver", groupByResult.Series[0].Labels["service"])
		assert.Equal(t, "ai", groupByResult.Series[0].Labels["system"])
		assert.Equal(t, "gameserver", groupByResult.Series[1].Labels["service"])
		assert.Equal(t, "physics", groupByResult.Series[1].Labels["system"])
		assertDistributionSeriesValid(t, groupByResult.Series[0])
		assertDistributionSeriesValid(t, groupByResult.Series[1])

		filteredEmptyBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution?name=game.tick.duration_ms&where=service%3Dmissing", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyResult model.MetricDistributionResult
		require.NoError(t, json.Unmarshal(filteredEmptyBody, &filteredEmptyResult))
		assert.Empty(t, filteredEmptyResult.Series)

		emptyQuery := "/v1/metrics/distribution?name=game.tick.duration_ms&from=" + url.QueryEscape(populated.windowFromRFC3339) + "&to=" + url.QueryEscape(populated.windowToRFC3339)
		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/metrics/distribution", emptyBaseURL, emptyQuery, emptyToken, nil, http.StatusOK)
		var emptyResult model.MetricDistributionResult
		require.NoError(t, json.Unmarshal(emptyBody, &emptyResult))
		assert.Empty(t, emptyResult.Series)

		assertJSONContract(t, "error-400-missing-name", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-where", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution?name=game.tick.duration_ms&where=missingequals", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-group-by", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution?name=game.tick.duration_ms&group_by=service,,system", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-top", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution?name=game.tick.duration_ms&top=-1", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-reversed-window", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution?name=game.tick.duration_ms&from="+url.QueryEscape(populated.windowToRFC3339)+"&to="+url.QueryEscape(populated.windowFromRFC3339), populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution?name=game.tick.duration_ms", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403-missing-query-grant", http.MethodGet, "/v1/metrics/distribution", populated.queryBaseURL, "/v1/metrics/distribution?name=game.tick.duration_ms", populated.pushOnlyDeviceToken, nil, http.StatusForbidden)

		corruptCfg := newTestConfig(t)
		corruptNow := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
		corruptServer, _ := startTestServerWithStoreOpts(t, corruptCfg, []storage.Option{storage.WithClock(func() time.Time { return corruptNow })})
		seedMetricDistributionSamples(t, corruptServer, []model.MetricSample{{
			Timestamp: corruptNow,
			ProjectID: "1",
			Name:      "contract.corrupt.dist",
			Type:      model.MetricTypeDistribution,
			Value:     42.0,
		}})
		corruptDBPath := filepath.Join(corruptCfg.Storage.DataDir, "partitions", corruptNow.Format("2006-01-02")+".db")
		corruptDB, openErr := sql.Open("sqlite", corruptDBPath)
		require.NoError(t, openErr)
		t.Cleanup(func() { _ = corruptDB.Close() })
		_, execErr := corruptDB.Exec(`UPDATE metric_buckets_10s SET sketch = X'DEADBEEF'`)
		require.NoError(t, execErr)

		corruptPath := "/v1/metrics/distribution?name=contract.corrupt.dist&from=" +
			url.QueryEscape(corruptNow.Add(-time.Minute).Format(time.RFC3339)) +
			"&to=" + url.QueryEscape(corruptNow.Add(time.Minute).Format(time.RFC3339))
		assertJSONContract(t, "error-500-corrupt-sketch", http.MethodGet, "/v1/metrics/distribution", "http://"+corruptServer.QueryAddr(), corruptPath, corruptCfg.Server.QueryToken, nil, http.StatusInternalServerError)
	})

	t.Run("POST /v1/metrics/batch", func(t *testing.T) {
		populatedReq := fmt.Appendf(nil, `{
			"from": %q,
			"to": %q,
			"step": "1m",
			"include_queries": true,
			"queries": [
				{"name": "errors", "source": "logs", "project": "game-server", "levels": ["error"], "where": {"service": "gameserver"}},
				{"name": "players", "project": "game-server", "metric": "game.players", "agg": "avg", "where": {"service": "gameserver"}}
			],
			"formulas": [
				{"name": "errors_per_player", "expression": "errors / players * 100"},
				{"name": "error_ratio", "expression": "errors / players * 100", "output": "scalar", "agg": "sum", "agg_order": "before", "compare": "previous_window"}
			]
		}`, populated.windowFromRFC3339, populated.windowToRFC3339)

		populatedBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, populatedReq, http.StatusOK)
		var populatedRes model.BatchMetricsResult
		require.NoError(t, json.Unmarshal(populatedBody, &populatedRes))
		require.Len(t, populatedRes.Formulas, 2)
		require.Len(t, populatedRes.Queries, 2)
		assert.Equal(t, model.BatchMetricOutputSeries, populatedRes.Formulas[0].Output)
		assert.Equal(t, model.BatchMetricOutputScalar, populatedRes.Formulas[1].Output)
		require.NotNil(t, populatedRes.Formulas[1].PreviousFrom)
		require.NotNil(t, populatedRes.Formulas[1].PreviousTo)
		require.Len(t, populatedRes.Formulas[1].Series, 1)
		assert.True(t, populatedRes.Formulas[1].Series[0].HasValue)
		assert.NotNil(t, populatedRes.Formulas[1].Series[0].Value)
		assert.True(t, populatedRes.Formulas[1].Series[0].HasPreviousValue)
		assert.Nil(t, populatedRes.Formulas[1].Series[0].PreviousValue)

		groupedReq := fmt.Appendf(nil, `{
			"from": %q,
			"to": %q,
			"step": "1m",
			"queries": [
				{"name": "system_ms", "project": "game-server", "metric": "game.tick.system_ms", "agg": "avg", "group_by": ["service", "system"]},
				{"name": "total_ms", "project": "game-server", "metric": "game.tick.duration_ms", "agg": "avg", "where": {"service": "gameserver"}}
			],
			"formulas": [
				{"name": "system_share", "expression": "system_ms / total_ms * 100", "top": 2}
			]
		}`, populated.windowFromRFC3339, populated.windowToRFC3339)

		groupedBody := assertJSONContract(t, "populated-grouped", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, groupedReq, http.StatusOK)
		var groupedWire map[string]any
		require.NoError(t, json.Unmarshal(groupedBody, &groupedWire))
		assert.NotContains(t, groupedWire, "queries")
		var groupedRes model.BatchMetricsResult
		require.NoError(t, json.Unmarshal(groupedBody, &groupedRes))
		require.Len(t, groupedRes.Formulas, 1)
		require.Len(t, groupedRes.Formulas[0].Series, 2)
		assert.Equal(t, "physics", groupedRes.Formulas[0].Series[0].Labels["system"])

		// Runtime division-by-zero gap produces explicit null point value that validates against OpenAPI.
		gapReq := fmt.Appendf(nil, `{
			"from": %q,
			"to": %q,
			"step": "1m",
			"queries": [
				{"name": "players", "project": "game-server", "metric": "game.players", "agg": "avg", "where": {"service": "gameserver"}}
			],
			"formulas": [
				{"name": "gap_ratio", "expression": "players / (players - players)"}
			]
		}`, populated.windowFromRFC3339, populated.windowToRFC3339)

		gapBody := assertJSONContract(t, "populated-gap", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, gapReq, http.StatusOK)
		var gapRes model.BatchMetricsResult
		require.NoError(t, json.Unmarshal(gapBody, &gapRes))
		require.Len(t, gapRes.Formulas, 1)
		require.Len(t, gapRes.Formulas[0].Series, 1)
		require.NotEmpty(t, gapRes.Formulas[0].Series[0].Points)
		assert.Nil(t, gapRes.Formulas[0].Series[0].Points[0].Value)

		emptyReq := fmt.Appendf(nil, `{
			"from": %q,
			"to": %q,
			"step": "1m",
			"queries": [{"name": "total", "metric": "game.tick.duration_ms", "agg": "sum"}],
			"formulas": [{"name": "doubled", "expression": "total * 2"}]
		}`, populated.windowFromRFC3339, populated.windowToRFC3339)
		emptyBody := assertJSONContract(t, "empty", http.MethodPost, "/v1/metrics/batch", emptyBaseURL, "/v1/metrics/batch", emptyToken, emptyReq, http.StatusOK)
		var emptyRes model.BatchMetricsResult
		require.NoError(t, json.Unmarshal(emptyBody, &emptyRes))
		require.Len(t, emptyRes.Formulas, 1)
		assert.Empty(t, emptyRes.Formulas[0].Series)
		assert.Nil(t, emptyRes.Queries)

		assertJSONContract(t, "error-400-malformed", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, []byte(`{"from":`), http.StatusBadRequest)
		assertJSONContract(t, "error-400-unknown-field", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, fmt.Appendf(nil, `{"from":%q,"to":%q,"extra":1,"queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`, populated.windowFromRFC3339, populated.windowToRFC3339), http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-step", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, fmt.Appendf(nil, `{"from":%q,"to":%q,"step":"-1m","queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"a"}]}`, populated.windowFromRFC3339, populated.windowToRFC3339), http.StatusBadRequest)
		assertJSONContract(t, "error-400-validation", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, fmt.Appendf(nil, `{"from":%q,"to":%q,"queries":[{"name":"a","metric":"m"}],"formulas":[{"name":"f","expression":"missing"}]}`, populated.windowFromRFC3339, populated.windowToRFC3339), http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", "", emptyReq, http.StatusUnauthorized)
		assertJSONContract(t, "error-403-missing-query-grant", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.pushOnlyDeviceToken, emptyReq, http.StatusForbidden)
		assertJSONContract(t, "error-413", http.MethodPost, "/v1/metrics/batch", populated.queryBaseURL, "/v1/metrics/batch", populated.queryToken, bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1), http.StatusRequestEntityTooLarge)

		failingCfg := newTestConfig(t)
		failingServer, _ := startTestServer(t, failingCfg)
		failingServer.batchQueryMetricsFunc = func(_ context.Context, _ model.BatchMetricsRequest) (*model.BatchMetricsResult, error) {
			return nil, errors.New("backend failure")
		}
		assertJSONContract(t, "error-500-backend", http.MethodPost, "/v1/metrics/batch", "http://"+failingServer.QueryAddr(), "/v1/metrics/batch", failingCfg.Server.QueryToken, emptyReq, http.StatusInternalServerError)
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
		assert.NotEmpty(t, firstPage.NextCursor)

		cursorQuery := fmt.Sprintf("%s&limit=1&cursor=%s", logsQuery, url.QueryEscape(firstPage.NextCursor))
		assertJSONContract(t, "populated", http.MethodGet, "/v1/logs", populated.queryBaseURL, cursorQuery, populated.queryToken, nil, http.StatusOK)

		legacyCursorQuery := fmt.Sprintf("%s&limit=1&cursor=%d", logsQuery, firstPage.Logs[0].Timestamp.UTC().UnixNano())
		assertJSONContract(t, "populated-legacy-cursor", http.MethodGet, "/v1/logs", populated.queryBaseURL, legacyCursorQuery, populated.queryToken, nil, http.StatusOK)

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

	t.Run("GET /v1/logs/facets", func(t *testing.T) {
		facetsQuery := "/v1/logs/facets?project=game-server" +
			"&from=" + url.QueryEscape(populated.windowFromRFC3339) +
			"&to=" + url.QueryEscape(populated.windowToRFC3339) +
			"&level=warn,error" +
			"&attr=" + url.QueryEscape("env=prod") +
			"&attr=" + url.QueryEscape("region=eu")

		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/logs/facets", populated.queryBaseURL, facetsQuery, populated.queryToken, nil, http.StatusOK)
		var facetsResp model.LogFacetsResponse
		require.NoError(t, json.Unmarshal(populatedBody, &facetsResp))
		assert.Equal(t, int64(populated.expectedLogCount), facetsResp.MatchingLogs)
		assert.NotEmpty(t, facetsResp.Fields)

		filteredEmptyBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/logs/facets", populated.queryBaseURL, "/v1/logs/facets?project=game-server&from="+url.QueryEscape(populated.windowFromRFC3339)+"&to="+url.QueryEscape(populated.windowToRFC3339)+"&attr=env%3Dmissing", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyResp model.LogFacetsResponse
		require.NoError(t, json.Unmarshal(filteredEmptyBody, &filteredEmptyResp))
		assert.Equal(t, int64(0), filteredEmptyResp.MatchingLogs)
		assert.Empty(t, filteredEmptyResp.Fields)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/logs/facets", emptyBaseURL, "/v1/logs/facets?from="+url.QueryEscape(populated.windowFromNano)+"&to="+url.QueryEscape(populated.windowToNano), emptyToken, nil, http.StatusOK)
		var emptyResp model.LogFacetsResponse
		require.NoError(t, json.Unmarshal(emptyBody, &emptyResp))
		assert.Equal(t, int64(0), emptyResp.MatchingLogs)
		assert.Empty(t, emptyResp.Fields)

		assertJSONContract(t, "error-400-bad-field-limit", http.MethodGet, "/v1/logs/facets", populated.queryBaseURL, "/v1/logs/facets?field_limit=101", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-legacy-attr", http.MethodGet, "/v1/logs/facets", populated.queryBaseURL, "/v1/logs/facets?attr.env=prod", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/logs/facets", populated.queryBaseURL, "/v1/logs/facets", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/logs/tail shared predicate contract", func(t *testing.T) {
		httpClient := &http.Client{Timeout: 5 * time.Second}

		unauthReq, reqErr := http.NewRequestWithContext(context.Background(), http.MethodGet, populated.queryBaseURL+"/v1/logs/tail?project=game-server", nil)
		require.NoError(t, reqErr)
		unauthResp, doErr := httpClient.Do(unauthReq)
		require.NoError(t, doErr)
		_ = unauthResp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, unauthResp.StatusCode)

		for _, badQuery := range []string{
			"/v1/logs/tail?service=" + url.QueryEscape(`bad\`),
			"/v1/logs/tail?env=prod&environment=staging",
			"/v1/logs/tail?attr.env=prod",
			"/v1/logs/tail?not=missingequals",
			"/v1/logs/tail?exists=unknown_field",
		} {
			badReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, populated.queryBaseURL+badQuery, nil)
			require.NoError(t, err)
			badReq.Header.Set("Authorization", "Bearer "+populated.queryToken)
			badResp, err := httpClient.Do(badReq)
			require.NoError(t, err)
			body, readErr := io.ReadAll(badResp.Body)
			_ = badResp.Body.Close()
			require.NoError(t, readErr)
			assert.Equal(t, http.StatusBadRequest, badResp.StatusCode, "query %s body %s", badQuery, string(body))
			assert.Contains(t, badResp.Header.Get("Content-Type"), "application/json")
		}

		streamCtx, cancelStream := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancelStream()
		tailURL := populated.queryBaseURL + "/v1/logs/tail?project=game-server" +
			"&service=" + url.QueryEscape("game*") +
			"&attr=" + url.QueryEscape("env=prod") +
			"&not=" + url.QueryEscape("attr.region=us-*") +
			"&exists=release"
		tailReq, err := http.NewRequestWithContext(streamCtx, http.MethodGet, tailURL, nil)
		require.NoError(t, err)
		tailReq.Header.Set("Authorization", "Bearer "+populated.queryToken)
		tailResp, err := httpClient.Do(tailReq)
		require.NoError(t, err)
		defer func() { _ = tailResp.Body.Close() }()
		assert.Equal(t, http.StatusOK, tailResp.StatusCode)
		assert.Contains(t, tailResp.Header.Get("Content-Type"), "text/event-stream")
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

	t.Run("GET /v1/issues/{group_id}/diagnostic-bundle", func(t *testing.T) {
		bundlePath := "/v1/issues/" + url.PathEscape(populated.groupID) + "/diagnostic-bundle?event_limit=10&include_logs=true&include_attachments=true&note=contract+check"
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/issues/{group_id}/diagnostic-bundle", populated.queryBaseURL, bundlePath, populated.queryToken, nil, http.StatusOK)
		var diagnosticBundle model.IssueDiagnosticBundle
		require.NoError(t, json.Unmarshal(populatedBody, &diagnosticBundle))
		assert.Equal(t, populated.groupID, diagnosticBundle.Bundle.Issue.GroupID)
		assert.NotEmpty(t, diagnosticBundle.SuggestedTitle)
		assert.NotEmpty(t, diagnosticBundle.Markdown)
		assert.NotEmpty(t, diagnosticBundle.Sections)
		assert.Equal(t, "contract check", diagnosticBundle.Bundle.AdditionalNotes)

		assertJSONContract(t, "empty", http.MethodGet, "/v1/issues/{group_id}/diagnostic-bundle", emptyBaseURL, "/v1/issues/nonexistent-group/diagnostic-bundle", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-400-bad-event-limit", http.MethodGet, "/v1/issues/{group_id}/diagnostic-bundle", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID)+"/diagnostic-bundle?event_limit=-1", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-include-logs", http.MethodGet, "/v1/issues/{group_id}/diagnostic-bundle", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID)+"/diagnostic-bundle?include_logs=notabool", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-404", http.MethodGet, "/v1/issues/{group_id}/diagnostic-bundle", populated.queryBaseURL, "/v1/issues/does-not-exist/diagnostic-bundle", populated.queryToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/issues/{group_id}/diagnostic-bundle", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID)+"/diagnostic-bundle", "", nil, http.StatusUnauthorized)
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

	t.Run("GET /v1/traces", func(t *testing.T) {
		tracesQuery := "/v1/traces?project=game-server" +
			"&from=" + url.QueryEscape(populated.windowFromRFC3339) +
			"&to=" + url.QueryEscape(populated.windowToRFC3339) +
			"&service=gameserver&op=game.tick&env=production&server_id=node-1&min_ms=0&limit=10"
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/traces", populated.queryBaseURL, tracesQuery, populated.queryToken, nil, http.StatusOK)
		var tracePage model.TracePage
		require.NoError(t, json.Unmarshal(populatedBody, &tracePage))
		require.Len(t, tracePage.Traces, 1)
		assert.Equal(t, populated.traceID, tracePage.Traces[0].TraceID)
		assert.Positive(t, tracePage.Traces[0].SpanCount)
		assert.Positive(t, tracePage.Traces[0].TransactionCount)

		filteredEmptyBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/traces", populated.queryBaseURL, "/v1/traces?op=nonexistent.op", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyPage model.TracePage
		require.NoError(t, json.Unmarshal(filteredEmptyBody, &filteredEmptyPage))
		assert.NotNil(t, filteredEmptyPage.Traces)
		assert.Empty(t, filteredEmptyPage.Traces)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/traces", emptyBaseURL, "/v1/traces?from="+url.QueryEscape(populated.windowFromNano)+"&to="+url.QueryEscape(populated.windowToNano), emptyToken, nil, http.StatusOK)
		var emptyPage model.TracePage
		require.NoError(t, json.Unmarshal(emptyBody, &emptyPage))
		assert.NotNil(t, emptyPage.Traces)
		assert.Empty(t, emptyPage.Traces)
		assert.Nil(t, emptyPage.Coverage)

		optInBody := assertJSONContract(t, "allow-partial-complete", http.MethodGet, "/v1/traces", populated.queryBaseURL, tracesQuery+"&allow_partial=true", populated.queryToken, nil, http.StatusOK)
		var optInPage model.TracePage
		require.NoError(t, json.Unmarshal(optInBody, &optInPage))
		require.NotNil(t, optInPage.Coverage)
		assert.False(t, optInPage.Coverage.Partial)
		assert.Empty(t, optInPage.Coverage.Reason)

		assertJSONContract(t, "error-400-bad-allow-partial", http.MethodGet, "/v1/traces", populated.queryBaseURL, "/v1/traces?allow_partial=maybe", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-cursor", http.MethodGet, "/v1/traces", populated.queryBaseURL, "/v1/traces?cursor=not-a-cursor", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-conflicting-env", http.MethodGet, "/v1/traces", populated.queryBaseURL, "/v1/traces?env=production&environment=staging", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-over-limit", http.MethodGet, "/v1/traces", populated.queryBaseURL, "/v1/traces?limit=201", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/traces", populated.queryBaseURL, "/v1/traces", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/traces/service-graph", func(t *testing.T) {
		const path = "/v1/traces/service-graph"
		query := path + "?project=game-server&from=" + url.QueryEscape(populated.windowFromRFC3339) + "&to=" + url.QueryEscape(populated.windowToRFC3339)
		body := assertJSONContract(t, "populated", http.MethodGet, path, populated.queryBaseURL, query, populated.queryToken, nil, http.StatusOK)
		var graph model.ServiceGraph
		require.NoError(t, json.Unmarshal(body, &graph))
		require.Len(t, graph.Edges, 1)
		assert.Equal(t, "gameserver", graph.Edges[0].Source)
		assert.Equal(t, "physics", graph.Edges[0].Target)
		assertJSONContract(t, "empty", http.MethodGet, path, populated.queryBaseURL, path+"?project=game-server&from=1&to=2", populated.queryToken, nil, http.StatusOK)
		assertJSONContract(t, "error-400", http.MethodGet, path, populated.queryBaseURL, path, populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, path, populated.queryBaseURL, query, "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/traces/facets", func(t *testing.T) {
		facetsQuery := "/v1/traces/facets?project=game-server" +
			"&from=" + url.QueryEscape(populated.windowFromRFC3339) +
			"&to=" + url.QueryEscape(populated.windowToRFC3339) +
			"&field_limit=16&value_limit=10"
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/traces/facets", populated.queryBaseURL, facetsQuery, populated.queryToken, nil, http.StatusOK)
		var facetsResponse model.TraceFacetsResponse
		require.NoError(t, json.Unmarshal(populatedBody, &facetsResponse))
		assert.Positive(t, facetsResponse.MatchingTraces)
		assert.NotEmpty(t, facetsResponse.Fields)

		filteredEmptyBody := assertJSONContract(t, "empty-filter", http.MethodGet, "/v1/traces/facets", populated.queryBaseURL, "/v1/traces/facets?project=game-server&from="+url.QueryEscape(populated.windowFromRFC3339)+"&to="+url.QueryEscape(populated.windowToRFC3339)+"&tag=missing%3Dvalue", populated.queryToken, nil, http.StatusOK)
		var filteredEmptyFacets model.TraceFacetsResponse
		require.NoError(t, json.Unmarshal(filteredEmptyBody, &filteredEmptyFacets))
		assert.Equal(t, int64(0), filteredEmptyFacets.MatchingTraces)
		assert.NotNil(t, filteredEmptyFacets.Fields)
		assert.Empty(t, filteredEmptyFacets.Fields)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/traces/facets", emptyBaseURL, "/v1/traces/facets?from="+url.QueryEscape(populated.windowFromNano)+"&to="+url.QueryEscape(populated.windowToNano), emptyToken, nil, http.StatusOK)
		var emptyFacets model.TraceFacetsResponse
		require.NoError(t, json.Unmarshal(emptyBody, &emptyFacets))
		assert.Equal(t, int64(0), emptyFacets.MatchingTraces)
		assert.NotNil(t, emptyFacets.Fields)
		assert.Empty(t, emptyFacets.Fields)
		assert.Nil(t, emptyFacets.Coverage)

		optInFacetBody := assertJSONContract(t, "allow-partial-complete", http.MethodGet, "/v1/traces/facets", populated.queryBaseURL, facetsQuery+"&allow_partial=true", populated.queryToken, nil, http.StatusOK)
		var optInFacets model.TraceFacetsResponse
		require.NoError(t, json.Unmarshal(optInFacetBody, &optInFacets))
		require.NotNil(t, optInFacets.Coverage)
		assert.False(t, optInFacets.Coverage.Partial)
		assert.Empty(t, optInFacets.Coverage.Reason)

		assertJSONContract(t, "error-400-bad-allow-partial", http.MethodGet, "/v1/traces/facets", populated.queryBaseURL, "/v1/traces/facets?allow_partial=maybe", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-field-limit", http.MethodGet, "/v1/traces/facets", populated.queryBaseURL, "/v1/traces/facets?field_limit=101", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-400-bad-tag", http.MethodGet, "/v1/traces/facets", populated.queryBaseURL, "/v1/traces/facets?tag=invalid", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/traces/facets", populated.queryBaseURL, "/v1/traces/facets", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/traces/{trace_id}", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/traces/{trace_id}", populated.queryBaseURL, "/v1/traces/"+url.PathEscape(populated.traceID), populated.queryToken, nil, http.StatusOK)
		var bundle model.TraceBundle
		require.NoError(t, json.Unmarshal(populatedBody, &bundle))
		assert.NotEmpty(t, bundle.Transactions)
		assert.NotEmpty(t, bundle.Logs)
		assert.NotEmpty(t, bundle.Events)

		assertJSONContract(t, "error-404", http.MethodGet, "/v1/traces/{trace_id}", populated.queryBaseURL, "/v1/traces/ffffffffffffffffffffffffffffffff", populated.queryToken, nil, http.StatusNotFound)
		assertJSONContract(t, "empty", http.MethodGet, "/v1/traces/{trace_id}", emptyBaseURL, "/v1/traces/00000000000000000000000000000000", emptyToken, nil, http.StatusNotFound)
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
		assertJSONContract(t, "error-403-missing-query-grant", http.MethodGet, "/v1/alerts", populated.queryBaseURL, "/v1/alerts", populated.pushOnlyDeviceToken, nil, http.StatusForbidden)
		assertJSONContract(t, "error-403-missing-issue-status-grant", http.MethodPatch, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), populated.queryOnlyDeviceToken, []byte(`{"status":"resolved"}`), http.StatusForbidden)
	})

	assertJSONContractWithHeaders := func(
		t *testing.T,
		shape string,
		method string,
		pathTemplate string,
		baseURL string,
		requestPathAndQuery string,
		token string,
		contentType string,
		requestBody []byte,
		expectedStatus int,
	) (http.Header, []byte) {
		t.Helper()

		statusCode, headers, body := executeHTTPRequestWithContentType(
			t,
			httpClient,
			method,
			baseURL+requestPathAndQuery,
			token,
			contentType,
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
		return headers, body
	}

	t.Run("POST /v1/alerts/{rule_id}/test", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/alerts/{rule_id}/test", populated.queryBaseURL, "/v1/alerts/slow-tick-p99/test", populated.queryToken, nil, http.StatusOK)
		var testResult testAlertResponse
		require.NoError(t, json.Unmarshal(populatedBody, &testResult))
		assert.Equal(t, "ok", testResult.Status)
		assert.Equal(t, "slow-tick-p99", testResult.RuleID)

		assertJSONContract(t, "empty", http.MethodPost, "/v1/alerts/{rule_id}/test", emptyBaseURL, "/v1/alerts/missing-rule/test", emptyToken, nil, http.StatusServiceUnavailable)
		assertJSONContract(t, "error-400", http.MethodPost, "/v1/alerts/{rule_id}/test", populated.queryBaseURL, "/v1/alerts/%20/test", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodPost, "/v1/alerts/{rule_id}/test", populated.queryBaseURL, "/v1/alerts/slow-tick-p99/test", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-404", http.MethodPost, "/v1/alerts/{rule_id}/test", populated.queryBaseURL, "/v1/alerts/does-not-exist/test", populated.queryToken, nil, http.StatusNotFound)

		badGatewayConfig := newTestConfig(t)
		badGatewayConfig.Alerts = config.AlertsConfig{
			EvalInterval: time.Hour,
			Notifiers: map[string]config.NotifierConfig{
				"broken": {Type: "noop", Default: true},
			},
			Rules: []config.AlertRuleEntry{
				{ID: "broken-rule", Type: "new_issue", Severity: "warning", Notify: "broken"},
			},
		}
		badGatewayStore, err := storage.Open(badGatewayConfig.Storage, badGatewayConfig.Projects)
		require.NoError(t, err)
		t.Cleanup(func() { _ = badGatewayStore.Close() })
		failingRegistry, err := alerts.NewStaticNotifierRegistry("broken", map[string]alerts.Notifier{
			"broken": failingNotifier{err: errors.New("discord upstream timeout")},
		})
		require.NoError(t, err)
		failingEvaluator := alerts.NewEvaluator(badGatewayConfig.Alerts, badGatewayStore, badGatewayStore, failingRegistry)
		badGatewayServer, err := New(badGatewayConfig, badGatewayStore, WithEvaluator(failingEvaluator))
		require.NoError(t, err)
		require.NoError(t, badGatewayServer.Start(t.Context()))
		t.Cleanup(func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = badGatewayServer.Shutdown(shutdownCtx)
		})
		assertJSONContract(t, "error-502", http.MethodPost, "/v1/alerts/{rule_id}/test", "http://"+badGatewayServer.QueryAddr(), "/v1/alerts/broken-rule/test", badGatewayConfig.Server.QueryToken, nil, http.StatusBadGateway)
	})

	t.Run("PUT /v1/alerts/rulesets/{name}", func(t *testing.T) {
		submissionPayload, err := json.Marshal(putAlertRuleSetRequest{
			RuleSet: "contract-rules",
			Source:  "contract-test@local",
			Rules: []config.AlertRuleEntry{
				{
					ID:             "high-tick",
					Type:           "metric_threshold",
					Severity:       "critical",
					Project:        "game-server",
					Metric:         "game.tick.duration_ms",
					Agg:            "p99",
					Window:         5 * time.Minute,
					Where:          map[string]string{"service": "gameserver"},
					GroupBy:        []string{"server_id"},
					Op:             ">",
					Threshold:      50,
					RepeatInterval: time.Hour,
					NotifyResolved: true,
					Notify:         "default",
				},
				{
					ID:             "error-burst",
					Type:           "log_rate",
					Severity:       "warning",
					Project:        "game-server",
					Levels:         []string{"error"},
					Window:         5 * time.Minute,
					Op:             ">",
					Threshold:      10,
					RepeatInterval: time.Hour,
				},
				{
					ID:   "fresh-crash",
					Type: "new_issue",
				},
			},
		})
		require.NoError(t, err)

		populatedBody := assertJSONContract(t, "populated", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.adminToken, submissionPayload, http.StatusOK)
		var putResult alertRuleSetPutResponse
		require.NoError(t, json.Unmarshal(populatedBody, &putResult))
		assert.Equal(t, "contract-rules", putResult.RuleSet)
		assert.Equal(t, int64(1), putResult.Revision)
		assert.Equal(t, []string{"error-burst", "fresh-crash", "high-tick"}, putResult.Created)

		emptySubmissionBody := assertJSONContract(t, "empty", http.MethodPut, "/v1/alerts/rulesets/{name}", emptyBaseURL, "/v1/alerts/rulesets/empty-preview?dry_run=true&prune=false", emptyAdminToken, []byte(`{"rules":[]}`), http.StatusOK)
		var emptyPutResult alertRuleSetPutResponse
		require.NoError(t, json.Unmarshal(emptySubmissionBody, &emptyPutResult))
		assert.True(t, emptyPutResult.DryRun)
		assert.Empty(t, emptyPutResult.Created)

		assertJSONContract(t, "error-400-invalid-name", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/Invalid_Name", populated.adminToken, []byte(`{"rules":[]}`), http.StatusBadRequest)
		assertJSONContract(t, "error-400-malformed-json", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.adminToken, []byte(`{bad`), http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", "", []byte(`{"rules":[]}`), http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.queryToken, []byte(`{"rules":[]}`), http.StatusForbidden)
		assertJSONContract(t, "error-413", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.adminToken, bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1), http.StatusRequestEntityTooLarge)
		assertJSONContractWithHeaders(t, "error-415", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.adminToken, "text/plain", []byte(`{"rules":[]}`), http.StatusUnsupportedMediaType)

		unknownNotifierBody, err := json.Marshal(putAlertRuleSetRequest{
			Rules: []config.AlertRuleEntry{
				{ID: "bad-notifier-rule", Type: "new_issue", Notify: "missing-destination"},
			},
		})
		require.NoError(t, err)
		unknownNotifierResponse := assertJSONContract(t, "error-422-unknown-notifier", http.MethodPut, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.adminToken, unknownNotifierBody, http.StatusUnprocessableEntity)
		var problem unknownNotifierProblem
		require.NoError(t, json.Unmarshal(unknownNotifierResponse, &problem))
		assert.Equal(t, []string{"default"}, problem.ValidNotifiers)

		assertJSONContract(t, "error-501", http.MethodPut, "/v1/alerts/rulesets/{name}", disabledAdminBaseURL, "/v1/alerts/rulesets/contract-rules", disabledAdminCfg.Server.QueryToken, []byte(`{"rules":[]}`), http.StatusNotImplemented)

		collisionConfig := newTestConfig(t)
		collisionConfig.Server.AdminToken = "collision-admin-token"
		collisionConfig.Alerts.Rules = []config.AlertRuleEntry{
			{ID: "contract-rules/collide", Type: "new_issue", Severity: "warning"},
		}
		collisionServer, _ := startTestServer(t, collisionConfig)
		assertJSONContract(t, "error-409", http.MethodPut, "/v1/alerts/rulesets/{name}", "http://"+collisionServer.QueryAddr(), "/v1/alerts/rulesets/contract-rules", collisionConfig.Server.AdminToken, []byte(`{"rules":[{"id":"collide","type":"new_issue"}]}`), http.StatusConflict)
	})

	t.Run("GET /v1/alerts/rulesets", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/alerts/rulesets", populated.queryBaseURL, "/v1/alerts/rulesets", populated.queryToken, nil, http.StatusOK)
		var listResult alertRuleSetListResponse
		require.NoError(t, json.Unmarshal(populatedBody, &listResult))
		require.Len(t, listResult.RuleSets, 1)
		assert.Equal(t, "contract-rules", listResult.RuleSets[0].Name)
		assert.Equal(t, 3, listResult.RuleSets[0].RuleCount)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/alerts/rulesets", emptyBaseURL, "/v1/alerts/rulesets", emptyToken, nil, http.StatusOK)
		var emptyList alertRuleSetListResponse
		require.NoError(t, json.Unmarshal(emptyBody, &emptyList))
		assert.Empty(t, emptyList.RuleSets)

		assertJSONContract(t, "error-401", http.MethodGet, "/v1/alerts/rulesets", populated.queryBaseURL, "/v1/alerts/rulesets", "", nil, http.StatusUnauthorized)
	})

	t.Run("GET /v1/alerts/rulesets/{name}", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.queryToken, nil, http.StatusOK)
		var ruleSet model.AlertRuleSet
		require.NoError(t, json.Unmarshal(populatedBody, &ruleSet))
		assert.Equal(t, "contract-rules", ruleSet.Name)
		require.Len(t, ruleSet.Rules, 3)

		assertJSONContract(t, "empty", http.MethodGet, "/v1/alerts/rulesets/{name}", emptyBaseURL, "/v1/alerts/rulesets/missing-ruleset", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-400", http.MethodGet, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/%20", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-404", http.MethodGet, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/does-not-exist", populated.queryToken, nil, http.StatusNotFound)
	})

	t.Run("DELETE /v1/alerts/rulesets/{name}", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodDelete, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.adminToken, nil, http.StatusOK)
		var deleteResult alertRuleSetDeleteResponse
		require.NoError(t, json.Unmarshal(populatedBody, &deleteResult))
		assert.Equal(t, "contract-rules", deleteResult.RuleSet)
		assert.Equal(t, []string{"error-burst", "fresh-crash", "high-tick"}, deleteResult.Deleted)

		assertJSONContract(t, "empty", http.MethodDelete, "/v1/alerts/rulesets/{name}", emptyBaseURL, "/v1/alerts/rulesets/missing-ruleset", emptyAdminToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-400", http.MethodDelete, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/%20", populated.adminToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.queryToken, nil, http.StatusForbidden)
		assertJSONContract(t, "error-404", http.MethodDelete, "/v1/alerts/rulesets/{name}", populated.queryBaseURL, "/v1/alerts/rulesets/contract-rules", populated.adminToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-501", http.MethodDelete, "/v1/alerts/rulesets/{name}", disabledAdminBaseURL, "/v1/alerts/rulesets/contract-rules", disabledAdminCfg.Server.QueryToken, nil, http.StatusNotImplemented)
	})

	t.Run("GET /v1/alerts/notifiers", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/alerts/notifiers", populated.queryBaseURL, "/v1/alerts/notifiers", populated.queryToken, nil, http.StatusOK)
		var notifiersResult alertNotifierListResponse
		require.NoError(t, json.Unmarshal(populatedBody, &notifiersResult))
		require.Len(t, notifiersResult.Notifiers, 1)
		assert.Equal(t, "default", notifiersResult.Notifiers[0].Name)
		assert.True(t, notifiersResult.Notifiers[0].Default)

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/alerts/notifiers", emptyBaseURL, "/v1/alerts/notifiers", emptyToken, nil, http.StatusOK)
		var emptyNotifiers alertNotifierListResponse
		require.NoError(t, json.Unmarshal(emptyBody, &emptyNotifiers))
		assert.Empty(t, emptyNotifiers.Notifiers)

		assertJSONContract(t, "error-401", http.MethodGet, "/v1/alerts/notifiers", populated.queryBaseURL, "/v1/alerts/notifiers", "", nil, http.StatusUnauthorized)
	})

	var enrolledPrimaryDevice model.EnrollClaimResponse
	var enrolledSecondaryDevice model.EnrollClaimResponse

	t.Run("POST /v1/enroll and POST /v1/enroll/claim", func(t *testing.T) {
		enrollHeaders, enrollBody := assertJSONContractWithHeaders(t, "populated", http.MethodPost, "/v1/enroll", populated.queryBaseURL, "/v1/enroll", populated.adminToken, "application/json", []byte(`{"label":"Contract Phone"}`), http.StatusCreated)
		assert.Equal(t, "no-store", enrollHeaders.Get("Cache-Control"))
		var mintedPrimary model.EnrollResponse
		require.NoError(t, json.Unmarshal(enrollBody, &mintedPrimary))
		assert.Equal(t, "Contract Phone", mintedPrimary.Label)
		assert.Equal(t, "https://observe.contract.example:8443", mintedPrimary.ServerURL)
		assert.NotEmpty(t, mintedPrimary.CertFingerprint)

		// Mint a second code on populated server so we can also exercise DELETE /v1/devices/{id}.
		_, secondEnrollBody := assertJSONContractWithHeaders(t, "populated", http.MethodPost, "/v1/enroll", populated.queryBaseURL, "/v1/enroll", populated.adminToken, "application/json", []byte(`{"label":"Revoke Target"}`), http.StatusCreated)
		var mintedSecondary model.EnrollResponse
		require.NoError(t, json.Unmarshal(secondEnrollBody, &mintedSecondary))

		emptyEnrollHeaders, emptyEnrollBody := assertJSONContractWithHeaders(t, "empty", http.MethodPost, "/v1/enroll", emptyBaseURL, "/v1/enroll", emptyAdminToken, "application/json", []byte(`{}`), http.StatusCreated)
		assert.Equal(t, "no-store", emptyEnrollHeaders.Get("Cache-Control"))
		var emptyMinted model.EnrollResponse
		require.NoError(t, json.Unmarshal(emptyEnrollBody, &emptyMinted))
		assert.Empty(t, emptyMinted.Label)
		assert.Empty(t, emptyMinted.ServerURL)

		assertJSONContract(t, "error-400", http.MethodPost, "/v1/enroll", populated.queryBaseURL, "/v1/enroll", populated.adminToken, []byte(`{"grants":["admin"]}`), http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodPost, "/v1/enroll", populated.queryBaseURL, "/v1/enroll", "", []byte(`{}`), http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodPost, "/v1/enroll", populated.queryBaseURL, "/v1/enroll", populated.queryToken, []byte(`{}`), http.StatusForbidden)
		assertJSONContract(t, "error-413", http.MethodPost, "/v1/enroll", populated.queryBaseURL, "/v1/enroll", populated.adminToken, bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1), http.StatusRequestEntityTooLarge)
		assertJSONContractWithHeaders(t, "error-415", http.MethodPost, "/v1/enroll", populated.queryBaseURL, "/v1/enroll", populated.adminToken, "text/plain", []byte(`{}`), http.StatusUnsupportedMediaType)
		assertJSONContract(t, "error-501", http.MethodPost, "/v1/enroll", disabledAdminBaseURL, "/v1/enroll", disabledAdminCfg.Server.QueryToken, []byte(`{}`), http.StatusNotImplemented)

		claimPayload, err := json.Marshal(model.EnrollClaimRequest{
			Code:        mintedPrimary.Code,
			DisplayName: "Contract Primary iPhone",
		})
		require.NoError(t, err)
		claimHeaders, claimBody := assertJSONContractWithHeaders(t, "populated", http.MethodPost, "/v1/enroll/claim", populated.queryBaseURL, "/v1/enroll/claim", "", "application/json", claimPayload, http.StatusOK)
		assert.Equal(t, "no-store", claimHeaders.Get("Cache-Control"))
		require.NoError(t, json.Unmarshal(claimBody, &enrolledPrimaryDevice))
		assert.NotEmpty(t, enrolledPrimaryDevice.Token)

		secondClaimPayload, err := json.Marshal(model.EnrollClaimRequest{
			Code:        mintedSecondary.Code,
			DisplayName: "Contract Secondary iPhone",
		})
		require.NoError(t, err)
		_, secondClaimBody := assertJSONContractWithHeaders(t, "populated", http.MethodPost, "/v1/enroll/claim", populated.queryBaseURL, "/v1/enroll/claim", "", "application/json", secondClaimPayload, http.StatusOK)
		require.NoError(t, json.Unmarshal(secondClaimBody, &enrolledSecondaryDevice))

		// Trigger an authenticated request from primary device so last_seen_at is populated in GET /v1/devices.
		assertJSONContract(t, "device-auth-touch", http.MethodGet, "/v1/healthz", populated.queryBaseURL, "/v1/healthz", "", nil, http.StatusOK)
		assertJSONContract(t, "device-auth-touch", http.MethodGet, "/v1/stats", populated.queryBaseURL, "/v1/stats", enrolledPrimaryDevice.Token, nil, http.StatusOK)

		assertJSONContract(t, "empty", http.MethodPost, "/v1/enroll/claim", emptyBaseURL, "/v1/enroll/claim", "", []byte(`{"code":"missing-code","display_name":"Missing"}`), http.StatusUnauthorized)
		assertJSONContract(t, "error-400", http.MethodPost, "/v1/enroll/claim", populated.queryBaseURL, "/v1/enroll/claim", "", []byte(`{"code":"","display_name":"Phone"}`), http.StatusBadRequest)
		assertJSONContract(t, "error-401-replay", http.MethodPost, "/v1/enroll/claim", populated.queryBaseURL, "/v1/enroll/claim", "", claimPayload, http.StatusUnauthorized)
		assertJSONContract(t, "error-413", http.MethodPost, "/v1/enroll/claim", populated.queryBaseURL, "/v1/enroll/claim", "", bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1), http.StatusRequestEntityTooLarge)
		assertJSONContractWithHeaders(t, "error-415", http.MethodPost, "/v1/enroll/claim", populated.queryBaseURL, "/v1/enroll/claim", "", "text/plain", claimPayload, http.StatusUnsupportedMediaType)

		rateLimitConfig := newTestConfig(t)
		rateLimitServer, _ := startTestServer(t, rateLimitConfig)
		rateLimitServer.claimLimiter = newIPRateLimiter(0.01, 1, 16, time.Minute, nil)
		rateLimitBaseURL := "http://" + rateLimitServer.QueryAddr()
		assertJSONContract(t, "rate-limit-warmup", http.MethodPost, "/v1/enroll/claim", rateLimitBaseURL, "/v1/enroll/claim", "", []byte(`{"code":"missing","display_name":"Phone"}`), http.StatusUnauthorized)
		rateLimitHeaders, _ := assertJSONContractWithHeaders(t, "error-429", http.MethodPost, "/v1/enroll/claim", rateLimitBaseURL, "/v1/enroll/claim", "", "application/json", []byte(`{"code":"missing","display_name":"Phone"}`), http.StatusTooManyRequests)
		assert.NotEmpty(t, rateLimitHeaders.Get("Retry-After"))
	})

	t.Run("POST /v1/devices/push and DELETE /v1/devices/push", func(t *testing.T) {
		pushHeaders, pushBody := assertJSONContractWithHeaders(t, "populated", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, "application/json", []byte(`{"push_token":"apns-contract-token","environment":"sandbox"}`), http.StatusOK)
		assert.Equal(t, "no-store", pushHeaders.Get("Cache-Control"))
		var pushResult model.DevicePushResponse
		require.NoError(t, json.Unmarshal(pushBody, &pushResult))
		assert.True(t, pushResult.Registered)
		assert.Equal(t, model.PushEnvironmentSandbox, pushResult.Environment)
		assert.Equal(t, model.PushPlatformIOS, pushResult.Platform)

		// Clearing via POST with empty push_token also matches the schema (environment and platform omitted).
		clearViaPostBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, []byte(`{"push_token":""}`), http.StatusOK)
		var clearedViaPostResult model.DevicePushResponse
		require.NoError(t, json.Unmarshal(clearViaPostBody, &clearedViaPostResult))
		assert.False(t, clearedViaPostResult.Registered)
		assert.Empty(t, clearedViaPostResult.Environment)
		assert.Empty(t, clearedViaPostResult.Platform)

		// Re-register with production environment and explicit macos platform before exercising DELETE /v1/devices/push.
		reRegisterBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, []byte(`{"push_token":"apns-contract-token-prod","environment":"production","platform":"macos"}`), http.StatusOK)
		var reRegisterResult model.DevicePushResponse
		require.NoError(t, json.Unmarshal(reRegisterBody, &reRegisterResult))
		assert.True(t, reRegisterResult.Registered)
		assert.Equal(t, model.PushEnvironmentProduction, reRegisterResult.Environment)
		assert.Equal(t, model.PushPlatformMacOS, reRegisterResult.Platform)

		assertJSONContract(t, "empty", http.MethodPost, "/v1/devices/push", emptyBaseURL, "/v1/devices/push", "", []byte(`{"push_token":""}`), http.StatusUnauthorized)
		assertJSONContract(t, "error-400", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, []byte(`{"push_token":"apns-contract-token","environment":"staging"}`), http.StatusBadRequest)
		assertJSONContract(t, "error-400-platform", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, []byte(`{"push_token":"apns-contract-token","environment":"sandbox","platform":"android"}`), http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", populated.queryToken, []byte(`{"push_token":"apns-contract-token","environment":"sandbox"}`), http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", populated.queryOnlyDeviceToken, []byte(`{"push_token":"apns-contract-token","environment":"sandbox"}`), http.StatusForbidden)
		assertJSONContract(t, "error-413", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1), http.StatusRequestEntityTooLarge)
		assertJSONContractWithHeaders(t, "error-415", http.MethodPost, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, "text/plain", []byte(`{"push_token":"apns-contract-token","environment":"sandbox"}`), http.StatusUnsupportedMediaType)

		// Exercise 422 contract when registering a platform whose APNs topic is not configured on the server.
		iosOnlyCfg := newTestConfig(t)
		iosOnlyCfg.Server.AdminToken = "ios-only-admin-token"
		iosOnlyCfg.Alerts.Notifier = config.NotifierConfig{
			Type:     "apns",
			BundleID: "com.cafecito.observe",
		}
		iosOnlyServer, iosOnlyStore := startTestServer(t, iosOnlyCfg)
		iosOnlyDevice := enrollDeviceWithGrants(t, iosOnlyStore, "mac-unresolvable", model.DefaultDeviceGrants())
		unresolvableBody := assertJSONContract(t, "error-422", http.MethodPost, "/v1/devices/push", "http://"+iosOnlyServer.QueryAddr(), "/v1/devices/push", iosOnlyDevice.Token, []byte(`{"push_token":"apns-contract-mac","environment":"production","platform":"macos"}`), http.StatusUnprocessableEntity)
		var unresolvableProblem huma.ErrorModel
		require.NoError(t, json.Unmarshal(unresolvableBody, &unresolvableProblem))
		require.NotEmpty(t, unresolvableProblem.Errors)
		assert.Equal(t, "body.platform", unresolvableProblem.Errors[0].Location)

		clearHeaders, clearBody := assertJSONContractWithHeaders(t, "populated", http.MethodDelete, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", enrolledPrimaryDevice.Token, "", nil, http.StatusOK)
		assert.Equal(t, "no-store", clearHeaders.Get("Cache-Control"))
		var clearResult model.DevicePushResponse
		require.NoError(t, json.Unmarshal(clearBody, &clearResult))
		assert.False(t, clearResult.Registered)
		assert.Empty(t, clearResult.Environment)
		assert.Empty(t, clearResult.Platform)

		assertJSONContract(t, "empty", http.MethodDelete, "/v1/devices/push", emptyBaseURL, "/v1/devices/push", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", populated.adminToken, nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/devices/push", populated.queryBaseURL, "/v1/devices/push", populated.queryOnlyDeviceToken, nil, http.StatusForbidden)
	})

	t.Run("DELETE /v1/devices/{id} and GET /v1/devices", func(t *testing.T) {
		revokeHeaders, revokeBody := assertJSONContractWithHeaders(t, "populated", http.MethodDelete, "/v1/devices/{id}", populated.queryBaseURL, "/v1/devices/"+url.PathEscape(enrolledSecondaryDevice.DeviceID), populated.adminToken, "", nil, http.StatusOK)
		assert.Equal(t, "no-store", revokeHeaders.Get("Cache-Control"))
		var revokeResult deviceRevokeResponse
		require.NoError(t, json.Unmarshal(revokeBody, &revokeResult))
		assert.Equal(t, enrolledSecondaryDevice.DeviceID, revokeResult.DeviceID)
		assert.True(t, revokeResult.Revoked)

		assertJSONContract(t, "empty", http.MethodDelete, "/v1/devices/{id}", emptyBaseURL, "/v1/devices/nonexistent-device", emptyAdminToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-400", http.MethodDelete, "/v1/devices/{id}", populated.queryBaseURL, "/v1/devices/%20", populated.adminToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/devices/{id}", populated.queryBaseURL, "/v1/devices/"+url.PathEscape(enrolledPrimaryDevice.DeviceID), "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/devices/{id}", populated.queryBaseURL, "/v1/devices/"+url.PathEscape(enrolledPrimaryDevice.DeviceID), populated.queryToken, nil, http.StatusForbidden)
		assertJSONContract(t, "error-404", http.MethodDelete, "/v1/devices/{id}", populated.queryBaseURL, "/v1/devices/does-not-exist", populated.adminToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-501", http.MethodDelete, "/v1/devices/{id}", disabledAdminBaseURL, "/v1/devices/any", disabledAdminCfg.Server.QueryToken, nil, http.StatusNotImplemented)

		listHeaders, listBody := assertJSONContractWithHeaders(t, "populated", http.MethodGet, "/v1/devices", populated.queryBaseURL, "/v1/devices", populated.adminToken, "", nil, http.StatusOK)
		assert.Equal(t, "no-store", listHeaders.Get("Cache-Control"))
		var deviceList listDevicesResponse
		require.NoError(t, json.Unmarshal(listBody, &deviceList))
		require.GreaterOrEqual(t, len(deviceList.Devices), 4)
		var sawLastSeen, sawRevoked bool
		for _, device := range deviceList.Devices {
			if device.ID == enrolledPrimaryDevice.DeviceID && device.LastSeenAt != nil {
				sawLastSeen = true
			}
			if device.ID == enrolledSecondaryDevice.DeviceID && device.RevokedAt != nil {
				sawRevoked = true
			}
		}
		assert.True(t, sawLastSeen, "expected last_seen_at populated for active device")
		assert.True(t, sawRevoked, "expected revoked_at populated for revoked device")

		emptyHeaders, emptyBody := assertJSONContractWithHeaders(t, "empty", http.MethodGet, "/v1/devices", emptyBaseURL, "/v1/devices", emptyAdminToken, "", nil, http.StatusOK)
		assert.Equal(t, "no-store", emptyHeaders.Get("Cache-Control"))
		var emptyList listDevicesResponse
		require.NoError(t, json.Unmarshal(emptyBody, &emptyList))
		assert.Empty(t, emptyList.Devices)

		assertJSONContract(t, "error-401", http.MethodGet, "/v1/devices", populated.queryBaseURL, "/v1/devices", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodGet, "/v1/devices", populated.queryBaseURL, "/v1/devices", populated.queryToken, nil, http.StatusForbidden)
		assertJSONContract(t, "error-501", http.MethodGet, "/v1/devices", disabledAdminBaseURL, "/v1/devices", disabledAdminCfg.Server.QueryToken, nil, http.StatusNotImplemented)
	})

	t.Run("GitHub integration and project-to-repo mapping operations", func(t *testing.T) {
		noRedirectClient := &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		// Empty server: unconfigured status, connect conflict, repositories conflict, unlinked project 404s.
		emptyStatusHeaders, emptyStatusBody := assertJSONContractWithHeaders(t, "empty", http.MethodGet, "/v1/integrations/github/status", emptyBaseURL, "/v1/integrations/github/status", emptyToken, "", nil, http.StatusOK)
		assert.Equal(t, "no-store", emptyStatusHeaders.Get("Cache-Control"))
		var emptyStatus model.GitHubStatus
		require.NoError(t, json.Unmarshal(emptyStatusBody, &emptyStatus))
		assert.Equal(t, model.GitHubAuthModeNone, emptyStatus.Mode)
		assert.False(t, emptyStatus.AppConfigured)
		assert.False(t, emptyStatus.Connected)

		assertJSONContract(t, "empty", http.MethodPost, "/v1/integrations/github/manifest/start", emptyBaseURL, "/v1/integrations/github/manifest/start", emptyAdminToken, nil, http.StatusCreated)
		assertJSONContract(t, "empty", http.MethodPost, "/v1/integrations/github/connect", emptyBaseURL, "/v1/integrations/github/connect", emptyToken, nil, http.StatusConflict)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/integrations/github/connection", emptyBaseURL, "/v1/integrations/github/connection", emptyToken, nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodGet, "/v1/integrations/github/repositories", emptyBaseURL, "/v1/integrations/github/repositories", emptyToken, nil, http.StatusConflict)
		assertJSONContract(t, "empty", http.MethodGet, "/v1/projects/{project}/github", emptyBaseURL, "/v1/projects/1/github", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/projects/{project}/github", emptyBaseURL, "/v1/projects/1/github", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "empty", http.MethodPut, "/v1/projects/{project}/github", emptyBaseURL, "/v1/projects/1/github", emptyToken, []byte(`{"repo":"cafecito-games/observe"}`), http.StatusNotFound)
		assertJSONContract(t, "empty", http.MethodPost, "/v1/issues/{group_id}/github-issue", emptyBaseURL, "/v1/issues/nonexistent-group/github-issue", emptyToken, nil, http.StatusNotFound)

		// Populated server: manifest bootstrap -> OAuth connect -> status -> repositories -> project link CRUD -> disconnect.
		manifestHeaders, manifestBody := assertJSONContractWithHeaders(t, "populated", http.MethodPost, "/v1/integrations/github/manifest/start", populated.queryBaseURL, "/v1/integrations/github/manifest/start", populated.adminToken, "application/json", []byte(`{"app_name":"Observe Contract"}`), http.StatusCreated)
		assert.Equal(t, "no-store", manifestHeaders.Get("Cache-Control"))
		var manifestStart model.GitHubManifestStartResponse
		require.NoError(t, json.Unmarshal(manifestBody, &manifestStart))
		require.NotEmpty(t, manifestStart.State)

		manifestCallbackResp, _ := doGitHubHTTP(t, noRedirectClient, http.MethodGet, populated.queryBaseURL+"/v1/integrations/github/manifest/callback?code=ok&state="+url.QueryEscape(manifestStart.State), "", nil)
		require.Equal(t, http.StatusOK, manifestCallbackResp.StatusCode)

		connectHeaders, connectBody := assertJSONContractWithHeaders(t, "populated", http.MethodPost, "/v1/integrations/github/connect", populated.queryBaseURL, "/v1/integrations/github/connect", populated.queryToken, "application/json", []byte(`{"mode":"install","return_uri":"observe://github/callback"}`), http.StatusCreated)
		assert.Equal(t, "no-store", connectHeaders.Get("Cache-Control"))
		var connectResp model.GitHubConnectResponse
		require.NoError(t, json.Unmarshal(connectBody, &connectResp))
		require.NotEmpty(t, connectResp.State)

		oauthCallbackResp, _ := doGitHubHTTP(t, noRedirectClient, http.MethodGet, populated.queryBaseURL+"/v1/integrations/github/callback?code=ok&installation_id=888&state="+url.QueryEscape(connectResp.State), "", nil)
		require.Equal(t, http.StatusFound, oauthCallbackResp.StatusCode)

		popStatusHeaders, popStatusBody := assertJSONContractWithHeaders(t, "populated", http.MethodGet, "/v1/integrations/github/status", populated.queryBaseURL, "/v1/integrations/github/status", populated.queryToken, "", nil, http.StatusOK)
		assert.Equal(t, "no-store", popStatusHeaders.Get("Cache-Control"))
		var popStatus model.GitHubStatus
		require.NoError(t, json.Unmarshal(popStatusBody, &popStatus))
		assert.Equal(t, model.GitHubAuthModeApp, popStatus.Mode)
		assert.True(t, popStatus.AppConfigured)
		assert.True(t, popStatus.Connected)
		assert.Equal(t, "octocat", popStatus.UserLogin)

		reposHeaders, reposBody := assertJSONContractWithHeaders(t, "populated", http.MethodGet, "/v1/integrations/github/repositories", populated.queryBaseURL, "/v1/integrations/github/repositories", populated.queryToken, "", nil, http.StatusOK)
		assert.Equal(t, "no-store", reposHeaders.Get("Cache-Control"))
		var reposList githubRepositoryListResponse
		require.NoError(t, json.Unmarshal(reposBody, &reposList))
		assert.NotEmpty(t, reposList.Repositories)

		putLinkBody := assertJSONContract(t, "populated", http.MethodPut, "/v1/projects/{project}/github", populated.queryBaseURL, "/v1/projects/game-server/github", populated.queryToken, []byte(`{"repo":"cafecito-games/observe","default_labels":["bug"],"default_assignees":["octocat"]}`), http.StatusOK)
		var linkedProject model.ProjectGitHubLink
		require.NoError(t, json.Unmarshal(putLinkBody, &linkedProject))
		assert.Equal(t, "1", linkedProject.ProjectID)
		assert.Equal(t, "cafecito-games/observe", linkedProject.Repo)

		getLinkBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/projects/{project}/github", populated.queryBaseURL, "/v1/projects/game-server/github", populated.queryToken, nil, http.StatusOK)
		var fetchedLink model.ProjectGitHubLink
		require.NoError(t, json.Unmarshal(getLinkBody, &fetchedLink))
		assert.Equal(t, "cafecito-games/observe", fetchedLink.Repo)

		// File a GitHub issue for populated.groupID, verify duplicate 409, and verify github_issues on GET /v1/issues and GET /v1/issues/{group_id}.
		filePath := "/v1/issues/" + url.PathEscape(populated.groupID) + "/github-issue"
		filedBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, filePath, populated.queryToken, []byte(`{"additional_notes":"Contract filing check"}`), http.StatusCreated)
		var filedResp model.CreateIssueGitHubIssueResponse
		require.NoError(t, json.Unmarshal(filedBody, &filedResp))
		assert.Equal(t, populated.groupID, filedResp.GroupID)
		assert.Equal(t, "cafecito-games/observe", filedResp.Repo)
		assert.Positive(t, filedResp.IssueNumber)
		assert.NotEmpty(t, filedResp.HTMLURL)
		assert.Equal(t, model.GitHubFilingAuthUserOAuth, filedResp.AuthKind)

		assertJSONContract(t, "error-409-duplicate", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, filePath, populated.queryToken, nil, http.StatusConflict)
		assertJSONContract(t, "error-400-bad-repo", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, filePath, populated.queryToken, []byte(`{"repo":"invalid"}`), http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, filePath, "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403-missing-grants", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, filePath, populated.queryOnlyDeviceToken, nil, http.StatusForbidden)
		assertJSONContract(t, "error-404", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, "/v1/issues/does-not-exist/github-issue", populated.queryToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-413", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, filePath, populated.queryToken, bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1), http.StatusRequestEntityTooLarge)
		assertJSONContract(t, "error-422-ungranted-repo", http.MethodPost, "/v1/issues/{group_id}/github-issue", populated.queryBaseURL, filePath, populated.queryToken, []byte(`{"repo":"evil/ungranted","allow_duplicate":true}`), http.StatusUnprocessableEntity)

		// Validate IssueGroup schema with non-empty github_issues on list and detail endpoints.
		linkedListBody := assertJSONContract(t, "populated-with-github-links", http.MethodGet, "/v1/issues", populated.queryBaseURL, "/v1/issues?project=game-server", populated.queryToken, nil, http.StatusOK)
		var linkedList issueListResponse
		require.NoError(t, json.Unmarshal(linkedListBody, &linkedList))
		require.NotEmpty(t, linkedList.Issues)
		var foundLinkedInList bool
		for _, item := range linkedList.Issues {
			if item.GroupID == populated.groupID {
				require.Len(t, item.GitHubIssues, 1)
				assert.Equal(t, filedResp.HTMLURL, item.GitHubIssues[0].HTMLURL)
				foundLinkedInList = true
				break
			}
		}
		assert.True(t, foundLinkedInList, "expected populated.groupID in GET /v1/issues response with github_issues")

		linkedDetailBody := assertJSONContract(t, "populated-with-github-links", http.MethodGet, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+url.PathEscape(populated.groupID), populated.queryToken, nil, http.StatusOK)
		var linkedDetail model.IssueDetail
		require.NoError(t, json.Unmarshal(linkedDetailBody, &linkedDetail))
		require.Len(t, linkedDetail.Issue.GitHubIssues, 1)
		assert.Equal(t, filedResp.HTMLURL, linkedDetail.Issue.GitHubIssues[0].HTMLURL)

		assertJSONContract(t, "populated", http.MethodDelete, "/v1/projects/{project}/github", populated.queryBaseURL, "/v1/projects/game-server/github", populated.queryToken, nil, http.StatusOK)
		assertJSONContract(t, "populated", http.MethodDelete, "/v1/integrations/github/connection", populated.queryBaseURL, "/v1/integrations/github/connection", populated.queryToken, nil, http.StatusOK)

		// Error contract checks.
		assertJSONContract(t, "error-401", http.MethodPost, "/v1/integrations/github/manifest/start", populated.queryBaseURL, "/v1/integrations/github/manifest/start", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodPost, "/v1/integrations/github/manifest/start", populated.queryBaseURL, "/v1/integrations/github/manifest/start", populated.queryToken, nil, http.StatusForbidden)
		assertJSONContract(t, "error-501", http.MethodPost, "/v1/integrations/github/manifest/start", disabledAdminBaseURL, "/v1/integrations/github/manifest/start", disabledAdminCfg.Server.QueryToken, nil, http.StatusNotImplemented)
		assertJSONContract(t, "error-400", http.MethodPost, "/v1/integrations/github/connect", populated.queryBaseURL, "/v1/integrations/github/connect", populated.queryToken, []byte(`{"return_uri":"https://evil.example"}`), http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/integrations/github/status", populated.queryBaseURL, "/v1/integrations/github/status", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-400", http.MethodPut, "/v1/projects/{project}/github", populated.queryBaseURL, "/v1/projects/1/github", populated.queryToken, []byte(`{"repo":"invalid"}`), http.StatusBadRequest)
		assertJSONContract(t, "error-404", http.MethodPut, "/v1/projects/{project}/github", populated.queryBaseURL, "/v1/projects/nonexistent/github", populated.queryToken, []byte(`{"repo":"cafecito-games/observe"}`), http.StatusNotFound)
	})

	t.Run("debug files", func(t *testing.T) {
		s3Archiver, archErr := archive.NewS3Archiver(config.ArchiveConfig{
			Enabled:   true,
			Endpoint:  "https://us-ord-1.linodeobjects.com",
			Region:    "us-ord-1",
			Bucket:    "observe-archive",
			Prefix:    "contract",
			AccessKey: "contract-access",
			SecretKey: "contract-secret",
		})
		require.NoError(t, archErr)

		archiveCfg := newTestConfig(t)
		archiveServer, _ := startTestServer(t, archiveCfg, WithArchiver(s3Archiver))
		archiveBaseURL := "http://" + archiveServer.QueryAddr()
		archiveToken := archiveCfg.Server.QueryToken

		debugIDBytes := [16]byte{0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0x9b, 0x9c, 0x9d, 0x9e, 0x9f, 0xa0}
		debugID, symcacheBytes := buildTestSymcache(t, debugIDBytes)
		uploadQuery := url.Values{
			"project":         {"1"},
			"object_name":     {"game.dSYM"},
			"original_sha256": {"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			"original_size":   {"2048"},
			"release":         {"1.0.0"},
		}.Encode()
		uploadPath := "/v1/debug-files/" + debugID + "/symcache?" + uploadQuery

		// Empty shape: list returns empty array, archive presign/confirm return 501 when archive is unconfigured,
		// and upload succeeds with empty optional fields.
		emptyListBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/debug-files", emptyBaseURL, "/v1/debug-files", emptyToken, nil, http.StatusOK)
		var emptyList debugFileListResponse
		require.NoError(t, json.Unmarshal(emptyListBody, &emptyList))
		assert.Empty(t, emptyList.DebugFiles)

		assertJSONContractWithHeaders(t, "empty", http.MethodPut, "/v1/debug-files/{debug_id}/symcache", emptyBaseURL, uploadPath, emptyToken, "application/octet-stream", symcacheBytes, http.StatusBadRequest)
		assertJSONContract(t, "empty", http.MethodPost, "/v1/debug-files/{debug_id}/archive/presign-put", emptyBaseURL, "/v1/debug-files/"+debugID+"/archive/presign-put", emptyToken, nil, http.StatusNotImplemented)
		assertJSONContract(t, "empty", http.MethodPost, "/v1/debug-files/{debug_id}/archive/confirm", emptyBaseURL, "/v1/debug-files/"+debugID+"/archive/confirm", emptyToken, []byte(`{"object_key":"contract/debug-files/`+debugID+`"}`), http.StatusNotImplemented)
		assertJSONContract(t, "empty", http.MethodPost, "/v1/debug-files/{debug_id}/archive/presign-get", emptyBaseURL, "/v1/debug-files/"+debugID+"/archive/presign-get", emptyToken, nil, http.StatusNotImplemented)

		// Populated shape against server with configured S3Archiver.
		_, uploadedBody := assertJSONContractWithHeaders(t, "populated", http.MethodPut, "/v1/debug-files/{debug_id}/symcache", archiveBaseURL, uploadPath, archiveToken, "application/octet-stream", symcacheBytes, http.StatusOK)
		var uploaded uploadDebugFileSymcacheResponse
		require.NoError(t, json.Unmarshal(uploadedBody, &uploaded))
		assert.True(t, uploaded.Created)

		// Unsupported symcache version returns 409 DebugFileConflictProblem with machine-readable code.
		badVersionBytes := append([]byte(nil), symcacheBytes...)
		badVersionBytes[8] = 99
		_, versionConflictBody := assertJSONContractWithHeaders(t, "populated", http.MethodPut, "/v1/debug-files/{debug_id}/symcache", archiveBaseURL, uploadPath, archiveToken, "application/octet-stream", badVersionBytes, http.StatusConflict)
		var versionConflict debugFileConflictProblem
		require.NoError(t, json.Unmarshal(versionConflictBody, &versionConflict))
		assert.Equal(t, debugFileConflictCodeUnsupportedVersion, versionConflict.Code)

		putPresignBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/debug-files/{debug_id}/archive/presign-put", archiveBaseURL, "/v1/debug-files/"+debugID+"/archive/presign-put", archiveToken, nil, http.StatusOK)
		var putPresign presignDebugFileResponse
		require.NoError(t, json.Unmarshal(putPresignBody, &putPresign))
		assert.Equal(t, http.MethodPut, putPresign.Method)

		confirmPayload, err := json.Marshal(confirmDebugFileArchiveRequest{ObjectKey: putPresign.ObjectKey})
		require.NoError(t, err)
		assertJSONContract(t, "populated", http.MethodPost, "/v1/debug-files/{debug_id}/archive/confirm", archiveBaseURL, "/v1/debug-files/"+debugID+"/archive/confirm", archiveToken, confirmPayload, http.StatusOK)

		getPresignBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/debug-files/{debug_id}/archive/presign-get", archiveBaseURL, "/v1/debug-files/"+debugID+"/archive/presign-get", archiveToken, nil, http.StatusOK)
		var getPresign presignDebugFileResponse
		require.NoError(t, json.Unmarshal(getPresignBody, &getPresign))
		assert.Equal(t, http.MethodGet, getPresign.Method)

		popListBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/debug-files", archiveBaseURL, "/v1/debug-files?project=1", archiveToken, nil, http.StatusOK)
		var popList debugFileListResponse
		require.NoError(t, json.Unmarshal(popListBody, &popList))
		require.Len(t, popList.DebugFiles, 1)
		assert.Equal(t, putPresign.ObjectKey, popList.DebugFiles[0].ArchiveKey)

		// Resymbolicate empty shape (no matching events).
		emptyResymBody := assertJSONContract(t, "empty", http.MethodPost, "/v1/events/resymbolicate", emptyBaseURL, "/v1/events/resymbolicate", emptyToken, []byte(`{}`), http.StatusOK)
		var emptyResym model.ResymbolicateEventsResult
		require.NoError(t, json.Unmarshal(emptyResymBody, &emptyResym))
		assert.Equal(t, 0, emptyResym.EventsScanned)
		assert.Empty(t, emptyResym.AbandonedGroups)

		// Resymbolicate populated shape against the populated archive server.
		popResymBody := assertJSONContract(t, "populated", http.MethodPost, "/v1/events/resymbolicate", archiveBaseURL, "/v1/events/resymbolicate", archiveToken, []byte(`{"project":"1","release":"1.0.0"}`), http.StatusOK)
		var popResym model.ResymbolicateEventsResult
		require.NoError(t, json.Unmarshal(popResymBody, &popResym))
		assert.Empty(t, popResym.AbandonedGroups)
	})

	t.Run("Dashboards CRUD endpoints", func(t *testing.T) {
		boardPayload := []byte(`{
			"document": {
				"version": 1,
				"dashboard": "contract-board",
				"title": "Contract Board",
				"project": "game-server",
				"sections": [
					{
						"id": "overview",
						"title": "Overview",
						"rows": [
							{
								"height": "compact",
								"widgets": [
									{"type": "note", "title": "Intro", "markdown": "Hello contract"}
								]
							}
						]
					}
				]
			}
		}`)

		// PUT create (populated) and dry_run preview (empty).
		putBody := assertJSONContract(t, "populated", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.adminToken, boardPayload, http.StatusOK)
		var putResp dashboardPutResponse
		require.NoError(t, json.Unmarshal(putBody, &putResp))
		assert.Equal(t, "contract-board", putResp.Name)
		assert.Equal(t, int64(1), putResp.Revision)
		assert.False(t, putResp.DryRun)
		assert.Equal(t, []string{"overview"}, putResp.Diff.SectionsAdded)

		emptyPutBody := assertJSONContract(t, "empty", http.MethodPut, "/v1/dashboards/{name}", emptyBaseURL, "/v1/dashboards/contract-board?dry_run=true", emptyToken, boardPayload, http.StatusOK)
		var emptyPutResp dashboardPutResponse
		require.NoError(t, json.Unmarshal(emptyPutBody, &emptyPutResp))
		assert.True(t, emptyPutResp.DryRun)

		// PUT error responses matching OpenAPI schemas (400, 401, 403, 409, 413, 415, 422).
		assertJSONContract(t, "error-400-invalid-name", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/Invalid_Name", populated.adminToken, boardPayload, http.StatusBadRequest)
		assertJSONContract(t, "error-400-name-mismatch", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/other-board", populated.adminToken, boardPayload, http.StatusBadRequest)
		assertJSONContract(t, "error-400-version-too-high", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.adminToken, []byte(`{"document":{"version":99,"dashboard":"contract-board","title":"Future","sections":[]}}`), http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", "", boardPayload, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.pushOnlyDeviceToken, boardPayload, http.StatusForbidden)
		conflictBody := assertJSONContract(t, "error-409", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.adminToken, boardPayload, http.StatusConflict)
		var conflictProblem dashboardConflictProblem
		require.NoError(t, json.Unmarshal(conflictBody, &conflictProblem))
		assert.Equal(t, int64(1), conflictProblem.Revision)
		assert.Equal(t, "admin", conflictProblem.UpdatedBy)
		assertJSONContract(t, "error-413", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.adminToken, bytes.Repeat([]byte(" "), maxQueryPatchBodyBytes+1), http.StatusRequestEntityTooLarge)
		assertJSONContractWithHeaders(t, "error-415", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.adminToken, "text/plain", boardPayload, http.StatusUnsupportedMediaType)
		validationBody := assertJSONContract(t, "error-422", http.MethodPut, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.adminToken, []byte(`{"document":{"version":1,"dashboard":"contract-board","title":"","sections":[]}}`), http.StatusUnprocessableEntity)
		var validationProblem dashboardValidationProblem
		require.NoError(t, json.Unmarshal(validationBody, &validationProblem))
		assert.NotEmpty(t, validationProblem.ValidationErrors)

		// GET /v1/dashboards (populated & empty).
		listBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/dashboards", populated.queryBaseURL, "/v1/dashboards", populated.queryToken, nil, http.StatusOK)
		var listResp dashboardListResponse
		require.NoError(t, json.Unmarshal(listBody, &listResp))
		require.Len(t, listResp.Dashboards, 1)
		assert.Equal(t, "contract-board", listResp.Dashboards[0].Name)
		assert.Equal(t, 1, listResp.Dashboards[0].WidgetCount)

		emptyListBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/dashboards", emptyBaseURL, "/v1/dashboards", emptyToken, nil, http.StatusOK)
		var emptyListResp dashboardListResponse
		require.NoError(t, json.Unmarshal(emptyListBody, &emptyListResp))
		assert.Empty(t, emptyListResp.Dashboards)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/dashboards", populated.queryBaseURL, "/v1/dashboards", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodGet, "/v1/dashboards", populated.queryBaseURL, "/v1/dashboards", populated.pushOnlyDeviceToken, nil, http.StatusForbidden)

		// GET /v1/dashboards/{name} (populated & empty/404).
		getBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.queryToken, nil, http.StatusOK)
		var getResp dashboardRecord
		require.NoError(t, json.Unmarshal(getBody, &getResp))
		assert.Equal(t, "contract-board", getResp.Name)
		assert.Equal(t, int64(1), getResp.Revision)
		assertJSONContract(t, "empty", http.MethodGet, "/v1/dashboards/{name}", emptyBaseURL, "/v1/dashboards/missing-board", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-400", http.MethodGet, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/Invalid_Name", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodGet, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.pushOnlyDeviceToken, nil, http.StatusForbidden)

		// DELETE /v1/dashboards/{name} (populated & empty/404).
		delBody := assertJSONContract(t, "populated", http.MethodDelete, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.adminToken, nil, http.StatusOK)
		var delResp dashboardDeleteResponse
		require.NoError(t, json.Unmarshal(delBody, &delResp))
		assert.Equal(t, "contract-board", delResp.Name)
		assert.True(t, delResp.Deleted)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/dashboards/{name}", emptyBaseURL, "/v1/dashboards/missing-board", emptyToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-400", http.MethodDelete, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/Invalid_Name", populated.adminToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/dashboards/{name}", populated.queryBaseURL, "/v1/dashboards/contract-board", populated.pushOnlyDeviceToken, nil, http.StatusForbidden)
	})

	t.Run("telemetry delete endpoints", func(t *testing.T) {
		// DELETE /v1/metrics (populated dry_run & empty dry_run + errors).
		assertJSONContract(t, "populated", http.MethodDelete, "/v1/metrics", populated.queryBaseURL, "/v1/metrics?project=1&environment=prod&dry_run=true", populated.adminToken, nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/metrics", emptyBaseURL, "/v1/metrics?project=1&environment=prod&dry_run=true", emptyAdminToken, nil, http.StatusOK)
		assertJSONContract(t, "error-400", http.MethodDelete, "/v1/metrics", populated.queryBaseURL, "/v1/metrics?project=1", populated.adminToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/metrics", populated.queryBaseURL, "/v1/metrics?project=1&environment=prod", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/metrics", populated.queryBaseURL, "/v1/metrics?project=1&environment=prod", populated.queryToken, nil, http.StatusForbidden)

		// DELETE /v1/logs (populated dry_run & empty dry_run + errors).
		assertJSONContract(t, "populated", http.MethodDelete, "/v1/logs", populated.queryBaseURL, "/v1/logs?project=1&environment=prod&dry_run=true", populated.adminToken, nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/logs", emptyBaseURL, "/v1/logs?project=1&environment=prod&dry_run=true", emptyAdminToken, nil, http.StatusOK)
		assertJSONContract(t, "error-400", http.MethodDelete, "/v1/logs", populated.queryBaseURL, "/v1/logs?project=1", populated.adminToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/logs", populated.queryBaseURL, "/v1/logs?project=1&environment=prod", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/logs", populated.queryBaseURL, "/v1/logs?project=1&environment=prod", populated.queryToken, nil, http.StatusForbidden)

		// DELETE /v1/events (populated dry_run & empty dry_run + errors).
		assertJSONContract(t, "populated", http.MethodDelete, "/v1/events", populated.queryBaseURL, "/v1/events?project=1&environment=prod&dry_run=true", populated.adminToken, nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/events", emptyBaseURL, "/v1/events?project=1&environment=prod&dry_run=true", emptyAdminToken, nil, http.StatusOK)
		assertJSONContract(t, "error-400", http.MethodDelete, "/v1/events", populated.queryBaseURL, "/v1/events?project=1", populated.adminToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/events", populated.queryBaseURL, "/v1/events?project=1&environment=prod", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/events", populated.queryBaseURL, "/v1/events?project=1&environment=prod", populated.queryToken, nil, http.StatusForbidden)

		// DELETE /v1/traces (populated dry_run & empty dry_run + errors).
		assertJSONContract(t, "populated", http.MethodDelete, "/v1/traces", populated.queryBaseURL, "/v1/traces?project=1&environment=prod&dry_run=true", populated.adminToken, nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/traces", emptyBaseURL, "/v1/traces?project=1&environment=prod&dry_run=true", emptyAdminToken, nil, http.StatusOK)
		assertJSONContract(t, "error-400", http.MethodDelete, "/v1/traces", populated.queryBaseURL, "/v1/traces?project=1", populated.adminToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/traces", populated.queryBaseURL, "/v1/traces?project=1&environment=prod", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/traces", populated.queryBaseURL, "/v1/traces?project=1&environment=prod", populated.queryToken, nil, http.StatusForbidden)

		// DELETE /v1/issues/{group_id} (populated dry_run & empty/404 + errors).
		assertJSONContract(t, "populated", http.MethodDelete, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+populated.groupID+"?dry_run=true", populated.adminToken, nil, http.StatusOK)
		assertJSONContract(t, "empty", http.MethodDelete, "/v1/issues/{group_id}", emptyBaseURL, "/v1/issues/missing-group", emptyAdminToken, nil, http.StatusNotFound)
		assertJSONContract(t, "error-401", http.MethodDelete, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+populated.groupID, "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodDelete, "/v1/issues/{group_id}", populated.queryBaseURL, "/v1/issues/"+populated.groupID, populated.queryToken, nil, http.StatusForbidden)
	})

	t.Run("GET /v1/quarantine", func(t *testing.T) {
		populatedBody := assertJSONContract(t, "populated", http.MethodGet, "/v1/quarantine", populated.queryBaseURL, "/v1/quarantine?project=game-client&limit=10", populated.queryToken, nil, http.StatusOK)
		var populatedResp quarantineListResponse
		require.NoError(t, json.Unmarshal(populatedBody, &populatedResp))
		require.Len(t, populatedResp.Samples, 1)
		assert.Equal(t, "2", populatedResp.Samples[0].ProjectID)
		assert.Positive(t, populatedResp.UsedBytesByProject["2"])

		emptyBody := assertJSONContract(t, "empty", http.MethodGet, "/v1/quarantine", emptyBaseURL, "/v1/quarantine", emptyToken, nil, http.StatusOK)
		var emptyResp quarantineListResponse
		require.NoError(t, json.Unmarshal(emptyBody, &emptyResp))
		assert.Empty(t, emptyResp.Samples)
		assert.Empty(t, emptyResp.UsedBytesByProject)

		assertJSONContract(t, "error-400", http.MethodGet, "/v1/quarantine", populated.queryBaseURL, "/v1/quarantine?limit=0", populated.queryToken, nil, http.StatusBadRequest)
		assertJSONContract(t, "error-401", http.MethodGet, "/v1/quarantine", populated.queryBaseURL, "/v1/quarantine", "", nil, http.StatusUnauthorized)
		assertJSONContract(t, "error-403", http.MethodGet, "/v1/quarantine", populated.queryBaseURL, "/v1/quarantine", populated.pushOnlyDeviceToken, nil, http.StatusForbidden)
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

	validator := loadOpenAPIContract(t, filepath.Join("..", "..", "..", "api", "openapi.yaml"))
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

	t.Run("additive extra property on response is accepted for forward compatibility", func(t *testing.T) {
		headers, payload := captureJSONMap(t, "/v1/metrics/query?name=game.tick.duration_ms&step=1m0s")
		series := payload["series"].([]any)
		firstSeries := series[0].(map[string]any)
		firstSeries["future_field"] = "v2"
		firstSeries["nested_future"] = map[string]any{"enabled": true}

		extended, err := json.Marshal(payload)
		require.NoError(t, err)

		require.NoError(t, validator.validateJSONResponse(http.MethodGet, "/v1/metrics/query", http.StatusOK, headers, extended))
	})

	t.Run("undocumented extra property on request body fails additionalProperties check with JSON path", func(t *testing.T) {
		validationErr := validator.validateJSONRequestBody(
			http.MethodPatch,
			"/v1/issues/{group_id}",
			[]byte(`{"status":"resolved","undocumented_field":"unexpected"}`),
		)
		require.Error(t, validationErr)
		message := validationErr.Error()
		assert.Contains(t, message, "PATCH /v1/issues/{group_id}")
		assert.Contains(t, message, "JSON path $")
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

func TestIOSContractFixturesMatchOpenAPI(t *testing.T) {
	t.Parallel()

	validator := loadOpenAPIContract(t, filepath.Join("..", "..", "..", "api", "openapi.yaml"))
	fixturesRoot := filepath.Join("..", "..", "..", "app", "Sources", "ObserveTestKit", "Fixtures")

	type fixtureEndpoint struct {
		method       string
		pathTemplate string
		statusCode   int
	}
	endpointByFilename := map[string]fixtureEndpoint{
		"alerts.json":                       {method: http.MethodGet, pathTemplate: "/v1/alerts", statusCode: http.StatusOK},
		"devices.json":                      {method: http.MethodGet, pathTemplate: "/v1/devices", statusCode: http.StatusOK},
		"enrollment_claim.json":             {method: http.MethodPost, pathTemplate: "/v1/enroll/claim", statusCode: http.StatusOK},
		"event.json":                        {method: http.MethodGet, pathTemplate: "/v1/events/{event_id}", statusCode: http.StatusOK},
		"event_simple.json":                 {method: http.MethodGet, pathTemplate: "/v1/events/{event_id}", statusCode: http.StatusOK},
		"feedback.json":                     {method: http.MethodGet, pathTemplate: "/v1/feedback", statusCode: http.StatusOK},
		"healthz.json":                      {method: http.MethodGet, pathTemplate: "/v1/healthz", statusCode: http.StatusOK},
		"issue_detail.json":                 {method: http.MethodGet, pathTemplate: "/v1/issues/{group_id}", statusCode: http.StatusOK},
		"issue_patch.json":                  {method: http.MethodPatch, pathTemplate: "/v1/issues/{group_id}", statusCode: http.StatusOK},
		"issues.json":                       {method: http.MethodGet, pathTemplate: "/v1/issues", statusCode: http.StatusOK},
		"logs.json":                         {method: http.MethodGet, pathTemplate: "/v1/logs", statusCode: http.StatusOK},
		"logs_midnight.json":                {method: http.MethodGet, pathTemplate: "/v1/logs", statusCode: http.StatusOK},
		"logs_midnight_page_1.json":         {method: http.MethodGet, pathTemplate: "/v1/logs", statusCode: http.StatusOK},
		"logs_midnight_page_2.json":         {method: http.MethodGet, pathTemplate: "/v1/logs", statusCode: http.StatusOK},
		"logs_paged.json":                   {method: http.MethodGet, pathTemplate: "/v1/logs", statusCode: http.StatusOK},
		"log_facets.json":                   {method: http.MethodGet, pathTemplate: "/v1/logs/facets", statusCode: http.StatusOK},
		"metric_names.json":                 {method: http.MethodGet, pathTemplate: "/v1/metrics/names", statusCode: http.StatusOK},
		"metrics_batch.json":                {method: http.MethodPost, pathTemplate: "/v1/metrics/batch", statusCode: http.StatusOK},
		"metrics_batch_grouped.json":        {method: http.MethodPost, pathTemplate: "/v1/metrics/batch", statusCode: http.StatusOK},
		"metrics_distribution.json":         {method: http.MethodGet, pathTemplate: "/v1/metrics/distribution", statusCode: http.StatusOK},
		"metrics_distribution_grouped.json": {method: http.MethodGet, pathTemplate: "/v1/metrics/distribution", statusCode: http.StatusOK},
		"metrics_distribution_slices.json":  {method: http.MethodGet, pathTemplate: "/v1/metrics/distribution", statusCode: http.StatusOK},
		"metrics_query.json":                {method: http.MethodGet, pathTemplate: "/v1/metrics/query", statusCode: http.StatusOK},
		"metrics_query_grouped.json":        {method: http.MethodGet, pathTemplate: "/v1/metrics/query", statusCode: http.StatusOK},
		"projects.json":                     {method: http.MethodGet, pathTemplate: "/v1/projects", statusCode: http.StatusOK},
		"readyz.json":                       {method: http.MethodGet, pathTemplate: "/v1/readyz", statusCode: http.StatusOK},
		"service_graph.json":                {method: http.MethodGet, pathTemplate: "/v1/traces/service-graph", statusCode: http.StatusOK},
		"sessions.json":                     {method: http.MethodGet, pathTemplate: "/v1/sessions", statusCode: http.StatusOK},
		"stats.json":                        {method: http.MethodGet, pathTemplate: "/v1/stats", statusCode: http.StatusOK},
		"trace.json":                        {method: http.MethodGet, pathTemplate: "/v1/traces/{trace_id}", statusCode: http.StatusOK},
		"trace_facets.json":                 {method: http.MethodGet, pathTemplate: "/v1/traces/facets", statusCode: http.StatusOK},
		"traces.json":                       {method: http.MethodGet, pathTemplate: "/v1/traces", statusCode: http.StatusOK},
		"transactions.json":                 {method: http.MethodGet, pathTemplate: "/v1/transactions", statusCode: http.StatusOK},
	}

	var validatedCount int
	err := filepath.WalkDir(fixturesRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			// Fixtures/legacy holds superseded wire forms kept so the iOS client's
			// backward-compatibility paths stay covered. They deliberately do not match the
			// current contract, so validating them here would always fail.
			if entry.Name() == "legacy" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(entry.Name()) != ".json" {
			return nil
		}

		relativePath, relErr := filepath.Rel(fixturesRoot, path)
		require.NoError(t, relErr)

		endpoint, known := endpointByFilename[entry.Name()]
		require.True(t, known, "unmapped iOS contract fixture %s; register its OpenAPI endpoint in TestIOSContractFixturesMatchOpenAPI", relativePath)

		body, readErr := os.ReadFile(path)
		require.NoError(t, readErr, "read fixture %s", relativePath)

		validationErr := validator.validateJSONResponse(endpoint.method, endpoint.pathTemplate, endpoint.statusCode, nil, body)
		assert.NoError(t, validationErr, "iOS contract fixture %s does not match api/openapi.yaml; run `task app:fixtures` to regenerate", relativePath)
		validatedCount++
		return nil
	})
	require.NoError(t, err)
	assert.Positive(t, validatedCount, "expected committed iOS contract fixtures under %s", fixturesRoot)
}
