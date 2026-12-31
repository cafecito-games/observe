// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
)

const (
	DefaultIngestAddr             = ":8080"
	DefaultQueryAddr              = "127.0.0.1:8081"
	DefaultMaxEnvelopeBytes       = 20 << 20  // 20 MiB
	DefaultMaxAttachmentBytes     = 10 << 20  // 10 MiB
	DefaultMaxSymcacheBytes       = 256 << 20 // 256 MiB
	DefaultDataDir                = "./data"
	DefaultRetentionDays          = 14
	DefaultMaxSeriesPerProject    = 50000
	DefaultFlushInterval          = 500 * time.Millisecond
	DefaultAlertEvalInterval      = 15 * time.Second
	DefaultRepeatInterval         = time.Hour
	DefaultNotifierName           = "default"
	DefaultAPNsProductionEndpoint = "https://api.push.apple.com"
	DefaultAPNsSandboxEndpoint    = "https://api.sandbox.push.apple.com"

	// PushPlatformIOS identifies Apple's iOS and iPadOS APNs platform.
	PushPlatformIOS = "ios"
	// PushPlatformMacOS identifies Apple's native macOS APNs platform.
	PushPlatformMacOS       = "macos"
	DefaultGitHubAPIBaseURL = "https://api.github.com"
	DefaultGitHubWebBaseURL = "https://github.com"
	DefaultQueueSize        = 2048
	QueryAuthNone           = "none"

	// DefaultMaxInflightBytes bounds the total decoded envelope bytes the ingest
	// pipeline may hold across every project at once. Admission is byte-based
	// because a count-bounded queue of maximum-size envelopes would otherwise
	// allow queue_size * max_envelope_bytes of resident payload.
	DefaultMaxInflightBytes = 128 << 20 // 128 MiB

	// DefaultMaxProjectInflightBytes bounds the in-flight envelope bytes a single
	// project may hold, so one noisy or hostile DSN cannot consume the whole
	// global budget.
	DefaultMaxProjectInflightBytes = 32 << 20 // 32 MiB

	// DefaultMaxQueuedBytes bounds the decoded envelope bytes the storage writer
	// queue may hold before Ingest applies backpressure.
	DefaultMaxQueuedBytes = 128 << 20 // 128 MiB

	// DefaultMaxRequestBodyDuration bounds how long a client may take to deliver
	// a request body. It is generous enough for a large attachment on a slow
	// mobile link but still disconnects a peer that trickles bytes to hold a
	// connection open.
	DefaultMaxRequestBodyDuration = 60 * time.Second

	// DefaultMaxIngestConnections bounds simultaneously served ingest
	// connections. Further connections stay in the kernel backlog.
	DefaultMaxIngestConnections = 512

	// DefaultMaxEnvelopeItems bounds the item count in a single envelope.
	DefaultMaxEnvelopeItems = 1024

	// DefaultMaxEnvelopeRecords bounds the total decoded records (metrics, logs,
	// events, spans, and the rest) produced by a single envelope.
	DefaultMaxEnvelopeRecords = 20000

	// DefaultMaxEnvelopeJSONNodes bounds the JSON structure of one envelope,
	// summed across its items.
	//
	// Neither the item count nor the record count bounds decode memory, because
	// one item — or one record with a large enough attribute map — can carry
	// millions of tiny JSON values, and each costs roughly 86 bytes once decoded
	// into Go values. Measured expansion on such a payload is about 70x its wire
	// size, so a 20 MiB envelope could allocate over 1 GiB while every other
	// limit was satisfied.
	//
	// The budget is set from both sides, and the measured numbers are worth
	// stating because they are not intuitive. Decode costs between roughly 250
	// and 1000 bytes per node depending on shape. A full 20,000-record log
	// batch carrying ten attributes per record — the most demanding legitimate
	// shape, since max_envelope_records bounds the batch — is 680,000 nodes and
	// 160 MiB, so the budget cannot fall much below a million without refusing
	// ordinary traffic.
	//
	// At this value the worst shape satisfying every bound measures about
	// 820 MiB, against 1.4 GiB for the same wire size before any bound existed
	// and against no fixed ceiling at all as max_envelope_bytes grows. The gap
	// between 160 MiB and 820 MiB is not a missing bound: it is what allowing
	// 20,000 records with attributes costs, and closing it means lowering this
	// budget or max_envelope_records, which is a capacity decision rather than
	// a correctness one.
	//
	// Worst-case decode is this budget times the envelopes max_inflight_bytes
	// admits concurrently. Operators wanting a tighter ceiling should lower
	// this rather than max_envelope_bytes, because it is the structure and not
	// the size that costs the memory.
	DefaultMaxEnvelopeJSONNodes = 1000000

	// DefaultMaxEnvelopeJSONMembers bounds the members of any single JSON
	// object or array, and DefaultMaxEnvelopeJSONDepth the nesting.
	//
	// Width needs its own bound because node count alone does not predict cost:
	// measured decode runs about 86 bytes per node for an array of empty
	// objects but over 1000 for one object carrying hundreds of thousands of
	// members, since a single enormous map pays for oversized buckets and
	// repeated rehashing. One record with 300,000 attributes and 20,000 records
	// with ten attributes each have similar node counts and a fourfold
	// difference in cost, and only the width bound tells them apart.
	//
	// The default matches DefaultMaxEnvelopeRecords, which is the widest
	// collection an envelope legitimately needs: a full batch's item array. A
	// tighter value would refuse ordinary batches, since real telemetry carries
	// a handful of attributes per record but may carry many records.
	// Arrays are bounded at the widest collection an envelope legitimately
	// needs, a full batch's item array; objects are bounded far tighter because
	// that is where the expense concentrates. Real telemetry carries a handful
	// of attributes per record, and measured decode runs about 250 bytes per
	// node at ten attributes but over 1000 at a thousand, since a wider map
	// pays for repeated rehashing as it grows.
	DefaultMaxEnvelopeJSONObjectMembers = 512
	DefaultMaxEnvelopeJSONArrayElements = DefaultMaxEnvelopeRecords
	DefaultMaxEnvelopeJSONDepth         = 64

	// DefaultMaxAttachmentsTotalBytes bounds the combined size of every
	// attachment in a single envelope, which max_attachment_bytes alone does not.
	DefaultMaxAttachmentsTotalBytes = 20 << 20 // 20 MiB

	// DefaultMaxQueryWindow bounds the time span a single metric query may scan.
	DefaultMaxQueryWindow = 90 * 24 * time.Hour

	// DefaultMaxQueryMatchedSeries bounds how many metric series one query may
	// match before any partition work is done.
	DefaultMaxQueryMatchedSeries = 10000

	// DefaultMaxQueryPoints bounds the total points a single metric query may
	// materialize across all returned series.
	//
	// This also bounds the response body, so it is bracketed from both sides.
	// The floor is a 90-day query at a 1-minute step over a single series,
	// 129,600 points, which DefaultMaxQueryWindow implicitly permits. The
	// ceiling is the first-party client's own read limit
	// (client.DefaultMaxResponseBytes, 64 MiB): at the worst case measured by
	// TestDefaultQueryPointBudgetFitsClientResponseLimit — all 11 aggregations,
	// whose computed averages and quantiles need 17 significant digits, spread
	// across the DefaultMaxQueryMatchedSeries cap so every series header and
	// summary is paid for — a point costs about 323 bytes, putting this budget
	// at ~46 MiB, roughly 72% of the limit.
	//
	// The remaining headroom is deliberate rather than slack: label values are
	// caller-controlled and unbounded in length, so no fixed point budget can
	// prove a response fits. This is a design margin, not a guarantee.
	DefaultMaxQueryPoints = 150000

	// DefaultMaxLogFacetScanRows bounds how many log rows a single contextual
	// log-facet query may scan across partitions before failing closed.
	DefaultMaxLogFacetScanRows = 100000

	// DefaultMaxLogFacetDistinctValues bounds how many distinct (field, value)
	// pairs a single contextual log-facet query may materialize while scanning
	// before failing closed.
	DefaultMaxLogFacetDistinctValues = 10000

	// DefaultMaxTraceScanRows bounds how many transaction rows a single trace
	// summary or facet query may scan across partitions before failing closed.
	DefaultMaxTraceScanRows = 100000

	// DefaultMaxTraceMaterializedTraces bounds how many distinct trace IDs a
	// single trace summary or facet query may materialize before failing closed.
	DefaultMaxTraceMaterializedTraces = 10000

	// DefaultMaxTraceFacetDistinctValues bounds how many distinct (field, value)
	// pairs a single contextual trace-facet query may materialize before failing
	// closed.
	DefaultMaxTraceFacetDistinctValues = 10000

	// DefaultResumeDiskPercent is the percentage of storage.max_disk_bytes below
	// which a shedding server resumes accepting ingest when
	// storage.resume_disk_bytes is unset.
	DefaultResumeDiskPercent = 95

	// SelfTelemetryProjectID is the reserved project ID for Observe's built-in
	// self-telemetry project.
	SelfTelemetryProjectID = "0"

	// SelfTelemetryProjectSlug is the reserved project slug for Observe's
	// built-in self-telemetry project.
	SelfTelemetryProjectSlug = "observe"

	// UnknownProjectLabel is the reserved fallback project_id label used by
	// ingest self-telemetry when a request does not match a configured project.
	UnknownProjectLabel = "unknown"

	// DefaultSelfTelemetryInterval is the default self-ingest collection cadence.
	// 60s bounds storage and archive volume while remaining fine-grained enough
	// for alerting and dashboards.
	DefaultSelfTelemetryInterval = 60 * time.Second

	// MinSelfTelemetryInterval is the floor for self_telemetry.interval,
	// matching the 10-second metric rollup bucket width in storage.
	MinSelfTelemetryInterval = 10 * time.Second

	apnsIdentifierLength       = 10
	maxAPNsSigningKeyFileBytes = 64 << 10 // 64 KiB
)

var notifierNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// IsValidNotifierName reports whether name matches the allowed notifier destination pattern.
func IsValidNotifierName(name string) bool {
	return notifierNamePattern.MatchString(name)
}

