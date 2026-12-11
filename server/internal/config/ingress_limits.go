// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"time"
)

const (
	// DefaultIngressBurstSeconds scales per-second pre-decode ingress budgets
	// into burst capacity when an explicit burst is omitted, matching the
	// post-decode limiter's burst window so ordinary SDK batching fits.
	DefaultIngressBurstSeconds = 10

	// DefaultIngressMaxSources bounds how many distinct source entries are
	// tracked per project when per-source pre-decode limits are enabled and
	// max_sources is omitted.
	DefaultIngressMaxSources = 10000

	// DefaultIngressSourceIdleTTL is how long an inactive source entry stays
	// tracked before it becomes eligible for idle expiry when source_idle_ttl
	// is omitted.
	DefaultIngressSourceIdleTTL = 15 * time.Minute
)

// IngestIngressConfig configures instance-wide pre-decode ingest request and
// wire-byte budgets along with trusted reverse-proxy networks.
type IngestIngressConfig struct {
	RequestsPerSec int      `yaml:"requests_per_sec"`
	RequestsBurst  int      `yaml:"requests_burst"`
	BytesPerSec    int64    `yaml:"bytes_per_sec"`
	BytesBurst     int64    `yaml:"bytes_burst"`
	TrustedProxies []string `yaml:"trusted_proxies"`
}

// Configured reports whether any instance-level pre-decode budget is enabled.
func (c IngestIngressConfig) Configured() bool {
	return c.RequestsPerSec > 0 || c.BytesPerSec > 0
}

// EffectiveRequestsBurst returns the instance request burst capacity,
// defaulting to DefaultIngressBurstSeconds seconds of sustained rate.
func (c IngestIngressConfig) EffectiveRequestsBurst() int {
	if c.RequestsPerSec <= 0 {
		return 0
	}
	if c.RequestsBurst > 0 {
		return c.RequestsBurst
	}
	return multiplyIntCapped(c.RequestsPerSec, DefaultIngressBurstSeconds)
}

// EffectiveBytesBurst returns the instance wire-byte burst capacity,
// defaulting to DefaultIngressBurstSeconds seconds of sustained rate.
func (c IngestIngressConfig) EffectiveBytesBurst() int64 {
	if c.BytesPerSec <= 0 {
		return 0
	}
	if c.BytesBurst > 0 {
		return c.BytesBurst
	}
	return multiplyInt64Capped(c.BytesPerSec, DefaultIngressBurstSeconds)
}

// ProjectIngressLimitsConfig configures optional pre-decode request and
// wire-byte budgets for a single project and each distinct source hitting it.
type ProjectIngressLimitsConfig struct {
	RequestsPerSec       int           `yaml:"requests_per_sec"`
	RequestsBurst        int           `yaml:"requests_burst"`
	BytesPerSec          int64         `yaml:"bytes_per_sec"`
	BytesBurst           int64         `yaml:"bytes_burst"`
	SourceRequestsPerSec int           `yaml:"source_requests_per_sec"`
	SourceRequestsBurst  int           `yaml:"source_requests_burst"`
	SourceBytesPerSec    int64         `yaml:"source_bytes_per_sec"`
	SourceBytesBurst     int64         `yaml:"source_bytes_burst"`
	MaxSources           int           `yaml:"max_sources"`
	SourceIdleTTL        time.Duration `yaml:"source_idle_ttl"`
}

// ProjectConfigured reports whether project-wide pre-decode budgets are enabled.
func (c ProjectIngressLimitsConfig) ProjectConfigured() bool {
	return c.RequestsPerSec > 0 || c.BytesPerSec > 0
}

// SourceConfigured reports whether per-source pre-decode budgets are enabled.
func (c ProjectIngressLimitsConfig) SourceConfigured() bool {
	return c.SourceRequestsPerSec > 0 || c.SourceBytesPerSec > 0
}

// Configured reports whether any pre-decode budget is enabled for the project.
func (c ProjectIngressLimitsConfig) Configured() bool {
	return c.ProjectConfigured() || c.SourceConfigured()
}

// EffectiveRequestsBurst returns the project request burst capacity.
func (c ProjectIngressLimitsConfig) EffectiveRequestsBurst() int {
	if c.RequestsPerSec <= 0 {
		return 0
	}
	if c.RequestsBurst > 0 {
		return c.RequestsBurst
	}
	return multiplyIntCapped(c.RequestsPerSec, DefaultIngressBurstSeconds)
}

