// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/cafecito-games/observe/server/internal/protocol"
)

const redactedPlaceholder = "[REDACTED]"

var (
	// exactSensitiveKeys matches normalized lowercase keys whose values must always be redacted.
	exactSensitiveKeys = map[string]struct{}{
		"authorization":                     {},
		"proxy-authorization":               {},
		"proxy_authorization":               {},
		"cookie":                            {},
		"set-cookie":                        {},
		"set_cookie":                        {},
		"x-api-key":                         {},
		"x_api_key":                         {},
		"x-auth-token":                      {},
		"x_auth_token":                      {},
		"x-access-token":                    {},
		"x_access_token":                    {},
		"x-csrf-token":                      {},
		"x_csrf_token":                      {},
		"x-xsrf-token":                      {},
		"x_xsrf_token":                      {},
		"x-sentry-auth":                     {},
		"x_sentry_auth":                     {},
		"x-observe-token":                   {},
		"x_observe_token":                   {},
		"api_key":                           {},
		"apikey":                            {},
		"api-key":                           {},
		"access_token":                      {},
		"access-token":                      {},
		"accesstoken":                       {},
		"refresh_token":                     {},
		"refresh-token":                     {},
		"refreshtoken":                      {},
		"id_token":                          {},
		"id-token":                          {},
		"idtoken":                           {},
		"auth_token":                        {},
		"auth-token":                        {},
		"authtoken":                         {},
		"bearer":                            {},
		"bearer_token":                      {},
		"bearertoken":                       {},
		"token":                             {},
		"secret":                            {},
		"secret_key":                        {},
		"secretkey":                         {},
		"client_secret":                     {},
		"client-secret":                     {},
		"clientsecret":                      {},
		"password":                          {},
		"passwd":                            {},
		"pwd":                               {},
		"passphrase":                        {},
		"private_key":                       {},
		"private-key":                       {},
		"privatekey":                        {},
		"signing_key":                       {},
		"signingkey":                        {},
		"encryption_key":                    {},
		"encryptionkey":                     {},
		"session_id":                        {},
		"sessionid":                         {},
		"session_token":                     {},
		"sessiontoken":                      {},
		"dsn":                               {},
		"sentry_dsn":                        {},
		"sentrydsn":                         {},
		"observe_dsn":                       {},
		"observedsn":                        {},
		"sentry_key":                        {},
		"sentrykey":                         {},
		"database_url":                      {},
		"databaseurl":                       {},
		"db_password":                       {},
		"dbpassword":                        {},
		"webhook_url":                       {},
		"webhookurl":                        {},
		"webhook_secret":                    {},
		"webhooksecret":                     {},
		"jwt":                               {},
		"credential":                        {},
		"credentials":                       {},
		"credit_card":                       {},
		"creditcard":                        {},
		"card_number":                       {},
		"cardnumber":                        {},
		"cvv":                               {},
		"ssn":                               {},
		"email":                             {},
		"user.email":                        {},
		"http.request.header.authorization": {},
		"http.request.header.cookie":        {},
		"http.request.header.set-cookie":    {},
		"http.request.header.x-api-key":     {},
		"http.request.header.x-auth-token":  {},
		"http.request.header.x-sentry-auth": {},
		"http.request.header.x_api_key":     {},
		"http.request.header.x_auth_token":  {},
		"http.request.header.x_sentry_auth": {},
		"http.response.header.set-cookie":   {},
		"http.response.header.set_cookie":   {},
	}

	// safeKeyExclusions prevents false-positive redactions on benign telemetry counters/metadata.
	safeKeyExclusions = map[string]struct{}{
		"token_count":             {},
		"max_tokens":              {},
		"prompt_tokens":           {},
		"completion_tokens":       {},
		"input_tokens":            {},
		"output_tokens":           {},
		"total_tokens":            {},
		"secret_version":          {},
		"key_count":               {},
		"password_reset_attempts": {},
	}

	sensitiveKeySuffixes = []string{
		"_token",
		"-token",
		".token",
		"_secret",
		"-secret",
		".secret",
		"_password",
		"-password",
		".password",
		"_passwd",
		"_api_key",
		"-api-key",
		".api_key",
		"_apikey",
		"_private_key",
		"-private-key",
		"_dsn",
		"-dsn",
		".authorization",
		".cookie",
		".set-cookie",
		".x-api-key",
		".x-auth-token",
		".x-sentry-auth",
	}

	pemPrivateKeyPattern      = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	quotedJSONSecretPattern   = regexp.MustCompile(`(?i)("(?:authorization|proxy-authorization|cookie|set-cookie|x-api-key|x-auth-token|x-access-token|x-csrf-token|x-xsrf-token|x-sentry-auth|x-observe-token|access_token|accesstoken|refresh_token|refreshtoken|id_token|idtoken|auth_token|authtoken|session_token|sessiontoken|session_id|sessionid|api_key|apikey|api-key|client_secret|clientsecret|password|passwd|pwd|passphrase|db_password|dbpassword|private_key|privatekey|secret_key|secretkey|sentry_dsn|sentrydsn|observe_dsn|observedsn|database_url|databaseurl|credential|credentials|jwt|token|secret)"\s*:\s*")((?:\\.|[^"\\\r\n])*)(")`)
	escapedJSONSecretPattern  = regexp.MustCompile(`(?i)(\\"(?:authorization|proxy-authorization|cookie|set-cookie|x-api-key|x-auth-token|x-access-token|x-csrf-token|x-xsrf-token|x-sentry-auth|x-observe-token|access_token|accesstoken|refresh_token|refreshtoken|id_token|idtoken|auth_token|authtoken|session_token|sessiontoken|session_id|sessionid|api_key|apikey|api-key|client_secret|clientsecret|password|passwd|pwd|passphrase|db_password|dbpassword|private_key|privatekey|secret_key|secretkey|sentry_dsn|sentrydsn|observe_dsn|observedsn|database_url|databaseurl|credential|credentials|jwt|token|secret)\\"\s*:\s*\\")([^"\\\r\n]*)(\\")`)
	quotedSingleSecretPattern = regexp.MustCompile(`(?i)('(?:authorization|proxy-authorization|cookie|set-cookie|x-api-key|x-auth-token|x-access-token|x-csrf-token|x-xsrf-token|x-sentry-auth|x-observe-token|access_token|accesstoken|refresh_token|refreshtoken|id_token|idtoken|auth_token|authtoken|session_token|sessiontoken|session_id|sessionid|api_key|apikey|api-key|client_secret|clientsecret|password|passwd|pwd|passphrase|db_password|dbpassword|private_key|privatekey|secret_key|secretkey|sentry_dsn|sentrydsn|observe_dsn|observedsn|database_url|databaseurl|credential|credentials|jwt|token|secret)'\s*:\s*')((?:\\.|[^'\\\r\n])*)(')`)
	quotedJSONArrayHeaderPat  = regexp.MustCompile(`(?i)("(?:authorization|proxy-authorization|cookie|set-cookie|x-api-key|x-auth-token|x-access-token|x-csrf-token|x-xsrf-token|x-sentry-auth|x-observe-token)"\s*:\s*\[)([^\]\r\n]+)(\])`)
	authHeaderPattern         = regexp.MustCompile(`(?i)\b(authorization|proxy-authorization)\s*([:=])\s*[^\r\n]+`)
	bearerBasicPattern        = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9\-._~+/=]{8,}`)
	cookieHeaderPattern       = regexp.MustCompile(`(?i)\b(cookie|set-cookie|x-api-key|x-auth-token|x-sentry-auth|x-observe-token)\s*:\s*[^\r\n]+`)
	sentryKeyPattern          = regexp.MustCompile(`(?i)\b(sentry_key=)[^,\s&;'"]+`)
	githubTokenPattern        = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)
	jwtPattern                = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	providerKeyPattern        = regexp.MustCompile(`\b(?:AKIA[0-9A-Z]{16}|sk-[A-Za-z0-9_-]{20,}|xox[baprs]-[A-Za-z0-9-]{10,})\b`)
	urlCredsPattern           = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s@'"<>]+)@`)
	querySecretPattern        = regexp.MustCompile(`(?i)([?&](?:access_token|accesstoken|refresh_token|refreshtoken|id_token|idtoken|api_key|apikey|token|secret|client_secret|clientsecret|password|passwd|pwd|auth|auth_token|authtoken|sentry_key|signature|sig|jwt)=)([^&\s#'"<>]+)`)
	kvSecretPattern           = regexp.MustCompile(`(?i)\b((?:access_token|accesstoken|refresh_token|refreshtoken|id_token|idtoken|auth_token|authtoken|session_token|sessiontoken|session_id|sessionid|api_key|apikey|api-key|x-api-key|x_api_key|x-auth-token|x_auth_token|client_secret|clientsecret|password|passwd|pwd|passphrase|db_password|dbpassword|private_key|privatekey|secret_key|secretkey|sentry_dsn|sentrydsn|observe_dsn|observedsn|database_url|databaseurl|credential|credentials|jwt|token|secret)\s*[:=]\s*)(?:"((?:\\.|[^"\\\r\n])+)"|'((?:\\.|[^'\\\r\n])+)'|([^\s,;&'"<>]+))`)
)

