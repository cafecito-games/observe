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
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 20000, MaxAttachmentsTotalBytes: 20 << 20,
		MaxJSONNodes:         1 << 30,
		MaxJSONObjectMembers: 1 << 30,
		MaxJSONArrayElements: 1 << 30,
		MaxJSONDepth:         64}
	// The JSON shape bounds are deliberately lifted here: they would refuse
	// this payload first, and this test exists to prove the *record* bound
	// stops the expansion. TestEnvelopeJSONNodeBudget covers them on their own.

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
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 20000, MaxAttachmentsTotalBytes: 20 << 20,
		MaxJSONNodes:         1 << 30,
		MaxJSONObjectMembers: 1 << 30,
		MaxJSONArrayElements: 1 << 30,
		MaxJSONDepth:         64}
	// The JSON shape bounds are deliberately lifted here: they would refuse
	// this payload first, and this test exists to prove the *record* bound
	// stops the expansion. TestEnvelopeJSONNodeBudget covers them on their own.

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
	limits := EnvelopeLimits{MaxItems: 1024, MaxRecords: 20000, MaxAttachmentsTotalBytes: 20 << 20,
		MaxJSONNodes:         1 << 30,
		MaxJSONObjectMembers: 1 << 30,
		MaxJSONArrayElements: 1 << 30,
		MaxJSONDepth:         64}
	// The JSON shape bounds are deliberately lifted here: they would refuse
	// this payload first, and this test exists to prove the *record* bound
	// stops the expansion. TestEnvelopeJSONNodeBudget covers them on their own.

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

// TestEnvelopeJSONNodeBudget covers the bound on JSON structure, which exists
// because neither the item count nor the record count limits decode memory.
// Decoding attacker-shaped JSON into Go values costs roughly 86 bytes per node,
// so a single item — or a single record with a large enough attribute map — can
// expand by a factor of about 70 with every other limit satisfied.
func TestEnvelopeJSONNodeBudget(t *testing.T) {
	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}

	wrap := func(itemType, payload string) []byte {
		var envelope bytes.Buffer
		envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
		fmt.Fprintf(&envelope, `{"type":%q,"length":%d}`+"\n", itemType, len(payload))
		envelope.WriteString(payload)
		envelope.WriteByte('\n')
		return envelope.Bytes()
	}

	repeat := func(prefix, unit, suffix string, target int) string {
		var builder strings.Builder
		builder.WriteString(prefix)
		for index := 0; builder.Len() < target; index++ {
			if index > 0 {
				builder.WriteByte(',')
			}
			builder.WriteString(unit)
		}
		builder.WriteString(suffix)
		return builder.String()
	}

	// Every generic decoder reaches map[string]any, and a batch record's
	// attribute map reaches it too, so all of these expand the same way.
	for _, testCase := range []struct {
		name     string
		itemType string
		payload  string
	}{
		{"transaction spans", "transaction", repeat(`{"spans":[`, `{}`, `]}`, 19<<20)},
		{"transaction span fields", "transaction", repeat(`{"spans":[`, `{"a":1}`, `]}`, 19<<20)},
		{"event breadcrumbs", "event", repeat(`{"breadcrumbs":[`, `{}`, `]}`, 19<<20)},
		{"feedback body", "feedback", repeat(`{"spans":[`, `{}`, `]}`, 19<<20)},
		{"log record attributes", "log",
			repeat(`{"items":[{"body":"x","attributes":{`, `"k":{"type":"integer","value":1}`, `}}]}`, 19<<20)},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			body := wrap(testCase.itemType, testCase.payload)
			require.Less(t, len(body), 20<<20,
				"the payload must stay inside max_envelope_bytes for the finding to apply")

			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)

			_, err := DecodeEnvelope(project, body, "", 20<<20, 1<<20, DefaultEnvelopeLimits())

			runtime.ReadMemStats(&after)
			require.ErrorIs(t, err, ErrTooManyJSONNodes)

			allocated := after.TotalAlloc - before.TotalAlloc
			ceiling := uint64(len(body))
			t.Logf("%s: %d MiB wire allocated %d MiB (ceiling %d MiB)",
				testCase.name, len(body)>>20, allocated>>20, ceiling>>20)

			assert.Lessf(t, allocated, ceiling,
				"refusing a %d MiB payload allocated %d MiB; the node bound is not preceding the decode",
				len(body)>>20, allocated>>20)
		})
	}
}

