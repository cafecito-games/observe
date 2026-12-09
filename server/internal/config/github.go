// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	maxGitHubPrivateKeyFileBytes = 64 << 10 // 64 KiB
	minGitHubRSAKeyBits          = 2048
)

// GitHubConfig configures optional headless GitHub credentials or endpoint overrides.
// Most self-hosted servers leave this empty and bootstrap a GitHub App through the
// zero-YAML App Manifest flow persisted in meta.db.
type GitHubConfig struct {
	Token           string `yaml:"token"`
	TokenEnv        string `yaml:"token_env"`
	AppID           int64  `yaml:"app_id"`
	AppSlug         string `yaml:"app_slug"`
	AppName         string `yaml:"app_name"`
	AppHTMLURL      string `yaml:"app_html_url"`
	ClientID        string `yaml:"client_id"`
	ClientSecret    string `yaml:"client_secret"`
	ClientSecretEnv string `yaml:"client_secret_env"`
	PrivateKey      string `yaml:"private_key"`
	PrivateKeyFile  string `yaml:"private_key_file"`
	PrivateKeyEnv   string `yaml:"private_key_env"`
	APIBaseURL      string `yaml:"api_base_url"`
	WebBaseURL      string `yaml:"web_base_url"`
}

// GitHubAppSettings holds validated, resolved static GitHub App configuration from observe.yaml.
type GitHubAppSettings struct {
	AppID         int64
	Slug          string
	Name          string
	HTMLURL       string
	ClientID      string
	ClientSecret  string
	PrivateKeyPEM string
	PrivateKey    *rsa.PrivateKey
}

// HasStaticApp reports whether any static GitHub App credential field is configured in YAML.
func (g GitHubConfig) HasStaticApp() bool {
	return g.AppID != 0 ||
		strings.TrimSpace(g.AppSlug) != "" ||
		strings.TrimSpace(g.AppName) != "" ||
		strings.TrimSpace(g.AppHTMLURL) != "" ||
		strings.TrimSpace(g.ClientID) != "" ||
		strings.TrimSpace(g.ClientSecret) != "" ||
		strings.TrimSpace(g.ClientSecretEnv) != "" ||
		strings.TrimSpace(g.PrivateKey) != "" ||
		strings.TrimSpace(g.PrivateKeyFile) != "" ||
		strings.TrimSpace(g.PrivateKeyEnv) != ""
}

// EffectiveAPIBaseURL returns the configured GitHub REST API base URL or the default.
func (g GitHubConfig) EffectiveAPIBaseURL() string {
	trimmed := strings.TrimSpace(g.APIBaseURL)
	if trimmed == "" {
		return DefaultGitHubAPIBaseURL
	}
	return trimmed
}

// EffectiveWebBaseURL returns the configured GitHub web base URL or the default.
func (g GitHubConfig) EffectiveWebBaseURL() string {
	trimmed := strings.TrimSpace(g.WebBaseURL)
	if trimmed == "" {
		return DefaultGitHubWebBaseURL
	}
	return trimmed
}

func (g *GitHubConfig) applyDefaults(lookupEnv func(string) string) {
	g.Token = strings.TrimSpace(g.Token)
	g.TokenEnv = strings.TrimSpace(g.TokenEnv)
	if g.Token == "" && g.TokenEnv != "" {
		g.Token = strings.TrimSpace(lookupEnv(g.TokenEnv))
	}

	g.AppSlug = strings.TrimSpace(g.AppSlug)
	g.AppName = strings.TrimSpace(g.AppName)
	g.AppHTMLURL = strings.TrimSpace(g.AppHTMLURL)
	if normalized, err := NormalizeAdvertiseURL(g.AppHTMLURL); err == nil {
		g.AppHTMLURL = normalized
	}

	g.ClientID = strings.TrimSpace(g.ClientID)
	g.ClientSecret = strings.TrimSpace(g.ClientSecret)
	g.ClientSecretEnv = strings.TrimSpace(g.ClientSecretEnv)
	if g.ClientSecret == "" && g.ClientSecretEnv != "" {
		g.ClientSecret = strings.TrimSpace(lookupEnv(g.ClientSecretEnv))
	}

	g.PrivateKey = strings.TrimSpace(g.PrivateKey)
	g.PrivateKeyFile = strings.TrimSpace(g.PrivateKeyFile)
	g.PrivateKeyEnv = strings.TrimSpace(g.PrivateKeyEnv)
	if g.PrivateKey == "" && g.PrivateKeyEnv != "" {
		g.PrivateKey = strings.TrimSpace(lookupEnv(g.PrivateKeyEnv))
	}

	g.APIBaseURL = strings.TrimSpace(g.APIBaseURL)
	if g.APIBaseURL == "" {
		g.APIBaseURL = DefaultGitHubAPIBaseURL
	} else if normalized, err := NormalizeAdvertiseURL(g.APIBaseURL); err == nil {
		g.APIBaseURL = normalized
	}

	g.WebBaseURL = strings.TrimSpace(g.WebBaseURL)
	if g.WebBaseURL == "" {
		g.WebBaseURL = DefaultGitHubWebBaseURL
	} else if normalized, err := NormalizeAdvertiseURL(g.WebBaseURL); err == nil {
		g.WebBaseURL = normalized
	}
}

