// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package githubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/cafecito-games/observe/server/internal/config"
)

const (
	// ManifestCallbackPath is the Observe route receiving GitHub's App Manifest code redirect.
	ManifestCallbackPath = "/v1/integrations/github/manifest/callback"
	// ManifestFormPath is the Observe route rendering the auto-submitting App Manifest HTML form.
	ManifestFormPath = "/v1/integrations/github/manifest/form"
	// OAuthCallbackPath is the Observe route receiving GitHub's OAuth and installation callback.
	OAuthCallbackPath = "/v1/integrations/github/callback"
)

// Manifest represents the JSON payload submitted to GitHub's App Manifest creation endpoint.
type Manifest struct {
	Name                  string            `json:"name"`
	URL                   string            `json:"url"`
	RedirectURL           string            `json:"redirect_url"`
	CallbackURLs          []string          `json:"callback_urls"`
	SetupURL              string            `json:"setup_url"`
	SetupOnUpdate         bool              `json:"setup_on_update"`
	RequestOAuthOnInstall bool              `json:"request_oauth_on_install"`
	Public                bool              `json:"public"`
	DefaultPermissions    map[string]string `json:"default_permissions"`
	DefaultEvents         []string          `json:"default_events"`
}

// ManifestConversion contains the GitHub App credentials returned by POST /app-manifests/{code}/conversions.
type ManifestConversion struct {
	AppID         int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	PrivateKeyPEM string `json:"pem"`
	HTMLURL       string `json:"html_url"`
}

// BuildManifest constructs a minimal-permission private GitHub App manifest targeting baseURL.
func BuildManifest(baseURL, appName string) (Manifest, error) {
	normalizedBase, err := config.NormalizeAdvertiseURL(baseURL)
	if err != nil {
		return Manifest{}, fmt.Errorf("invalid base url: %w", err)
	}
	if normalizedBase == "" {
		return Manifest{}, errors.New("base url is required to build github app manifest")
	}
	validatedName, err := ValidateAppName(appName)
	if err != nil {
		return Manifest{}, err
	}

	oauthCallback := normalizedBase + OAuthCallbackPath
	return Manifest{
		Name:                  validatedName,
		URL:                   normalizedBase,
		RedirectURL:           normalizedBase + ManifestCallbackPath,
		CallbackURLs:          []string{oauthCallback},
		SetupURL:              oauthCallback,
		SetupOnUpdate:         true,
		RequestOAuthOnInstall: true,
		Public:                false,
		DefaultPermissions: map[string]string{
			"issues":   "write",
			"metadata": "read",
		},
		DefaultEvents: []string{},
	}, nil
}

// ConvertManifest exchanges a temporary GitHub App Manifest code for permanent App credentials.
func (c *Client) ConvertManifest(ctx context.Context, code string) (*ManifestConversion, error) {
	trimmedCode := strings.TrimSpace(code)
	if trimmedCode == "" {
		return nil, errors.New("manifest conversion code is required")
	}

	endpoint := c.apiBaseURL + "/app-manifests/" + url.PathEscape(trimmedCode) + "/conversions"
	body, err := c.doAPIRequest(ctx, http.MethodPost, endpoint, "", nil)
	if err != nil {
		return nil, err
	}

	var conversion ManifestConversion
	if err := json.Unmarshal(body, &conversion); err != nil {
		return nil, fmt.Errorf("decode github manifest conversion: %w", err)
	}
	if conversion.AppID <= 0 || strings.TrimSpace(conversion.Slug) == "" ||
		strings.TrimSpace(conversion.ClientID) == "" || strings.TrimSpace(conversion.ClientSecret) == "" ||
		strings.TrimSpace(conversion.PrivateKeyPEM) == "" {
		return nil, errors.New("github manifest conversion response missing required credentials")
	}
	if _, err := config.ParseGitHubPrivateKey(conversion.PrivateKeyPEM); err != nil {
		return nil, fmt.Errorf("github manifest conversion returned invalid private key: %w", err)
	}

	conversion.Slug = strings.TrimSpace(conversion.Slug)
	conversion.Name = strings.TrimSpace(conversion.Name)
	if conversion.Name == "" {
		conversion.Name = conversion.Slug
	}
	conversion.ClientID = strings.TrimSpace(conversion.ClientID)
	conversion.ClientSecret = strings.TrimSpace(conversion.ClientSecret)
	conversion.HTMLURL = strings.TrimSpace(conversion.HTMLURL)
	if conversion.HTMLURL == "" {
		conversion.HTMLURL = c.webBaseURL + "/apps/" + url.PathEscape(conversion.Slug)
	}
	return &conversion, nil
}
