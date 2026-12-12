// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package pgxobserve

import "strings"

const (
	// defaultQueryOperation is the fallback operation and summary when SQL does
	// not begin with an allowlisted operation keyword.
	defaultQueryOperation = "QUERY"

	// maxSQLCIdentifierLen is the maximum length accepted for a sqlc query name.
	maxSQLCIdentifierLen = 80

	// maxSQLScanBytes bounds how many leading bytes of a SQL statement are
	// inspected so large payloads are classified in constant time.
	maxSQLScanBytes = 4096

	// sqlcNamePrefix is the exact leading prefix required for a sqlc query
	// declaration on the first line of a trusted application SQL template.
	sqlcNamePrefix = "-- name: "
)

var knownSQLCCommands = map[string]struct{}{
	":one":        {},
	":many":       {},
	":exec":       {},
	":execrows":   {},
	":execresult": {},
	":execlastid": {},
	":batchexec":  {},
	":batchone":   {},
	":batchmany":  {},
	":copyfrom":   {},
}

var allowedSQLOperations = map[string]struct{}{
	"SELECT":     {},
	"INSERT":     {},
	"UPDATE":     {},
	"DELETE":     {},
	"WITH":       {},
	"MERGE":      {},
	"VALUES":     {},
	"BEGIN":      {},
	"START":      {},
	"COMMIT":     {},
	"ROLLBACK":   {},
	"SAVEPOINT":  {},
	"RELEASE":    {},
	"PREPARE":    {},
	"EXECUTE":    {},
	"DEALLOCATE": {},
	"CREATE":     {},
	"ALTER":      {},
	"DROP":       {},
	"TRUNCATE":   {},
	"COPY":       {},
	"CALL":       {},
	"DO":         {},
	"EXPLAIN":    {},
	"ANALYZE":    {},
	"VACUUM":     {},
	"LOCK":       {},
	"SET":        {},
	"RESET":      {},
	"SHOW":       {},
	"DECLARE":    {},
	"FETCH":      {},
	"CLOSE":      {},
	"LISTEN":     {},
	"UNLISTEN":   {},
	"NOTIFY":     {},
	"REFRESH":    {},
	"REINDEX":    {},
	"CLUSTER":    {},
	"GRANT":      {},
	"REVOKE":     {},
	"COMMENT":    {},
}

type sqlClassification struct {
	operation string
	summary   string
}

// classifySQL derives a bounded, fail-closed operation name and query summary
// from a SQL statement without ever copying arbitrary SQL text or arguments.
func classifySQL(sqlText string) sqlClassification {
	bounded := sqlText
	if len(bounded) > maxSQLScanBytes {
		bounded = bounded[:maxSQLScanBytes]
	}

	operation := classifyLeadingOperation(bounded)
	if name, ok := parseLeadingSQLCName(bounded, len(sqlText) > maxSQLScanBytes); ok {
		return sqlClassification{
			operation: operation,
			summary:   name,
		}
	}
	return sqlClassification{
		operation: operation,
		summary:   operation,
	}
}

// parseLeadingSQLCName accepts only a complete first line matching
// "-- name: Identifier :command" with an ASCII identifier up to 80 characters
// and a known sqlc command, and rejects any statement with a conflicting
// "-- name:" declaration in the leading comment block.
func parseLeadingSQLCName(bounded string, truncated bool) (string, bool) {
	lineEnd := strings.IndexAny(bounded, "\r\n")
	var firstLine, rest string
	if lineEnd < 0 {
		if truncated {
			return "", false
		}
		firstLine = bounded
	} else {
		firstLine = bounded[:lineEnd]
		next := lineEnd + 1
		if bounded[lineEnd] == '\r' && next < len(bounded) && bounded[next] == '\n' {
			next++
		}
		rest = bounded[next:]
	}

	if !strings.HasPrefix(firstLine, sqlcNamePrefix) {
		return "", false
	}

	trimmed := strings.TrimRight(firstLine[len(sqlcNamePrefix):], " \t")
	identifier, command, hasSpace := strings.Cut(trimmed, " ")
	if !hasSpace {
		return "", false
	}
	if !isValidSQLCIdentifier(identifier) {
		return "", false
	}
	if _, ok := knownSQLCCommands[command]; !ok {
		return "", false
	}

	if hasConflictingSQLCDeclaration(rest, truncated) {
		return "", false
	}

	return identifier, true
}