func (g *GitHubConfig) validate() []error {
	var errs []error

	if g.TokenEnv != "" && g.Token == "" {
		errs = append(errs, fmt.Errorf("github.token_env names %s, which is unset or empty", g.TokenEnv))
	}

	if normalized, err := NormalizeAdvertiseURL(g.APIBaseURL); err != nil {
		errs = append(errs, fmt.Errorf("github.api_base_url: %w", err))
	} else if normalized != "" {
		g.APIBaseURL = normalized
	}

	if normalized, err := NormalizeAdvertiseURL(g.WebBaseURL); err != nil {
		errs = append(errs, fmt.Errorf("github.web_base_url: %w", err))
	} else if normalized != "" {
		g.WebBaseURL = normalized
	}

	if g.HasStaticApp() {
		_, appErrs := resolveGitHubAppSettings(*g)
		errs = append(errs, appErrs...)
	}

	return errs
}

// ResolveGitHubAppSettings validates and resolves static GitHub App configuration from YAML.
// Returns (nil, nil) when no static GitHub App fields are set.
func ResolveGitHubAppSettings(cfg GitHubConfig) (*GitHubAppSettings, error) {
	if !cfg.HasStaticApp() {
		return nil, nil
	}
	settings, errs := resolveGitHubAppSettings(cfg)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return settings, nil
}

