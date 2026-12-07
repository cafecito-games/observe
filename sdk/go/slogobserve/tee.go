// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package slogobserve

import (
	"context"
	"errors"
	"log/slog"
)

// NewTeeHandler returns a slog.Handler that fans out records to every non-nil
// handler in handlers. Nil entries are ignored; an empty or all-nil list
// produces a disabled no-op handler.
//
// Enabled reports true when at least one child handler is enabled for the
// level. Handle delivers record.Clone() to every child handler that is enabled
// for record.Level; an error from one child does not stop delivery to its
// siblings, and all non-nil errors are combined with errors.Join. WithAttrs
// and WithGroup derive new tee handlers without mutating the parent.
func NewTeeHandler(handlers ...slog.Handler) slog.Handler {
	active := make([]slog.Handler, 0, len(handlers))
	for _, handler := range handlers {
		if handler == nil {
			continue
		}
		if nested, ok := handler.(*teeHandler); ok {
			active = append(active, nested.handlers...)
			continue
		}
		active = append(active, handler)
	}
	return &teeHandler{handlers: active}
}

type teeHandler struct {
	handlers []slog.Handler
}

func (t *teeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range t.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (t *teeHandler) Handle(ctx context.Context, record slog.Record) error {
	var errs []error
	for _, handler := range t.handlers {
		if !handler.Enabled(ctx, record.Level) {
			continue
		}
		if err := handler.Handle(ctx, record.Clone()); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (t *teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 || len(t.handlers) == 0 {
		return t
	}
	derived := make([]slog.Handler, len(t.handlers))
	for index, handler := range t.handlers {
		derived[index] = handler.WithAttrs(attrs)
	}
	return &teeHandler{handlers: derived}
}

func (t *teeHandler) WithGroup(name string) slog.Handler {
	if name == "" || len(t.handlers) == 0 {
		return t
	}
	derived := make([]slog.Handler, len(t.handlers))
	for index, handler := range t.handlers {
		derived[index] = handler.WithGroup(name)
	}
	return &teeHandler{handlers: derived}
}
