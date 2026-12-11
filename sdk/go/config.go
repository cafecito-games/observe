// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	cryptorand "crypto/rand"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/internal/transport"
	"github.com/cafecito-games/observe/sdk/go/internal/wire"
)

// Version is this SDK's version. It is reported to the ingest server so that
// producers can be told apart in server-side diagnostics.
const Version = "0.1.0"

// Default configuration values applied when the corresponding Config field is
// left at its zero value.
const (
	DefaultQueueSize      = 1024
	DefaultBatchSize      = 100
	DefaultFlushInterval  = time.Second
	DefaultRequestTimeout = 10 * time.Second
	DefaultMaxAttempts    = 3
)

// Config configures a Client. Endpoint, ProjectID, and at least one of
// ProjectKey or CredentialProvider are required; every other field has a
// documented default.
type Config struct {
	// Endpoint is the absolute http or https URL of the Observe ingest
	// server, optionally including a reverse-proxy path prefix
	// (for example https://observe.example.com/telemetry). Only trailing
	// slashes are normalized. A URL without a host, or carrying userinfo, a
	// query string, or a fragment, is rejected.
	Endpoint string

	// ProjectID is the Observe project to ingest into. It must be non-empty
	// and must not contain a path separator, a control character, or a "."
	// or ".." segment.
	ProjectID string

	// ProjectKey is the project's configured public ingestion key for legacy
	// public-mode projects. It is not the private Query API bearer token, and
	// it never appears in an error, callback, or Stats value.
	//
	// At least one of ProjectKey or CredentialProvider must be set. When both
	// are set, the SDK sends both X-Sentry-Auth and Authorization: Bearer
	// headers to support zero-downtime migration from public to signed or
	// private ingest policies.
	ProjectKey string

	// CredentialProvider supplies refreshable bearer credentials sent in
	// Authorization: Bearer <token> for signed or private ingest projects.
	// At least one of ProjectKey or CredentialProvider must be set.
	CredentialProvider CredentialProvider

	// CredentialRefreshLeeway controls how far before IngestCredential.ExpiresAt
	// a cached credential is proactively refreshed. When CredentialProvider is
	// set and CredentialRefreshLeeway is zero, it defaults to
	// DefaultCredentialRefreshLeeway. Must not be negative, and must be zero
	// when CredentialProvider is nil.
	CredentialRefreshLeeway time.Duration

	// Service, ServerID, Environment, and Release are the common values
	// attached to every record, in the semantic fields the server promotes to
	// queryable columns. A per-record attribute or tag naming the same
	// semantic field overrides the configured value.
	Service     string
	ServerID    string
	Environment string
	Release     string

	// HTTPClient, when set, supplies the transport and timeouts used for
	// delivery. The value is cloned and redirects are disabled on the clone,
	// so the project key can never be forwarded to another origin. The
	// caller's client and its transport are never mutated or closed.
	//
	// Defaults to a private client using http.DefaultTransport.
	HTTPClient *http.Client

	// QueueSize bounds how many accepted records may await delivery,
	// counting both the records still queued and those in a batch the
	// client is currently delivering. A producer call that finds the queue
	// full returns ErrQueueFull and evicts nothing. Defaults to
	// DefaultQueueSize.
	QueueSize int

	// BatchSize bounds how many records are delivered in one envelope.
	// Defaults to DefaultBatchSize.
	BatchSize int

	// FlushInterval is how long a partial batch waits before being delivered.
	// Defaults to DefaultFlushInterval.
	FlushInterval time.Duration

	// RequestTimeout bounds one HTTP attempt, not the whole retry sequence.
	// Defaults to DefaultRequestTimeout.
	RequestTimeout time.Duration

	// MaxAttempts is the total number of delivery attempts per envelope,
	// including the first. Defaults to DefaultMaxAttempts.
	MaxAttempts int

	// OnError receives permanent asynchronous delivery failures after the
	// attempt budget is exhausted. It is invoked serially, outside every
	// internal lock, and a panic from it is recovered so the delivery worker
	// survives. Errors are redacted before they reach it.
	//
	// The callback runs after the failed batch is marked terminal, so a Flush
	// covering that batch may return before OnError has been invoked. Flush
	// returns the same failure, so neither path can miss it.
	OnError func(error)

	// clock, randReader, and sleep are unexported test hooks. Production code
	// always uses the real clock, crypto/rand, and a context-aware timer.
	clock      func() time.Time
	randReader io.Reader
	sleep      func(ctx context.Context, delay time.Duration) error
	random     func() float64
}