// Config is the root configuration for Observe.
type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Storage       StorageConfig       `yaml:"storage"`
	SelfTelemetry SelfTelemetryConfig `yaml:"self_telemetry"`
	Projects      []ProjectConfig     `yaml:"projects"`
	Alerts        AlertsConfig        `yaml:"alerts"`
	GitHub        GitHubConfig        `yaml:"github"`
}

// SelfTelemetryConfig configures Observe's built-in self-telemetry pipeline.
type SelfTelemetryConfig struct {
	// Enabled controls whether the internal self-ingest ticker writes
	// self-telemetry series into local storage under the reserved observe
	// project (id "0"). Defaults to true when omitted; the reserved project
	// exists either way.
	Enabled *bool `yaml:"enabled"`

	// Interval is the cadence at which self-telemetry samples are collected
	// and written into local storage. Defaults to 60s and is clamped to a
	// floor of 10s (the metric rollup bucket width).
	Interval time.Duration `yaml:"interval"`
}

// IsEnabled reports whether internal self-telemetry ingestion is enabled.
func (s SelfTelemetryConfig) IsEnabled() bool {
	if s.Enabled == nil {
		return true
	}
	return *s.Enabled
}

// EffectiveInterval returns the collection cadence defaulted to 60s and
// clamped to at least MinSelfTelemetryInterval (10s).
func (s SelfTelemetryConfig) EffectiveInterval() time.Duration {
	interval := s.Interval
	if interval <= 0 {
		interval = DefaultSelfTelemetryInterval
	}
	if interval < MinSelfTelemetryInterval {
		return MinSelfTelemetryInterval
	}
	return interval
}

// SystemSelfTelemetryProject returns the synthesized reserved system project
// that holds Observe's own self-telemetry series.
func SystemSelfTelemetryProject() ProjectConfig {
	stripIP := true
	spanMetricsEnabled := false
	return ProjectConfig{
		ID:      SelfTelemetryProjectID,
		Slug:    SelfTelemetryProjectSlug,
		StripIP: &stripIP,
		System:  true,
		SpanMetrics: SpanMetricsConfig{
			Enabled: &spanMetricsEnabled,
		},
	}
}

// ServerConfig configures the split Ingest and Query HTTP servers.
type ServerConfig struct {
	IngestAddr    string `yaml:"ingest_addr"`
	QueryAddr     string `yaml:"query_addr"`
	QueryToken    string `yaml:"query_token"`
	QueryTokenEnv string `yaml:"query_token_env"`
	QueryAuth     string `yaml:"query_auth"`

	// QueryTailOriginPatterns lists browser origins permitted to open the Loki
	// live tail WebSocket. Empty means same-host origins only. A WebSocket
	// handshake is not subject to CORS, so this is the only cross-origin
	// control on that endpoint; set it only for a real browser client, and
	// never to "*" on a listener reachable from an operator's browser.
	QueryTailOriginPatterns []string `yaml:"query_tail_origin_patterns"`
	AdminToken              string   `yaml:"admin_token"`
	AdminTokenEnv           string   `yaml:"admin_token_env"`
	AdvertiseURL            string   `yaml:"advertise_url"`

	// EnrollmentAllowInsecureLoopback permits http:// enrollment URLs on a
	// loopback host, for local development only. LAN HTTP stays refused.
	EnrollmentAllowInsecureLoopback bool `yaml:"enrollment_allow_insecure_loopback"`

	TLSCertFile        string `yaml:"tls_cert_file"`
	TLSKeyFile         string `yaml:"tls_key_file"`
	TLSCertFingerprint string `yaml:"tls_cert_fingerprint"`
	MaxEnvelopeBytes   int64  `yaml:"max_envelope_bytes"`
	MaxAttachmentBytes int64  `yaml:"max_attachment_bytes"`
	MaxSymcacheBytes   int64  `yaml:"max_symcache_bytes"`
	QueueSize          int    `yaml:"queue_size"`

	// MaxInflightBytes and MaxProjectInflightBytes bound the decoded envelope
	// bytes held between the request body read and the handoff to storage,
	// globally and per project.
	MaxInflightBytes        int64 `yaml:"max_inflight_bytes"`
	MaxProjectInflightBytes int64 `yaml:"max_project_inflight_bytes"`

	// MaxRequestBodyDuration bounds how long a client may take to deliver a
	// request body. Zero selects DefaultMaxRequestBodyDuration; there is
	// deliberately no way to disable the deadline, because a slow-body peer
	// holding a connection open indefinitely is the exhaustion this bounds.
	MaxRequestBodyDuration time.Duration `yaml:"max_request_body_duration"`

	// MaxIngestConnections bounds simultaneously served ingest connections.
	// Zero selects DefaultMaxIngestConnections; as above, the limit cannot be
	// disabled, only raised.
	MaxIngestConnections int `yaml:"max_ingest_connections"`

	// Envelope shape limits applied during decoding.
	MaxEnvelopeItems             int   `yaml:"max_envelope_items"`
	MaxEnvelopeRecords           int   `yaml:"max_envelope_records"`
	MaxEnvelopeJSONNodes         int   `yaml:"max_envelope_json_nodes"`
	MaxEnvelopeJSONObjectMembers int   `yaml:"max_envelope_json_object_members"`
	MaxEnvelopeJSONArrayElements int   `yaml:"max_envelope_json_array_elements"`
	MaxEnvelopeJSONDepth         int   `yaml:"max_envelope_json_depth"`
	MaxAttachmentsTotalBytes     int64 `yaml:"max_attachments_total_bytes"`

	// IngestIngress configures optional instance-wide pre-decode request and
	// wire-byte budgets along with trusted reverse-proxy CIDRs/IPs.
	IngestIngress IngestIngressConfig `yaml:"ingest_ingress"`
}

// StorageConfig configures SQLite partitioning, retention, and optional S3 archival.
type StorageConfig struct {
	DataDir             string              `yaml:"data_dir"`
	RetentionDays       int                 `yaml:"retention_days"`
	MetricRollups       MetricRollupsConfig `yaml:"metric_rollups"`
	MaxSeriesPerProject int                 `yaml:"max_series_per_project"`
	FlushInterval       time.Duration       `yaml:"flush_interval"`
	Archive             ArchiveConfig       `yaml:"archive"`

	// CompactOnSeal repacks a daily partition when it is sealed, reclaiming the
	// space that ingest's random-order inserts leave in half-filled b-tree
	// pages: about 9% of a partition's size.
	//
	// It defaults to off because it is an operational trade, not a free win. A
	// repack writes a complete second copy of the partition before replacing
	// the original, so it needs roughly the partition's own size in free disk
	// while it runs and proceeds at around 200 MB/s. Nothing bounds a
	// partition's size but the ingest rate: a day of saturated ingest measured
	// 644 GiB, which would be a multi-hour rewrite needing 644 GiB spare.
	// Operators who know their daily partitions are modest can turn it on.
	CompactOnSeal bool `yaml:"compact_on_seal"`

	// MaxQueuedBytes bounds the decoded envelope bytes the writer queue may hold
	// before Ingest blocks. Zero uses DefaultMaxQueuedBytes.
	MaxQueuedBytes int64 `yaml:"max_queued_bytes"`

	// MaxDiskBytes stops accepting ingest when the data directory reaches or
	// exceeds this size. Zero disables the check, matching how rate limits
	// default to unlimited.
	MaxDiskBytes int64 `yaml:"max_disk_bytes"`

	// ResumeDiskBytes is the disk usage below which a server shedding ingest
	// for MaxDiskBytes resumes accepting envelopes. Defaults to 95% of
	// MaxDiskBytes when MaxDiskBytes is set and ResumeDiskBytes is omitted.
	ResumeDiskBytes int64 `yaml:"resume_disk_bytes"`

	// Query work budgets. A request that exceeds any of these is rejected rather
	// than served, because the expensive scan and aggregation happen before a
	// result limit could take effect.
	MaxQueryWindow              time.Duration `yaml:"max_query_window"`
	MaxQueryMatchedSeries       int           `yaml:"max_query_matched_series"`
	MaxQueryPoints              int           `yaml:"max_query_points"`
	MaxLogFacetScanRows         int           `yaml:"max_log_facet_scan_rows"`
	MaxLogFacetDistinctValues   int           `yaml:"max_log_facet_distinct_values"`
	MaxTraceScanRows            int           `yaml:"max_trace_scan_rows"`
	MaxTraceMaterializedTraces  int           `yaml:"max_trace_materialized_traces"`
	MaxTraceFacetDistinctValues int           `yaml:"max_trace_facet_distinct_values"`
}

// DefaultResumeDiskBytes returns the default resume threshold (95% of
// maxDiskBytes) without overflowing int64 for large budgets.
func DefaultResumeDiskBytes(maxDiskBytes int64) int64 {
	if maxDiskBytes <= 0 {
		return 0
	}
	resume := (maxDiskBytes/100)*DefaultResumeDiskPercent + ((maxDiskBytes%100)*DefaultResumeDiskPercent)/100
	if resume <= 0 {
		return 1
	}
	return resume
}

// EffectiveResumeDiskBytes returns the configured ResumeDiskBytes, defaulting to
// 95% of MaxDiskBytes when MaxDiskBytes is positive and ResumeDiskBytes is unset.
func (c StorageConfig) EffectiveResumeDiskBytes() int64 {
	if c.MaxDiskBytes <= 0 {
		return 0
	}
	if c.ResumeDiskBytes > 0 {
		return min(c.ResumeDiskBytes, c.MaxDiskBytes)
	}
	return DefaultResumeDiskBytes(c.MaxDiskBytes)
}

// ArchiveConfig configures optional zstd archival to S3-compatible Linode Object Storage.
type ArchiveConfig struct {
	Enabled             bool   `yaml:"enabled"`
	Endpoint            string `yaml:"endpoint"`
	Region              string `yaml:"region"`
	Bucket              string `yaml:"bucket"`
	Prefix              string `yaml:"prefix"`
	AccessKey           string `yaml:"access_key"`
	AccessKeyEnv        string `yaml:"access_key_env"`
	SecretKey           string `yaml:"secret_key"`
	SecretKeyEnv        string `yaml:"secret_key_env"`
	RequireBeforeDelete bool   `yaml:"require_before_delete"`
}

