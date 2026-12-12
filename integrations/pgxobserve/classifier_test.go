// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClassifySQLValidSQLCDeclarations(t *testing.T) {
	t.Parallel()

	maxLenName := strings.Repeat("a", 80)

	cases := []struct {
		name      string
		sql       string
		operation string
		summary   string
	}{
		{
			name:      "select one",
			sql:       "-- name: GetUserByID :one\nSELECT id, email FROM users WHERE id = $1",
			operation: "SELECT",
			summary:   "GetUserByID",
		},
		{
			name:      "select many with crlf",
			sql:       "-- name: ListFlags :many\r\nSELECT key FROM flags",
			operation: "SELECT",
			summary:   "ListFlags",
		},
		{
			name:      "insert exec",
			sql:       "-- name: InsertFlag :exec\nINSERT INTO flags (key) VALUES ($1)",
			operation: "INSERT",
			summary:   "InsertFlag",
		},
		{
			name:      "update execrows",
			sql:       "-- name: UpdateFlag :execrows\nUPDATE flags SET enabled = $1",
			operation: "UPDATE",
			summary:   "UpdateFlag",
		},
		{
			name:      "delete execresult",
			sql:       "-- name: DeleteFlag :execresult\nDELETE FROM flags WHERE id = $1",
			operation: "DELETE",
			summary:   "DeleteFlag",
		},
		{
			name:      "execlastid",
			sql:       "-- name: CreateItem :execlastid\nINSERT INTO items VALUES ($1)",
			operation: "INSERT",
			summary:   "CreateItem",
		},
		{
			name:      "batchexec",
			sql:       "-- name: BatchInsert :batchexec\nINSERT INTO items VALUES ($1)",
			operation: "INSERT",
			summary:   "BatchInsert",
		},
		{
			name:      "batchone",
			sql:       "-- name: BatchGet :batchone\nSELECT 1",
			operation: "SELECT",
			summary:   "BatchGet",
		},
		{
			name:      "batchmany",
			sql:       "-- name: BatchList :batchmany\nSELECT 1",
			operation: "SELECT",
			summary:   "BatchList",
		},
		{
			name:      "copyfrom",
			sql:       "-- name: CopyRows :copyfrom\nCOPY items FROM STDIN",
			operation: "COPY",
			summary:   "CopyRows",
		},
		{
			name:      "leading underscore and digits",
			sql:       "-- name: _v2_Load_42 :one\nWITH cte AS (SELECT 1) SELECT * FROM cte",
			operation: "WITH",
			summary:   "_v2_Load_42",
		},
		{
			name:      "max length 80 chars",
			sql:       "-- name: " + maxLenName + " :one\nSELECT 1",
			operation: "SELECT",
			summary:   maxLenName,
		},
		{
			name:      "non-conflicting second comment line",
			sql:       "-- name: GetUser :one\n-- fetched for admin dashboard\nSELECT 1",
			operation: "SELECT",
			summary:   "GetUser",
		},
		{
			name:      "trailing horizontal spaces on declaration line",
			sql:       "-- name: GetUser :one   \t\nSELECT 1",
			operation: "SELECT",
			summary:   "GetUser",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got := classifySQL(testCase.sql)
			assert.Equal(t, testCase.operation, got.operation)
			assert.Equal(t, testCase.summary, got.summary)
		})
	}
}