// hasConflictingSQLCDeclaration scans leading comments after the first line
// and reports whether another "-- name:" declaration appears before the SQL
// statement begins, or whether the bounded buffer was exhausted before the
// leading comment block finished.
func hasConflictingSQLCDeclaration(rest string, truncated bool) bool {
	index := 0
	for index < len(rest) {
		for index < len(rest) && isASCIIWhitespace(rest[index]) {
			index++
		}
		if index >= len(rest) {
			return truncated
		}
		if index+1 < len(rest) && rest[index] == '-' && rest[index+1] == '-' {
			lineEnd := strings.IndexAny(rest[index:], "\r\n")
			var line string
			if lineEnd < 0 {
				line = rest[index:]
				index = len(rest)
			} else {
				line = rest[index : index+lineEnd]
				index += lineEnd + 1
			}
			if isSQLCDeclarationLine(line) {
				return true
			}
			continue
		}
		if index+1 < len(rest) && rest[index] == '/' && rest[index+1] == '*' {
			next, closed := skipBlockComment(rest, index)
			if !closed {
				return true
			}
			index = next
			continue
		}
		if truncated && index+1 == len(rest) && (rest[index] == '-' || rest[index] == '/') {
			return true
		}
		return false
	}
	return truncated
}

func isSQLCDeclarationLine(line string) bool {
	if !strings.HasPrefix(line, "--") {
		return false
	}
	trimmed := strings.TrimLeft(line[2:], " \t")
	return strings.HasPrefix(trimmed, "name:")
}

func isValidSQLCIdentifier(identifier string) bool {
	if len(identifier) == 0 || len(identifier) > maxSQLCIdentifierLen {
		return false
	}
	for index := range len(identifier) {
		character := identifier[index]
		isLetter := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
		isDigit := character >= '0' && character <= '9'
		isUnderscore := character == '_'
		if index == 0 {
			if !isLetter && !isUnderscore {
				return false
			}
			continue
		}
		if !isLetter && !isDigit && !isUnderscore {
			return false
		}
	}
	return true
}

// classifyLeadingOperation skips leading whitespace and SQL comments and maps
// the first standalone SQL keyword to an explicit allowlist.
func classifyLeadingOperation(bounded string) string {
	index := 0
	for index < len(bounded) {
		for index < len(bounded) && isASCIIWhitespace(bounded[index]) {
			index++
		}
		if index >= len(bounded) {
			return defaultQueryOperation
		}
		if index+1 < len(bounded) && bounded[index] == '-' && bounded[index+1] == '-' {
			newline := strings.IndexAny(bounded[index:], "\r\n")
			if newline < 0 {
				return defaultQueryOperation
			}
			index += newline + 1
			continue
		}
		if index+1 < len(bounded) && bounded[index] == '/' && bounded[index+1] == '*' {
			next, closed := skipBlockComment(bounded, index)
			if !closed {
				return defaultQueryOperation
			}
			index = next
			continue
		}
		break
	}

	start := index
	for index < len(bounded) && isASCIILetter(bounded[index]) {
		index++
		if index-start > 32 {
			return defaultQueryOperation
		}
	}
	if index == start {
		return defaultQueryOperation
	}
	if index < len(bounded) && isIdentifierContinuation(bounded[index]) {
		return defaultQueryOperation
	}

	keyword := strings.ToUpper(bounded[start:index])
	if _, ok := allowedSQLOperations[keyword]; ok {
		return keyword
	}
	return defaultQueryOperation
}

// skipBlockComment advances past a PostgreSQL block comment starting at start,
// supporting nested /* ... */ comments.
func skipBlockComment(input string, start int) (int, bool) {
	depth := 1
	index := start + 2
	for index+1 < len(input) {
		if input[index] == '/' && input[index+1] == '*' {
			depth++
			index += 2
			continue
		}
		if input[index] == '*' && input[index+1] == '/' {
			depth--
			index += 2
			if depth == 0 {
				return index, true
			}
			continue
		}
		index++
	}
	return len(input), false
}

func isASCIIWhitespace(character byte) bool {
	switch character {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	default:
		return false
	}
}

func isASCIILetter(character byte) bool {
	return (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
}

func isIdentifierContinuation(character byte) bool {
	return isASCIILetter(character) || (character >= '0' && character <= '9') || character == '_' || character == '$'
}