// EffectiveBytesBurst returns the project wire-byte burst capacity.
func (c ProjectIngressLimitsConfig) EffectiveBytesBurst() int64 {
	if c.BytesPerSec <= 0 {
		return 0
	}
	if c.BytesBurst > 0 {
		return c.BytesBurst
	}
	return multiplyInt64Capped(c.BytesPerSec, DefaultIngressBurstSeconds)
}

// EffectiveSourceRequestsBurst returns the per-source request burst capacity.
func (c ProjectIngressLimitsConfig) EffectiveSourceRequestsBurst() int {
	if c.SourceRequestsPerSec <= 0 {
		return 0
	}
	if c.SourceRequestsBurst > 0 {
		return c.SourceRequestsBurst
	}
	return multiplyIntCapped(c.SourceRequestsPerSec, DefaultIngressBurstSeconds)
}

// EffectiveSourceBytesBurst returns the per-source wire-byte burst capacity.
func (c ProjectIngressLimitsConfig) EffectiveSourceBytesBurst() int64 {
	if c.SourceBytesPerSec <= 0 {
		return 0
	}
	if c.SourceBytesBurst > 0 {
		return c.SourceBytesBurst
	}
	return multiplyInt64Capped(c.SourceBytesPerSec, DefaultIngressBurstSeconds)
}

// EffectiveMaxSources returns the bounded source-table cap when per-source
// budgets are enabled, or 0 when per-source budgets are disabled.
func (c ProjectIngressLimitsConfig) EffectiveMaxSources() int {
	if !c.SourceConfigured() {
		return 0
	}
	if c.MaxSources > 0 {
		return c.MaxSources
	}
	return DefaultIngressMaxSources
}

// EffectiveSourceIdleTTL returns the source-table idle expiry duration when
// per-source budgets are enabled, or 0 when per-source budgets are disabled.
func (c ProjectIngressLimitsConfig) EffectiveSourceIdleTTL() time.Duration {
	if !c.SourceConfigured() {
		return 0
	}
	if c.SourceIdleTTL > 0 {
		return c.SourceIdleTTL
	}
	return DefaultIngressSourceIdleTTL
}

// IngressPolicy is the validated, resolved pre-decode ingress policy for a
// server instance and its projects. Both config validation and server runtime
// enforcement construct this single policy so reporting and enforcement never
// diverge.
type IngressPolicy struct {
	InstanceRequestsPerSec int
	InstanceRequestsBurst  int
	InstanceBytesPerSec    int64
	InstanceBytesBurst     int64
	TrustedProxies         []netip.Prefix
	Projects               map[string]ProjectIngressPolicy
}

// Enabled reports whether any instance, project, or per-source pre-decode
// budget is configured.
func (p IngressPolicy) Enabled() bool {
	return p.InstanceRequestsPerSec > 0 || p.InstanceBytesPerSec > 0 || len(p.Projects) > 0
}

// ProjectIngressPolicy is the validated, resolved pre-decode ingress policy
// for one project.
type ProjectIngressPolicy struct {
	ProjectID            string
	RequestsPerSec       int
	RequestsBurst        int
	BytesPerSec          int64
	BytesBurst           int64
	SourceRequestsPerSec int
	SourceRequestsBurst  int
	SourceBytesPerSec    int64
	SourceBytesBurst     int64
	MaxSources           int
	SourceIdleTTL        time.Duration
}

// SourceConfigured reports whether per-source budgets are active for the project.
func (p ProjectIngressPolicy) SourceConfigured() bool {
	return p.SourceRequestsPerSec > 0 || p.SourceBytesPerSec > 0
}

