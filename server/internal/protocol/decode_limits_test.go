// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

// buildLogBatchEnvelope builds one log item holding recordCount minimal
// records. Each record is only a few bytes, so a payload far inside
// max_envelope_bytes can still carry enormously more records than
// max_envelope_records permits.
func buildLogBatchEnvelope(recordCount int) []byte {
	var items strings.Builder
	items.WriteString(`{"items":[`)
	for index := range recordCount {
		if index > 0 {
			items.WriteByte(',')
		}
		items.WriteString(`{"body":""}`)
	}
	items.WriteString(`]}`)

	payload := items.String()
	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"log","length":%d}`+"\n", len(payload))
	envelope.WriteString(payload)
	envelope.WriteByte('\n')
	return envelope.Bytes()
}

// TestDecodeStopsExpandingBatchAtRecordBudget covers the ordering the record
// limit depends on. Decoding an item's whole array before counting would mean
// the expansion the limit exists to prevent had already happened: the payload
// below is a fraction of max_envelope_bytes but would otherwise materialize
// every record before being refused.
func TestDecodeStopsExpandingBatchAtRecordBudget(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 1000, MaxAttachmentsTotalBytes: 20 << 20}

	t.Run("one oversized item is refused", func(t *testing.T) {
		t.Parallel()

		body := buildLogBatchEnvelope(limits.MaxRecords * 10)
		require.Less(t, len(body), 20<<20, "the payload must stay inside the envelope size limit")

		_, err := DecodeEnvelope(project, body, "", 20<<20, 1<<20, limits)
		require.ErrorIs(t, err, ErrTooManyRecords,
			"a single item above the record budget must be refused")
	})

	t.Run("a batch within the budget still decodes", func(t *testing.T) {
		t.Parallel()

		decoded, err := DecodeEnvelope(project, buildLogBatchEnvelope(limits.MaxRecords), "", 20<<20, 1<<20, limits)
		require.NoError(t, err)
		assert.Len(t, decoded.Logs, limits.MaxRecords)
	})

	t.Run("the budget spans items rather than resetting", func(t *testing.T) {
		t.Parallel()

		// Two items, each inside the budget alone but together over it.
		half := limits.MaxRecords/2 + 10
		first := buildLogBatchEnvelope(half)
		second := buildLogBatchEnvelope(half)
		// Splice the second envelope's item onto the first.
		combined := append(bytes.TrimRight(first, "\n"), '\n')
		combined = append(combined, bytes.SplitN(second, []byte("\n"), 2)[1]...)

		_, err := DecodeEnvelope(project, combined, "", 20<<20, 1<<20, limits)
		require.ErrorIs(t, err, ErrTooManyRecords,
			"records already decoded must count against a later item's allowance")
	})
}

// TestDecodeBatchAllocationStaysBounded is the test that distinguishes
// streaming the batch from decoding it whole. Both orderings end in
// ErrTooManyRecords, so the error alone proves nothing; what matters is how
// much was allocated on the way there. Decoding the array first materializes
// every raw item and then every record, which is the exhaustion the record
// limit is supposed to prevent.
func TestDecodeBatchAllocationStaysBounded(t *testing.T) {
	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 20000, MaxAttachmentsTotalBytes: 20 << 20}

	const recordCount = 1_000_000
	body := buildLogBatchEnvelope(recordCount)
	require.Less(t, len(body), 20<<20,
		"the payload must stay inside max_envelope_bytes for the finding to apply")

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	_, err := DecodeEnvelope(project, body, "", 20<<20, 1<<20, limits)

	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, ErrTooManyRecords)

	allocated := after.TotalAlloc - before.TotalAlloc
	budget := uint64(4 * len(body))
	t.Logf("decoding %d records with a %d record budget allocated %d MiB from a %d MiB payload (ceiling %d MiB)",
		recordCount, limits.MaxRecords, allocated>>20, len(body)>>20, budget>>20)

	assert.Lessf(t, allocated, budget,
		"decoding allocated %d MiB for a %d MiB payload; the batch is being materialized before the record budget is applied",
		allocated>>20, len(body)>>20)
}

// buildDuplicateItemsEnvelope repeats the "items" member of one log payload.
// Duplicate object keys are legal JSON, so this is a payload a peer can
// actually send, not a malformed one.
func buildDuplicateItemsEnvelope(members, recordsPerMember int) []byte {
	var payload strings.Builder
	payload.WriteByte('{')
	for member := range members {
		if member > 0 {
			payload.WriteByte(',')
		}
		payload.WriteString(`"items":[`)
		for record := range recordsPerMember {
			if record > 0 {
				payload.WriteByte(',')
			}
			payload.WriteString(`{"body":""}`)
		}
		payload.WriteByte(']')
	}
	payload.WriteByte('}')

	body := payload.String()
	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"log","length":%d}`+"\n", len(body))
	envelope.WriteString(body)
	envelope.WriteByte('\n')
	return envelope.Bytes()
}

