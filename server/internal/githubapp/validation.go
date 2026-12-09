// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package githubapp

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	// DefaultAppName is the default GitHub App name proposed in the App Manifest.
	DefaultAppName = "Observe"
	// MaxAppNameLength is GitHub's maximum character length for a GitHub App name.
	MaxAppNameLength = 34
	// MaxReturnURILength bounds accepted OAuth return_uri strings.
	MaxReturnURILength = 2048
)

var (
	githubOwnerPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	githubRepoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ValidateReturnURI validates an optional client return URI used after browser OAuth or manifest
// callbacks. Only observe:// custom scheme URIs (iOS ASWebAuthenticationSession) and explicit
// IP loopback HTTP URIs with a port (http://127.0.0.1:<port>/... or http://[::1]:<port>/...)
// are permitted to prevent open redirects.
func ValidateReturnURI(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > MaxReturnURILength {
		return "", fmt.Errorf("return_uri exceeds %d bytes", MaxReturnURILength)
	}
	if strings.ContainsFunc(trimmed, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return "", errors.New("return_uri must not contain whitespace or control characters")
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid return_uri: %w", err)
	}
	if parsed.User != nil {
		return "", errors.New("return_uri must not contain userinfo")
	}
	if parsed.Fragment != "" || strings.Contains(trimmed, "#") {
		return "", errors.New("return_uri must not contain fragments")
	}

	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "observe":
		if parsed.Host == "" && strings.TrimLeft(parsed.Path, "/") == "" {
			return "", errors.New("observe:// return_uri must include a host or path")
		}
		parsed.Scheme = "observe"
		return parsed.String(), nil
	case "http":
		hostname := parsed.Hostname()
		if hostname != "127.0.0.1" && hostname != "::1" {
			return "", errors.New("http return_uri must target explicit loopback host 127.0.0.1 or [::1]")
		}
		portText := parsed.Port()
		if portText == "" {
			return "", errors.New("loopback return_uri must specify an explicit port")
		}
		portNumber, portErr := strconv.Atoi(portText)
		if portErr != nil || portNumber < 1 || portNumber > 65535 {
			return "", errors.New("loopback return_uri port must be between 1 and 65535")
		}
		parsed.Scheme = "http"
		return parsed.String(), nil
	default:
		return "", errors.New("return_uri must use observe:// or loopback http://127.0.0.1:<port> URL")
	}
}

// BuildReturnRedirectURL appends non-secret status parameters to a previously validated return_uri.
func BuildReturnRedirectURL(returnURI string, params map[string]string) (string, error) {
	validated, err := ValidateReturnURI(returnURI)
	if err != nil {
		return "", err
	}
	if validated == "" {
		return "", errors.New("return_uri is empty")
	}
	parsed, err := url.Parse(validated)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		value := strings.TrimSpace(params[key])
		if value != "" {
			query.Set(key, value)
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// ValidateRepoFullName validates a GitHub repository identifier in owner/name form.
func ValidateRepoFullName(raw string) (owner string, name string, canonical string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", errors.New("repo is required (expected owner/name)")
	}
	if strings.ContainsFunc(trimmed, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "", "", "", errors.New("repo must not contain whitespace or control characters")
	}

	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 {
		return "", "", "", fmt.Errorf("invalid repo %q: expected owner/name", raw)
	}
	owner = parts[0]
	name = parts[1]
	if !githubOwnerPattern.MatchString(owner) {
		return "", "", "", fmt.Errorf("invalid repo owner %q", owner)
	}
	if !githubRepoPattern.MatchString(name) || name == "." || name == ".." {
		return "", "", "", fmt.Errorf("invalid repo name %q", name)
	}
	return owner, name, owner + "/" + name, nil
}

// ValidateGitHubLogin validates a GitHub username/handle (such as an issue assignee).
func ValidateGitHubLogin(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if !githubOwnerPattern.MatchString(trimmed) {
		return "", fmt.Errorf("invalid github username %q", raw)
	}
	return trimmed, nil
}

// ValidateAppName validates and normalizes an optional GitHub App display name for Manifest setup.
func ValidateAppName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultAppName, nil
	}
	if len(trimmed) > MaxAppNameLength {
		return "", fmt.Errorf("app_name exceeds %d characters", MaxAppNameLength)
	}
	if strings.ContainsFunc(trimmed, unicode.IsControl) {
		return "", errors.New("app_name must not contain control characters")
	}
	return trimmed, nil
}