func resolveGitHubAppSettings(cfg GitHubConfig) (*GitHubAppSettings, []error) {
	var errs []error

	appSlug := strings.TrimSpace(cfg.AppSlug)
	appName := strings.TrimSpace(cfg.AppName)
	appHTMLURL := strings.TrimSpace(cfg.AppHTMLURL)
	clientID := strings.TrimSpace(cfg.ClientID)
	clientSecret := strings.TrimSpace(cfg.ClientSecret)
	clientSecretEnv := strings.TrimSpace(cfg.ClientSecretEnv)
	privateKey := strings.TrimSpace(cfg.PrivateKey)
	privateKeyFile := strings.TrimSpace(cfg.PrivateKeyFile)
	privateKeyEnv := strings.TrimSpace(cfg.PrivateKeyEnv)

	if cfg.AppID <= 0 {
		errs = append(errs, errors.New("github.app_id must be a positive integer when configuring a static GitHub App"))
	}
	if appSlug == "" {
		errs = append(errs, errors.New("github.app_slug is required when configuring a static GitHub App"))
	}
	if appHTMLURL != "" {
		normalized, err := NormalizeAdvertiseURL(appHTMLURL)
		if err != nil {
			errs = append(errs, fmt.Errorf("github.app_html_url: %w", err))
		} else {
			appHTMLURL = normalized
		}
	}
	if clientID == "" {
		errs = append(errs, errors.New("github.client_id is required when configuring a static GitHub App"))
	}
	if clientSecret == "" {
		if clientSecretEnv != "" {
			errs = append(errs, fmt.Errorf("github.client_secret_env names %s, which is unset or empty", clientSecretEnv))
		} else {
			errs = append(errs, errors.New("github.client_secret or github.client_secret_env is required when configuring a static GitHub App"))
		}
	}

	var (
		resolvedPEM string
		parsedKey   *rsa.PrivateKey
	)
	switch {
	case privateKeyFile != "" && privateKeyEnv != "":
		errs = append(errs, errors.New("github.private_key_file and github.private_key_env cannot both be set"))
	case privateKeyFile != "" && privateKey != "":
		errs = append(errs, errors.New("github.private_key and github.private_key_file cannot both be set"))
	case privateKeyEnv != "" && privateKey == "":
		errs = append(errs, fmt.Errorf("github.private_key_env names %s, which is unset or empty", privateKeyEnv))
	case privateKey == "" && privateKeyFile == "":
		errs = append(errs, errors.New("github: one of private_key, private_key_file, or private_key_env is required when configuring a static GitHub App"))
	case privateKeyFile != "":
		rawPEM, readErr := readGitHubPrivateKeyFile(privateKeyFile)
		if readErr != nil {
			errs = append(errs, fmt.Errorf("github.private_key_file: %w", readErr))
		} else {
			key, parseErr := ParseGitHubPrivateKey(rawPEM)
			if parseErr != nil {
				errs = append(errs, fmt.Errorf("github.private_key_file: %w", parseErr))
			} else {
				resolvedPEM = normalizePEMText(rawPEM)
				parsedKey = key
			}
		}
	default:
		key, parseErr := ParseGitHubPrivateKey(privateKey)
		if parseErr != nil {
			errs = append(errs, fmt.Errorf("github.private_key: %w", parseErr))
		} else {
			resolvedPEM = normalizePEMText(privateKey)
			parsedKey = key
		}
	}

	if len(errs) > 0 {
		return nil, errs
	}

	if appName == "" {
		appName = appSlug
	}
	if appHTMLURL == "" {
		appHTMLURL = cfg.EffectiveWebBaseURL() + "/apps/" + appSlug
	}

	return &GitHubAppSettings{
		AppID:         cfg.AppID,
		Slug:          appSlug,
		Name:          appName,
		HTMLURL:       appHTMLURL,
		ClientID:      clientID,
		ClientSecret:  clientSecret,
		PrivateKeyPEM: resolvedPEM,
		PrivateKey:    parsedKey,
	}, nil
}

// ParseGitHubPrivateKey parses an unencrypted PKCS#1 or PKCS#8 PEM-encoded RSA private key
// suitable for signing GitHub App RS256 JWTs.
func ParseGitHubPrivateKey(raw string) (*rsa.PrivateKey, error) {
	normalized := normalizePEMText(raw)
	if normalized == "" {
		return nil, errors.New("private key is empty")
	}

	block, remainder := pem.Decode([]byte(normalized))
	if block == nil {
		return nil, errors.New("private key is not valid PEM")
	}
	if len(bytes.TrimSpace(remainder)) > 0 {
		return nil, errors.New("private key PEM must contain a single block without trailing data")
	}
	if len(block.Headers) > 0 {
		return nil, errors.New("encrypted or headered PEM private keys are not supported")
	}

	var rsaKey *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		parsed, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("private key is not a valid PKCS#1 RSA private key")
		}
		rsaKey = parsed
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("private key is not a valid PKCS#8 private key")
		}
		typed, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("private key must be an RSA private key, got %T", parsed)
		}
		rsaKey = typed
	default:
		return nil, fmt.Errorf("private key PEM block type %q must be RSA PRIVATE KEY or PRIVATE KEY", block.Type)
	}

	if rsaKey.N.BitLen() < minGitHubRSAKeyBits {
		return nil, fmt.Errorf("RSA private key must be at least %d bits (got %d)", minGitHubRSAKeyBits, rsaKey.N.BitLen())
	}
	if err := rsaKey.Validate(); err != nil {
		return nil, errors.New("RSA private key failed validation")
	}
	return rsaKey, nil
}

func readGitHubPrivateKeyFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory", path)
	}
	if info.Size() > maxGitHubPrivateKeyFileBytes {
		return "", fmt.Errorf("%q exceeds %d bytes", path, maxGitHubPrivateKeyFileBytes)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxGitHubPrivateKeyFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %q: %w", path, err)
	}
	if len(data) > maxGitHubPrivateKeyFileBytes {
		return "", fmt.Errorf("%q exceeds %d bytes", path, maxGitHubPrivateKeyFileBytes)
	}
	return string(data), nil
}