// RateLimitConfig specifies optional per-project ingestion budgets. Every field
// defaults to unlimited. Per-second budgets carry a burst capacity of several
// seconds of sustained rate so that ordinary SDK batching is not rejected.
type RateLimitConfig struct {
	MetricsPerSec int `yaml:"metrics_per_sec"`
	LogsPerSec    int `yaml:"logs_per_sec"`
	EventsPerMin  int `yaml:"events_per_min"`

	// BytesPerSec meters envelope wire bytes, which is what bounds attachment,
	// feedback, transaction, session, and client report volume: those item
	// types have no dedicated per-category bucket.
	BytesPerSec int `yaml:"bytes_per_sec"`

	// ItemsPerSec meters the total decoded records in an envelope across every
	// item category.
	ItemsPerSec int `yaml:"items_per_sec"`
}

// Configured reports whether any budget in the set is set to a finite value.
func (r RateLimitConfig) Configured() bool {
	return r.MetricsPerSec > 0 ||
		r.LogsPerSec > 0 ||
		r.EventsPerMin > 0 ||
		r.BytesPerSec > 0 ||
		r.ItemsPerSec > 0
}

// ProjectConfig defines one Sentry project accepted by Observe.
type ProjectConfig struct {
	ID                string                       `yaml:"id"`
	Slug              string                       `yaml:"slug"`
	System            bool                         `yaml:"-"`
	PublicKeys        []string                     `yaml:"public_keys"`
	PublicKeysEnv     []string                     `yaml:"public_keys_env"`
	UploadKeys        []string                     `yaml:"upload_keys"`
	UploadKeysEnv     []string                     `yaml:"upload_keys_env"`
	StripIP           *bool                        `yaml:"strip_ip"`
	AllowedOrigins    []string                     `yaml:"allowed_origins"`
	AllowedCategories *[]string                    `yaml:"allowed_categories"`
	RateLimits        RateLimitConfig              `yaml:"rate_limits"`
	IngressLimits     ProjectIngressLimitsConfig   `yaml:"ingress_limits"`
	IngestPolicy      IngestPolicyConfig           `yaml:"ingest_policy"`
	SubjectQuotas     ProjectSubjectQuotasConfig   `yaml:"subject_quotas"`
	IncidentControl   ProjectIncidentControlConfig `yaml:"incident_control"`
	QueueBudget       ProjectQueueBudgetConfig     `yaml:"queue_budget"`
	StorageQuota      ProjectStorageQuotaConfig    `yaml:"storage_quota"`
	MetricContract    *MetricContractConfig        `yaml:"metric_contract"`
	SpanMetrics       SpanMetricsConfig            `yaml:"span_metrics"`
	AnomalyQuarantine *AnomalyQuarantineConfig     `yaml:"anomaly_quarantine"`

	unresolvedUploadKeyEnvs []string
}

// ShouldStripIP reports whether IP scrubbing is enabled for the project (default true).
func (p ProjectConfig) ShouldStripIP() bool {
	if p.StripIP == nil {
		return true
	}
	return *p.StripIP
}

// HasCategoryPolicy reports whether the project configures an explicit envelope
// category allowlist (including an explicit empty deny-all list).
func (p ProjectConfig) HasCategoryPolicy() bool {
	return p.AllowedCategories != nil
}

// AllowsCategory reports whether the project permits the given canonical
// envelope category. When AllowedCategories is omitted (nil), all categories
// are allowed (legacy behavior).
func (p ProjectConfig) AllowsCategory(category string) bool {
	if p.AllowedCategories == nil {
		return true
	}
	if !IsValidEnvelopeCategory(category) {
		return false
	}
	return slices.Contains(*p.AllowedCategories, category)
}

// AllowedCategorySet validates and compiles the project's allowed_categories
// setting into a lookup set. It returns (nil, nil) when no category policy is
// configured, or a non-nil (possibly empty) set when a policy is active.
func (p ProjectConfig) AllowedCategorySet() (map[string]struct{}, error) {
	return BuildAllowedCategorySet(p.AllowedCategories)
}

// AlertsConfig configures rule evaluation and Discord notification via vox.
type AlertsConfig struct {
	EvalInterval time.Duration             `yaml:"eval_interval"`
	Notifier     NotifierConfig            `yaml:"notifier"`
	Notifiers    map[string]NotifierConfig `yaml:"notifiers"`
	Rules        []AlertRuleEntry          `yaml:"rules"`

	singularNotifierConflict bool
	singularNotifierApplied  bool
}

// IsValidPushPlatform reports whether platform is a supported APNs client platform.
func IsValidPushPlatform(platform string) bool {
	return platform == PushPlatformIOS || platform == PushPlatformMacOS
}

// NotifierConfig configures how alert notifications are delivered.
type NotifierConfig struct {
	Type               string            `yaml:"type"`                // vox | apns | noop
	Mode               string            `yaml:"mode"`                // webhook | bot
	WebhookURL         string            `yaml:"webhook_url"`         // direct override (tests)
	WebhookURLEnv      string            `yaml:"webhook_url_env"`     // env var carrying DISCORD_WEBHOOK_URL
	BotToken           string            `yaml:"bot_token"`           // direct override (tests)
	BotTokenEnv        string            `yaml:"bot_token_env"`       // env var carrying DISCORD_BOT_TOKEN
	ChannelID          string            `yaml:"channel_id"`          // required in bot mode
	KeyID              string            `yaml:"key_id"`              // 10-character Apple APNs key ID
	TeamID             string            `yaml:"team_id"`             // 10-character Apple Developer Team ID
	BundleID           string            `yaml:"bundle_id"`           // iOS app bundle ID for apns-topic (default for pre-upgrade devices)
	Topic              string            `yaml:"topic"`               // alias for bundle_id (iOS apns-topic)
	Topics             map[string]string `yaml:"topics"`              // per-platform APNs topics (ios, macos)
	SigningKey         string            `yaml:"signing_key"`         // inline or resolved ECDSA P-256 PKCS#8 PEM private key
	SigningKeyFile     string            `yaml:"signing_key_file"`    // path to ECDSA P-256 PKCS#8 .p8 PEM private key file
	SigningKeyEnv      string            `yaml:"signing_key_env"`     // env var carrying .p8 PEM private key
	ProductionEndpoint string            `yaml:"production_endpoint"` // optional APNs production base URL override
	SandboxEndpoint    string            `yaml:"sandbox_endpoint"`    // optional APNs sandbox base URL override
	Default            bool              `yaml:"default"`             // marks this destination as the default
}

// APNsSettings holds validated, resolved configuration for an APNs alert notifier.
type APNsSettings struct {
	KeyID              string
	TeamID             string
	Topic              string
	Topics             map[string]string
	SigningKey         *ecdsa.PrivateKey
	ProductionEndpoint string
	SandboxEndpoint    string
}

// TopicForPlatform resolves the APNs topic for the given device platform.
// An empty platform represents a pre-upgrade device row and resolves only to
// PushPlatformIOS; it never falls back to another platform's topic.
func (s APNsSettings) TopicForPlatform(platform string) (string, bool) {
	return resolveTopicFromMap(s.Topics, platform)
}

// APNsTopicForPlatform resolves the APNs topic configured on this notifier for
// the given device platform without loading signing key material. Returns
// ("", false) for non-APNs notifiers, malformed/conflicting topic configs, or
// platforms without a configured topic.
func (n NotifierConfig) APNsTopicForPlatform(platform string) (string, bool) {
	if strings.ToLower(strings.TrimSpace(n.Type)) != "apns" {
		return "", false
	}
	topics, errs := resolveAPNsTopics("", n)
	if len(errs) > 0 {
		return "", false
	}
	return resolveTopicFromMap(topics, platform)
}

// ResolveAPNsSettings validates and resolves APNs notifier configuration,
// reading any referenced environment variable or signing key file and verifying
// that the key is a valid unencrypted PKCS#8 ECDSA P-256 private key.
func ResolveAPNsSettings(notifier NotifierConfig, lookupEnv func(string) string) (APNsSettings, error) {
	settings, errs := validateAndResolveAPNs("", notifier, lookupEnv)
	if len(errs) > 0 {
		return APNsSettings{}, errors.Join(errs...)
	}
	return settings, nil
}

// ParseAPNsSigningKey parses an unencrypted PKCS#8 PEM-encoded ECDSA P-256 private key (.p8).
func ParseAPNsSigningKey(raw string) (*ecdsa.PrivateKey, error) {
	normalized := normalizePEMText(raw)
	if normalized == "" {
		return nil, errors.New("signing key is empty")
	}

	block, remainder := pem.Decode([]byte(normalized))
	if block == nil {
		return nil, errors.New("signing key is not valid PEM")
	}
	if len(bytes.TrimSpace(remainder)) > 0 {
		return nil, errors.New("signing key PEM must contain a single block without trailing data")
	}
	if block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("signing key PEM block type %q must be PRIVATE KEY", block.Type)
	}
	if len(block.Headers) > 0 {
		return nil, errors.New("encrypted or headered PEM private keys are not supported")
	}

	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("signing key is not a valid PKCS#8 private key")
	}
	ecKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("signing key must be an ECDSA private key, got %T", parsed)
	}
	if ecKey.Curve != elliptic.P256() {
		return nil, fmt.Errorf("signing key must use ECDSA P-256 curve (got %s)", ecKey.Curve.Params().Name)
	}
	if _, err := ecKey.ECDH(); err != nil {
		return nil, errors.New("signing key is not a valid ECDSA P-256 private key")
	}
	return ecKey, nil
}

// IsZero reports whether every field of the notifier configuration is unset.
func (n NotifierConfig) IsZero() bool {
	return n.Type == "" &&
		n.Mode == "" &&
		n.WebhookURL == "" &&
		n.WebhookURLEnv == "" &&
		n.BotToken == "" &&
		n.BotTokenEnv == "" &&
		n.ChannelID == "" &&
		n.KeyID == "" &&
		n.TeamID == "" &&
		n.BundleID == "" &&
		n.Topic == "" &&
		len(n.Topics) == 0 &&
		n.SigningKey == "" &&
		n.SigningKeyFile == "" &&
		n.SigningKeyEnv == "" &&
		n.ProductionEndpoint == "" &&
		n.SandboxEndpoint == "" &&
		!n.Default
}

