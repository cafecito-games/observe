// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package observetest provides an in-process fake Observe ingest server for
// consumer unit tests.
//
//	server := observetest.NewServer(t)
//	client := server.Client(t)
//	_ = client.RecordMetric(ctx, observe.Metric{
//		Name:  "orders.created",
//		Type:  observe.MetricCounter,
//		Value: 1,
//	})
//	_ = client.Flush(ctx)
//	metrics := server.Metrics()
//
// Every inspection method returns a defensive copy, so tests may record and
// inspect telemetry concurrently under the race detector.
package observetest

import (
	"compress/gzip"
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

const (
	defaultProjectID       = "1"
	defaultProjectKey      = "test-key"
	defaultFlushInterval   = 10 * time.Millisecond
	defaultRequestTimeout  = 5 * time.Second
	defaultShutdownTimeout = 5 * time.Second
)

// Server is an in-process fake Observe ingest server backed by httptest.Server.
// A Server is safe for concurrent use.
type Server struct {
	server    *httptest.Server
	closeOnce sync.Once

	mu           sync.RWMutex
	metrics      []RecordedMetric
	logs         []RecordedLog
	errors       []RecordedError
	transactions []RecordedTransaction
}

// RecordedMetric is one metric sample received by a Server.
type RecordedMetric struct {
	ProjectID  string
	Name       string
	Type       observe.MetricType
	Value      float64
	Unit       string
	Timestamp  time.Time
	TraceID    string
	SpanID     string
	Attributes observe.Attributes
}

// RecordedLog is one structured log record received by a Server.
type RecordedLog struct {
	ProjectID  string
	Timestamp  time.Time
	Level      observe.LogLevel
	Message    string
	TraceID    string
	SpanID     string
	Attributes observe.Attributes
}

// RecordedFrame is one stack frame captured on a RecordedError.
type RecordedFrame struct {
	Module   string
	Function string
	File     string
	Line     int
	InApp    bool
}

// RecordedError is one captured error event received by a Server.
type RecordedError struct {
	ProjectID string
	EventID   observe.EventID
	Timestamp time.Time
	Level     observe.LogLevel
	Type      string
	Value     string
	Frames    []RecordedFrame
	Tags      map[string]string
	UserID    string
	TraceID   string
	SpanID    string
}

// RecordedSpan is one child span carried inside a RecordedTransaction.
type RecordedSpan struct {
	SpanID       string
	ParentSpanID string
	Name         string
	Operation    string
	Status       observe.SpanStatus
	StartTime    time.Time
	EndTime      time.Time
	Attributes   observe.Attributes
}

// RecordedTransaction is one completed root span transaction received by a Server.
type RecordedTransaction struct {
	ProjectID    string
	EventID      observe.EventID
	Name         string
	Operation    string
	Status       observe.SpanStatus
	TraceID      string
	SpanID       string
	ParentSpanID string
	StartTime    time.Time
	EndTime      time.Time
	Tags         map[string]string
	Attributes   observe.Attributes
	Spans        []RecordedSpan
}

// NewServer starts an in-process fake ingest server and registers tb.Cleanup to
// close it when tb is non-nil.
func NewServer(tb testing.TB) *Server {
	if tb != nil {
		tb.Helper()
	}
	recorder := NewRecorder()
	if tb != nil {
		tb.Cleanup(recorder.Close)
	}
	return recorder
}

// NewRecorder starts an in-process fake ingest server for callers without a
// testing.TB. The caller must call Close when finished.
func NewRecorder() *Server {
	recorder := &Server{}
	recorder.server = httptest.NewServer(http.HandlerFunc(recorder.handleIngest))
	return recorder
}

// URL returns the base URL of the fake ingest server.
func (s *Server) URL() string {
	return s.server.URL
}

// Close shuts down the underlying httptest.Server. Calling Close more than once
// is safe.
func (s *Server) Close() {
	s.closeOnce.Do(s.server.Close)
}

// Config returns an observe.Config targeting the fake ingest server with fast
// test-friendly flush and timeout defaults. Empty projectID or projectKey values
// are replaced with non-empty test defaults.
func (s *Server) Config(projectID, projectKey string) observe.Config {
	if strings.TrimSpace(projectID) == "" {
		projectID = defaultProjectID
	}
	if strings.TrimSpace(projectKey) == "" {
		projectKey = defaultProjectKey
	}
	return observe.Config{
		Endpoint:       s.URL(),
		ProjectID:      projectID,
		ProjectKey:     projectKey,
		HTTPClient:     s.server.Client(),
		FlushInterval:  defaultFlushInterval,
		RequestTimeout: defaultRequestTimeout,
		MaxAttempts:    1,
	}
}

// Client creates an observe.Client configured to deliver to the fake ingest
// server. When tb is non-nil, construction errors fail the test via tb.Fatalf
// and tb.Cleanup shuts the client down cleanly.
func (s *Server) Client(tb testing.TB) *observe.Client {
	if tb != nil {
		tb.Helper()
	}
	client, err := observe.New(s.Config("", ""))
	if err != nil {
		if tb != nil {
			tb.Fatalf("observetest: create client: %v", err)
		}
		panic("observetest: create client: " + err.Error())
	}
	if tb != nil {
		tb.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
			defer cancel()
			_ = client.Shutdown(ctx)
		})
	}
	return client
}