// TestDecodeRecordBudgetSurvivesDuplicateItemsMembers covers the way a
// per-member element counter can be reset to restore the very expansion the
// record budget prevents. Each repeated "items" array stays within the
// allowance on its own while the decoder appends all of them to one slice, so
// the budget has to count across the whole payload rather than per member.
func TestDecodeRecordBudgetSurvivesDuplicateItemsMembers(t *testing.T) {
	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 20000, MaxAttachmentsTotalBytes: 20 << 20}

	// Every array is exactly at the allowance, so a per-member counter would
	// admit all of them.
	const members = 80
	body := buildDuplicateItemsEnvelope(members, limits.MaxRecords)
	require.Less(t, len(body), 20<<20,
		"the payload must stay inside max_envelope_bytes for the finding to apply")

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	_, err := DecodeEnvelope(project, body, "", 20<<20, 1<<20, limits)

	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, ErrTooManyRecords)

	allocated := after.TotalAlloc - before.TotalAlloc
	budget := uint64(4 * len(body))
	t.Logf("%d duplicate members of %d records in a %d MiB payload allocated %d MiB (ceiling %d MiB)",
		members, limits.MaxRecords, len(body)>>20, allocated>>20, budget>>20)

	assert.Lessf(t, allocated, budget,
		"decoding allocated %d MiB for a %d MiB payload; the record budget is being reset per items member",
		allocated>>20, len(body)>>20)
}

// TestParseEnvelopeBoundsItemsDuringFraming covers the item limit's ordering.
// An implicitly framed item can be as short as "{}\n\n", so an envelope inside
// max_envelope_bytes carries millions of them; counting after framing reports
// the right error having already paid for the slice it is complaining about.
func TestParseEnvelopeBoundsItemsDuringFraming(t *testing.T) {
	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 20000, MaxAttachmentsTotalBytes: 20 << 20}

	var body bytes.Buffer
	body.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	for body.Len() < 19<<20 {
		body.WriteString("{}\n\n")
	}
	require.Less(t, body.Len(), 20<<20,
		"the payload must stay inside max_envelope_bytes for the finding to apply")

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	_, err := DecodeEnvelope(project, body.Bytes(), "", 20<<20, 1<<20, limits)

	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, ErrTooManyItems)

	allocated := after.TotalAlloc - before.TotalAlloc
	ceiling := uint64(body.Len())
	t.Logf("a %d MiB envelope of minimal item frames allocated %d MiB (ceiling %d MiB)",
		body.Len()>>20, allocated>>20, ceiling>>20)

	assert.Lessf(t, allocated, ceiling,
		"framing allocated %d MiB for a %d MiB envelope; items are being materialized before the limit applies",
		allocated>>20, body.Len()>>20)
}

// TestDecodeClientReportBoundsDiscardedEvents covers the batch array that is
// not called "items". discarded_events expands the same way a log or metric
// batch does, so it needs the same streaming bound; decoding it whole left the
// record limit unable to bound its memory.
func TestDecodeClientReportBoundsDiscardedEvents(t *testing.T) {
	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 20000, MaxAttachmentsTotalBytes: 20 << 20}

	var discards strings.Builder
	discards.WriteString(`{"discarded_events":[`)
	for index := 0; discards.Len() < 19<<20; index++ {
		if index > 0 {
			discards.WriteByte(',')
		}
		discards.WriteString(`{"quantity":1}`)
	}
	discards.WriteString(`]}`)
	payload := discards.String()

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"client_report","length":%d}`+"\n", len(payload))
	envelope.WriteString(payload)
	envelope.WriteByte('\n')

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	_, err := DecodeEnvelope(project, envelope.Bytes(), "", 20<<20, 1<<20, limits)

	runtime.ReadMemStats(&after)
	require.ErrorIs(t, err, ErrTooManyRecords)

	allocated := after.TotalAlloc - before.TotalAlloc
	ceiling := uint64(2 * envelope.Len())
	t.Logf("a %d MiB client_report allocated %d MiB (ceiling %d MiB)",
		envelope.Len()>>20, allocated>>20, ceiling>>20)

	assert.Lessf(t, allocated, ceiling,
		"decoding allocated %d MiB for a %d MiB payload; discarded_events is not being streamed",
		allocated>>20, envelope.Len()>>20)
}

// TestDecodeClientReportStillDecodesWithinBudget guards the streaming rewrite
// against breaking the ordinary case.
func TestDecodeClientReportStillDecodesWithinBudget(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := DefaultEnvelopeLimits()

	payload := `{"timestamp":"2026-12-09T00:00:00Z","discarded_events":[` +
		`{"reason":"ratelimit_backoff","category":"error","quantity":7},` +
		`{"reason":"queue_overflow","category":"transaction","quantity":3},` +
		`{"reason":"ignored","category":"error","quantity":0}]}`

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"client_report","length":%d}`+"\n", len(payload))
	envelope.WriteString(payload)
	envelope.WriteByte('\n')

	decoded, err := DecodeEnvelope(project, envelope.Bytes(), "", 20<<20, 1<<20, limits)
	require.NoError(t, err)

	// The zero-quantity entry is dropped, and the sibling timestamp member is
	// skipped without disturbing the array.
	require.Len(t, decoded.ClientReports, 2)
	assert.Equal(t, "ratelimit_backoff", decoded.ClientReports[0].Reason)
	assert.Equal(t, "error", decoded.ClientReports[0].Category)
	assert.Equal(t, int64(7), decoded.ClientReports[0].Quantity)
	assert.Equal(t, int64(3), decoded.ClientReports[1].Quantity)
}