// Equal reports whether two notifier configurations hold identical settings.
func (n NotifierConfig) Equal(other NotifierConfig) bool {
	return n.Type == other.Type &&
		n.Mode == other.Mode &&
		n.WebhookURL == other.WebhookURL &&
		n.WebhookURLEnv == other.WebhookURLEnv &&
		n.BotToken == other.BotToken &&
		n.BotTokenEnv == other.BotTokenEnv &&
		n.ChannelID == other.ChannelID &&
		n.KeyID == other.KeyID &&
		n.TeamID == other.TeamID &&
		n.BundleID == other.BundleID &&
		n.Topic == other.Topic &&
		maps.Equal(n.Topics, other.Topics) &&
		n.SigningKey == other.SigningKey &&
		n.SigningKeyFile == other.SigningKeyFile &&
		n.SigningKeyEnv == other.SigningKeyEnv &&
		n.ProductionEndpoint == other.ProductionEndpoint &&
		n.SandboxEndpoint == other.SandboxEndpoint &&
		n.Default == other.Default
}

func (n NotifierConfig) clone() NotifierConfig {
	cloned := n
	if n.Topics != nil {
		cloned.Topics = maps.Clone(n.Topics)
	}
	return cloned
}

func (n NotifierConfig) isZero() bool {
	return n.IsZero()
}

// AlertRuleEntry defines a single declarative alert rule.
type AlertRuleEntry struct {
	ID             string            `yaml:"id"`
	Type           string            `yaml:"type"`                       // metric_threshold | log_rate | new_issue | absence
	Severity       string            `yaml:"severity" json:",omitempty"` // critical | warning | info
	Project        string            `yaml:"project" json:",omitempty"`
	Metric         string            `yaml:"metric" json:",omitempty"`
	Agg            string            `yaml:"agg" json:",omitempty"`
	Window         time.Duration     `yaml:"window" json:",omitempty"`
	Where          map[string]string `yaml:"where" json:",omitempty"`
	GroupBy        []string          `yaml:"group_by" json:",omitempty"`
	Op             string            `yaml:"op" json:",omitempty"` // >, >=, <, <=, ==
	Threshold      float64           `yaml:"threshold" json:",omitempty"`
	Levels         []string          `yaml:"levels" json:",omitempty"`
	Service        string            `yaml:"service" json:",omitempty"`
	ServerID       string            `yaml:"server_id" json:",omitempty"`
	Search         string            `yaml:"q" json:",omitempty"`
	For            time.Duration     `yaml:"for" json:",omitempty"`
	RepeatInterval time.Duration     `yaml:"repeat_interval" json:",omitempty"`
	NotifyResolved bool              `yaml:"notify_resolved" json:",omitempty"`
	Notify         string            `yaml:"notify" json:",omitempty"`
	MentionRoleID  string            `yaml:"mention_role_id" json:",omitempty"`
}

// ApplyAlertRuleDefaults populates default severity, repeat_interval, and window
// on a single alert rule when those fields are unset.
func ApplyAlertRuleDefaults(rule *AlertRuleEntry) {
	if rule == nil {
		return
	}
	if rule.Severity == "" {
		rule.Severity = "warning"
	}
	if rule.RepeatInterval == 0 {
		rule.RepeatInterval = DefaultRepeatInterval
	}
	if rule.Window == 0 && (rule.Type == "metric_threshold" || rule.Type == "log_rate") {
		rule.Window = time.Minute
	}
}

// ValidateAlertRules validates a slice of alert rules. When destinations is
// non-nil, every rule with a non-empty notify field must name one of the
// provided destinations; when destinations is nil, destination existence checks
// are skipped (used by offline CLI validation). qualify, when non-empty, is the
// owning ruleset name included in error messages. When strictRuleIDs is true
// (used for submitted alerts.yaml rule sets), rule IDs must not contain '/' and
// must match the identifier pattern; when false (legacy observe.yaml rules),
// only non-empty and unique IDs are required so existing deployments do not break.
func ValidateAlertRules(rules []AlertRuleEntry, destinations []string, qualify string, strictRuleIDs bool) error {
	var errs []error

	var destSet map[string]struct{}
	var sortedDestinations []string
	if destinations != nil {
		destSet = make(map[string]struct{}, len(destinations))
		for _, dest := range destinations {
			if _, exists := destSet[dest]; !exists {
				destSet[dest] = struct{}{}
				sortedDestinations = append(sortedDestinations, dest)
			}
		}
		slices.Sort(sortedDestinations)
	}

	seenRules := make(map[string]struct{}, len(rules))
	for index, rule := range rules {
		indexLabel := alertRuleIndexLabel(qualify, index)
		if strings.TrimSpace(rule.ID) == "" {
			errs = append(errs, fmt.Errorf("%s: id is required", indexLabel))
			continue
		}
		if strictRuleIDs {
			if strings.Contains(rule.ID, "/") {
				errs = append(errs, fmt.Errorf("%s: rule id %q must not contain '/'", indexLabel, rule.ID))
			} else if !IsValidNotifierName(rule.ID) {
				errs = append(errs, fmt.Errorf("%s: invalid rule id %q (must match %s)", indexLabel, rule.ID, notifierNamePattern.String()))
			}
		}
		if _, exists := seenRules[rule.ID]; exists {
			errs = append(errs, fmt.Errorf("%s: duplicate rule id %q", indexLabel, rule.ID))
		}
		seenRules[rule.ID] = struct{}{}

		label := alertRuleLabel(qualify, rule.ID)
		if destSet != nil && rule.Notify != "" {
			if _, exists := destSet[rule.Notify]; !exists {
				if len(sortedDestinations) > 0 {
					errs = append(errs, fmt.Errorf("%s: notify %q is not a configured notifier (valid: %s)", label, rule.Notify, strings.Join(sortedDestinations, ", ")))
				} else {
					errs = append(errs, fmt.Errorf("%s: notify %q is not a configured notifier (none configured)", label, rule.Notify))
				}
			}
		}

		if rule.Window < 0 {
			errs = append(errs, fmt.Errorf("%s: window must not be negative", label))
		}
		if rule.For < 0 {
			errs = append(errs, fmt.Errorf("%s: for must not be negative", label))
		}
		if rule.RepeatInterval < 0 {
			errs = append(errs, fmt.Errorf("%s: repeat_interval must not be negative", label))
		}

		switch rule.Type {
		case "metric_threshold":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("%s: metric is required", label))
			}
			if rule.Agg == "" {
				errs = append(errs, fmt.Errorf("%s: agg is required", label))
			}
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("%s: invalid op %q", label, rule.Op))
			}
		case "log_rate":
			if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, rule.Op) {
				errs = append(errs, fmt.Errorf("%s: invalid op %q", label, rule.Op))
			}
		case "new_issue":
		case "absence":
			if rule.Metric == "" {
				errs = append(errs, fmt.Errorf("%s: metric is required for absence rule", label))
			}
		default:
			errs = append(errs, fmt.Errorf("%s: unknown rule type %q", label, rule.Type))
		}
	}

	return errors.Join(errs...)
}

func alertRuleIndexLabel(qualify string, index int) string {
	if qualify != "" {
		return fmt.Sprintf("ruleset %q rules[%d]", qualify, index)
	}
	return fmt.Sprintf("alerts.rules[%d]", index)
}

func alertRuleLabel(qualify, ruleID string) string {
	if qualify != "" {
		return fmt.Sprintf("alerts.rules[%s/%s]", qualify, ruleID)
	}
	return fmt.Sprintf("alerts.rules[%s]", ruleID)
}

// Load reads and validates a YAML configuration file, resolving secret env vars.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return Parse(data, os.Getenv)
}

