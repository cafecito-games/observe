// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package selfmetrics

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWritePrometheusText_GoldenOutput(t *testing.T) {
	reg := NewRegistry()

	reg.RegisterSpec(Spec{
		Name: "observe.ingest.envelopes_accepted",
		Kind: KindCounter,
		Help: "Total Sentry envelopes accepted for storage.",
	}, func() []Sample {
		return []Sample{{Value: 123}}
	})

	reg.RegisterSpec(Spec{
		Name:              "observe.ingest.items",
		Kind:              KindCounter,
		Help:              "Decoded telemetry items persisted by kind.",
		AllowedAttributes: []string{"kind"},
	}, func() []Sample {
		return []Sample{
			{Attributes: map[string]string{"kind": "metric"}, Value: 500},
			{Attributes: map[string]string{"kind": "log"}, Value: 40},
		}
	})

	reg.RegisterSpec(Spec{
		Name:              "observe.query.request_duration_ms",
		Kind:              KindDistribution,
		Unit:              "millisecond",
		Help:              "Query API request latency in milliseconds.",
		AllowedAttributes: []string{"endpoint", "status_class"},
	}, func() []Sample {
		dist := NewDistribution([]float64{1, 10})
		dist.Observe(0.5)
		dist.Observe(5)
		dist.Observe(20)
		return []Sample{{
			Attributes: map[string]string{"endpoint": "/v1/stats", "status_class": "2xx"},
			Histogram:  dist.Snapshot(),
		}}
	})

	reg.RegisterSpec(Spec{
		Name: "observe.storage.series",
		Kind: KindGauge,
		Help: "Active metric series cached in meta.db.",
	}, func() []Sample {
		return []Sample{{Value: 18}}
	})

	var buf bytes.Buffer
	require.NoError(t, WritePrometheusText(&buf, reg))

	want := strings.Join([]string{
		"# HELP observe_ingest_envelopes_accepted Total Sentry envelopes accepted for storage.",
		"# TYPE observe_ingest_envelopes_accepted counter",
		"observe_ingest_envelopes_accepted 123",
		"# HELP observe_ingest_items Decoded telemetry items persisted by kind.",
		"# TYPE observe_ingest_items counter",
		`observe_ingest_items{kind="log"} 40`,
		`observe_ingest_items{kind="metric"} 500`,
		"# HELP observe_query_request_duration_ms Query API request latency in milliseconds.",
		"# TYPE observe_query_request_duration_ms histogram",
		`observe_query_request_duration_ms_bucket{endpoint="/v1/stats",status_class="2xx",le="1"} 1`,
		`observe_query_request_duration_ms_bucket{endpoint="/v1/stats",status_class="2xx",le="10"} 2`,
		`observe_query_request_duration_ms_bucket{endpoint="/v1/stats",status_class="2xx",le="+Inf"} 3`,
		`observe_query_request_duration_ms_sum{endpoint="/v1/stats",status_class="2xx"} 25.5`,
		`observe_query_request_duration_ms_count{endpoint="/v1/stats",status_class="2xx"} 3`,
		"# HELP observe_storage_series Active metric series cached in meta.db.",
		"# TYPE observe_storage_series gauge",
		"observe_storage_series 18",
		"",
	}, "\n")

	assert.Equal(t, want, buf.String())
}

func TestWritePrometheusText_EmptyRegistry(t *testing.T) {
	reg := NewRegistry()
	var buf bytes.Buffer
	require.NoError(t, WritePrometheusText(&buf, reg))
	assert.Empty(t, buf.String())
}

func TestWritePrometheusText_EscapesLabelValuesAndHelp(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterSpec(Spec{
		Name:              "observe.alerts.notifications",
		Kind:              KindCounter,
		Help:              "Line 1\nLine 2 \\ trailing",
		AllowedAttributes: []string{"notifier", "outcome"},
	}, func() []Sample {
		return []Sample{{
			Attributes: map[string]string{
				"notifier": "ops\"slash\\line\nbreak",
				"outcome":  "failed",
			},
			Value: 2,
		}}
	})

	var buf bytes.Buffer
	require.NoError(t, WritePrometheusText(&buf, reg))
	assert.Contains(t, buf.String(), `# HELP observe_alerts_notifications Line 1\nLine 2 \\ trailing`+"\n")
	assert.Contains(t, buf.String(), `observe_alerts_notifications{notifier="ops\"slash\\line\nbreak",outcome="failed"} 2`+"\n")
}

func TestSanitizePrometheusNameAndCollisions(t *testing.T) {
	assert.Equal(t, "observe_ingest_envelopes_accepted", SanitizePrometheusName("observe.ingest.envelopes_accepted"))
	assert.Equal(t, "observe_archive_sync", SanitizePrometheusName("observe.archive.sync"))

	require.NoError(t, ValidateNoPrometheusCollisions([]string{
		"observe.ingest.envelopes_accepted",
		"observe.ingest.envelopes_rejected",
		"observe.archive.sync",
	}))
	require.Error(t, ValidateNoPrometheusCollisions([]string{
		"observe.a.b_c",
		"observe.a_b.c",
	}))
}
