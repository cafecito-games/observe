// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

// traceparentHeader is the W3C Trace Context header the SDK reads and writes.
const traceparentHeader = "traceparent"

// SpanStatus is the outcome recorded on a finished span.
type SpanStatus string

// The span statuses Observe stores.
const (
	SpanStatusOK               SpanStatus = "ok"
	SpanStatusCanceled         SpanStatus = "cancelled"
	SpanStatusInvalidArgument  SpanStatus = "invalid_argument"
	SpanStatusDeadlineExceeded SpanStatus = "deadline_exceeded"
	SpanStatusInternalError    SpanStatus = "internal_error"
)

func validSpanStatus(status SpanStatus) bool {
	switch status {
	case SpanStatusOK, SpanStatusCanceled, SpanStatusInvalidArgument,
		SpanStatusDeadlineExceeded, SpanStatusInternalError:
		return true
	default:
		return false
	}
}

// SpanOptions describes a span to start.
type SpanOptions struct {
	// Name is the span's human-readable description, and the transaction name
	// when the span is a root. It must be non-empty after trimming.
	Name string
	// Operation is the span's operation category, such as "http.server" or
	// "db.query".
	Operation string
	// StartTime is when the operation began. The zero value means the SDK's
	// UTC clock at the time of the call.
	StartTime time.Time
	// Attributes are the span's structured details.
	Attributes Attributes
}

// Span is one manually instrumented unit of work.
//
// A root span owns the trace: ending it serializes a transaction containing
// every child span that finished beneath it and enqueues that transaction. A
// child span is recorded on its root when it ends. A Span is safe for
// concurrent use.
type Span struct {
	client *Client

	traceID      string
	spanID       string
	parentSpanID string
	name         string
	operation    string
	start        time.Time
	attributes   map[string]any

	// root is the span that owns the transaction. A root span points at
	// itself.
	root *Span

	mu           sync.Mutex
	ended        bool
	endStatus    SpanStatus
	end          time.Time
	openChildren int
	children     []wire.Span
}

// spanContextKey is the private key under which an active span is carried.
type spanContextKey struct{}

// remoteParentKey is the private key under which an extracted remote parent is
// carried.
type remoteParentKey struct{}

// remoteParent is a validated inbound W3C trace context.
type remoteParent struct {
	traceID string
	spanID  string
}

// SpanFromContext returns the active SDK span carried by ctx, if any.
func SpanFromContext(ctx context.Context) (*Span, bool) {
	if ctx == nil {
		return nil, false
	}
	span, ok := ctx.Value(spanContextKey{}).(*Span)
	return span, ok && span != nil
}

// spanIDsFromContext resolves the trace and span IDs that telemetry produced
// under ctx should inherit. A local span wins over an extracted remote parent.
func spanIDsFromContext(ctx context.Context) (traceID, spanID string) {
	if span, ok := SpanFromContext(ctx); ok {
		return span.traceID, span.spanID
	}
	if parent, ok := remoteParentFromContext(ctx); ok {
		return parent.traceID, parent.spanID
	}
	return "", ""
}

func remoteParentFromContext(ctx context.Context) (remoteParent, bool) {
	if ctx == nil {
		return remoteParent{}, false
	}
	parent, ok := ctx.Value(remoteParentKey{}).(remoteParent)
	return parent, ok
}

// StartSpan begins a span and returns a context carrying it.
//
// When ctx already holds an SDK span the new span becomes its child in the
// same trace. Otherwise, when ctx holds a remote parent extracted with
// ExtractHTTP, the new span becomes the local root of that trace. With
// neither, the new span starts a fresh trace. Identifiers come from
// crypto/rand and a failure of that source is returned rather than worked
// around.
//
// Every returned span must be ended; ending a root enqueues its transaction.
func (c *Client) StartSpan(ctx context.Context, options SpanOptions) (context.Context, *Span, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.isNoop() {
		return ctx, nil, nil
	}

	name := strings.TrimSpace(options.Name)
	if name == "" {
		return ctx, nil, invalidTelemetry("span name must not be empty")
	}
	attributes, err := normalizeAttributes(options.Attributes, "span "+name)
	if err != nil {
		return ctx, nil, err
	}

	spanID, err := c.randomHex(8)
	if err != nil {
		return ctx, nil, err
	}

	span := &Span{
		client:     c,
		spanID:     spanID,
		name:       name,
		operation:  strings.TrimSpace(options.Operation),
		start:      c.timestampOrNow(options.StartTime),
		attributes: attributes,
	}

	switch parentSpan, hasParent := SpanFromContext(ctx); {
	case hasParent:
		span.traceID = parentSpan.traceID
		span.parentSpanID = parentSpan.spanID
		span.root = parentSpan.root
	default:
		if remote, hasRemote := remoteParentFromContext(ctx); hasRemote {
			span.traceID = remote.traceID
			span.parentSpanID = remote.spanID
		} else {
			traceID, traceErr := c.randomHex(16)
			if traceErr != nil {
				return ctx, nil, traceErr
			}
			span.traceID = traceID
		}
		span.root = span
	}

	if span.root != span {
		if err := span.root.addChild(); err != nil {
			return ctx, nil, err
		}
	}

	return context.WithValue(ctx, spanContextKey{}, span), span, nil
}

