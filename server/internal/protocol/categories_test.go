// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func buildCategoryTestEnvelope(eventID string, items ...struct {
	header  map[string]any
	payload []byte
}) []byte {
	var buf bytes.Buffer
	headerJSON, _ := json.Marshal(map[string]any{"event_id": eventID})
	buf.Write(headerJSON)
	buf.WriteByte('\n')
	for _, item := range items {
		itemHeaderJSON, _ := json.Marshal(item.header)
		buf.Write(itemHeaderJSON)
		buf.WriteByte('\n')
		buf.Write(item.payload)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func TestDecodeSwitchMatchesCanonicalCategoryRegistry(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "decode.go", nil, 0)
	require.NoError(t, err)

	handledWireTypes := make(map[string]struct{})
	foundSwitch := false

	ast.Inspect(file, func(node ast.Node) bool {
		switchStmt, ok := node.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		ident, ok := switchStmt.Tag.(*ast.Ident)
		if !ok || ident.Name != "itemType" {
			return true
		}
		foundSwitch = true
		for _, stmt := range switchStmt.Body.List {
			caseClause, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, expr := range caseClause.List {
				lit, ok := expr.(*ast.BasicLit)
				require.True(t, ok && lit.Kind == token.STRING, "switch itemType cases must be string literals")
				value, unquoteErr := strconv.Unquote(lit.Value)
				require.NoError(t, unquoteErr)
				handledWireTypes[value] = struct{}{}
			}
		}
		return false
	})

	require.True(t, foundSwitch, "decode.go must contain switch itemType")
	require.NotEmpty(t, handledWireTypes)

	coveredCanonical := make(map[string]struct{})
	for wireType := range handledWireTypes {
		if wireType == "event" {
			coveredCanonical[config.CategoryEvent] = struct{}{}
			coveredCanonical[config.CategoryFeedback] = struct{}{}
			continue
		}
		canonical, ok := wireItemHeaderCategories[wireType]
		require.True(t, ok, "handled wire item type %q in decode.go is missing from wireItemHeaderCategories", wireType)
		require.True(t, config.IsValidEnvelopeCategory(canonical), "wire item type %q maps to non-canonical category %q", wireType, canonical)
		coveredCanonical[canonical] = struct{}{}
	}

	for wireType, canonical := range wireItemHeaderCategories {
		_, handled := handledWireTypes[wireType]
		assert.True(t, handled, "wireItemHeaderCategories entry %q is not handled in decode.go", wireType)
		assert.True(t, config.IsValidEnvelopeCategory(canonical), "wireItemHeaderCategories[%q] = %q is not canonical", wireType, canonical)
	}

	for _, canonical := range config.CanonicalEnvelopeCategories() {
		_, covered := coveredCanonical[canonical]
		assert.True(t, covered, "canonical category %q has no handled wire item type in decode.go", canonical)
	}
}

func TestCategoryPolicyCoversEveryWireItemType(t *testing.T) {
	t.Parallel()

	type itemFixture struct {
		name      string
		wireType  string
		canonical string
		payload   []byte
	}

	fixtures := []itemFixture{
		{
			name:      "trace_metric",
			wireType:  "trace_metric",
			canonical: config.CategoryTraceMetric,
			payload:   []byte(`{"items":[{"name":"game.players","type":"gauge","value":42}]}`),
		},
		{
			name:      "log",
			wireType:  "log",
			canonical: config.CategoryLog,
			payload:   []byte(`{"items":[{"level":"info","body":"hello"}]}`),
		},
		{
			name:      "event",
			wireType:  "event",
			canonical: config.CategoryEvent,
			payload:   []byte(`{"event_id":"11111111111111111111111111111111","level":"error","message":"boom"}`),
		},
		{
			name:      "attachment",
			wireType:  "attachment",
			canonical: config.CategoryAttachment,
			payload:   []byte("binary-blob"),
		},
		{
			name:      "feedback",
			wireType:  "feedback",
			canonical: config.CategoryFeedback,
			payload:   []byte(`{"event_id":"22222222222222222222222222222222","type":"feedback","contexts":{"feedback":{"message":"great"}}}`),
		},
		{
			name:      "user_report alias",
			wireType:  "user_report",
			canonical: config.CategoryFeedback,
			payload:   []byte(`{"event_id":"33333333333333333333333333333333","name":"Ada","comments":"stuck"}`),
		},
		{
			name:      "feedback inside event item",
			wireType:  "event",
			canonical: config.CategoryFeedback,
			payload:   []byte(`{"event_id":"44444444444444444444444444444444","type":"feedback","contexts":{"feedback":{"message":"v2"}}}`),
		},
		{
			name:      "transaction",
			wireType:  "transaction",
			canonical: config.CategoryTransaction,
			payload:   []byte(`{"event_id":"55555555555555555555555555555555","type":"transaction","transaction":"GET /","start_timestamp":1765119600,"timestamp":1765119601}`),
		},
		{
			name:      "session",
			wireType:  "session",
			canonical: config.CategorySession,
			payload:   []byte(`{"sid":"12345678-1234-4123-8123-123456789abc","status":"ok","started":"2026-12-07T15:00:00Z"}`),
		},
		{
			name:      "client_report",
			wireType:  "client_report",
			canonical: config.CategoryClientReport,
			payload:   []byte(`{"timestamp":1765119602,"discarded_events":[{"reason":"queue_overflow","category":"error","quantity":1}]}`),
		},
	}

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			t.Parallel()

			envelope := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", struct {
				header  map[string]any
				payload []byte
			}{
				header:  map[string]any{"type": fixture.wireType, "length": len(fixture.payload)},
				payload: fixture.payload,
			})

			allowOnly := []string{fixture.canonical}
			allowedProject := testProject(nil)
			allowedProject.AllowedCategories = &allowOnly

			decoded, err := DecodeEnvelope(allowedProject, envelope, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
			require.NoError(t, err)
			assert.Zero(t, decoded.UnknownItems)

			otherCategory := config.CategoryTraceMetric
			if fixture.canonical == config.CategoryTraceMetric {
				otherCategory = config.CategoryLog
			}
			denyList := []string{otherCategory}
			deniedProject := testProject(nil)
			deniedProject.AllowedCategories = &denyList

			_, err = DecodeEnvelope(deniedProject, envelope, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
			require.ErrorIs(t, err, ErrCategoryDisallowed)
		})
	}
}