// Reset clears all recorded telemetry.
func (s *Server) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.metrics = nil
	s.logs = nil
	s.errors = nil
	s.transactions = nil
}

// Metrics returns a defensive copy of all metric samples received so far.
func (s *Server) Metrics() []RecordedMetric {
	s.mu.RLock()
	defer s.mu.RUnlock()

	copied := make([]RecordedMetric, len(s.metrics))
	for index, metric := range s.metrics {
		metric.Attributes = cloneAttributes(metric.Attributes)
		copied[index] = metric
	}
	return copied
}

// Logs returns a defensive copy of all log records received so far.
func (s *Server) Logs() []RecordedLog {
	s.mu.RLock()
	defer s.mu.RUnlock()

	copied := make([]RecordedLog, len(s.logs))
	for index, record := range s.logs {
		record.Attributes = cloneAttributes(record.Attributes)
		copied[index] = record
	}
	return copied
}

// Errors returns a defensive copy of all captured errors received so far.
func (s *Server) Errors() []RecordedError {
	s.mu.RLock()
	defer s.mu.RUnlock()

	copied := make([]RecordedError, len(s.errors))
	for index, event := range s.errors {
		event.Tags = cloneStringMap(event.Tags)
		event.Frames = cloneFrames(event.Frames)
		copied[index] = event
	}
	return copied
}

// Transactions returns a defensive copy of all transactions received so far.
func (s *Server) Transactions() []RecordedTransaction {
	s.mu.RLock()
	defer s.mu.RUnlock()

	copied := make([]RecordedTransaction, len(s.transactions))
	for index, transaction := range s.transactions {
		transaction.Tags = cloneStringMap(transaction.Tags)
		transaction.Attributes = cloneAttributes(transaction.Attributes)
		transaction.Spans = cloneSpans(transaction.Spans)
		copied[index] = transaction
	}
	return copied
}

func (s *Server) handleIngest(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	projectID, ok := wire.ParseEnvelopePath(request.URL.EscapedPath())
	if !ok {
		http.Error(writer, "invalid ingest path", http.StatusNotFound)
		return
	}

	if _, validAuth := wire.ParseAuthKey(request.Header.Get(wire.AuthHeaderName)); !validAuth {
		http.Error(writer, "missing or invalid authentication header", http.StatusUnauthorized)
		return
	}

	body, statusCode, err := readRequestBody(request)
	if err != nil {
		http.Error(writer, err.Error(), statusCode)
		return
	}

	decoded, err := wire.DecodeEnvelope(body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusBadRequest)
		return
	}

	s.record(projectID, decoded)

	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write([]byte("{}"))
}

func readRequestBody(request *http.Request) ([]byte, int, error) {
	var reader io.Reader = request.Body
	encoding := strings.ToLower(strings.TrimSpace(request.Header.Get("Content-Encoding")))
	switch encoding {
	case "", "identity":
	case "gzip":
		gzipReader, err := gzip.NewReader(request.Body)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		defer func() { _ = gzipReader.Close() }()
		reader = gzipReader
	default:
		return nil, http.StatusUnsupportedMediaType, http.ErrNotSupported
	}

	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return body, http.StatusOK, nil
}