// Validate checks the configuration for errors without starting a delivery
// worker or allocating a transport or queue. On any configuration error it
// returns an ErrInvalidConfig-wrapping error, matching the validation
// performed by New.
func (c Config) Validate() error {
	_, err := resolveConfig(c)
	return err
}

// resolvedConfig is the validated, defaulted form of a Config.
type resolvedConfig struct {
	envelopeURL             string
	projectKey              string
	credentialProvider      CredentialProvider
	credentialRefreshLeeway time.Duration
	common                  wire.Common
	httpClient              *http.Client
	queueSize               int
	batchSize               int
	flushInterval           time.Duration
	requestTimeout          time.Duration
	maxAttempts             int
	onError                 func(error)

	clock      func() time.Time
	randReader io.Reader
	sleep      func(ctx context.Context, delay time.Duration) error
	random     func() float64
}

func resolveConfig(config Config) (resolvedConfig, error) {
	switch {
	case config.QueueSize < 0:
		return resolvedConfig{}, invalidConfig("QueueSize must not be negative")
	case config.BatchSize < 0:
		return resolvedConfig{}, invalidConfig("BatchSize must not be negative")
	case config.FlushInterval < 0:
		return resolvedConfig{}, invalidConfig("FlushInterval must not be negative")
	case config.RequestTimeout < 0:
		return resolvedConfig{}, invalidConfig("RequestTimeout must not be negative")
	case config.MaxAttempts < 0:
		return resolvedConfig{}, invalidConfig("MaxAttempts must not be negative")
	case config.CredentialRefreshLeeway < 0:
		return resolvedConfig{}, invalidConfig("CredentialRefreshLeeway must not be negative")
	}

	if fn, ok := config.CredentialProvider.(CredentialProviderFunc); ok && fn == nil {
		return resolvedConfig{}, invalidConfig("CredentialProvider must not be a nil CredentialProviderFunc")
	}
	if config.CredentialProvider == nil && config.CredentialRefreshLeeway > 0 {
		return resolvedConfig{}, invalidConfig("CredentialRefreshLeeway requires CredentialProvider")
	}

	envelopeURL, err := envelopeURL(config.Endpoint, config.ProjectID)
	if err != nil {
		return resolvedConfig{}, err
	}

	projectKey := strings.TrimSpace(config.ProjectKey)
	if projectKey == "" && config.CredentialProvider == nil {
		return resolvedConfig{}, invalidConfig("ProjectKey or CredentialProvider is required")
	}
	if projectKey != "" && (strings.ContainsAny(projectKey, "\r\n") || containsControl(projectKey)) {
		return resolvedConfig{}, invalidConfig("ProjectKey must not contain control characters")
	}

	var credentialRefreshLeeway time.Duration
	if config.CredentialProvider != nil {
		credentialRefreshLeeway = orDefaultDuration(config.CredentialRefreshLeeway, DefaultCredentialRefreshLeeway)
	}

	resolved := resolvedConfig{
		envelopeURL:             envelopeURL,
		projectKey:              projectKey,
		credentialProvider:      config.CredentialProvider,
		credentialRefreshLeeway: credentialRefreshLeeway,
		common: wire.Common{
			Service:     strings.TrimSpace(config.Service),
			ServerID:    strings.TrimSpace(config.ServerID),
			Environment: strings.TrimSpace(config.Environment),
			Release:     strings.TrimSpace(config.Release),
		},
		queueSize:      orDefaultInt(config.QueueSize, DefaultQueueSize),
		batchSize:      orDefaultInt(config.BatchSize, DefaultBatchSize),
		flushInterval:  orDefaultDuration(config.FlushInterval, DefaultFlushInterval),
		requestTimeout: orDefaultDuration(config.RequestTimeout, DefaultRequestTimeout),
		maxAttempts:    orDefaultInt(config.MaxAttempts, DefaultMaxAttempts),
		onError:        config.OnError,
		clock:          config.clock,
		randReader:     config.randReader,
		sleep:          config.sleep,
		random:         config.random,
	}

	if resolved.clock == nil {
		resolved.clock = func() time.Time { return time.Now().UTC() }
	}
	if resolved.randReader == nil {
		resolved.randReader = cryptorand.Reader
	}
	if resolved.batchSize > resolved.queueSize {
		resolved.batchSize = resolved.queueSize
	}

	resolved.httpClient = cloneHTTPClient(config.HTTPClient)
	return resolved, nil
}

