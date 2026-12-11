// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package selfmetrics

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// PrometheusTextContentType is the MIME type for Prometheus text exposition format 0.0.4.
const PrometheusTextContentType = "text/plain; version=0.0.4; charset=utf-8"

// WritePrometheusText renders every collected sample in r using Prometheus text
// exposition format 0.0.4. Dots in canonical metric names are mapped to
// underscores on this surface only. An empty registry writes zero bytes.
func WritePrometheusText(w io.Writer, r *Registry) error {
	if r == nil {
		return nil
	}
	samples := r.Collect()
	if len(samples) == 0 {
		return nil
	}

	helpByName := make(map[string]string)
	for _, spec := range r.Describe() {
		if spec.Help != "" {
			helpByName[spec.Name] = spec.Help
		}
	}

	var buf bytes.Buffer
	renderPrometheusSamples(&buf, samples, helpByName)
	_, err := w.Write(buf.Bytes())
	return err
}

// FormatPrometheusText renders samples as Prometheus text exposition format 0.0.4.
func FormatPrometheusText(samples []Sample, helpByName map[string]string) []byte {
	if len(samples) == 0 {
		return nil
	}
	var buf bytes.Buffer
	renderPrometheusSamples(&buf, samples, helpByName)
	return buf.Bytes()
}

func renderPrometheusSamples(buf *bytes.Buffer, samples []Sample, helpByName map[string]string) {
	currentFamily := ""
	for _, sample := range samples {
		promName := SanitizePrometheusName(sample.Name)
		if promName == "" {
			continue
		}
		if sample.Kind == KindDistribution && sample.Histogram == nil {
			continue
		}

		if sample.Name != currentFamily {
			currentFamily = sample.Name
			if help := strings.TrimSpace(helpByName[sample.Name]); help != "" {
				buf.WriteString("# HELP ")
				buf.WriteString(promName)
				buf.WriteByte(' ')
				writeEscapedHelp(buf, help)
				buf.WriteByte('\n')
			}
			buf.WriteString("# TYPE ")
			buf.WriteString(promName)
			buf.WriteByte(' ')
			buf.WriteString(sample.Kind.prometheusType())
			buf.WriteByte('\n')
		}

		switch sample.Kind {
		case KindCounter, KindGauge:
			buf.WriteString(promName)
			writePrometheusLabels(buf, sample.Attributes, "", "")
			buf.WriteByte(' ')
			buf.WriteString(formatPrometheusFloat(sample.Value))
			buf.WriteByte('\n')
		case KindDistribution:
			renderPrometheusHistogram(buf, promName, sample.Attributes, sample.Histogram)
		}
	}
}

func renderPrometheusHistogram(buf *bytes.Buffer, promName string, attrs map[string]string, hist *Histogram) {
	for _, bucket := range hist.Buckets {
		buf.WriteString(promName)
		buf.WriteString("_bucket")
		writePrometheusLabels(buf, attrs, "le", formatPrometheusFloat(bucket.UpperBound))
		buf.WriteByte(' ')
		buf.WriteString(strconv.FormatUint(bucket.Count, 10))
		buf.WriteByte('\n')
	}

	buf.WriteString(promName)
	buf.WriteString("_bucket")
	writePrometheusLabels(buf, attrs, "le", "+Inf")
	buf.WriteByte(' ')
	buf.WriteString(strconv.FormatUint(hist.Count, 10))
	buf.WriteByte('\n')

	buf.WriteString(promName)
	buf.WriteString("_sum")
	writePrometheusLabels(buf, attrs, "", "")
	buf.WriteByte(' ')
	buf.WriteString(formatPrometheusFloat(hist.Sum))
	buf.WriteByte('\n')

	buf.WriteString(promName)
	buf.WriteString("_count")
	writePrometheusLabels(buf, attrs, "", "")
	buf.WriteByte(' ')
	buf.WriteString(strconv.FormatUint(hist.Count, 10))
	buf.WriteByte('\n')
}

func writePrometheusLabels(buf *bytes.Buffer, attrs map[string]string, extraKey, extraValue string) {
	keys := sortedKeys(attrs)
	hasExtra := extraKey != ""
	if len(keys) == 0 && !hasExtra {
		return
	}

	buf.WriteByte('{')
	written := 0
	for _, key := range keys {
		if hasExtra && key == extraKey {
			continue
		}
		if written > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(key)
		buf.WriteString(`="`)
		writeEscapedLabelValue(buf, attrs[key])
		buf.WriteByte('"')
		written++
	}
	if hasExtra {
		if written > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(extraKey)
		buf.WriteString(`="`)
		writeEscapedLabelValue(buf, extraValue)
		buf.WriteByte('"')
	}
	buf.WriteByte('}')
}

func writeEscapedLabelValue(buf *bytes.Buffer, value string) {
	for index := range len(value) {
		switch value[index] {
		case '\\':
			buf.WriteString(`\\`)
		case '"':
			buf.WriteString(`\"`)
		case '\n':
			buf.WriteString(`\n`)
		default:
			buf.WriteByte(value[index])
		}
	}
}

func writeEscapedHelp(buf *bytes.Buffer, help string) {
	for index := range len(help) {
		switch help[index] {
		case '\\':
			buf.WriteString(`\\`)
		case '\n':
			buf.WriteString(`\n`)
		default:
			buf.WriteByte(help[index])
		}
	}
}

func formatPrometheusFloat(value float64) string {
	switch {
	case math.IsNaN(value):
		return "NaN"
	case math.IsInf(value, 1):
		return "+Inf"
	case math.IsInf(value, -1):
		return "-Inf"
	default:
		if value == 0 {
			// Avoid "-0" in output.
			return "0"
		}
		return strconv.FormatFloat(value, 'g', -1, 64)
	}
}

// ValidateNoPrometheusCollisions returns an error if any two distinct canonical
// names sanitize to the same Prometheus metric name.
func ValidateNoPrometheusCollisions(names []string) error {
	seen := make(map[string]string, len(names))
	for _, name := range names {
		prom := SanitizePrometheusName(name)
		if prev, exists := seen[prom]; exists && prev != name {
			return fmt.Errorf("prometheus name collision: %q and %q both map to %q", prev, name, prom)
		}
		seen[prom] = name
	}
	return nil
}
