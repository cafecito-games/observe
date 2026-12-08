// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cafecito-games/observe/internal/config"
)

// NotifierRegistry maps configured destination names to their Notifier implementations.
type NotifierRegistry struct {
	notifiers   map[string]Notifier
	names       []string
	defaultName string
}

// NewNotifierRegistry builds one Notifier per configured destination.
func NewNotifierRegistry(cfg config.AlertsConfig) (*NotifierRegistry, error) {
	source := cfg.Notifiers
	if len(source) == 0 {
		if cfg.Notifier == (config.NotifierConfig{}) {
			return nil, errors.New("alerts: at least one notifier destination must be configured")
		}
		singular := cfg.Notifier
		singular.Default = true
		source = map[string]config.NotifierConfig{
			config.DefaultNotifierName: singular,
		}
	} else if cfg.Notifier != (config.NotifierConfig{}) {
		if existing, ok := source[config.DefaultNotifierName]; !ok || existing != cfg.Notifier {
			return nil, errors.New("alerts: alerts.notifier conflicts with alerts.notifiers")
		}
	}

	names := make([]string, 0, len(source))
	for name := range source {
		names = append(names, name)
	}
	slices.Sort(names)

	var (
		errs         []error
		defaultNames []string
		built        = make(map[string]Notifier, len(source))
	)

	for _, name := range names {
		if !config.IsValidNotifierName(name) {
			errs = append(errs, fmt.Errorf("alerts: invalid notifier name %q", name))
			continue
		}

		notifierCfg := source[name]
		if notifierCfg.Default {
			defaultNames = append(defaultNames, name)
		}

		notifier, err := buildNotifier(name, notifierCfg)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		built[name] = notifier
	}

	switch len(defaultNames) {
	case 0:
		errs = append(errs, errors.New("alerts: notifier registry requires exactly one default destination (none configured)"))
	case 1:
	default:
		errs = append(errs, fmt.Errorf("alerts: notifier registry requires exactly one default destination (multiple configured: %s)", strings.Join(defaultNames, ", ")))
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return &NotifierRegistry{
		notifiers:   built,
		names:       names,
		defaultName: defaultNames[0],
	}, nil
}

// NewSingleNotifierRegistry wraps a single Notifier as the default destination.
// If notifier is nil, NoopNotifier is used.
func NewSingleNotifierRegistry(notifier Notifier) *NotifierRegistry {
	if notifier == nil {
		notifier = NoopNotifier{}
	}
	return &NotifierRegistry{
		notifiers: map[string]Notifier{
			config.DefaultNotifierName: notifier,
		},
		names:       []string{config.DefaultNotifierName},
		defaultName: config.DefaultNotifierName,
	}
}

// NewStaticNotifierRegistry builds a NotifierRegistry from pre-constructed Notifiers.
func NewStaticNotifierRegistry(defaultName string, notifiers map[string]Notifier) (*NotifierRegistry, error) {
	if len(notifiers) == 0 {
		return nil, errors.New("alerts: at least one notifier destination must be configured")
	}

	names := make([]string, 0, len(notifiers))
	for name := range notifiers {
		names = append(names, name)
	}
	slices.Sort(names)

	built := make(map[string]Notifier, len(notifiers))
	for _, name := range names {
		if !config.IsValidNotifierName(name) {
			return nil, fmt.Errorf("alerts: invalid notifier name %q", name)
		}
		n := notifiers[name]
		if n == nil {
			return nil, fmt.Errorf("alerts: notifier %q must not be nil", name)
		}
		built[name] = n
	}

	if _, ok := built[defaultName]; !ok {
		return nil, fmt.Errorf("alerts: default notifier %q is not in registry", defaultName)
	}

	return &NotifierRegistry{
		notifiers:   built,
		names:       names,
		defaultName: defaultName,
	}, nil
}

// Resolve returns the Notifier for name, or the default when name is empty.
// ok is false when name is non-empty and unknown.
func (r *NotifierRegistry) Resolve(name string) (Notifier, string, bool) {
	if r == nil {
		return nil, "", false
	}
	target := name
	if target == "" {
		target = r.defaultName
	}
	notifier, ok := r.notifiers[target]
	if !ok || notifier == nil {
		return nil, "", false
	}
	return notifier, target, true
}

// Names returns the configured destination names, sorted.
func (r *NotifierRegistry) Names() []string {
	if r == nil {
		return nil
	}
	return slices.Clone(r.names)
}

// Default returns the default destination's name.
func (r *NotifierRegistry) Default() string {
	if r == nil {
		return ""
	}
	return r.defaultName
}

func buildNotifier(name string, cfg config.NotifierConfig) (Notifier, error) {
	notifierType := strings.ToLower(strings.TrimSpace(cfg.Type))
	switch notifierType {
	case "noop":
		return NewNotifier(cfg), nil
	case "vox":
		mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
		switch mode {
		case "", "webhook":
		case "bot":
			if strings.TrimSpace(cfg.ChannelID) == "" {
				return nil, fmt.Errorf("alerts: notifier %q: channel_id is required in bot mode", name)
			}
		default:
			return nil, fmt.Errorf("alerts: notifier %q: unsupported vox notifier mode %q", name, cfg.Mode)
		}
		return NewNotifier(cfg), nil
	default:
		return nil, fmt.Errorf("alerts: notifier %q: unsupported notifier type %q", name, cfg.Type)
	}
}
