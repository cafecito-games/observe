// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/promscrape"
	"github.com/cafecito-games/observe/scout/config"
)

func loadScoutOperatorDoc(t *testing.T) string {
	t.Helper()

	docPath := filepath.Join("..", "..", "docs", "scout.md")
	data, err := os.ReadFile(docPath)
	if errors.Is(err, os.ErrNotExist) {
		// When scout is tested outside the monorepo (e.g. from a Go module zip),
		// docs/scout.md is not present above the module root.
		if _, repoErr := os.Stat(filepath.Join("..", "..", "go.mod")); errors.Is(repoErr, os.ErrNotExist) {
			t.Skip("docs/scout.md not present outside repository checkout")
		}
	}
	require.NoError(t, err, "docs/scout.md must exist in repository checkout")
	return string(data)
}

func extractMarkedSection(t *testing.T, doc, name string) string {
	t.Helper()

	startMarker := fmt.Sprintf("<!-- %s:start -->", name)
	endMarker := fmt.Sprintf("<!-- %s:end -->", name)

	startIdx := strings.Index(doc, startMarker)
	require.NotEqual(t, -1, startIdx, "missing marker %q in docs/scout.md", startMarker)
	afterStart := doc[startIdx+len(startMarker):]

	endIdx := strings.Index(afterStart, endMarker)
	require.NotEqual(t, -1, endIdx, "missing marker %q in docs/scout.md", endMarker)

	return strings.TrimSpace(afterStart[:endIdx])
}

func parseMarkdownTableDefaults(t *testing.T, section string) map[string]string {
	t.Helper()

	result := make(map[string]string)
	for line := range strings.SplitSeq(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") || !strings.HasSuffix(trimmed, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(trimmed, "|"), "|")
		if len(cells) < 2 {
			continue
		}
		key := strings.TrimSpace(cells[0])
		val := strings.TrimSpace(cells[1])
		// Skip header and separator rows.
		if key == "Field" || key == "Constant" || strings.Trim(key, "- ") == "" {
			continue
		}
		key = strings.Trim(key, "`")
		val = strings.Trim(val, "`")
		_, duplicate := result[key]
		require.False(t, duplicate, "duplicate documented entry %q", key)
		result[key] = val
	}
	require.NotEmpty(t, result, "expected at least one row in markdown table")
	return result
}

func collectYAMLFieldPaths(t reflect.Type, prefix string, out *[]string) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for field := range t.Fields() {
		if !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("yaml")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		ft := field.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		switch ft.Kind() {
		case reflect.Struct:
			// time.Duration is int64; nested structs are recursed.
			collectYAMLFieldPaths(ft, path, out)
		case reflect.Slice:
			*out = append(*out, path)
			elem := ft.Elem()
			if elem.Kind() == reflect.Pointer {
				elem = elem.Elem()
			}
			if elem.Kind() == reflect.Struct {
				collectYAMLFieldPaths(elem, path+"[]", out)
			}
		default:
			*out = append(*out, path)
		}
	}
}

func formatStringSlice(values []string) string {
	return "[" + strings.Join(values, ", ") + "]"
}

