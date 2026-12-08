// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const (
	defaultProfileName   = "default"
	envObserveConfigFile = "OBSERVE_CONFIG_FILE"
)

type connectionProfile struct {
	URL   string `yaml:"url" json:"url"`
	Token string `yaml:"token,omitempty" json:"-"`
}

type connectionConfig struct {
	DefaultProfile string                       `yaml:"default_profile,omitempty"`
	Profiles       map[string]connectionProfile `yaml:"profiles"`
}

type connectionProfileSummary struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	TokenConfigured bool   `json:"token_configured"`
	Default         bool   `json:"default"`
}

func (app *cliApp) newConfigureCommand() *cobra.Command {
	var makeDefault bool
	cmd := &cobra.Command{
		Use:   "configure",
		Short: "Create or update a CLI connection profile",
		Long: "Create or update a connection profile in the Observe CLI config file.\n\n" +
			"Use --profile to write a named profile and --default to make it the profile used\n" +
			"when --profile is omitted. Omitted --url and --token values are\n" +
			"preserved when the profile already exists. Tokens are stored in a user-only file.",
		Example: "  observe configure --profile region-01 --default --url https://observe.example.com --token \"$OBSERVE_TOKEN\"\n" +
			"  observe configure --profile region-02 --url https://region-02.example.com --token \"$OBSERVE_TOKEN\"\n" +
			"  observe top --profile region-02",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.configureProfile(cmd, makeDefault)
		},
	}
	cmd.Flags().BoolVar(&makeDefault, "default", false, "Use this profile when --profile is omitted")

	cmd.AddCommand(&cobra.Command{
		Use:     "list",
		Aliases: []string{"list-profiles"},
		Short:   "List configured profiles without revealing tokens",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.listConnectionProfiles(cmd)
		},
	})

	return cmd
}

func (app *cliApp) configureProfile(cmd *cobra.Command, makeDefault bool) error {
	urlChanged := cmd.Flags().Changed("url")
	tokenChanged := cmd.Flags().Changed("token")
	if !urlChanged && !tokenChanged && !makeDefault {
		return usageError("configure requires --url, --token, and/or --default")
	}

	profileName := app.profile
	if !app.profileChosen {
		profileName = defaultProfileName
	}
	profileName, err := normalizeProfileName(profileName)
	if err != nil {
		return err
	}
	configPath, err := connectionConfigPath()
	if err != nil {
		return runtimeError(err)
	}
	cfg, err := loadConnectionConfig(configPath)
	if err != nil {
		return runtimeError(err)
	}

	profile, exists := cfg.Profiles[profileName]
	if urlChanged {
		profile.URL = strings.TrimSpace(app.url)
		if err := validateProfileURL(profile.URL); err != nil {
			return err
		}
	} else if !exists {
		return usageError("--url is required when creating profile %q", profileName)
	}
	if tokenChanged {
		profile.Token = strings.TrimSpace(app.token)
	}
	if err := validateConnectionProfile(profileName, profile); err != nil {
		return err
	}
	cfg.Profiles[profileName] = profile
	if makeDefault || cfg.DefaultProfile == "" {
		cfg.DefaultProfile = profileName
	}

	if err := writeConnectionConfig(configPath, cfg); err != nil {
		return runtimeError(err)
	}

	summary := connectionProfileSummary{
		Name:            profileName,
		URL:             profile.URL,
		TokenConfigured: profile.Token != "",
		Default:         cfg.DefaultProfile == profileName,
	}
	if app.jsonOutput {
		return app.writeJSON(cmd, summary)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Configured profile %q in %s\n", profileName, configPath)
	return runtimeError(err)
}

func (app *cliApp) listConnectionProfiles(cmd *cobra.Command) error {
	configPath, err := connectionConfigPath()
	if err != nil {
		return runtimeError(err)
	}
	cfg, err := loadConnectionConfig(configPath)
	if err != nil {
		return runtimeError(err)
	}

	names := make([]string, 0, len(cfg.Profiles))
	for name := range cfg.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	summaries := make([]connectionProfileSummary, 0, len(names))
	for _, name := range names {
		profile := cfg.Profiles[name]
		summaries = append(summaries, connectionProfileSummary{
			Name:            name,
			URL:             profile.URL,
			TokenConfigured: profile.Token != "",
			Default:         cfg.DefaultProfile == name,
		})
	}

	if app.jsonOutput {
		return app.writeJSON(cmd, map[string]any{"profiles": summaries})
	}
	if len(summaries) == 0 {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "No profiles configured.")
		return runtimeError(err)
	}
	for _, summary := range summaries {
		marker := " "
		if summary.Default {
			marker = "*"
		}
		tokenState := "not configured"
		if summary.TokenConfigured {
			tokenState = "configured"
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s\t%s\ttoken: %s\n", marker, summary.Name, summary.URL, tokenState); err != nil {
			return runtimeError(err)
		}
	}
	return nil
}