// Parse parses YAML bytes, resolves secrets using lookupEnv, applies defaults, and validates.
func Parse(data []byte, lookupEnv func(string) string) (*Config, error) {
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}
	if err := validateSpanMetricsYAML(data); err != nil {
		return nil, err
	}
	if err := validateMetricRollupsYAML(data); err != nil {
		return nil, err
	}
	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}
	if err := validateAllowedCategoriesYAML(data); err != nil {
		return nil, err
	}
	markExplicitSubjectQuotasYAML(data, &cfg)
	if err := validateIncidentControlYAML(data); err != nil {
		return nil, err
	}

	cfg.applyDefaults(lookupEnv)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults(lookupEnv func(string) string) {
	if c.Server.IngestAddr == "" {
		c.Server.IngestAddr = DefaultIngestAddr
	}
	if c.Server.QueryAddr == "" {
		c.Server.QueryAddr = DefaultQueryAddr
	}
	c.Server.QueryToken = strings.TrimSpace(c.Server.QueryToken)
	c.Server.QueryTokenEnv = strings.TrimSpace(c.Server.QueryTokenEnv)
	c.Server.QueryAuth = strings.TrimSpace(c.Server.QueryAuth)
	if c.Server.QueryToken == "" && c.Server.QueryTokenEnv != "" {
		c.Server.QueryToken = strings.TrimSpace(lookupEnv(c.Server.QueryTokenEnv))
	}
	c.Server.AdminToken = strings.TrimSpace(c.Server.AdminToken)
	c.Server.AdminTokenEnv = strings.TrimSpace(c.Server.AdminTokenEnv)
	if c.Server.AdminToken == "" && c.Server.AdminTokenEnv != "" {
		c.Server.AdminToken = strings.TrimSpace(lookupEnv(c.Server.AdminTokenEnv))
	}
	c.Server.AdvertiseURL = strings.TrimSpace(c.Server.AdvertiseURL)
	if normalized, err := NormalizeAdvertiseURL(c.Server.AdvertiseURL); err == nil {
		c.Server.AdvertiseURL = normalized
	}
	c.Server.TLSCertFile = strings.TrimSpace(c.Server.TLSCertFile)
	c.Server.TLSKeyFile = strings.TrimSpace(c.Server.TLSKeyFile)
	c.Server.TLSCertFingerprint = strings.TrimSpace(c.Server.TLSCertFingerprint)
	if normalized, err := NormalizeCertFingerprint(c.Server.TLSCertFingerprint); err == nil {
		c.Server.TLSCertFingerprint = normalized
	}
	if c.Server.MaxEnvelopeBytes <= 0 {
		c.Server.MaxEnvelopeBytes = DefaultMaxEnvelopeBytes
	}
	if c.Server.MaxAttachmentBytes <= 0 {
		c.Server.MaxAttachmentBytes = DefaultMaxAttachmentBytes
	}
	if c.Server.MaxSymcacheBytes == 0 {
		c.Server.MaxSymcacheBytes = DefaultMaxSymcacheBytes
	}
	if c.Server.QueueSize <= 0 {
		c.Server.QueueSize = DefaultQueueSize
	}
	if c.Server.MaxInflightBytes <= 0 {
		c.Server.MaxInflightBytes = DefaultMaxInflightBytes
	}
	if c.Server.MaxProjectInflightBytes <= 0 {
		c.Server.MaxProjectInflightBytes = DefaultMaxProjectInflightBytes
	}
	if c.Server.MaxRequestBodyDuration == 0 {
		c.Server.MaxRequestBodyDuration = DefaultMaxRequestBodyDuration
	}
	if c.Server.MaxIngestConnections == 0 {
		c.Server.MaxIngestConnections = DefaultMaxIngestConnections
	}
	if c.Server.MaxEnvelopeItems <= 0 {
		c.Server.MaxEnvelopeItems = DefaultMaxEnvelopeItems
	}
	if c.Server.MaxEnvelopeRecords <= 0 {
		c.Server.MaxEnvelopeRecords = DefaultMaxEnvelopeRecords
	}
	if c.Server.MaxEnvelopeJSONNodes <= 0 {
		c.Server.MaxEnvelopeJSONNodes = DefaultMaxEnvelopeJSONNodes
	}
	if c.Server.MaxEnvelopeJSONObjectMembers <= 0 {
		c.Server.MaxEnvelopeJSONObjectMembers = DefaultMaxEnvelopeJSONObjectMembers
	}
	if c.Server.MaxEnvelopeJSONArrayElements <= 0 {
		c.Server.MaxEnvelopeJSONArrayElements = DefaultMaxEnvelopeJSONArrayElements
	}
	if c.Server.MaxEnvelopeJSONDepth <= 0 {
		c.Server.MaxEnvelopeJSONDepth = DefaultMaxEnvelopeJSONDepth
	}
	if c.Server.MaxAttachmentsTotalBytes <= 0 {
		c.Server.MaxAttachmentsTotalBytes = DefaultMaxAttachmentsTotalBytes
	}

	if c.Storage.DataDir == "" {
		c.Storage.DataDir = DefaultDataDir
	}
	if c.Storage.RetentionDays <= 0 {
		c.Storage.RetentionDays = DefaultRetentionDays
	}
	c.Storage.MetricRollups.applyDefaults(c.Storage.RetentionDays)
	if c.Storage.MaxSeriesPerProject <= 0 {
		c.Storage.MaxSeriesPerProject = DefaultMaxSeriesPerProject
	}
	if c.Storage.FlushInterval <= 0 {
		c.Storage.FlushInterval = DefaultFlushInterval
	}
	if c.Storage.MaxQueuedBytes <= 0 {
		c.Storage.MaxQueuedBytes = DefaultMaxQueuedBytes
	}
	if c.Storage.MaxDiskBytes > 0 && c.Storage.ResumeDiskBytes == 0 {
		c.Storage.ResumeDiskBytes = DefaultResumeDiskBytes(c.Storage.MaxDiskBytes)
	}
	if c.Storage.MaxQueryWindow <= 0 {
		c.Storage.MaxQueryWindow = c.Storage.EffectiveMaxQueryWindow()
	}
	if c.Storage.MaxQueryMatchedSeries <= 0 {
		c.Storage.MaxQueryMatchedSeries = DefaultMaxQueryMatchedSeries
	}
	if c.Storage.MaxQueryPoints <= 0 {
		c.Storage.MaxQueryPoints = DefaultMaxQueryPoints
	}
	if c.Storage.MaxLogFacetScanRows == 0 {
		c.Storage.MaxLogFacetScanRows = DefaultMaxLogFacetScanRows
	}
	if c.Storage.MaxLogFacetDistinctValues == 0 {
		c.Storage.MaxLogFacetDistinctValues = DefaultMaxLogFacetDistinctValues
	}
	if c.Storage.MaxTraceScanRows == 0 {
		c.Storage.MaxTraceScanRows = DefaultMaxTraceScanRows
	}
	if c.Storage.MaxTraceMaterializedTraces == 0 {
		c.Storage.MaxTraceMaterializedTraces = DefaultMaxTraceMaterializedTraces
	}
	if c.Storage.MaxTraceFacetDistinctValues == 0 {
		c.Storage.MaxTraceFacetDistinctValues = DefaultMaxTraceFacetDistinctValues
	}
	if c.Storage.Archive.AccessKey == "" && c.Storage.Archive.AccessKeyEnv != "" {
		c.Storage.Archive.AccessKey = strings.TrimSpace(lookupEnv(c.Storage.Archive.AccessKeyEnv))
	}
	if c.Storage.Archive.SecretKey == "" && c.Storage.Archive.SecretKeyEnv != "" {
		c.Storage.Archive.SecretKey = strings.TrimSpace(lookupEnv(c.Storage.Archive.SecretKeyEnv))
	}

	if c.SelfTelemetry.Enabled == nil {
		enabled := true
		c.SelfTelemetry.Enabled = &enabled
	}
	if c.SelfTelemetry.Interval == 0 {
		c.SelfTelemetry.Interval = DefaultSelfTelemetryInterval
	}
	if c.SelfTelemetry.Interval > 0 && c.SelfTelemetry.Interval < MinSelfTelemetryInterval {
		c.SelfTelemetry.Interval = MinSelfTelemetryInterval
	}

	hasSystemSelfTelemetry := false
	hasReservedProjectCollision := false
	for index := range c.Projects {
		project := &c.Projects[index]
		if project.Slug == "" {
			project.Slug = project.ID
		}
		if project.System {
			hasSystemSelfTelemetry = true
		} else if strings.TrimSpace(project.ID) == SelfTelemetryProjectID ||
			strings.EqualFold(strings.TrimSpace(project.Slug), SelfTelemetryProjectSlug) {
			hasReservedProjectCollision = true
		}
		for _, envName := range project.PublicKeysEnv {
			if value := strings.TrimSpace(lookupEnv(envName)); value != "" {
				if !slices.Contains(project.PublicKeys, value) {
					project.PublicKeys = append(project.PublicKeys, value)
				}
			}
		}
		normalizedUploadKeys := make([]string, 0, len(project.UploadKeys)+len(project.UploadKeysEnv))
		for _, key := range project.UploadKeys {
			if trimmed := strings.TrimSpace(key); trimmed != "" && !slices.Contains(normalizedUploadKeys, trimmed) {
				normalizedUploadKeys = append(normalizedUploadKeys, trimmed)
			}
		}
		project.unresolvedUploadKeyEnvs = nil
		for _, rawEnvName := range project.UploadKeysEnv {
			envName := strings.TrimSpace(rawEnvName)
			if envName == "" {
				continue
			}
			value := strings.TrimSpace(lookupEnv(envName))
			if value == "" {
				project.unresolvedUploadKeyEnvs = append(project.unresolvedUploadKeyEnvs, envName)
				continue
			}
			if !slices.Contains(normalizedUploadKeys, value) {
				normalizedUploadKeys = append(normalizedUploadKeys, value)
			}
		}
		project.UploadKeys = normalizedUploadKeys
		applyIngestPolicyDefaults(&project.IngestPolicy, lookupEnv)
		project.applyIsolationDefaults()
		project.MetricContract.applyDefaults()
		project.SpanMetrics.applyDefaults()
		project.AnomalyQuarantine.applyDefaults()
	}
	if !hasSystemSelfTelemetry && !hasReservedProjectCollision {
		c.Projects = append(c.Projects, SystemSelfTelemetryProject())
	}

	if c.Alerts.EvalInterval <= 0 {
		c.Alerts.EvalInterval = DefaultAlertEvalInterval
	}
	hasSingularNotifier := !c.Alerts.Notifier.isZero()
	_, hasDefaultKey := c.Alerts.Notifiers[DefaultNotifierName]

	if hasSingularNotifier && hasDefaultKey {
		c.Alerts.singularNotifierConflict = true
		applyNotifierDefaults(&c.Alerts.Notifier, lookupEnv, "vox")
	} else if hasSingularNotifier {
		applyNotifierDefaults(&c.Alerts.Notifier, lookupEnv, "vox")
		c.Alerts.Notifier.Default = true
		if c.Alerts.Notifiers == nil {
			c.Alerts.Notifiers = make(map[string]NotifierConfig, 1)
		}
		c.Alerts.Notifiers[DefaultNotifierName] = c.Alerts.Notifier.clone()
		c.Alerts.singularNotifierApplied = true
	} else if len(c.Alerts.Notifiers) == 0 {
		defaultType := "noop"
		if len(c.Alerts.Rules) > 0 {
			defaultType = "vox"
		}
		applyNotifierDefaults(&c.Alerts.Notifier, lookupEnv, defaultType)
		c.Alerts.Notifier.Default = true
		c.Alerts.Notifiers = map[string]NotifierConfig{
			DefaultNotifierName: c.Alerts.Notifier.clone(),
		}
		c.Alerts.singularNotifierApplied = true
	}

	for name, notifier := range c.Alerts.Notifiers {
		applyNotifierDefaults(&notifier, lookupEnv, "vox")
		c.Alerts.Notifiers[name] = notifier
	}

	for index := range c.Alerts.Rules {
		ApplyAlertRuleDefaults(&c.Alerts.Rules[index])
	}

	c.GitHub.applyDefaults(lookupEnv)
}