func TestOperatorDocConfigDefaultsMatchCode(t *testing.T) {
	doc := loadScoutOperatorDoc(t)

	// 1. Verify every Config struct YAML field is documented with its exact default.
	defaultsSection := extractMarkedSection(t, doc, "config-defaults")
	documented := parseMarkdownTableDefaults(t, defaultsSection)

	var schemaFields []string
	collectYAMLFieldPaths(reflect.TypeFor[config.Config](), "", &schemaFields)
	require.NotEmpty(t, schemaFields)

	expectedDefaults := map[string]string{
		"observe.endpoint":                       "*(required)*",
		"observe.project_id":                     "*(required)*",
		"observe.project_key_env":                "*(required)*",
		"observe.environment":                    `""`,
		"observe.release":                        `""`,
		"observe.service":                        config.DefaultService,
		"observe.server_id":                      "os.Hostname()",
		"metrics.interval":                       config.DefaultMetricsInterval.String(),
		"metrics.collectors":                     formatStringSlice(config.ValidCollectors()),
		"metrics.disk.ignore_fs_types":           formatStringSlice(config.DefaultDiskIgnoreFSTypes()),
		"metrics.network.ignore_interfaces":      formatStringSlice(config.DefaultNetworkIgnoreInterfaces()),
		"metrics.scrape":                         "[]",
		"metrics.scrape[].name":                  "*(required)*",
		"metrics.scrape[].url":                   "*(required)*",
		"metrics.scrape[].service":               "observe.service",
		"metrics.scrape[].interval":              "metrics.interval",
		"metrics.scrape[].allow":                 "*(required)*",
		"metrics.scrape[].keep_labels":           "[]",
		"logs.checkpoint_path":                   config.DefaultCheckpointPath,
		"logs.fingerprint_bytes":                 strconv.Itoa(config.DefaultFingerprintBytes),
		"logs.batch_size":                        strconv.Itoa(config.DefaultLogBatchSize),
		"logs.flush_interval":                    config.DefaultLogFlushInterval.String(),
		"logs.backoff_initial":                   config.DefaultLogBackoffInitial.String(),
		"logs.backoff_max":                       config.DefaultLogBackoffMax.String(),
		"logs.sources":                           "[]",
		"logs.sources[].name":                    "*(required)*",
		"logs.sources[].paths":                   "*(required)*",
		"logs.sources[].service":                 "observe.service",
		"logs.sources[].format":                  config.DefaultLogFormat,
		"logs.sources[].default_severity":        config.DefaultLogSeverity,
		"logs.sources[].multiline_start_pattern": `""`,
	}

	assert.Len(t, schemaFields, len(expectedDefaults), "expectedDefaults map must cover every Config YAML field")
	for _, fieldPath := range schemaFields {
		expected, ok := expectedDefaults[fieldPath]
		require.True(t, ok, "Config field %q missing from expectedDefaults test map", fieldPath)
		actual, docOK := documented[fieldPath]
		require.True(t, docOK, "Config field %q missing from docs/scout.md config-defaults table", fieldPath)
		assert.Equal(t, expected, actual, "docs/scout.md default for %q disagrees with scout/config", fieldPath)
	}
	for docField := range documented {
		_, ok := expectedDefaults[docField]
		assert.True(t, ok, "docs/scout.md documents unknown Config field %q", docField)
	}

	// 2. Verify internal runtime bounds table matches compiled constants.
	boundsSection := extractMarkedSection(t, doc, "runtime-bounds")
	documentedBounds := parseMarkdownTableDefaults(t, boundsSection)

	expectedBounds := map[string]string{
		"DefaultShutdownTimeout":         config.DefaultShutdownTimeout.String(),
		"DefaultMaxLineBytes":            strconv.Itoa(config.DefaultMaxLineBytes),
		"DefaultRescanInterval":          config.DefaultRescanInterval.String(),
		"DefaultPollInterval":            config.DefaultPollInterval.String(),
		"DefaultMultilineFlushTimeout":   config.DefaultMultilineFlushTimeout.String(),
		"DefaultMultilineMaxBytes":       strconv.Itoa(config.DefaultMultilineMaxBytes),
		"promscrape.DefaultTimeout":      promscrape.DefaultTimeout.String(),
		"promscrape.DefaultMaxBodyBytes": strconv.FormatInt(promscrape.DefaultMaxBodyBytes, 10),
		"promscrape.DefaultMaxSamples":   strconv.Itoa(promscrape.DefaultMaxSamples),
	}
	for name, expected := range expectedBounds {
		actual, ok := documentedBounds[name]
		require.True(t, ok, "runtime bound %q missing from docs/scout.md", name)
		assert.Equal(t, expected, actual, "docs/scout.md runtime bound %q disagrees with code", name)
	}
}

func TestOperatorDocExampleConfigParsesCleanly(t *testing.T) {
	doc := loadScoutOperatorDoc(t)
	section := extractMarkedSection(t, doc, "example-config")

	yamlBody := strings.TrimPrefix(section, "```yaml")
	yamlBody = strings.TrimSuffix(strings.TrimSpace(yamlBody), "```")
	yamlBody = strings.TrimSpace(yamlBody)

	cfg, err := config.Parse([]byte(yamlBody), func(key string) string {
		if key == "OBSERVE_SCOUT_PROJECT_KEY" {
			return "0123456789abcdef0123456789abcdef"
		}
		return ""
	}, func() (string, error) {
		return "example-host", nil
	})
	require.NoError(t, err, "example config in docs/scout.md must parse and validate cleanly")
	assert.Equal(t, "example-host", cfg.Observe.ServerID)
	assert.Len(t, cfg.Metrics.Scrape, 1)
	assert.Len(t, cfg.Logs.Sources, 1)
}

func TestOperatorDocCoversAllSelfObservabilitySeries(t *testing.T) {
	doc := loadScoutOperatorDoc(t)

	allSeries := []string{
		collect.MetricScoutSourcesMatched,
		collect.MetricScoutUnreadableFiles,
		collect.MetricScoutCollectorErrors,
		collect.MetricScoutCounterResets,
		collect.MetricScoutLogsShipped,
		collect.MetricScoutLinesDropped,
		collect.MetricScoutQueueDepth,
		collect.MetricScoutScrapeErrors,
		collect.MetricScoutFlushFailures,
		collect.MetricScoutUptimeSeconds,
	}
	for _, metricName := range allSeries {
		assert.Contains(t, doc, metricName, "docs/scout.md must document self-observability series %q", metricName)
	}
	for _, reason := range collect.ValidDropReasons() {
		assert.Contains(t, doc, string(reason), "docs/scout.md must document DropReason %q", reason)
	}
}