func (app *cliApp) applyConnectionProfile() error {
	if app.profileChosen && strings.TrimSpace(app.profile) == "" {
		return usageError("profile name must not be empty")
	}
	if app.urlOverride && app.tokenOverride && !app.profileChosen {
		return nil
	}

	configPath, err := connectionConfigPath()
	if err != nil {
		return runtimeError(err)
	}
	cfg, err := loadConnectionConfig(configPath)
	if err != nil {
		return runtimeError(err)
	}
	profileName := cfg.DefaultProfile
	if app.profileChosen {
		profileName = app.profile
	}
	if profileName == "" {
		return nil
	}
	profileName, err = normalizeProfileName(profileName)
	if err != nil {
		return err
	}
	profile, exists := cfg.Profiles[profileName]
	if !exists {
		if app.profileChosen {
			return usageError("profile %q is not configured; run `observe configure --profile %s --url <url>`", profileName, profileName)
		}
		return nil
	}
	if !app.urlOverride {
		app.url = profile.URL
	}
	if !app.tokenOverride {
		app.token = profile.Token
	}
	return nil
}

func connectionConfigPath() (string, error) {
	if configured := strings.TrimSpace(os.Getenv(envObserveConfigFile)); configured != "" {
		return configured, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config directory: %w", err)
	}
	return filepath.Join(dir, "observe", "config.yaml"), nil
}

func loadConnectionConfig(path string) (connectionConfig, error) {
	cfg := connectionConfig{Profiles: make(map[string]connectionProfile)}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read CLI config %q: %w", path, err)
	}

	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("decode CLI config %q: %w", path, err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = make(map[string]connectionProfile)
	}
	for name, profile := range cfg.Profiles {
		normalizedName, err := normalizeProfileName(name)
		if err != nil {
			return cfg, fmt.Errorf("decode CLI config %q: %w", path, err)
		}
		if normalizedName != name {
			return cfg, fmt.Errorf("decode CLI config %q: profile name %q has surrounding whitespace", path, name)
		}
		profile.URL = strings.TrimSpace(profile.URL)
		profile.Token = strings.TrimSpace(profile.Token)
		if err := validateConnectionProfile(name, profile); err != nil {
			return cfg, fmt.Errorf("decode CLI config %q: %w", path, err)
		}
		cfg.Profiles[name] = profile
	}
	if cfg.DefaultProfile != "" {
		defaultName, err := normalizeProfileName(cfg.DefaultProfile)
		if err != nil {
			return cfg, fmt.Errorf("decode CLI config %q: invalid default profile: %w", path, err)
		}
		if defaultName != cfg.DefaultProfile {
			return cfg, fmt.Errorf("decode CLI config %q: default profile has surrounding whitespace", path)
		}
		if _, exists := cfg.Profiles[defaultName]; !exists {
			return cfg, fmt.Errorf("decode CLI config %q: default profile %q is not defined", path, defaultName)
		}
	}
	return cfg, nil
}

func writeConnectionConfig(path string, cfg connectionConfig) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode CLI config: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create CLI config directory %q: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".config.yaml-*")
	if err != nil {
		return fmt.Errorf("create temporary CLI config: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("secure temporary CLI config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary CLI config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temporary CLI config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temporary CLI config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace CLI config %q: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("secure CLI config %q: %w", path, err)
	}
	return nil
}

func normalizeProfileName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", usageError("profile name must not be empty")
	}
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			continue
		}
		return "", usageError("invalid profile name %q: use letters, digits, hyphens, underscores, or periods", raw)
	}
	return name, nil
}

func validateConnectionProfile(name string, profile connectionProfile) error {
	if profile.URL == "" {
		return usageError("profile %q has no URL", name)
	}
	return validateProfileURL(profile.URL)
}

func validateProfileURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return usageError("invalid profile URL %q: expected an absolute http:// or https:// URL", raw)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return usageError("invalid profile URL %q: query strings and fragments are not supported", raw)
	}
	return nil
}
