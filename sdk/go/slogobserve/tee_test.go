// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package slogobserve_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/slogobserve"
)

type stubHandler struct {
	level     slog.Level
	err       error
	mutateRec bool

	mu      sync.Mutex
	records []slog.Record
	groups  []string
	attrs   []slog.Attr
}

func (s *stubHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= s.level
}

func (s *stubHandler) Handle(_ context.Context, record slog.Record) error {
	if s.mutateRec {
		record.AddAttrs(slog.String("mutated", "yes"))
	}
	s.mu.Lock()
	s.records = append(s.records, record)
	s.mu.Unlock()
	return s.err
}

func (s *stubHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	copied := &stubHandler{
		level:     s.level,
		err:       s.err,
		mutateRec: s.mutateRec,
		groups:    append([]string(nil), s.groups...),
		attrs:     append(append([]slog.Attr(nil), s.attrs...), attrs...),
	}
	return copied
}

func (s *stubHandler) WithGroup(name string) slog.Handler {
	copied := &stubHandler{
		level:     s.level,
		err:       s.err,
		mutateRec: s.mutateRec,
		groups:    append(append([]string(nil), s.groups...), name),
		attrs:     append([]slog.Attr(nil), s.attrs...),
	}
	return copied
}

func TestNewTeeHandlerEmptyAndNilHandlers(t *testing.T) {
	t.Parallel()

	for _, handler := range []slog.Handler{
		slogobserve.NewTeeHandler(),
		slogobserve.NewTeeHandler(nil, nil),
	} {
		assert.False(t, handler.Enabled(context.Background(), slog.LevelError))
		assert.NoError(t, handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelError, "msg", 0)))
		derived := handler.WithAttrs([]slog.Attr{slog.String("k", "v")}).WithGroup("g")
		assert.False(t, derived.Enabled(context.Background(), slog.LevelError))
		assert.NoError(t, derived.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelError, "msg", 0)))
	}
}

func TestNewTeeHandlerSingleHandler(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	text := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})
	tee := slogobserve.NewTeeHandler(nil, text, nil)

	assert.False(t, tee.Enabled(context.Background(), slog.LevelDebug))
	assert.True(t, tee.Enabled(context.Background(), slog.LevelInfo))

	logger := slog.New(tee).WithGroup("app").With("env", "test")
	logger.Info("hello", "count", 3)

	output := buf.String()
	assert.Contains(t, output, "msg=hello")
	assert.Contains(t, output, "app.env=test")
	assert.Contains(t, output, "app.count=3")
}

func TestNewTeeHandlerFansOutRespectsLevelsAndClonesRecords(t *testing.T) {
	t.Parallel()

	first := &stubHandler{level: slog.LevelDebug, mutateRec: true}
	second := &stubHandler{level: slog.LevelWarn}

	slice := []slog.Handler{first, second}
	tee := slogobserve.NewTeeHandler(slice...)
	// Mutating the caller's slice must not affect the tee handler.
	slice[0] = nil

	assert.True(t, tee.Enabled(context.Background(), slog.LevelDebug))
	assert.False(t, tee.Enabled(context.Background(), slog.LevelDebug-1))

	// Info record goes only to first (second requires Warn).
	require.NoError(t, tee.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "info-msg", 0)))
	assert.Len(t, first.records, 1)
	assert.Empty(t, second.records)

	// Warn record goes to both; first mutates its clone without affecting second.
	record := slog.NewRecord(time.Now(), slog.LevelWarn, "warn-msg", 0)
	record.AddAttrs(slog.String("origin", "caller"))
	require.NoError(t, tee.Handle(context.Background(), record))
	require.Len(t, first.records, 2)
	require.Len(t, second.records, 1)

	var secondKeys []string
	second.records[0].Attrs(func(attr slog.Attr) bool {
		secondKeys = append(secondKeys, attr.Key)
		return true
	})
	assert.Equal(t, []string{"origin"}, secondKeys, "sibling must receive an unmutated record clone")
}

func TestNewTeeHandlerContinuesOnErrorAndJoinsErrors(t *testing.T) {
	t.Parallel()

	errFirst := errors.New("first failed")
	errThird := errors.New("third failed")

	first := &stubHandler{level: slog.LevelInfo, err: errFirst}
	second := &stubHandler{level: slog.LevelInfo}
	third := &stubHandler{level: slog.LevelInfo, err: errThird}

	tee := slogobserve.NewTeeHandler(first, second, third)
	err := tee.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "boom", 0))

	require.Error(t, err)
	assert.ErrorIs(t, err, errFirst)
	assert.ErrorIs(t, err, errThird)
	assert.Len(t, first.records, 1)
	assert.Len(t, second.records, 1, "sibling after failing handler must still receive the record")
	assert.Len(t, third.records, 1)
}

func TestNewTeeHandlerWithAttrsWithGroupAndNestedTee(t *testing.T) {
	t.Parallel()

	var localBuf bytes.Buffer
	local := slog.NewTextHandler(&localBuf, &slog.HandlerOptions{Level: slog.LevelDebug})

	fake := newIngest(t)
	client := newClient(t, fake)
	remote := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug})

	inner := slogobserve.NewTeeHandler(local)
	outer := slogobserve.NewTeeHandler(inner, remote)

	base := slog.New(outer)
	branchA := base.WithGroup("a").With("k", "1")
	branchB := base.WithGroup("b").With("k", "2")

	branchA.Info("from-a", "extra", "alpha")
	branchB.Info("from-b", "extra", "beta")
	flush(t, client)

	localOut := localBuf.String()
	assert.Contains(t, localOut, "a.k=1")
	assert.Contains(t, localOut, "a.extra=alpha")
	assert.Contains(t, localOut, "b.k=2")
	assert.Contains(t, localOut, "b.extra=beta")

	entries := fake.logEntries()
	require.Len(t, entries, 2)
	byBody := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		body, _ := entry["body"].(string)
		byBody[body] = entry
	}
	assert.Equal(t, "1", attributeValue(t, byBody["from-a"], "a.k"))
	assert.Equal(t, "alpha", attributeValue(t, byBody["from-a"], "a.extra"))
	assert.Equal(t, "2", attributeValue(t, byBody["from-b"], "b.k"))
	assert.Equal(t, "beta", attributeValue(t, byBody["from-b"], "b.extra"))
}

func TestNewTeeHandlerWithObserveOnErrorDoesNotDisruptLocalLogging(t *testing.T) {
	t.Parallel()

	var localBuf bytes.Buffer
	local := slog.NewTextHandler(&localBuf, &slog.HandlerOptions{Level: slog.LevelInfo})

	fake := newIngest(t)
	client := newClient(t, fake)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Shutdown(ctx))

	var observeErr error
	remote := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level: slog.LevelInfo,
		OnError: func(err error) {
			observeErr = err
		},
	})

	tee := slogobserve.NewTeeHandler(local, remote)
	err := tee.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "still-local", 0))
	require.NoError(t, err)
	assert.ErrorIs(t, observeErr, observe.ErrClosed)
	assert.Contains(t, localBuf.String(), "msg=still-local")
}