// TraceID returns the 32-character lowercase hexadecimal trace identifier the
// span belongs to, or an empty string for a nil span.
func (s *Span) TraceID() string {
	if s == nil {
		return ""
	}
	return s.traceID
}

// SpanID returns the span's 16-character lowercase hexadecimal identifier, or
// an empty string for a nil span.
func (s *Span) SpanID() string {
	if s == nil {
		return ""
	}
	return s.spanID
}

// SetName updates the span's human-readable name while the span is open.
//
// It returns an ErrInvalidTelemetry-wrapping error when name is empty or
// whitespace-only, and ErrSpanEnded once the span has finished. Calling
// SetName on a nil Span is a no-op and returns nil.
func (s *Span) SetName(name string) error {
	if s == nil {
		return nil
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return invalidTelemetry("span name must not be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return ErrSpanEnded
	}
	s.name = trimmed
	return nil
}

// currentName returns the span's current name under its mutex.
func (s *Span) currentName() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.name
}

// SetAttribute validates and attaches one attribute to the span. It returns
// an ErrInvalidTelemetry-wrapping error for an unsupported value and
// ErrSpanEnded once the span has finished. A nil span is a no-op.
func (s *Span) SetAttribute(key string, value any) error {
	if s == nil {
		return nil
	}
	if strings.TrimSpace(key) == "" {
		return invalidTelemetry("span %q: attribute key must not be empty or whitespace", s.currentName())
	}
	scalar, err := normalizeAttributeValue(value)
	if err != nil {
		return invalidTelemetry("span %q: attribute %q: %s", s.currentName(), key, err.Error())
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return ErrSpanEnded
	}
	if s.attributes == nil {
		s.attributes = make(map[string]any, 1)
	}
	s.attributes[key] = scalar
	return nil
}

// addChild registers an open child on a root span.
func (s *Span) addChild() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return ErrSpanEnded
	}
	s.openChildren++
	return nil
}

// End finishes the span with status.
//
// Ending a child records it on its root. Ending a root serializes one
// transaction containing every finished child and enqueues it, so End can
// return ErrQueueFull or ErrClosed. Ending a root while a child is still open
// returns ErrOpenSpans and leaves the root open.
//
// End is idempotent for the same status; a second call with a different status
// returns ErrSpanEnded. The end time is captured once. A nil span is a no-op.
func (s *Span) End(status SpanStatus) error {
	if s == nil {
		return nil
	}
	if !validSpanStatus(status) {
		return invalidTelemetry("span %q: unknown status %q", s.currentName(), string(status))
	}

	s.mu.Lock()
	if s.ended {
		previous := s.endStatus
		s.mu.Unlock()
		if previous == status {
			return nil
		}
		return ErrSpanEnded
	}
	if s.root == s && s.openChildren > 0 {
		open := s.openChildren
		name := s.name
		s.mu.Unlock()
		return invalidOpenSpans(name, open)
	}

	s.ended = true
	s.endStatus = status
	s.end = s.client.now()
	finished := wire.Span{
		SpanID:       s.spanID,
		ParentSpanID: s.parentSpanID,
		Name:         s.name,
		Operation:    s.operation,
		Status:       string(status),
		Start:        s.start,
		End:          s.end,
		Attributes:   copyAnyMap(s.attributes),
	}
	endTime := s.end
	s.mu.Unlock()

	if s.root != s {
		s.root.recordChild(finished)
		return nil
	}
	return s.enqueueTransaction(status, endTime)
}

// recordChild stores a finished child on its root and clears its open count.
func (s *Span) recordChild(child wire.Span) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.children = append(s.children, child)
	if s.openChildren > 0 {
		s.openChildren--
	}
}