// Validate checks all configuration invariants and fails closed on errors.
func (c *Config) Validate() error {
	var errs []error

	queryAuth := strings.TrimSpace(c.Server.QueryAuth)
	queryToken := strings.TrimSpace(c.Server.QueryToken)
	queryTokenEnv := strings.TrimSpace(c.Server.QueryTokenEnv)
	switch queryAuth {
	case "":
		if queryToken == "" {
			if queryTokenEnv != "" {
				errs = append(errs, fmt.Errorf("server.query_token_env names %s, which is unset or empty", queryTokenEnv))
			} else {
				errs = append(errs, errors.New("server.query_token or server.query_token_env is required (or set server.query_auth: none to disable query authentication)"))
			}
		}
	case QueryAuthNone:
		if queryToken != "" || queryTokenEnv != "" {
			errs = append(errs, errors.New(`server.query_auth cannot be "none" when server.query_token or server.query_token_env is set`))
		}
	default:
		errs = append(errs, fmt.Errorf("server.query_auth %q must be empty or %q", queryAuth, QueryAuthNone))
	}

	adminToken := strings.TrimSpace(c.Server.AdminToken)
	adminTokenEnv := strings.TrimSpace(c.Server.AdminTokenEnv)
	if adminToken == "" && adminTokenEnv != "" {
		errs = append(errs, fmt.Errorf("server.admin_token_env names %s, which is unset or empty", adminTokenEnv))
	}

	if normalized, err := NormalizeAdvertiseURL(c.Server.AdvertiseURL); err != nil {
		errs = append(errs, fmt.Errorf("server.advertise_url: %w", err))
	} else {
		c.Server.AdvertiseURL = normalized
	}

	certFile := strings.TrimSpace(c.Server.TLSCertFile)
	keyFile := strings.TrimSpace(c.Server.TLSKeyFile)
	if (certFile == "") != (keyFile == "") {
		errs = append(errs, errors.New("server.tls_cert_file and server.tls_key_file must both be set when configuring TLS"))
	}

	if normalized, err := NormalizeCertFingerprint(c.Server.TLSCertFingerprint); err != nil {
		errs = append(errs, fmt.Errorf("server.tls_cert_fingerprint: %w", err))
	} else {
		c.Server.TLSCertFingerprint = normalized
	}

	if c.Server.MaxRequestBodyDuration < 0 {
		errs = append(errs, errors.New("server.max_request_body_duration cannot be negative"))
	}
	if c.Server.MaxSymcacheBytes < 0 {
		errs = append(errs, errors.New("server.max_symcache_bytes cannot be negative"))
	}
	if c.Server.MaxIngestConnections < 0 {
		errs = append(errs, errors.New("server.max_ingest_connections cannot be negative"))
	}
	if c.Server.MaxProjectInflightBytes > c.Server.MaxInflightBytes {
		errs = append(errs, fmt.Errorf(
			"server.max_project_inflight_bytes (%d) cannot exceed server.max_inflight_bytes (%d)",
			c.Server.MaxProjectInflightBytes, c.Server.MaxInflightBytes,
		))
	}
	// A single maximum-size envelope must fit in both budgets, otherwise every
	// envelope at the size limit would be rejected as unservable.
	if c.Server.MaxEnvelopeBytes > c.Server.MaxProjectInflightBytes {
		errs = append(errs, fmt.Errorf(
			"server.max_envelope_bytes (%d) cannot exceed server.max_project_inflight_bytes (%d)",
			c.Server.MaxEnvelopeBytes, c.Server.MaxProjectInflightBytes,
		))
	}
	if c.Server.MaxEnvelopeBytes > c.Storage.MaxQueuedBytes {
		errs = append(errs, fmt.Errorf(
			"server.max_envelope_bytes (%d) cannot exceed storage.max_queued_bytes (%d)",
			c.Server.MaxEnvelopeBytes, c.Storage.MaxQueuedBytes,
		))
	}
	if c.Server.MaxAttachmentBytes > c.Server.MaxAttachmentsTotalBytes {
		errs = append(errs, fmt.Errorf(
			"server.max_attachment_bytes (%d) cannot exceed server.max_attachments_total_bytes (%d)",
			c.Server.MaxAttachmentBytes, c.Server.MaxAttachmentsTotalBytes,
		))
	}

	if c.SelfTelemetry.Interval < 0 {
		errs = append(errs, errors.New("self_telemetry.interval cannot be negative"))
	}

	userProjectCount := 0
	for _, project := range c.Projects {
		if !project.System {
			userProjectCount++
		}
	}
	if userProjectCount == 0 {
		errs = append(errs, errors.New("at least one project must be configured"))
	}

	seenIDs := make(map[string]struct{}, len(c.Projects))
	seenSlugs := make(map[string]struct{}, len(c.Projects))
	publicKeys := make(map[string]struct{})
	uploadKeys := make(map[string]struct{})
	for _, project := range c.Projects {
		for _, key := range project.PublicKeys {
			publicKeys[key] = struct{}{}
		}
		for _, key := range project.UploadKeys {
			uploadKeys[key] = struct{}{}
		}
	}
	for index := range c.Projects {
		project := &c.Projects[index]
		trimmedID := strings.TrimSpace(project.ID)
		if trimmedID == "" {
			errs = append(errs, fmt.Errorf("projects[%d]: id is required", index))
			continue
		}
		if !project.System {
			if trimmedID == SelfTelemetryProjectID {
				errs = append(errs, fmt.Errorf("projects[%d]: id %q is reserved for Observe's built-in self-telemetry project", index, SelfTelemetryProjectID))
			}
			if trimmedID == UnknownProjectLabel {
				errs = append(errs, fmt.Errorf("projects[%d]: id %q is reserved for Observe's unknown-project telemetry fallback", index, UnknownProjectLabel))
			}
			if strings.EqualFold(strings.TrimSpace(project.Slug), SelfTelemetryProjectSlug) {
				errs = append(errs, fmt.Errorf("projects[%d]: slug %q is reserved for Observe's built-in self-telemetry project", index, SelfTelemetryProjectSlug))
			}
		}
		if _, exists := seenIDs[project.ID]; exists {
			errs = append(errs, fmt.Errorf("projects[%d]: duplicate project id %q", index, project.ID))
		}
		seenIDs[project.ID] = struct{}{}

		if _, exists := seenSlugs[project.Slug]; exists {
			errs = append(errs, fmt.Errorf("projects[%d]: duplicate project slug %q", index, project.Slug))
		}
		seenSlugs[project.Slug] = struct{}{}

		if !project.System && project.EffectiveIngestMode() == IngestPolicyModePublic && len(project.PublicKeys) == 0 {
			var envNames []string
			for _, envName := range project.PublicKeysEnv {
				if trimmed := strings.TrimSpace(envName); trimmed != "" {
					envNames = append(envNames, trimmed)
				}
			}
			if len(envNames) > 0 {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): at least one public key is required (public_keys_env %s unset or empty)", index, project.ID, strings.Join(envNames, ", ")))
			} else {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): at least one public key is required", index, project.ID))
			}
		}

		for envIndex, envName := range project.UploadKeysEnv {
			if strings.TrimSpace(envName) == "" {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): upload_keys_env[%d] must name a non-empty environment variable", index, project.ID, envIndex))
			}
		}
		for _, envName := range project.unresolvedUploadKeyEnvs {
			errs = append(errs, fmt.Errorf("projects[%d] (%s): upload_keys_env names %s, which is unset or empty", index, project.ID, envName))
		}
		for _, key := range project.UploadKeys {
			if key == queryToken {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): upload key must not equal server.query_token", index, project.ID))
			}
			if adminToken != "" && key == adminToken {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): upload key must not equal server.admin_token", index, project.ID))
			}
			if _, exists := publicKeys[key]; exists {
				errs = append(errs, fmt.Errorf("projects[%d] (%s): upload key must not equal any projects[].public_keys value", index, project.ID))
			}
		}
		if !project.System {
			errs = append(errs, ValidateIngestPolicy(
				fmt.Sprintf("projects[%d] (%s)", index, project.ID),
				&project.IngestPolicy,
				queryToken,
				adminToken,
				publicKeys,
				uploadKeys,
			)...)
		}
		errs = append(errs, ValidateIncidentControl(
			fmt.Sprintf("projects[%d] (%s)", index, project.ID),
			project,
		)...)
		if err := ValidateAllowedCategories(project.AllowedCategories); err != nil {
			errs = append(errs, fmt.Errorf("projects[%d] (%s): %w", index, project.ID, err))
		}
		errs = append(errs, c.validateProjectIsolation(index, *project)...)
		errs = append(errs, project.MetricContract.validate(fmt.Sprintf("projects[%d] (%s)", index, project.ID), c.Storage.MaxSeriesPerProject)...)
		errs = append(errs, project.SpanMetrics.validate(fmt.Sprintf("projects[%d] (%s)", index, project.ID))...)
		if project.System && project.AnomalyQuarantine != nil {
			errs = append(errs, fmt.Errorf("projects[%d] (%s): anomaly_quarantine is not supported on the reserved system project", index, project.ID))
		} else {
			errs = append(errs, project.AnomalyQuarantine.validate(fmt.Sprintf("projects[%d] (%s)", index, project.ID))...)
		}
	}

	errs = append(errs, c.Storage.MetricRollups.validate(c.Storage.effectiveRetentionDays())...)

	if c.Storage.MaxDiskBytes < 0 {
		errs = append(errs, errors.New("storage.max_disk_bytes cannot be negative"))
	}
	if c.Storage.ResumeDiskBytes < 0 {
		errs = append(errs, errors.New("storage.resume_disk_bytes cannot be negative"))
	}
	if c.Storage.MaxDiskBytes == 0 && c.Storage.ResumeDiskBytes > 0 {
		errs = append(errs, errors.New("storage.resume_disk_bytes requires storage.max_disk_bytes to be set"))
	}
	if c.Storage.MaxDiskBytes > 0 && c.Storage.ResumeDiskBytes > c.Storage.MaxDiskBytes {
		errs = append(errs, fmt.Errorf(
			"storage.resume_disk_bytes (%d) cannot exceed storage.max_disk_bytes (%d)",
			c.Storage.ResumeDiskBytes, c.Storage.MaxDiskBytes,
		))
	}

	if c.Storage.MaxLogFacetScanRows < 0 {
		errs = append(errs, errors.New("storage.max_log_facet_scan_rows cannot be negative"))
	}
	if c.Storage.MaxLogFacetDistinctValues < 0 {
		errs = append(errs, errors.New("storage.max_log_facet_distinct_values cannot be negative"))
	}
	if c.Storage.MaxTraceScanRows < 0 {
		errs = append(errs, errors.New("storage.max_trace_scan_rows cannot be negative"))
	}
	if c.Storage.MaxTraceMaterializedTraces < 0 {
		errs = append(errs, errors.New("storage.max_trace_materialized_traces cannot be negative"))
	}
	if c.Storage.MaxTraceFacetDistinctValues < 0 {
		errs = append(errs, errors.New("storage.max_trace_facet_distinct_values cannot be negative"))
	}

	if c.Storage.Archive.Enabled {
		if c.Storage.Archive.Endpoint == "" {
			errs = append(errs, errors.New("storage.archive.endpoint is required when archive is enabled"))
		}
		if c.Storage.Archive.Bucket == "" {
			errs = append(errs, errors.New("storage.archive.bucket is required when archive is enabled"))
		}
		if c.Storage.Archive.AccessKey == "" || c.Storage.Archive.SecretKey == "" {
			errs = append(errs, errors.New("storage.archive credentials are required when archive is enabled"))
		}
	}

	notifiers := c.Alerts.Notifiers
	if c.Alerts.singularNotifierConflict {
		errs = append(errs, errors.New("alerts.notifier and alerts.notifiers.default cannot both be set"))
	} else if !c.Alerts.singularNotifierApplied && !c.Alerts.Notifier.isZero() {
		if _, hasDefault := notifiers[DefaultNotifierName]; hasDefault {
			errs = append(errs, errors.New("alerts.notifier and alerts.notifiers.default cannot both be set"))
		} else {
			merged := make(map[string]NotifierConfig, len(notifiers)+1)
			maps.Copy(merged, notifiers)
			singular := c.Alerts.Notifier.clone()
			singular.Default = true
			merged[DefaultNotifierName] = singular
			notifiers = merged
		}
	}

	validNotifierNames := make([]string, 0, len(notifiers))
	if len(notifiers) == 0 {
		errs = append(errs, validateNotifier("alerts.notifier", c.Alerts.Notifier)...)
	} else {
		names := make([]string, 0, len(notifiers))
		for name := range notifiers {
			names = append(names, name)
		}
		slices.Sort(names)

		var defaultNames []string
		for _, name := range names {
			if !IsValidNotifierName(name) {
				errs = append(errs, fmt.Errorf("alerts.notifiers[%q]: invalid notifier name (must match %s)", name, notifierNamePattern.String()))
			} else {
				validNotifierNames = append(validNotifierNames, name)
			}
			notifier := notifiers[name]
			if notifier.Default {
				defaultNames = append(defaultNames, name)
			}
			errs = append(errs, validateNotifier(fmt.Sprintf("alerts.notifiers[%s]", name), notifier)...)
		}
		switch len(defaultNames) {
		case 0:
			errs = append(errs, errors.New("alerts.notifiers: exactly one notifier must have default: true (none configured)"))
		case 1:
		default:
			errs = append(errs, fmt.Errorf("alerts.notifiers: exactly one notifier must have default: true (multiple configured: %s)", strings.Join(defaultNames, ", ")))
		}
	}

	if err := ValidateAlertRules(c.Alerts.Rules, validNotifierNames, "", false); err != nil {
		errs = append(errs, err)
	}

	if _, err := c.BuildIngressPolicy(); err != nil {
		errs = append(errs, err)
	}
	if _, err := c.BuildSubjectQuotaPolicy(); err != nil {
		errs = append(errs, err)
	}

	errs = append(errs, c.GitHub.validate()...)

	return errors.Join(errs...)
}