func (s *Server) record(projectID string, decoded wire.DecodedEnvelope) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, metric := range decoded.Metrics {
		s.metrics = append(s.metrics, RecordedMetric{
			ProjectID:  projectID,
			Name:       metric.Name,
			Type:       observe.MetricType(metric.Type),
			Value:      metric.Value,
			Unit:       metric.Unit,
			Timestamp:  metric.Timestamp,
			TraceID:    metric.TraceID,
			SpanID:     metric.SpanID,
			Attributes: cloneAttributes(metric.Attributes),
		})
	}

	for _, record := range decoded.Logs {
		s.logs = append(s.logs, RecordedLog{
			ProjectID:  projectID,
			Timestamp:  record.Timestamp,
			Level:      observe.LogLevel(record.Level),
			Message:    record.Body,
			TraceID:    record.TraceID,
			SpanID:     record.SpanID,
			Attributes: cloneAttributes(record.Attributes),
		})
	}

	for _, event := range decoded.Events {
		frames := make([]RecordedFrame, len(event.Frames))
		for index, frame := range event.Frames {
			frames[index] = RecordedFrame{
				Module:   frame.Module,
				Function: frame.Function,
				File:     frame.File,
				Line:     frame.Line,
				InApp:    frame.InApp,
			}
		}
		s.errors = append(s.errors, RecordedError{
			ProjectID: projectID,
			EventID:   observe.EventID(event.EventID),
			Timestamp: event.Timestamp,
			Level:     observe.LogLevel(event.Level),
			Type:      event.ExceptionType,
			Value:     event.ExceptionValue,
			Frames:    frames,
			Tags:      cloneStringMap(event.Tags),
			UserID:    event.UserID,
			TraceID:   event.TraceID,
			SpanID:    event.SpanID,
		})
	}

	for _, transaction := range decoded.Transactions {
		spans := make([]RecordedSpan, len(transaction.Spans))
		for index, span := range transaction.Spans {
			spans[index] = RecordedSpan{
				SpanID:       span.SpanID,
				ParentSpanID: span.ParentSpanID,
				Name:         span.Name,
				Operation:    span.Operation,
				Status:       observe.SpanStatus(span.Status),
				StartTime:    span.Start,
				EndTime:      span.End,
				Attributes:   cloneAttributes(span.Attributes),
			}
		}
		s.transactions = append(s.transactions, RecordedTransaction{
			ProjectID:    projectID,
			EventID:      observe.EventID(transaction.EventID),
			Name:         transaction.Name,
			Operation:    transaction.Operation,
			Status:       observe.SpanStatus(transaction.Status),
			TraceID:      transaction.TraceID,
			SpanID:       transaction.SpanID,
			ParentSpanID: transaction.ParentSpanID,
			StartTime:    transaction.Start,
			EndTime:      transaction.End,
			Tags:         cloneStringMap(transaction.Tags),
			Attributes:   cloneAttributes(transaction.Attributes),
			Spans:        spans,
		})
	}
}

func cloneAttributes(source map[string]any) observe.Attributes {
	if len(source) == 0 {
		return nil
	}
	copied := make(observe.Attributes, len(source))
	maps.Copy(copied, source)
	return copied
}

func cloneStringMap(source map[string]string) map[string]string {
	if len(source) == 0 {
		return nil
	}
	copied := make(map[string]string, len(source))
	maps.Copy(copied, source)
	return copied
}

func cloneFrames(source []RecordedFrame) []RecordedFrame {
	if len(source) == 0 {
		return nil
	}
	copied := make([]RecordedFrame, len(source))
	copy(copied, source)
	return copied
}

func cloneSpans(source []RecordedSpan) []RecordedSpan {
	if len(source) == 0 {
		return nil
	}
	copied := make([]RecordedSpan, len(source))
	for index, span := range source {
		span.Attributes = cloneAttributes(span.Attributes)
		copied[index] = span
	}
	return copied
}