// TestEnvelopeJSONNodeBudgetAdmitsRealisticTraffic guards the other side of the
// bound. The node budget is only useful if it refuses pathological shapes
// without refusing the largest shapes real SDKs send, so the most demanding
// legitimate payload — a full record batch carrying attributes on every
// record — must still decode.
func TestEnvelopeJSONNodeBudgetAdmitsRealisticTraffic(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := DefaultEnvelopeLimits()

	var payload strings.Builder
	payload.WriteString(`{"items":[`)
	for record := range limits.MaxRecords {
		if record > 0 {
			payload.WriteByte(',')
		}
		fmt.Fprintf(&payload, `{"body":"request %d completed","level":"info","attributes":{`, record)
		for attribute, name := range []string{
			"service", "server_id", "environment", "release",
			"http.method", "http.route", "http.status_code", "user.id", "span.kind", "retry",
		} {
			if attribute > 0 {
				payload.WriteByte(',')
			}
			fmt.Fprintf(&payload, `%q:{"type":"string","value":"v"}`, name)
		}
		payload.WriteString(`}}`)
	}
	payload.WriteString(`]}`)

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"log","length":%d}`+"\n", payload.Len())
	envelope.WriteString(payload.String())
	envelope.WriteByte('\n')

	nodes, err := scanJSONShape(envelope.Bytes(), jsonShapeLimits{}, 0)
	require.NoError(t, err)
	t.Logf("a full %d-record batch with ten attributes each is %d nodes against a budget of %d",
		limits.MaxRecords, nodes, limits.MaxJSONNodes)

	decoded, err := DecodeEnvelope(project, envelope.Bytes(), "", 20<<20, 1<<20, limits)
	require.NoError(t, err, "the most demanding legitimate batch must still decode")
	assert.Len(t, decoded.Logs, limits.MaxRecords)
	// The margin here is deliberately modest, about 1.5x. The budget sets the
	// worst-case decode ceiling directly, so a larger margin would mean a
	// proportionally larger ceiling; this asserts there is real room above
	// ordinary traffic without pretending the headroom is generous.
	assert.Lessf(t, nodes*14/10, limits.MaxJSONNodes,
		"the node budget must clear the most demanding legitimate batch by at least 1.4x, but it used %d of %d",
		nodes, limits.MaxJSONNodes)
}

// TestEnvelopeJSONShapeBoundsWidthAndDepth covers the two bounds that exist
// because node count alone does not predict decode cost. Objects are bounded
// far tighter than arrays: a record batch legitimately arrives as a wide array,
// while a map of hundreds of thousands of attributes is a shape no SDK sends
// and the most expensive one to decode.
func TestEnvelopeJSONShapeBoundsWidthAndDepth(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{ID: "1", Slug: "test", PublicKeys: []string{"key-primary"}}
	limits := DefaultEnvelopeLimits()

	decode := func(t *testing.T, payload string) error {
		t.Helper()
		var envelope bytes.Buffer
		envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
		fmt.Fprintf(&envelope, `{"type":"transaction","length":%d}`+"\n", len(payload))
		envelope.WriteString(payload)
		envelope.WriteByte('\n')
		_, err := DecodeEnvelope(project, envelope.Bytes(), "", 20<<20, 1<<20, limits)
		return err
	}

	wideObject := func(members int) string {
		var builder strings.Builder
		builder.WriteString(`{"contexts":{`)
		for member := range members {
			if member > 0 {
				builder.WriteByte(',')
			}
			fmt.Fprintf(&builder, `"k%06d":1`, member)
		}
		builder.WriteString(`}}`)
		return builder.String()
	}

	require.NoError(t, decode(t, wideObject(limits.MaxJSONObjectMembers)),
		"an object at the member limit must be accepted")
	require.ErrorIs(t, decode(t, wideObject(limits.MaxJSONObjectMembers+1)), ErrTooManyJSONNodes,
		"an object past the member limit must be refused")

	wideArray := func(elements int) string {
		var builder strings.Builder
		builder.WriteString(`{"spans":[`)
		for element := range elements {
			if element > 0 {
				builder.WriteByte(',')
			}
			builder.WriteString(`1`)
		}
		builder.WriteString(`]}`)
		return builder.String()
	}

	// Arrays are deliberately looser than objects, so a width an object would
	// be refused for is fine here.
	require.Greater(t, limits.MaxJSONArrayElements, limits.MaxJSONObjectMembers,
		"arrays must stay looser than objects, since a record batch is a wide array")
	require.NoError(t, decode(t, wideArray(limits.MaxJSONObjectMembers+1)),
		"an array wider than the object limit must still be accepted")
	require.ErrorIs(t, decode(t, wideArray(limits.MaxJSONArrayElements+1)), ErrTooManyJSONNodes,
		"an array past the element limit must be refused")

	nested := func(depth int) string {
		return strings.Repeat(`{"a":`, depth) + `1` + strings.Repeat(`}`, depth)
	}

	require.NoError(t, decode(t, nested(limits.MaxJSONDepth-1)),
		"nesting inside the depth limit must be accepted")
	require.ErrorIs(t, decode(t, nested(limits.MaxJSONDepth+1)), ErrTooManyJSONNodes,
		"nesting past the depth limit must be refused")
}

// TestScanJSONShapeIgnoresStructureInsideStrings guards the scanner's only
// subtlety: braces, brackets, and commas inside string literals are data, not
// structure, and an escaped quote does not end the string. Miscounting here
// would refuse ordinary payloads that merely mention JSON in a log message.
func TestScanJSONShapeIgnoresStructureInsideStrings(t *testing.T) {
	t.Parallel()

	payload := []byte(`{"body":"{\"a\":[1,2,3]},{},[],\\","level":"info"}`)
	nodes, err := scanJSONShape(payload, jsonShapeLimits{}, 0)
	require.NoError(t, err)

	// One opening brace plus one separating comma: everything else is inside
	// string literals.
	assert.Equal(t, 2, nodes, "structure inside string literals must not be counted")

	// The same payload must survive a budget that only the real structure fits.
	_, err = scanJSONShape(payload, jsonShapeLimits{maxNodes: 2, maxObjectMembers: 2, maxDepth: 4}, 0)
	assert.NoError(t, err)
}