// FindProject resolves a project by either ID or slug.
func (c *Config) FindProject(idOrSlug string) (ProjectConfig, bool) {
	for _, project := range c.Projects {
		if project.ID == idOrSlug || project.Slug == idOrSlug {
			return project, true
		}
	}
	return ProjectConfig{}, false
}

// ResolveProjectID maps a project slug or ID to its canonical project ID.
func (c *Config) ResolveProjectID(idOrSlug string) string {
	if idOrSlug == "" {
		return ""
	}
	if project, ok := c.FindProject(idOrSlug); ok {
		return project.ID
	}
	return idOrSlug
}

// NormalizeAdvertiseURL validates and normalizes an advertised server URL.
// Empty values are returned unchanged. Non-empty values must be absolute http:// or https://
// URLs with a non-empty hostname and no embedded credentials, query string, or fragment.
func NormalizeAdvertiseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid url %q: %w", raw, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("invalid url %q: scheme must be http or https", raw)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("invalid url %q: host is required", raw)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("invalid url %q: embedded userinfo is not allowed", raw)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(trimmed, "?#") {
		return "", fmt.Errorf("invalid url %q: query strings and fragments are not allowed", raw)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return strings.TrimRight(parsed.String(), "/"), nil
}

// NormalizeEnrollmentURL validates and normalizes a URL that will be advertised
// to a device for enrollment. It is deliberately stricter than
// NormalizeAdvertiseURL: a device enrollment claim carries a one-time code and
// returns a long-lived device bearer token, so an on-path observer of a
// cleartext claim learns both, and an active attacker can race the claim.
//
// HTTPS is therefore required. When allowInsecureLoopback is set, http:// is
// permitted for a loopback host only; LAN HTTP is never permitted, because it is
// exactly the case that looks like it works and is not private.
func NormalizeEnrollmentURL(raw string, allowInsecureLoopback bool) (string, error) {
	normalized, err := NormalizeAdvertiseURL(raw)
	if err != nil {
		return "", err
	}
	if normalized == "" {
		return "", nil
	}

	parsed, err := url.Parse(normalized)
	if err != nil {
		return "", fmt.Errorf("invalid url %q: %w", raw, err)
	}
	if parsed.Scheme == "https" {
		return normalized, nil
	}

	if !allowInsecureLoopback {
		return "", fmt.Errorf(
			"invalid url %q: device enrollment requires https, because the enrollment code and the "+
				"device token it returns would otherwise travel in cleartext",
			raw,
		)
	}
	if !isLoopbackHost(parsed.Hostname()) {
		return "", fmt.Errorf(
			"invalid url %q: http is permitted for device enrollment only on a loopback host; "+
				"%q is not loopback, so use https",
			raw, parsed.Hostname(),
		)
	}
	return normalized, nil
}

// isLoopbackHost reports whether host is a loopback address or a loopback name.
func isLoopbackHost(host string) bool {
	trimmed := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if trimmed == "localhost" || strings.HasSuffix(trimmed, ".localhost") {
		return true
	}
	address, err := netip.ParseAddr(trimmed)
	if err != nil {
		return false
	}
	return address.Unmap().IsLoopback()
}

// NormalizeCertFingerprint validates and canonicalizes a TLS certificate SHA-256 fingerprint
// to lowercase "sha256:<64-hex-chars>". Empty values are returned unchanged.
func NormalizeCertFingerprint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	prefix, rest, found := strings.Cut(trimmed, ":")
	if !found || !strings.EqualFold(prefix, "sha256") {
		return "", fmt.Errorf("invalid fingerprint %q: must use sha256:<hex> format", raw)
	}
	if len(rest) != 64 {
		return "", fmt.Errorf("invalid fingerprint %q: expected 64 hex characters after sha256 prefix", raw)
	}
	decoded, err := hex.DecodeString(rest)
	if err != nil || len(decoded) != 32 {
		return "", fmt.Errorf("invalid fingerprint %q: invalid hex encoding", raw)
	}
	return "sha256:" + hex.EncodeToString(decoded), nil
}

func applyNotifierDefaults(notifier *NotifierConfig, lookupEnv func(string) string, defaultType string) {
	notifier.Type = strings.ToLower(strings.TrimSpace(notifier.Type))
	notifier.Mode = strings.TrimSpace(notifier.Mode)
	notifier.WebhookURL = strings.TrimSpace(notifier.WebhookURL)
	notifier.WebhookURLEnv = strings.TrimSpace(notifier.WebhookURLEnv)
	notifier.BotToken = strings.TrimSpace(notifier.BotToken)
	notifier.BotTokenEnv = strings.TrimSpace(notifier.BotTokenEnv)
	notifier.ChannelID = strings.TrimSpace(notifier.ChannelID)
	notifier.KeyID = strings.TrimSpace(notifier.KeyID)
	notifier.TeamID = strings.TrimSpace(notifier.TeamID)
	notifier.BundleID = strings.TrimSpace(notifier.BundleID)
	notifier.Topic = strings.TrimSpace(notifier.Topic)
	notifier.SigningKey = strings.TrimSpace(notifier.SigningKey)
	notifier.SigningKeyFile = strings.TrimSpace(notifier.SigningKeyFile)
	notifier.SigningKeyEnv = strings.TrimSpace(notifier.SigningKeyEnv)
	notifier.ProductionEndpoint = strings.TrimSpace(notifier.ProductionEndpoint)
	notifier.SandboxEndpoint = strings.TrimSpace(notifier.SandboxEndpoint)

	if notifier.Type == "" {
		notifier.Type = defaultType
	}
	switch notifier.Type {
	case "vox":
		if notifier.Mode == "" {
			notifier.Mode = "webhook"
		}
		if notifier.WebhookURL == "" && notifier.WebhookURLEnv != "" {
			notifier.WebhookURL = strings.TrimSpace(lookupEnv(notifier.WebhookURLEnv))
		}
		if notifier.BotToken == "" && notifier.BotTokenEnv != "" {
			notifier.BotToken = strings.TrimSpace(lookupEnv(notifier.BotTokenEnv))
		}
	case "apns":
		if notifier.SigningKey == "" && notifier.SigningKeyEnv != "" {
			notifier.SigningKey = strings.TrimSpace(lookupEnv(notifier.SigningKeyEnv))
		}
		if notifier.ProductionEndpoint == "" {
			notifier.ProductionEndpoint = DefaultAPNsProductionEndpoint
		} else if normalized, err := NormalizeAdvertiseURL(notifier.ProductionEndpoint); err == nil {
			notifier.ProductionEndpoint = normalized
		}
		if notifier.SandboxEndpoint == "" {
			notifier.SandboxEndpoint = DefaultAPNsSandboxEndpoint
		} else if normalized, err := NormalizeAdvertiseURL(notifier.SandboxEndpoint); err == nil {
			notifier.SandboxEndpoint = normalized
		}
	}
}