// enqueueTransaction serializes the root span and its finished children into
// one transaction record.
func (s *Span) enqueueTransaction(status SpanStatus, endTime time.Time) error {
	eventID, err := s.client.randomHex(16)
	if err != nil {
		return err
	}

	s.mu.Lock()
	name := s.name
	children := make([]wire.Span, len(s.children))
	copy(children, s.children)
	attributes := copyAnyMap(s.attributes)
	s.mu.Unlock()

	return s.client.enqueue(wire.Record{
		Kind: wire.KindTransaction,
		Transaction: &wire.Transaction{
			EventID:      eventID,
			Name:         name,
			Operation:    s.operation,
			Status:       string(status),
			TraceID:      s.traceID,
			SpanID:       s.spanID,
			ParentSpanID: s.parentSpanID,
			Start:        s.start,
			End:          endTime,
			Attributes:   attributes,
			Spans:        children,
		},
	})
}

func copyAnyMap(source map[string]any) map[string]any {
	if len(source) == 0 {
		return nil
	}
	copied := make(map[string]any, len(source))
	maps.Copy(copied, source)
	return copied
}

// invalidOpenSpans builds an ErrOpenSpans-wrapping error naming the root.
func invalidOpenSpans(name string, open int) error {
	return &openSpansError{name: name, open: open}
}

type openSpansError struct {
	name string
	open int
}

func (e *openSpansError) Error() string {
	return ErrOpenSpans.Error() + ": " + e.name + " has open child spans"
}

func (e *openSpansError) Unwrap() error { return ErrOpenSpans }

// InjectHTTP writes the active span's W3C traceparent header into header,
// replacing any value already present.
//
// It returns ErrNoSpan when ctx carries no active span, leaving header
// unchanged. Only version 00 is written; baggage, sampling decisions, and
// tracestate are out of scope for v0.1.
func InjectHTTP(ctx context.Context, header http.Header) error {
	if header == nil {
		return invalidTelemetry("InjectHTTP requires a non-nil header")
	}
	traceID, spanID := spanIDsFromContext(ctx)
	if traceID == "" || spanID == "" {
		return ErrNoSpan
	}
	header.Set(traceparentHeader, "00-"+traceID+"-"+spanID+"-01")
	return nil
}

// ExtractHTTP reads a W3C traceparent header and returns a context carrying
// the remote parent, so that telemetry and spans created under it join the
// caller's trace.
//
// Only version 00 is accepted. A missing header returns ctx unchanged with a
// nil error. Malformed input, uppercase hexadecimal, all-zero identifiers, and
// multiple conflicting header values return ErrInvalidTraceparent and the
// original context.
func ExtractHTTP(ctx context.Context, header http.Header) (context.Context, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if header == nil {
		return ctx, nil
	}

	values := header.Values(traceparentHeader)
	if len(values) == 0 {
		return ctx, nil
	}
	if len(values) > 1 {
		return ctx, ErrInvalidTraceparent
	}

	parent, err := parseTraceparent(values[0])
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, remoteParentKey{}, parent), nil
}

// parseTraceparent validates a version-00 traceparent value.
func parseTraceparent(raw string) (remoteParent, error) {
	// A folded multi-value header arrives as one comma-separated string and is
	// as ambiguous as repeated header lines.
	if strings.Contains(raw, ",") {
		return remoteParent{}, ErrInvalidTraceparent
	}

	fields := strings.Split(strings.TrimSpace(raw), "-")
	if len(fields) != 4 {
		return remoteParent{}, ErrInvalidTraceparent
	}
	if fields[0] != "00" {
		return remoteParent{}, ErrInvalidTraceparent
	}
	if !isLowercaseHex(fields[1], 32) || isAllZero(fields[1]) {
		return remoteParent{}, ErrInvalidTraceparent
	}
	if !isLowercaseHex(fields[2], 16) || isAllZero(fields[2]) {
		return remoteParent{}, ErrInvalidTraceparent
	}
	if !isLowercaseHex(fields[3], 2) {
		return remoteParent{}, ErrInvalidTraceparent
	}
	return remoteParent{traceID: fields[1], spanID: fields[2]}, nil
}

func isLowercaseHex(value string, width int) bool {
	if len(value) != width {
		return false
	}
	for index := range len(value) {
		character := value[index]
		isDigit := character >= '0' && character <= '9'
		isLower := character >= 'a' && character <= 'f'
		if !isDigit && !isLower {
			return false
		}
	}
	return true
}

func isAllZero(value string) bool {
	return strings.Count(value, "0") == len(value)
}