func TestCategoryPolicyEdgeCases(t *testing.T) {
	t.Parallel()

	metricItem := struct {
		header  map[string]any
		payload []byte
	}{
		header:  map[string]any{"type": "trace_metric"},
		payload: []byte(`{"items":[{"name":"game.players","type":"gauge","value":1}]}`),
	}
	logItem := struct {
		header  map[string]any
		payload []byte
	}{
		header:  map[string]any{"type": "log"},
		payload: []byte(`{"items":[{"level":"info","body":"hi"}]}`),
	}
	eventItem := struct {
		header  map[string]any
		payload []byte
	}{
		header:  map[string]any{"type": "event"},
		payload: []byte(`{"event_id":"11111111111111111111111111111111","message":"boom"}`),
	}
	feedbackEventItem := struct {
		header  map[string]any
		payload []byte
	}{
		header:  map[string]any{"type": "event"},
		payload: []byte(`{"event_id":"22222222222222222222222222222222","type":"feedback","contexts":{"feedback":{"message":"bug"}}}`),
	}
	attachmentItem := struct {
		header  map[string]any
		payload []byte
	}{
		header:  map[string]any{"type": "attachment", "filename": "dump.bin", "length": 4},
		payload: []byte("DUMP"),
	}

	t.Run("explicit empty policy rejects empty and non-empty envelopes", func(t *testing.T) {
		t.Parallel()

		empty := []string{}
		project := testProject(nil)
		project.AllowedCategories = &empty

		zeroItemEnv := []byte(`{"event_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}` + "\n")
		_, err := DecodeEnvelope(project, zeroItemEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)

		metricEnv := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", metricItem)
		_, err = DecodeEnvelope(project, metricEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)
	})

	t.Run("omitted policy preserves legacy behavior including unknown items and empty envelopes", func(t *testing.T) {
		t.Parallel()

		project := testProject(nil)
		require.Nil(t, project.AllowedCategories)

		zeroItemEnv := []byte(`{"event_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}` + "\n")
		decoded, err := DecodeEnvelope(project, zeroItemEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.NoError(t, err)
		assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", decoded.EventID)

		unknownEnv := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", metricItem, struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{"type": "replay_recording"},
			payload: []byte(`{}`),
		})
		decoded, err = DecodeEnvelope(project, unknownEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.NoError(t, err)
		assert.Len(t, decoded.Metrics, 1)
		assert.Equal(t, 1, decoded.UnknownItems)
	})

	t.Run("unknown and missing item types refused under active policy", func(t *testing.T) {
		t.Parallel()

		allowAll := config.CanonicalEnvelopeCategories()
		project := testProject(nil)
		project.AllowedCategories = &allowAll

		unknownEnv := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", metricItem, struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{"type": "replay_recording"},
			payload: []byte(`{}`),
		})
		_, err := DecodeEnvelope(project, unknownEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)

		missingTypeEnv := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{},
			payload: []byte(`{}`),
		})
		_, err = DecodeEnvelope(project, missingTypeEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)
	})

	t.Run("disallowed items rejected before payload decode", func(t *testing.T) {
		t.Parallel()

		metricsOnly := []string{config.CategoryTraceMetric}
		project := testProject(nil)
		project.AllowedCategories = &metricsOnly

		// Disallowed log and event items with malformed JSON must fail with
		// ErrCategoryDisallowed rather than ErrInvalidEnvelope.
		malformedDisallowed := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{"type": "event"},
			payload: []byte(`{not valid json`),
		})
		_, err := DecodeEnvelope(project, malformedDisallowed, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)

		malformedLog := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", metricItem, struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{"type": "log"},
			payload: []byte(`{not valid json`),
		})
		_, err = DecodeEnvelope(project, malformedLog, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)
	})

	t.Run("event vs feedback disambiguation fails closed on malformed or non-object payloads", func(t *testing.T) {
		t.Parallel()

		eventOnly := []string{config.CategoryEvent}
		eventProject := testProject(nil)
		eventProject.AllowedCategories = &eventOnly

		feedbackOnly := []string{config.CategoryFeedback}
		feedbackProject := testProject(nil)
		feedbackProject.AllowedCategories = &feedbackOnly

		// Feedback-typed event rejected when only event is allowed.
		mixed := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", eventItem, feedbackEventItem)
		_, err := DecodeEnvelope(eventProject, mixed, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)

		// Regular event rejected when only feedback is allowed.
		_, err = DecodeEnvelope(feedbackProject, mixed, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)

		// Malformed or non-object JSON fails closed with ErrInvalidEnvelope.
		badPayloads := [][]byte{
			[]byte(`{broken`),
			[]byte(`null`),
			[]byte(`[1,2,3]`),
			[]byte(`"feedback"`),
			[]byte(`{"type":"feedback"} trailing`),
			[]byte(``),
		}
		for _, payload := range badPayloads {
			env := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", struct {
				header  map[string]any
				payload []byte
			}{
				header:  map[string]any{"type": "event", "length": len(payload)},
				payload: payload,
			})
			_, err = DecodeEnvelope(eventProject, env, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
			require.ErrorIs(t, err, ErrInvalidEnvelope, "payload %q under event-only", string(payload))

			_, err = DecodeEnvelope(feedbackProject, env, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
			require.ErrorIs(t, err, ErrInvalidEnvelope, "payload %q under feedback-only", string(payload))
		}

		// Non-string "type" field in event payload behaves identically to decodeEvent
		// (classified as event, never feedback).
		nonStringTypeEnv := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{"type": "event"},
			payload: []byte(`{"type":123,"message":"weird"}`),
		})
		decoded, err := DecodeEnvelope(eventProject, nonStringTypeEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.NoError(t, err)
		assert.Len(t, decoded.Events, 1)
		assert.Empty(t, decoded.Feedback)

		_, err = DecodeEnvelope(feedbackProject, nonStringTypeEnv, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)
	})

	t.Run("event payload classification enforces JSON shape limits before unmarshaling", func(t *testing.T) {
		t.Parallel()

		eventOnly := []string{config.CategoryEvent}
		project := testProject(nil)
		project.AllowedCategories = &eventOnly

		// Build a wide JSON object exceeding a tight object-member cap.
		var wide strings.Builder
		wide.WriteString(`{"k0":0`)
		for i := 1; i < 40; i++ {
			fmt.Fprintf(&wide, `,"k%d":%d`, i, i)
		}
		wide.WriteByte('}')

		env := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{"type": "event"},
			payload: []byte(wide.String()),
		})
		limits := DefaultEnvelopeLimits()
		limits.MaxJSONObjectMembers = 10

		_, err := DecodeEnvelope(project, env, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, limits)
		require.ErrorIs(t, err, ErrTooManyJSONNodes)
	})

	t.Run("dependent attachment is never implicitly allowed by event or feedback", func(t *testing.T) {
		t.Parallel()

		eventAndFeedback := []string{config.CategoryEvent, config.CategoryFeedback}
		project := testProject(nil)
		project.AllowedCategories = &eventAndFeedback

		env := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", eventItem, attachmentItem)
		_, err := DecodeEnvelope(project, env, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)

		// Also reject attachment-first ordering with a disallowed trailing item.
		attachmentOnly := []string{config.CategoryAttachment}
		project.AllowedCategories = &attachmentOnly
		envAttachmentFirst := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", attachmentItem, eventItem)
		_, err = DecodeEnvelope(project, envAttachmentFirst, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.ErrorIs(t, err, ErrCategoryDisallowed)
	})

	t.Run("wire header case and whitespace normalize cleanly", func(t *testing.T) {
		t.Parallel()

		feedbackOnly := []string{config.CategoryFeedback}
		project := testProject(nil)
		project.AllowedCategories = &feedbackOnly

		env := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", struct {
			header  map[string]any
			payload []byte
		}{
			header:  map[string]any{"type": " USER_REPORT "},
			payload: []byte(`{"comments":"uppercase wire alias"}`),
		})
		decoded, err := DecodeEnvelope(project, env, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.NoError(t, err)
		require.Len(t, decoded.Feedback, 1)
		assert.Equal(t, "uppercase wire alias", decoded.Feedback[0].Message)
	})

	t.Run("invalid allowed category policy fails closed", func(t *testing.T) {
		t.Parallel()

		invalid := []string{"metric"}
		project := testProject(nil)
		project.AllowedCategories = &invalid

		env := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", metricItem)
		_, err := DecodeEnvelope(project, env, "", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "metric")

		_, err = DecodeEnvelopeWithCategories(
			testProject(nil),
			env,
			"",
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			DefaultEnvelopeLimits(),
			map[string]struct{}{"bogus": {}},
		)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid allowed envelope category")
	})

	t.Run("DecodeEnvelopeWithCategories supports narrowed scope intersection", func(t *testing.T) {
		t.Parallel()

		// Project allows metrics and logs, while scoped caller narrows to metrics only.
		projectAllowed := []string{config.CategoryTraceMetric, config.CategoryLog}
		project := testProject(nil)
		project.AllowedCategories = &projectAllowed

		mixedEnv := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", metricItem, logItem)
		narrowed := map[string]struct{}{config.CategoryTraceMetric: {}}

		_, err := DecodeEnvelopeWithCategories(
			project,
			mixedEnv,
			"",
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			DefaultEnvelopeLimits(),
			narrowed,
		)
		require.ErrorIs(t, err, ErrCategoryDisallowed)

		metricOnlyEnv := buildCategoryTestEnvelope("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", metricItem)
		decoded, err := DecodeEnvelopeWithCategories(
			project,
			metricOnlyEnv,
			"",
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			DefaultEnvelopeLimits(),
			narrowed,
		)
		require.NoError(t, err)
		assert.Len(t, decoded.Metrics, 1)
	})
}