// scrubber redacts sensitive keys and secret patterns while counting applied redactions.
type scrubber struct {
	redactions int
}

// isSensitiveKey reports whether a header, tag, attribute, or field key may hold secrets or PII.
func isSensitiveKey(key string) bool {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return false
	}
	normalized := strings.ToLower(trimmed)
	snake := camelToSnakeLower(trimmed)

	if _, excluded := safeKeyExclusions[normalized]; excluded {
		return false
	}
	if _, excluded := safeKeyExclusions[snake]; excluded {
		return false
	}
	if protocol.IsIPBearingKey(normalized) || protocol.IsIPBearingKey(snake) {
		return true
	}
	if _, exact := exactSensitiveKeys[normalized]; exact {
		return true
	}
	if _, exact := exactSensitiveKeys[snake]; exact {
		return true
	}
	for _, suffix := range sensitiveKeySuffixes {
		if strings.HasSuffix(normalized, suffix) || strings.HasSuffix(snake, suffix) {
			return true
		}
	}
	return false
}

// camelToSnakeLower converts camelCase/PascalCase identifiers into lowercase snake_case
// so keys like accessToken, clientSecret, or stripeApiKey match standard sensitive suffixes.
func camelToSnakeLower(raw string) string {
	runes := []rune(raw)
	var builder strings.Builder
	builder.Grow(len(raw) + 4)
	for index, r := range runes {
		if unicode.IsUpper(r) {
			if index > 0 {
				prev := runes[index-1]
				hasNextLower := index+1 < len(runes) && unicode.IsLower(runes[index+1])
				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && hasNextLower) {
					builder.WriteByte('_')
				}
			}
			builder.WriteRune(unicode.ToLower(r))
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}

// scrubString redacts sensitive credentials, tokens, headers, and query parameters from text.
func (s *scrubber) scrubString(text string) string {
	if text == "" {
		return ""
	}

	result := text
	result = s.replaceAllString(result, pemPrivateKeyPattern, "[REDACTED PRIVATE KEY]")
	result = s.replaceAllStringFunc(result, quotedJSONSecretPattern, func(match string) string {
		parts := quotedJSONSecretPattern.FindStringSubmatch(match)
		if len(parts) < 4 {
			return redactedPlaceholder
		}
		if strings.TrimSpace(parts[2]) == "" || parts[2] == redactedPlaceholder {
			return match
		}
		return parts[1] + redactedPlaceholder + parts[3]
	})
	result = s.replaceAllStringFunc(result, escapedJSONSecretPattern, func(match string) string {
		parts := escapedJSONSecretPattern.FindStringSubmatch(match)
		if len(parts) < 4 {
			return redactedPlaceholder
		}
		if strings.TrimSpace(parts[2]) == "" || parts[2] == redactedPlaceholder {
			return match
		}
		return parts[1] + redactedPlaceholder + parts[3]
	})
	result = s.replaceAllStringFunc(result, quotedSingleSecretPattern, func(match string) string {
		parts := quotedSingleSecretPattern.FindStringSubmatch(match)
		if len(parts) < 4 {
			return redactedPlaceholder
		}
		if strings.TrimSpace(parts[2]) == "" || parts[2] == redactedPlaceholder {
			return match
		}
		return parts[1] + redactedPlaceholder + parts[3]
	})
	result = s.replaceAllStringFunc(result, quotedJSONArrayHeaderPat, func(match string) string {
		parts := quotedJSONArrayHeaderPat.FindStringSubmatch(match)
		if len(parts) < 4 {
			return redactedPlaceholder
		}
		if strings.TrimSpace(parts[2]) == `"`+redactedPlaceholder+`"` {
			return match
		}
		return parts[1] + `"` + redactedPlaceholder + `"` + parts[3]
	})
	result = s.replaceAllStringFunc(result, authHeaderPattern, func(match string) string {
		parts := authHeaderPattern.FindStringSubmatch(match)
		if len(parts) < 3 {
			return redactedPlaceholder
		}
		prefix := parts[1] + parts[2]
		remainder := strings.TrimSpace(match[len(prefix):])
		if remainder == redactedPlaceholder {
			return match
		}
		return prefix + " " + redactedPlaceholder
	})
	result = s.replaceAllStringFunc(result, bearerBasicPattern, func(match string) string {
		if strings.Contains(match, redactedPlaceholder) {
			return match
		}
		parts := bearerBasicPattern.FindStringSubmatch(match)
		if len(parts) < 2 {
			return redactedPlaceholder
		}
		return parts[1] + " " + redactedPlaceholder
	})
	result = s.replaceAllStringFunc(result, cookieHeaderPattern, func(match string) string {
		parts := cookieHeaderPattern.FindStringSubmatch(match)
		if len(parts) < 2 {
			return redactedPlaceholder
		}
		if strings.TrimSpace(strings.TrimPrefix(match, parts[1]+":")) == redactedPlaceholder {
			return match
		}
		return parts[1] + ": " + redactedPlaceholder
	})
	result = s.replaceAllStringFunc(result, sentryKeyPattern, func(match string) string {
		parts := sentryKeyPattern.FindStringSubmatch(match)
		if len(parts) < 2 {
			return redactedPlaceholder
		}
		if strings.HasSuffix(match, redactedPlaceholder) {
			return match
		}
		return parts[1] + redactedPlaceholder
	})
	result = s.replaceAllString(result, githubTokenPattern, redactedPlaceholder)
	result = s.replaceAllString(result, jwtPattern, redactedPlaceholder)
	result = s.replaceAllString(result, providerKeyPattern, redactedPlaceholder)
	result = s.replaceAllStringFunc(result, urlCredsPattern, func(match string) string {
		parts := urlCredsPattern.FindStringSubmatch(match)
		if len(parts) < 3 {
			return redactedPlaceholder
		}
		if parts[2] == redactedPlaceholder {
			return match
		}
		return parts[1] + redactedPlaceholder + "@"
	})
	result = s.replaceAllStringFunc(result, querySecretPattern, func(match string) string {
		parts := querySecretPattern.FindStringSubmatch(match)
		if len(parts) < 3 {
			return redactedPlaceholder
		}
		if parts[2] == redactedPlaceholder {
			return match
		}
		return parts[1] + redactedPlaceholder
	})
	result = s.replaceAllStringFunc(result, kvSecretPattern, func(match string) string {
		parts := kvSecretPattern.FindStringSubmatch(match)
		if len(parts) < 5 {
			return redactedPlaceholder
		}
		value := parts[2]
		if value == "" {
			value = parts[3]
		}
		if value == "" {
			value = parts[4]
		}
		if value == redactedPlaceholder {
			return match
		}
		return parts[1] + redactedPlaceholder
	})
	return result
}

func (s *scrubber) replaceAllString(input string, pattern *regexp.Regexp, replacement string) string {
	matches := pattern.FindAllStringIndex(input, -1)
	if len(matches) == 0 {
		return input
	}
	s.redactions += len(matches)
	return pattern.ReplaceAllString(input, replacement)
}

func (s *scrubber) replaceAllStringFunc(input string, pattern *regexp.Regexp, replacer func(string) string) string {
	return pattern.ReplaceAllStringFunc(input, func(match string) string {
		replaced := replacer(match)
		if replaced != match {
			s.redactions++
		}
		return replaced
	})
}

// scrubURL redacts embedded credentials and sensitive query parameters from a URL string.
func (s *scrubber) scrubURL(rawURL string) string {
	return s.scrubURLDepth(rawURL, 0)
}

func (s *scrubber) scrubURLDepth(rawURL string, depth int) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if depth > 3 {
		return s.scrubString(trimmed)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return s.scrubString(trimmed)
	}
	if parsed.RawQuery != "" {
		parsed.RawQuery = s.scrubQueryStringDepth(parsed.RawQuery, depth)
	}
	return s.scrubString(parsed.String())
}