// cloneHTTPClient copies a caller-owned client by value and disables redirects
// on the copy. The caller's client, transport, and cookie jar are left
// untouched.
func cloneHTTPClient(source *http.Client) *http.Client {
	if source == nil {
		return &http.Client{
			Transport:     http.DefaultTransport,
			CheckRedirect: transport.BlockRedirects,
		}
	}
	cloned := *source
	cloned.CheckRedirect = transport.BlockRedirects
	if cloned.Transport == nil {
		cloned.Transport = http.DefaultTransport
	}
	return &cloned
}

// envelopeURL validates the endpoint and project ID and returns the absolute
// compatibility-transport URL to post envelopes to.
func envelopeURL(endpoint, projectID string) (string, error) {
	trimmedEndpoint := strings.TrimSpace(endpoint)
	if trimmedEndpoint == "" {
		return "", invalidConfig("Endpoint must not be empty")
	}

	parsed, err := url.Parse(trimmedEndpoint)
	if err != nil {
		return "", invalidConfig("Endpoint %q is not a valid URL", endpoint)
	}
	switch parsed.Scheme {
	case "http", "https":
	default:
		return "", invalidConfig("Endpoint scheme must be http or https, got %q", parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", invalidConfig("Endpoint must include a host")
	}
	if parsed.User != nil {
		return "", invalidConfig("Endpoint must not contain userinfo")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return "", invalidConfig("Endpoint must not contain a query string")
	}
	if parsed.Fragment != "" {
		return "", invalidConfig("Endpoint must not contain a fragment")
	}

	if err := validateProjectID(projectID); err != nil {
		return "", err
	}

	// The prefix keeps its original escaping and the project ID is escaped
	// exactly once: Path carries the decoded form and RawPath the encoded one,
	// which is what url.URL.String reuses verbatim.
	escapedPath := strings.TrimRight(parsed.EscapedPath(), "/") + wire.EnvelopePath(projectID)
	decodedPath, err := url.PathUnescape(escapedPath)
	if err != nil {
		return "", invalidConfig("Endpoint path %q is not a valid URL path", parsed.Path)
	}
	parsed.Path = decodedPath
	parsed.RawPath = escapedPath
	return parsed.String(), nil
}

func validateProjectID(projectID string) error {
	if strings.TrimSpace(projectID) == "" {
		return invalidConfig("ProjectID must not be empty")
	}
	if projectID != strings.TrimSpace(projectID) {
		return invalidConfig("ProjectID must not have leading or trailing whitespace")
	}
	if strings.ContainsAny(projectID, `/\`) {
		return invalidConfig("ProjectID must not contain a path separator")
	}
	if containsControl(projectID) {
		return invalidConfig("ProjectID must not contain control characters")
	}
	if projectID == "." || projectID == ".." {
		return invalidConfig("ProjectID must not be %q", projectID)
	}
	return nil
}

func containsControl(value string) bool {
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return true
		}
	}
	return false
}

func orDefaultInt(value, fallback int) int {
	if value == 0 {
		return fallback
	}
	return value
}

func orDefaultDuration(value, fallback time.Duration) time.Duration {
	if value == 0 {
		return fallback
	}
	return value
}