func validateNotifier(prefix string, notifier NotifierConfig) []error {
	var errs []error
	switch notifier.Type {
	case "noop":
	case "vox":
		switch notifier.Mode {
		case "webhook":
		case "bot":
			if notifier.ChannelID == "" {
				errs = append(errs, fmt.Errorf("%s.channel_id is required in bot mode", prefix))
			}
		default:
			errs = append(errs, fmt.Errorf("%s.mode %q must be webhook or bot", prefix, notifier.Mode))
		}
		if notifier.WebhookURLEnv != "" && notifier.WebhookURL == "" {
			errs = append(errs, fmt.Errorf("%s.webhook_url_env names %s, which is unset or empty", prefix, notifier.WebhookURLEnv))
		}
		if notifier.BotTokenEnv != "" && notifier.BotToken == "" {
			errs = append(errs, fmt.Errorf("%s.bot_token_env names %s, which is unset or empty", prefix, notifier.BotTokenEnv))
		}
	case "apns":
		_, apnsErrs := validateAndResolveAPNs(prefix, notifier, nil)
		errs = append(errs, apnsErrs...)
	default:
		errs = append(errs, fmt.Errorf("%s.type %q must be vox, apns, or noop", prefix, notifier.Type))
	}
	return errs
}

func validateAndResolveAPNs(prefix string, notifier NotifierConfig, lookupEnv func(string) string) (APNsSettings, []error) {
	var errs []error
	settings := APNsSettings{
		KeyID:  strings.TrimSpace(notifier.KeyID),
		TeamID: strings.TrimSpace(notifier.TeamID),
	}

	if settings.KeyID == "" {
		errs = append(errs, apnsFieldError(prefix, "key_id", "is required"))
	} else if !isAPNsIdentifier(settings.KeyID) {
		errs = append(errs, apnsFieldError(prefix, "key_id", "must be a 10-character alphanumeric Apple key ID"))
	}

	if settings.TeamID == "" {
		errs = append(errs, apnsFieldError(prefix, "team_id", "is required"))
	} else if !isAPNsIdentifier(settings.TeamID) {
		errs = append(errs, apnsFieldError(prefix, "team_id", "must be a 10-character alphanumeric Apple team ID"))
	}

	resolvedTopics, topicErrs := resolveAPNsTopics(prefix, notifier)
	errs = append(errs, topicErrs...)
	if len(resolvedTopics) > 0 {
		settings.Topics = resolvedTopics
		settings.Topic = resolvedTopics[PushPlatformIOS]
	}

	signingKey := strings.TrimSpace(notifier.SigningKey)
	signingKeyFile := strings.TrimSpace(notifier.SigningKeyFile)
	signingKeyEnv := strings.TrimSpace(notifier.SigningKeyEnv)
	if signingKey == "" && signingKeyEnv != "" && lookupEnv != nil {
		signingKey = strings.TrimSpace(lookupEnv(signingKeyEnv))
	}

	switch {
	case signingKeyFile != "" && signingKeyEnv != "":
		errs = append(errs, apnsPrefixError(prefix, "signing_key_file and signing_key_env cannot both be set"))
	case signingKeyFile != "" && signingKey != "":
		errs = append(errs, apnsPrefixError(prefix, "signing_key and signing_key_file cannot both be set"))
	case signingKeyEnv != "" && signingKey == "":
		errs = append(errs, apnsFieldError(prefix, "signing_key_env", fmt.Sprintf("names %s, which is unset or empty", signingKeyEnv)))
	case signingKey == "" && signingKeyFile == "":
		errs = append(errs, apnsPrefixError(prefix, "one of signing_key, signing_key_file, or signing_key_env is required"))
	case signingKeyFile != "":
		rawPEM, readErr := readAPNsSigningKeyFile(signingKeyFile)
		if readErr != nil {
			errs = append(errs, apnsFieldError(prefix, "signing_key_file", readErr.Error()))
		} else {
			parsedKey, parseErr := ParseAPNsSigningKey(rawPEM)
			if parseErr != nil {
				errs = append(errs, apnsFieldError(prefix, "signing_key_file", parseErr.Error()))
			} else {
				settings.SigningKey = parsedKey
			}
		}
	default:
		parsedKey, parseErr := ParseAPNsSigningKey(signingKey)
		if parseErr != nil {
			errs = append(errs, apnsFieldError(prefix, "signing_key", parseErr.Error()))
		} else {
			settings.SigningKey = parsedKey
		}
	}

	productionEndpoint := strings.TrimSpace(notifier.ProductionEndpoint)
	if productionEndpoint == "" {
		settings.ProductionEndpoint = DefaultAPNsProductionEndpoint
	} else if normalized, err := NormalizeAdvertiseURL(productionEndpoint); err != nil {
		errs = append(errs, apnsFieldError(prefix, "production_endpoint", err.Error()))
	} else {
		settings.ProductionEndpoint = normalized
	}

	sandboxEndpoint := strings.TrimSpace(notifier.SandboxEndpoint)
	if sandboxEndpoint == "" {
		settings.SandboxEndpoint = DefaultAPNsSandboxEndpoint
	} else if normalized, err := NormalizeAdvertiseURL(sandboxEndpoint); err != nil {
		errs = append(errs, apnsFieldError(prefix, "sandbox_endpoint", err.Error()))
	} else {
		settings.SandboxEndpoint = normalized
	}

	return settings, errs
}

func apnsFieldError(prefix, field, detail string) error {
	if prefix == "" {
		return fmt.Errorf("%s %s", field, detail)
	}
	return fmt.Errorf("%s.%s %s", prefix, field, detail)
}

func apnsPrefixError(prefix, detail string) error {
	if prefix == "" {
		return errors.New(detail)
	}
	return fmt.Errorf("%s: %s", prefix, detail)
}

func resolveAPNsTopics(prefix string, notifier NotifierConfig) (map[string]string, []error) {
	var errs []error
	resolved := make(map[string]string, max(len(notifier.Topics), 1))

	bundleID := strings.TrimSpace(notifier.BundleID)
	topic := strings.TrimSpace(notifier.Topic)
	legacyConflict := false
	if bundleID != "" && topic != "" && bundleID != topic {
		errs = append(errs, apnsPrefixError(prefix, "bundle_id and topic cannot both be set to different values"))
		legacyConflict = true
	}

	effectiveLegacyTopic := bundleID
	if effectiveLegacyTopic == "" {
		effectiveLegacyTopic = topic
	}
	if !legacyConflict && effectiveLegacyTopic != "" {
		if hasInvalidAPNsTopicChars(effectiveLegacyTopic) {
			errs = append(errs, apnsFieldError(prefix, "bundle_id", "must not contain whitespace or control characters"))
			effectiveLegacyTopic = ""
		}
	}

	if len(notifier.Topics) > 0 {
		platforms := make([]string, 0, len(notifier.Topics))
		for platform := range notifier.Topics {
			platforms = append(platforms, platform)
		}
		slices.Sort(platforms)

		for _, platform := range platforms {
			rawTopic := notifier.Topics[platform]
			if !IsValidPushPlatform(platform) {
				errs = append(errs, apnsFieldError(prefix, fmt.Sprintf("topics[%q]", platform), "must be ios or macos"))
				continue
			}
			if strings.TrimSpace(rawTopic) == "" {
				errs = append(errs, apnsFieldError(prefix, fmt.Sprintf("topics[%s]", platform), "must not be empty"))
				continue
			}
			if hasInvalidAPNsTopicChars(rawTopic) {
				errs = append(errs, apnsFieldError(prefix, fmt.Sprintf("topics[%s]", platform), "must not contain whitespace or control characters"))
				continue
			}
			resolved[platform] = rawTopic
		}
	}

	if !legacyConflict && effectiveLegacyTopic != "" {
		if configuredIOS, hasIOS := resolved[PushPlatformIOS]; hasIOS {
			if configuredIOS != effectiveLegacyTopic {
				errs = append(errs, apnsPrefixError(prefix, "bundle_id/topic and topics[ios] cannot both be set to different values"))
			}
		} else {
			resolved[PushPlatformIOS] = effectiveLegacyTopic
		}
	}

	if len(resolved) == 0 && len(errs) == 0 {
		errs = append(errs, apnsFieldError(prefix, "bundle_id", "or topic is required (or configure topics)"))
	}

	if len(errs) > 0 {
		return nil, errs
	}
	return resolved, nil
}

func resolveTopicFromMap(topics map[string]string, platform string) (string, bool) {
	if len(topics) == 0 {
		return "", false
	}
	if platform == "" {
		topic, ok := topics[PushPlatformIOS]
		return topic, ok && topic != ""
	}
	if !IsValidPushPlatform(platform) {
		return "", false
	}
	topic, ok := topics[platform]
	return topic, ok && topic != ""
}

func hasInvalidAPNsTopicChars(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

func isAPNsIdentifier(value string) bool {
	if len(value) != apnsIdentifierLength {
		return false
	}
	for index := range len(value) {
		character := value[index]
		isDigit := character >= '0' && character <= '9'
		isUpper := character >= 'A' && character <= 'Z'
		isLower := character >= 'a' && character <= 'z'
		if !isDigit && !isUpper && !isLower {
			return false
		}
	}
	return true
}

func normalizePEMText(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	trimmed = strings.ReplaceAll(trimmed, "\r\n", "\n")
	if !strings.Contains(trimmed, "\n") && strings.Contains(trimmed, `\n`) {
		trimmed = strings.ReplaceAll(trimmed, `\n`, "\n")
	}
	return trimmed
}

func readAPNsSigningKeyFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory", path)
	}
	if info.Size() > maxAPNsSigningKeyFileBytes {
		return "", fmt.Errorf("%q exceeds %d bytes", path, maxAPNsSigningKeyFileBytes)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxAPNsSigningKeyFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %q: %w", path, err)
	}
	if len(data) > maxAPNsSigningKeyFileBytes {
		return "", fmt.Errorf("%q exceeds %d bytes", path, maxAPNsSigningKeyFileBytes)
	}
	return string(data), nil
}
