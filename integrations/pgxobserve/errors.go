// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	observe "github.com/cafecito-games/observe/sdk/go"
)

// classifyError maps a driver error to an Observe span status and an optional
// validated five-character uppercase alphanumeric PostgreSQL SQLSTATE code.
// Raw error messages, details, DSNs, arguments, identifiers, and malformed
// codes are never returned.
func classifyError(ctx context.Context, err error) (observe.SpanStatus, string) {
	if err == nil {
		return observe.SpanStatusOK, ""
	}

	sqlState := extractSQLState(err)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return observe.SpanStatusDeadlineExceeded, sqlState
	case errors.Is(err, context.Canceled):
		return observe.SpanStatusCanceled, sqlState
	case sqlState == "57014" && ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		return observe.SpanStatusDeadlineExceeded, sqlState
	case sqlState == "57014" && ctx != nil && errors.Is(ctx.Err(), context.Canceled):
		return observe.SpanStatusCanceled, sqlState
	default:
		return observe.SpanStatusInternalError, sqlState
	}
}

func extractSQLState(err error) string {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr == nil {
		return ""
	}
	if !isValidSQLState(pgErr.Code) {
		return ""
	}
	return pgErr.Code
}

func isValidSQLState(code string) bool {
	if len(code) != 5 {
		return false
	}
	for index := range len(code) {
		character := code[index]
		isDigit := character >= '0' && character <= '9'
		isUpper := character >= 'A' && character <= 'Z'
		if !isDigit && !isUpper {
			return false
		}
	}
	return true
}