func TestClassifySQLRejectsInvalidOrConflictingDeclarations(t *testing.T) {
	t.Parallel()

	oversizedName := strings.Repeat("a", 81)

	cases := []struct {
		name      string
		sql       string
		operation string
	}{
		{
			name:      "oversized identifier 81 chars",
			sql:       "-- name: " + oversizedName + " :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "unknown sqlc command",
			sql:       "-- name: GetUser :stream\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "extra tokens on declaration line",
			sql:       "-- name: GetUser :one extra\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "inline sql on declaration line",
			sql:       "-- name: GetUser :one SELECT 1",
			operation: "QUERY",
		},
		{
			name:      "leading whitespace before declaration",
			sql:       " -- name: GetUser :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "declaration on second line",
			sql:       "-- header\n-- name: GetUser :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "leading digit in identifier",
			sql:       "-- name: 1GetUser :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "hyphen in identifier",
			sql:       "-- name: get-user :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "non-ascii identifier",
			sql:       "-- name: GetÜser :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "vertical tab between tokens",
			sql:       "-- name: GetUser\v:one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "conflicting second declaration",
			sql:       "-- name: First :one\n-- name: Second :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "conflicting declaration after blank line and comment",
			sql:       "-- name: First :one\n\n/* note */\n--name: Second :many\nUPDATE users SET a = 1",
			operation: "UPDATE",
		},
		{
			name:      "unterminated block comment after declaration",
			sql:       "-- name: First :one\n/* unterminated\nSELECT 1",
			operation: "QUERY",
		},
		{
			name:      "truncated oversized first line",
			sql:       "-- name: First :one" + strings.Repeat(" ", maxSQLScanBytes+64),
			operation: "QUERY",
		},
		{
			name:      "conflicting declaration concealed past scan bound",
			sql:       "-- name: First :one\n-- " + strings.Repeat("x", maxSQLScanBytes) + "\n-- name: Second :one\nSELECT 1",
			operation: "QUERY",
		},
		{
			name:      "leading comment block truncated before statement begins",
			sql:       "-- name: First :one\n-- " + strings.Repeat("x", maxSQLScanBytes) + "\nSELECT 1",
			operation: "QUERY",
		},
		{
			name:      "line comment opener split across scan boundary",
			sql:       "-- name: First :one\n" + strings.Repeat(" ", maxSQLScanBytes-len("-- name: First :one\n")-1) + "-- name: Second :one\nSELECT 1",
			operation: "QUERY",
		},
		{
			name:      "conflicting declaration after standalone cr",
			sql:       "-- name: First :one\n-- generated comment\r-- name: Second :one\nSELECT 1",
			operation: "SELECT",
		},
		{
			name:      "block comment opener split across scan boundary",
			sql:       "-- name: First :one\n" + strings.Repeat(" ", maxSQLScanBytes-len("-- name: First :one\n")-1) + "/* note */\n-- name: Second :one\nSELECT 1",
			operation: "QUERY",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got := classifySQL(testCase.sql)
			assert.Equal(t, testCase.operation, got.operation)
			assert.Equal(t, testCase.operation, got.summary)
		})
	}
}

func TestClassifySQLLeadingOperationsAndFallbacks(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		sql  string
		want string
	}{
		{name: "lowercase select", sql: "select 1", want: "SELECT"},
		{name: "leading whitespace and tabs", sql: " \t\n\r INSERT INTO t VALUES (1)", want: "INSERT"},
		{name: "leading line comments", sql: "-- note\n-- second\nDELETE FROM t", want: "DELETE"},
		{name: "leading cr line comment", sql: "-- note\rSELECT 1", want: "SELECT"},
		{name: "nested block comments", sql: "/* outer /* inner */ still outer */ UPDATE t SET x = 1", want: "UPDATE"},
		{name: "begin", sql: "BEGIN", want: "BEGIN"},
		{name: "begin isolation", sql: "begin isolation level serializable", want: "BEGIN"},
		{name: "commit", sql: "COMMIT;", want: "COMMIT"},
		{name: "rollback", sql: "ROLLBACK TO SAVEPOINT sp_1", want: "ROLLBACK"},
		{name: "savepoint", sql: "SAVEPOINT sp_1", want: "SAVEPOINT"},
		{name: "release savepoint", sql: "RELEASE SAVEPOINT sp_1", want: "RELEASE"},
		{name: "merge", sql: "MERGE INTO dst USING src ON dst.id = src.id", want: "MERGE"},
		{name: "empty string", sql: "", want: "QUERY"},
		{name: "whitespace only", sql: "   \n\t  ", want: "QUERY"},
		{name: "comment only", sql: "-- just a comment", want: "QUERY"},
		{name: "unterminated block comment", sql: "/* open SELECT 1", want: "QUERY"},
		{name: "unknown keyword", sql: "FROBNICATE secrets_table", want: "QUERY"},
		{name: "keyword prefix of identifier", sql: "SELECT_SECRET()", want: "QUERY"},
		{name: "huge comment beyond scan bound", sql: "/* " + strings.Repeat("x", maxSQLScanBytes+100) + " */ SELECT 1", want: "QUERY"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got := classifySQL(testCase.sql)
			assert.Equal(t, testCase.want, got.operation)
			assert.Equal(t, testCase.want, got.summary)
		})
	}
}
