// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/cafecito-games/observe/server/internal/config"
)

// NotifierRegistryOption configures optional dependencies applied to built notifiers.
type NotifierRegistryOption func(*registryOptions)

type registryOptions struct {
	store      PushTargetStore
	logger     *slog.Logger
	httpClient *http.Client
}

// WithRegistryStore attaches a PushTargetStore to APNs notifiers built by the registry.
func WithRegistryStore(store PushTargetStore) NotifierRegistryOption {
	return func(options *registryOptions) {
		if store != nil {
			options.store = store
		}
	}
}

// WithRegistryLogger attaches a structured logger to APNs notifiers built by the registry.
func WithRegistryLogger(logger *slog.Logger) NotifierRegistryOption {
	return func(options *registryOptions) {
		if logger != nil {
			options.logger = logger
		}
	}
}

// WithRegistryHTTPClient overrides the HTTP client used by Discord and APNs notifiers built by the registry.
func WithRegistryHTTPClient(httpClient *http.Client) NotifierRegistryOption {
	return func(options *registryOptions) {
		if httpClient != nil {
			options.httpClient = httpClient
		}
	}
}

// NotifierRegistry maps configured destination names to their Notifier implementations.
type NotifierRegistry struct {
	notifiers   map[string]Notifier
	names       []string
	defaultName string
}

// NewNotifierRegistry builds one Notifier per configured destination.
func NewNotifierRegistry(cfg config.AlertsConfig, opts ...NotifierRegistryOption) (*NotifierRegistry, error) {
	var options registryOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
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

		notifier, err := buildNotifier(name, notifierCfg, options)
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

// BindDependencies attaches a PushTargetStore and logger to registered notifiers that accept them.
func (r *NotifierRegistry) BindDependencies(store PushTargetStore, logger *slog.Logger) {
	if r == nil {
		return
	}
	type dependencyBinder interface {
		BindDependencies(store PushTargetStore, logger *slog.Logger)
	}
	for _, name := range r.names {
		if binder, ok := r.notifiers[name].(dependencyBinder); ok {
			binder.BindDependencies(store, logger)
		}
	}
}

// Close gracefully drains and shuts down any stateful notifiers in the registry.
func (r *NotifierRegistry) Close(ctx context.Context) error {
	if r == nil {
		return nil
	}
	type notifierCloser interface {
		Close(ctx context.Context) error
	}
	var errs []error
	for _, name := range r.names {
		if closer, ok := r.notifiers[name].(notifierCloser); ok {
			if err := closer.Close(ctx); err != nil {
				errs = append(errs, fmt.Errorf("notifier %q: %w", name, err))
			}
		}
	}
	return errors.Join(errs...)
}

func buildNotifier(name string, cfg config.NotifierConfig, options registryOptions) (Notifier, error) {
	notifierType := strings.ToLower(strings.TrimSpace(cfg.Type))
	switch notifierType {
	case "noop":
		return NewNotifier(cfg), nil
	case "vox":
		cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
		voxOptions := make([]VoxOption, 0, 1)
		if options.httpClient != nil {
			voxOptions = append(voxOptions, WithVoxHTTPClient(options.httpClient))
		}
		// Resolving the Discord client here turns a bad webhook URL, a missing
		// token, or an unsupported mode into a startup failure rather than an
		// error on every notification once an alert finally fires.
		notifier, err := NewVoxNotifier(cfg, voxOptions...)
		if err != nil {
			return nil, fmt.Errorf("alerts: notifier %q: %w", name, err)
		}
		return notifier, nil
	case "apns":
		apnsOptions := make([]APNsOption, 0, 3)
		if options.store != nil {
			apnsOptions = append(apnsOptions, WithAPNsStore(options.store))
		}
		if options.logger != nil {
			apnsOptions = append(apnsOptions, WithAPNsLogger(options.logger))
		}
		if options.httpClient != nil {
			apnsOptions = append(apnsOptions, WithAPNsHTTPClient(options.httpClient))
		}
		notifier, err := NewAPNsNotifier(cfg, apnsOptions...)
		if err != nil {
			return nil, fmt.Errorf("alerts: notifier %q: %w", name, err)
		}
		return notifier, nil
	default:
		return nil, fmt.Errorf("alerts: notifier %q: unsupported notifier type %q", name, cfg.Type)
	}
}