// BuildIngressPolicy validates all instance, project, and per-source
// pre-decode ingress settings and returns the resolved enforcement policy.
// Any invalid or conflicting explicit setting fails closed without returning a
// partial policy.
func (c *Config) BuildIngressPolicy() (IngressPolicy, error) {
	if c == nil {
		return IngressPolicy{}, nil
	}

	var errs []error
	instance := c.Server.IngestIngress

	if instance.RequestsPerSec < 0 {
		errs = append(errs, errors.New("server.ingest_ingress.requests_per_sec cannot be negative"))
	}
	if instance.RequestsBurst < 0 {
		errs = append(errs, errors.New("server.ingest_ingress.requests_burst cannot be negative"))
	}
	if instance.RequestsPerSec == 0 && instance.RequestsBurst > 0 {
		errs = append(errs, errors.New("server.ingest_ingress.requests_burst requires server.ingest_ingress.requests_per_sec to be set"))
	}
	if instance.BytesPerSec < 0 {
		errs = append(errs, errors.New("server.ingest_ingress.bytes_per_sec cannot be negative"))
	}
	if instance.BytesBurst < 0 {
		errs = append(errs, errors.New("server.ingest_ingress.bytes_burst cannot be negative"))
	}
	if instance.BytesPerSec == 0 && instance.BytesBurst > 0 {
		errs = append(errs, errors.New("server.ingest_ingress.bytes_burst requires server.ingest_ingress.bytes_per_sec to be set"))
	}

	trustedProxies, proxyErrs := parseTrustedProxyPrefixes(instance.TrustedProxies)
	errs = append(errs, proxyErrs...)

	instanceReqBurst := instance.EffectiveRequestsBurst()
	instanceByteBurst := instance.EffectiveBytesBurst()

	projects := make(map[string]ProjectIngressPolicy)
	for index, project := range c.Projects {
		limits := project.IngressLimits
		prefix := fmt.Sprintf("projects[%d] (%s).ingress_limits", index, project.ID)

		if project.System {
			if limits != (ProjectIngressLimitsConfig{}) {
				errs = append(errs, fmt.Errorf("%s cannot be configured on the built-in system project", prefix))
			}
			continue
		}

		if limits.RequestsPerSec < 0 {
			errs = append(errs, fmt.Errorf("%s.requests_per_sec cannot be negative", prefix))
		}
		if limits.RequestsBurst < 0 {
			errs = append(errs, fmt.Errorf("%s.requests_burst cannot be negative", prefix))
		}
		if limits.RequestsPerSec == 0 && limits.RequestsBurst > 0 {
			errs = append(errs, fmt.Errorf("%s.requests_burst requires %s.requests_per_sec to be set", prefix, prefix))
		}
		if limits.BytesPerSec < 0 {
			errs = append(errs, fmt.Errorf("%s.bytes_per_sec cannot be negative", prefix))
		}
		if limits.BytesBurst < 0 {
			errs = append(errs, fmt.Errorf("%s.bytes_burst cannot be negative", prefix))
		}
		if limits.BytesPerSec == 0 && limits.BytesBurst > 0 {
			errs = append(errs, fmt.Errorf("%s.bytes_burst requires %s.bytes_per_sec to be set", prefix, prefix))
		}
		if limits.SourceRequestsPerSec < 0 {
			errs = append(errs, fmt.Errorf("%s.source_requests_per_sec cannot be negative", prefix))
		}
		if limits.SourceRequestsBurst < 0 {
			errs = append(errs, fmt.Errorf("%s.source_requests_burst cannot be negative", prefix))
		}
		if limits.SourceRequestsPerSec == 0 && limits.SourceRequestsBurst > 0 {
			errs = append(errs, fmt.Errorf("%s.source_requests_burst requires %s.source_requests_per_sec to be set", prefix, prefix))
		}
		if limits.SourceBytesPerSec < 0 {
			errs = append(errs, fmt.Errorf("%s.source_bytes_per_sec cannot be negative", prefix))
		}
		if limits.SourceBytesBurst < 0 {
			errs = append(errs, fmt.Errorf("%s.source_bytes_burst cannot be negative", prefix))
		}
		if limits.SourceBytesPerSec == 0 && limits.SourceBytesBurst > 0 {
			errs = append(errs, fmt.Errorf("%s.source_bytes_burst requires %s.source_bytes_per_sec to be set", prefix, prefix))
		}
		if limits.MaxSources < 0 {
			errs = append(errs, fmt.Errorf("%s.max_sources cannot be negative", prefix))
		}
		if limits.SourceIdleTTL < 0 {
			errs = append(errs, fmt.Errorf("%s.source_idle_ttl cannot be negative", prefix))
		}
		if !limits.SourceConfigured() {
			if limits.MaxSources > 0 {
				errs = append(errs, fmt.Errorf("%s.max_sources requires source_requests_per_sec or source_bytes_per_sec to be set", prefix))
			}
			if limits.SourceIdleTTL > 0 {
				errs = append(errs, fmt.Errorf("%s.source_idle_ttl requires source_requests_per_sec or source_bytes_per_sec to be set", prefix))
			}
		}

		projectReqBurst := limits.EffectiveRequestsBurst()
		projectByteBurst := limits.EffectiveBytesBurst()
		sourceReqBurst := limits.EffectiveSourceRequestsBurst()
		sourceByteBurst := limits.EffectiveSourceBytesBurst()

		if instance.RequestsPerSec > 0 && limits.RequestsPerSec > instance.RequestsPerSec {
			errs = append(errs, fmt.Errorf(
				"%s.requests_per_sec (%d) cannot exceed server.ingest_ingress.requests_per_sec (%d)",
				prefix, limits.RequestsPerSec, instance.RequestsPerSec,
			))
		}
		if instanceReqBurst > 0 && projectReqBurst > instanceReqBurst {
			errs = append(errs, fmt.Errorf(
				"%s.requests_burst (%d) cannot exceed server.ingest_ingress.requests_burst (%d)",
				prefix, projectReqBurst, instanceReqBurst,
			))
		}
		if instance.BytesPerSec > 0 && limits.BytesPerSec > instance.BytesPerSec {
			errs = append(errs, fmt.Errorf(
				"%s.bytes_per_sec (%d) cannot exceed server.ingest_ingress.bytes_per_sec (%d)",
				prefix, limits.BytesPerSec, instance.BytesPerSec,
			))
		}
		if instanceByteBurst > 0 && projectByteBurst > instanceByteBurst {
			errs = append(errs, fmt.Errorf(
				"%s.bytes_burst (%d) cannot exceed server.ingest_ingress.bytes_burst (%d)",
				prefix, projectByteBurst, instanceByteBurst,
			))
		}

		if limits.RequestsPerSec > 0 && limits.SourceRequestsPerSec > limits.RequestsPerSec {
			errs = append(errs, fmt.Errorf(
				"%s.source_requests_per_sec (%d) cannot exceed %s.requests_per_sec (%d)",
				prefix, limits.SourceRequestsPerSec, prefix, limits.RequestsPerSec,
			))
		}
		if projectReqBurst > 0 && sourceReqBurst > projectReqBurst {
			errs = append(errs, fmt.Errorf(
				"%s.source_requests_burst (%d) cannot exceed %s.requests_burst (%d)",
				prefix, sourceReqBurst, prefix, projectReqBurst,
			))
		}
		if instance.RequestsPerSec > 0 && limits.SourceRequestsPerSec > instance.RequestsPerSec {
			errs = append(errs, fmt.Errorf(
				"%s.source_requests_per_sec (%d) cannot exceed server.ingest_ingress.requests_per_sec (%d)",
				prefix, limits.SourceRequestsPerSec, instance.RequestsPerSec,
			))
		}
		if instanceReqBurst > 0 && sourceReqBurst > instanceReqBurst {
			errs = append(errs, fmt.Errorf(
				"%s.source_requests_burst (%d) cannot exceed server.ingest_ingress.requests_burst (%d)",
				prefix, sourceReqBurst, instanceReqBurst,
			))
		}

		if limits.BytesPerSec > 0 && limits.SourceBytesPerSec > limits.BytesPerSec {
			errs = append(errs, fmt.Errorf(
				"%s.source_bytes_per_sec (%d) cannot exceed %s.bytes_per_sec (%d)",
				prefix, limits.SourceBytesPerSec, prefix, limits.BytesPerSec,
			))
		}
		if projectByteBurst > 0 && sourceByteBurst > projectByteBurst {
			errs = append(errs, fmt.Errorf(
				"%s.source_bytes_burst (%d) cannot exceed %s.bytes_burst (%d)",
				prefix, sourceByteBurst, prefix, projectByteBurst,
			))
		}
		if instance.BytesPerSec > 0 && limits.SourceBytesPerSec > instance.BytesPerSec {
			errs = append(errs, fmt.Errorf(
				"%s.source_bytes_per_sec (%d) cannot exceed server.ingest_ingress.bytes_per_sec (%d)",
				prefix, limits.SourceBytesPerSec, instance.BytesPerSec,
			))
		}
		if instanceByteBurst > 0 && sourceByteBurst > instanceByteBurst {
			errs = append(errs, fmt.Errorf(
				"%s.source_bytes_burst (%d) cannot exceed server.ingest_ingress.bytes_burst (%d)",
				prefix, sourceByteBurst, instanceByteBurst,
			))
		}

		if !limits.Configured() {
			continue
		}
		projects[project.ID] = ProjectIngressPolicy{
			ProjectID:            project.ID,
			RequestsPerSec:       limits.RequestsPerSec,
			RequestsBurst:        projectReqBurst,
			BytesPerSec:          limits.BytesPerSec,
			BytesBurst:           projectByteBurst,
			SourceRequestsPerSec: limits.SourceRequestsPerSec,
			SourceRequestsBurst:  sourceReqBurst,
			SourceBytesPerSec:    limits.SourceBytesPerSec,
			SourceBytesBurst:     sourceByteBurst,
			MaxSources:           limits.EffectiveMaxSources(),
			SourceIdleTTL:        limits.EffectiveSourceIdleTTL(),
		}
	}

	if len(errs) > 0 {
		return IngressPolicy{}, errors.Join(errs...)
	}

	return IngressPolicy{
		InstanceRequestsPerSec: instance.RequestsPerSec,
		InstanceRequestsBurst:  instanceReqBurst,
		InstanceBytesPerSec:    instance.BytesPerSec,
		InstanceBytesBurst:     instanceByteBurst,
		TrustedProxies:         trustedProxies,
		Projects:               projects,
	}, nil
}