// scrubQueryString redacts values of sensitive keys in a URL query string.
func (s *scrubber) scrubQueryString(rawQuery string) string {
	return s.scrubQueryStringDepth(rawQuery, 0)
}

func (s *scrubber) scrubQueryStringDepth(rawQuery string, depth int) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(rawQuery), "?")
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "&")
	for index, part := range parts {
		if part == "" {
			continue
		}
		key, value, hasEquals := strings.Cut(part, "=")
		decodedKey, err := url.QueryUnescape(key)
		if err != nil {
			decodedKey = key
		}
		scrubbedKey := s.scrubQueryComponent(key, depth)
		if isSensitiveKey(decodedKey) {
			if hasEquals && value != redactedPlaceholder && value != "" {
				s.redactions++
			}
			parts[index] = scrubbedKey + "=" + redactedPlaceholder
			continue
		}
		if hasEquals {
			parts[index] = scrubbedKey + "=" + s.scrubQueryComponent(value, depth)
		} else {
			parts[index] = s.scrubQueryComponent(part, depth)
		}
	}
	return strings.Join(parts, "&")
}

func (s *scrubber) scrubQueryComponent(rawComponent string, depth int) string {
	decoded, err := url.QueryUnescape(rawComponent)
	if err != nil {
		return s.scrubString(rawComponent)
	}
	if decoded == rawComponent {
		if depth < 3 && strings.Contains(decoded, "://") {
			return s.scrubURLDepth(decoded, depth+1)
		}
		return s.scrubString(decoded)
	}

	var scrubbedDecoded string
	if depth < 3 && strings.Contains(decoded, "://") {
		scrubbedDecoded = s.scrubURLDepth(decoded, depth+1)
	} else {
		scrubbedDecoded = s.scrubString(decoded)
	}
	if scrubbedDecoded == decoded {
		return rawComponent
	}
	return url.QueryEscape(scrubbedDecoded)
}

// scrubStringMap returns a copy of values with sensitive keys, secret-bearing keys, and secret patterns redacted.
func (s *scrubber) scrubStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	result := make(map[string]string, len(values))
	for _, key := range keys {
		value := values[key]
		scrubbedKey := s.scrubString(key)
		if isSensitiveKey(key) {
			if strings.TrimSpace(value) != "" && value != redactedPlaceholder {
				s.redactions++
			}
			result[scrubbedKey] = redactedPlaceholder
			continue
		}
		result[scrubbedKey] = s.scrubString(value)
	}
	return result
}

// scrubAnyMap recursively copies and scrubs an arbitrary JSON-decoded map, including map keys.
func (s *scrubber) scrubAnyMap(values map[string]any, depth int) map[string]any {
	if len(values) == 0 {
		return nil
	}
	if depth > 6 {
		return map[string]any{"_truncated": "max depth reached"}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	result := make(map[string]any, len(values))
	for _, key := range keys {
		value := values[key]
		scrubbedKey := s.scrubString(key)
		if isSensitiveKey(key) {
			if value != nil && fmt.Sprint(value) != redactedPlaceholder {
				s.redactions++
			}
			result[scrubbedKey] = redactedPlaceholder
			continue
		}
		result[scrubbedKey] = s.scrubAny(value, depth+1)
	}
	return result
}

func (s *scrubber) scrubAny(value any, depth int) any {
	switch typed := value.(type) {
	case string:
		return s.scrubString(typed)
	case map[string]any:
		return s.scrubAnyMap(typed, depth)
	case []any:
		if depth > 6 {
			return "[truncated]"
		}
		cleaned := make([]any, 0, len(typed))
		for _, element := range typed {
			cleaned = append(cleaned, s.scrubAny(element, depth+1))
		}
		return cleaned
	default:
		return value
	}
}