func parseTrustedProxyPrefixes(entries []string) ([]netip.Prefix, []error) {
	if len(entries) == 0 {
		return nil, nil
	}

	var (
		prefixes []netip.Prefix
		errs     []error
		seen     = make(map[netip.Prefix]struct{}, len(entries))
	)
	for index, raw := range entries {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			errs = append(errs, fmt.Errorf("server.ingest_ingress.trusted_proxies[%d] must be a non-empty IP address or CIDR prefix", index))
			continue
		}

		prefix, err := parseTrustedProxyEntry(trimmed)
		if err != nil {
			errs = append(errs, fmt.Errorf("server.ingest_ingress.trusted_proxies[%d] (%q): %w", index, raw, err))
			continue
		}
		if _, dup := seen[prefix]; !dup {
			seen[prefix] = struct{}{}
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes, errs
}

func parseTrustedProxyEntry(raw string) (netip.Prefix, error) {
	if strings.Contains(raw, "/") {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			return netip.Prefix{}, errors.New("must be a valid IP address or CIDR prefix")
		}
		if prefix.Addr().Zone() != "" {
			return netip.Prefix{}, errors.New("zone identifiers are not allowed")
		}
		if prefix.Bits() == 0 {
			return netip.Prefix{}, errors.New("wildcard /0 prefixes are not allowed")
		}
		if prefix != prefix.Masked() {
			return netip.Prefix{}, fmt.Errorf("non-canonical CIDR prefix; use %s", prefix.Masked())
		}
		if prefix.Addr().Is4In6() {
			if prefix.Bits() < 96 {
				return netip.Prefix{}, errors.New("IPv4-mapped IPv6 prefix must be at least /96")
			}
			unmapped := netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96).Masked()
			if unmapped.Bits() == 0 {
				return netip.Prefix{}, errors.New("wildcard /0 prefixes are not allowed")
			}
			return unmapped, nil
		}
		return prefix, nil
	}

	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Prefix{}, errors.New("must be a valid IP address or CIDR prefix")
	}
	if addr.Zone() != "" {
		return netip.Prefix{}, errors.New("zone identifiers are not allowed")
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

func multiplyIntCapped(value, factor int) int {
	if value <= 0 || factor <= 0 {
		return 0
	}
	if value > math.MaxInt/factor {
		return math.MaxInt
	}
	return value * factor
}

func multiplyInt64Capped(value, factor int64) int64 {
	if value <= 0 || factor <= 0 {
		return 0
	}
	if value > math.MaxInt64/factor {
		return math.MaxInt64
	}
	return value * factor
}
