// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
)

func testProject(stripIP *bool) config.ProjectConfig {
	return config.ProjectConfig{
		ID:         "2",
		Slug:       "game-client",
		PublicKeys: []string{"abcdef0123456789abcdef0123456789", "fedcba9876543210fedcba9876543210"},
		StripIP:    stripIP,
	}
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	_, err := writer.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buf.Bytes()
}

func zlibBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zlib.NewWriter(&buf)
	_, err := writer.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buf.Bytes()
}

func rawDeflateBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer, err := flate.NewWriter(&buf, flate.DefaultCompression)
	require.NoError(t, err)
	_, err = writer.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return buf.Bytes()
}

func TestExtractPublicKeyAndAuthenticateProject(t *testing.T) {
	t.Parallel()

	project := testProject(nil)

	t.Run("X-Sentry-Auth takes precedence", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/api/2/envelope/?sentry_key=querykey", nil)
		req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_client=sentry.go/0.46.2, sentry_key=abcdef0123456789abcdef0123456789")
		key := ExtractPublicKey(req, "https://dsnkey@observe.example.com/2")
		assert.Equal(t, "abcdef0123456789abcdef0123456789", key)
		assert.True(t, AuthenticateProject(project, key))
	})

	t.Run("query parameter sentry_key fallback", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/api/2/envelope/?sentry_key=fedcba9876543210fedcba9876543210", nil)
		key := ExtractPublicKey(req, "https://dsnkey@observe.example.com/2")
		assert.Equal(t, "fedcba9876543210fedcba9876543210", key)
		assert.True(t, AuthenticateProject(project, key))
	})

	t.Run("envelope header dsn fallback", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/api/2/envelope/", nil)
		key := ExtractPublicKey(req, "https://abcdef0123456789abcdef0123456789@ingest.observe.example.com/2")
		assert.Equal(t, "abcdef0123456789abcdef0123456789", key)
		assert.True(t, AuthenticateProject(project, key))
	})

	t.Run("invalid and empty keys rejected", func(t *testing.T) {
		t.Parallel()
		assert.False(t, AuthenticateProject(project, ""))
		assert.False(t, AuthenticateProject(project, "wrongkey"))
		assert.False(t, AuthenticateProject(config.ProjectConfig{ID: "2"}, "abcdef0123456789abcdef0123456789"))
		assert.Empty(t, ExtractPublicKey(nil, "not-a-valid-dsn"))
	})
}

func TestDecompressBodyAndZipBombProtection(t *testing.T) {
	t.Parallel()

	sample := bytes.Repeat([]byte("A"), 2048)

	t.Run("identity gzip zlib and raw deflate", func(t *testing.T) {
		t.Parallel()
		out, err := DecompressBody(sample, "", 4096)
		require.NoError(t, err)
		assert.Equal(t, sample, out)

		out, err = DecompressBody(sample, "identity", 4096)
		require.NoError(t, err)
		assert.Equal(t, sample, out)

		out, err = DecompressBody(gzipBytes(t, sample), "gzip", 4096)
		require.NoError(t, err)
		assert.Equal(t, sample, out)

		out, err = DecompressBody(zlibBytes(t, sample), "deflate", 4096)
		require.NoError(t, err)
		assert.Equal(t, sample, out)

		out, err = DecompressBody(rawDeflateBytes(t, sample), "deflate", 4096)
		require.NoError(t, err)
		assert.Equal(t, sample, out)
	})

	t.Run("zip bomb rejected with ErrEnvelopeTooLarge", func(t *testing.T) {
		t.Parallel()
		// 1 MiB of zeros compresses to ~1 KiB in gzip, simulating a zip bomb against a 4 KiB cap.
		bomb := gzipBytes(t, make([]byte, 1<<20))
		require.Less(t, len(bomb), 4096)

		_, err := DecompressBody(bomb, "gzip", 4096)
		require.ErrorIs(t, err, ErrEnvelopeTooLarge)

		_, err = DecompressBody(zlibBytes(t, make([]byte, 1<<20)), "deflate", 4096)
		require.ErrorIs(t, err, ErrEnvelopeTooLarge)

		_, err = DecompressBody(make([]byte, 5000), "identity", 4096)
		require.ErrorIs(t, err, ErrEnvelopeTooLarge)
	})

	t.Run("unsupported content encoding", func(t *testing.T) {
		t.Parallel()
		_, err := DecompressBody([]byte("hello"), "br", 4096)
		require.ErrorIs(t, err, ErrUnsupportedEncoding)
	})
}

func TestParseEnvelopeFramingModes(t *testing.T) {
	t.Parallel()

	binaryPayload := []byte{0x4d, 0x44, 0x4d, 0x50, '\n', 0x00, '\r', '\n', 0xff, 0x10, '\n'}
	implicitPayload := []byte(`{"items":[{"name":"game.players","type":"gauge","value":42}]}`)

	var buf bytes.Buffer
	buf.WriteString(`{"event_id":"11111111111111111111111111111111","dsn":"https://abc@host/1"}` + "\n")
	// Explicit length item containing embedded newlines and NUL bytes.
	fmt.Fprintf(&buf, `{"type":"attachment","filename":"event.minidump","length":%d}`+"\n", len(binaryPayload))
	buf.Write(binaryPayload)
	buf.WriteByte('\n')
	// Implicit newline-delimited item (length omitted).
	buf.WriteString(`{"type":"trace_metric","content_type":"application/vnd.sentry.items.trace-metric+json"}` + "\n")
	buf.Write(implicitPayload)
	buf.WriteByte('\n')

	assert.Equal(t, "https://abc@host/1", PeekEnvelopeDSN(buf.Bytes()))

	parsed, err := ParseEnvelope(buf.Bytes())
	require.NoError(t, err)
	assert.Equal(t, "11111111111111111111111111111111", parsed.Header.EventID)
	require.Len(t, parsed.Items, 2)
	assert.Equal(t, "attachment", parsed.Items[0].Header.Type)
	assert.Equal(t, binaryPayload, parsed.Items[0].Payload)
	assert.Equal(t, "trace_metric", parsed.Items[1].Header.Type)
	assert.Equal(t, implicitPayload, parsed.Items[1].Payload)

	t.Run("truncated explicit payload rejected", func(t *testing.T) {
		t.Parallel()
		bad := []byte("{\"event_id\":\"abc\"}\n{\"type\":\"attachment\",\"length\":100}\nshort")
		_, err := ParseEnvelope(bad)
		require.ErrorIs(t, err, ErrInvalidEnvelope)
	})
}

func TestDecodeGodotStyleEnvelope(t *testing.T) {
	t.Parallel()

	project := testProject(nil)
	eventID := "9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d"
	bugReportJSON := []byte("{\n  \"zone\": \"town_square\",\n  \"fps\": 60\n}")
	minidumpBytes := []byte{'M', 'D', 'M', 'P', 0x93, 0xa7, '\n', 0x00, '\r', '\n', 0xde, 0xad, 0xbe, 0xef}

	eventPayload := []byte(`{
		"event_id": "` + eventID + `",
		"timestamp": 1765119600.5,
		"level": "error",
		"release": "game-client@1.6.0",
		"environment": "production",
		"tags": {"service": "client", "os": "windows"},
		"user": {"id": "char-42", "username": "Arin", "ip_address": "{{auto}}"},
		"exception": {
			"values": [{
				"type": "SIGSEGV",
				"value": "Invalid read at 0x00000018",
				"stacktrace": {
					"frames": [
						{"module": "godot", "filename": "main.cpp", "function": "main_loop", "in_app": false},
						{"module": "game", "filename": "combat.gd", "function": "apply_damage", "in_app": true},
						{"module": "libc", "filename": "signal.c", "function": "raise", "in_app": false}
					]
				}
			}]
		}
	}`)

	feedbackPayload := []byte(`{
		"event_id": "fb000000000000000000000000000001",
		"type": "feedback",
		"timestamp": 1765119601,
		"release": "game-client@1.6.0",
		"environment": "production",
		"user": {"name": "Arin", "ip_address": "198.51.100.22"},
		"contexts": {
			"feedback": {
				"associated_event_id": "` + eventID + `",
				"name": "Arin",
				"message": "Fell through bridge near Town Square tavern"
			}
		}
	}`)

	userReportPayload := []byte(`{
		"event_id": "` + eventID + `",
		"name": "Arin",
		"email": "arin@example.com",
		"comments": "Legacy report comment",
		"ip_address": "198.51.100.22"
	}`)

	sessionPayload := []byte(`{
		"sid": "12345678-1234-4123-8123-123456789abc",
		"started": "2026-12-07T15:00:00Z",
		"timestamp": "2026-12-07T15:05:00Z",
		"status": "crashed",
		"attrs": {"release": "game-client@1.6.0", "environment": "production"}
	}`)

	clientReportPayload := []byte(`{
		"timestamp": 1765119602,
		"discarded_events": [
			{"reason": "queue_overflow", "category": "error", "quantity": 4}
		]
	}`)

	var env bytes.Buffer
	fmt.Fprintf(&env, `{"event_id":%q,"sent_at":"2026-12-07T15:00:05Z"}`+"\n", eventID)
	writeLengthItem(&env, map[string]any{"type": "event", "length": len(eventPayload)}, eventPayload)
	writeLengthItem(&env, map[string]any{
		"type":            "attachment",
		"filename":        "../../nested/bug_report.json",
		"content_type":    "application/json",
		"attachment_type": "event.attachment",
		"length":          len(bugReportJSON),
	}, bugReportJSON)
	writeLengthItem(&env, map[string]any{
		"type":            "attachment",
		"filename":        `C:\Temp\..\..\event.minidump`,
		"content_type":    "application/octet-stream",
		"attachment_type": "event.minidump",
		"length":          len(minidumpBytes),
	}, minidumpBytes)
	writeLengthItem(&env, map[string]any{"type": "feedback", "length": len(feedbackPayload)}, feedbackPayload)
	writeLengthItem(&env, map[string]any{"type": "user_report", "length": len(userReportPayload)}, userReportPayload)
	writeLengthItem(&env, map[string]any{"type": "session", "length": len(sessionPayload)}, sessionPayload)
	writeLengthItem(&env, map[string]any{"type": "client_report", "length": len(clientReportPayload)}, clientReportPayload)
	writeLengthItem(&env, map[string]any{"type": "replay_recording", "length": 2}, []byte("{}"))

	decoded, err := DecodeEnvelope(project, env.Bytes(), "identity", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes)
	require.NoError(t, err)

	assert.Equal(t, project.ID, decoded.ProjectID)
	assert.Equal(t, eventID, decoded.EventID)
	assert.Equal(t, 1, decoded.UnknownItems)

	require.Len(t, decoded.Events, 1)
	evt := decoded.Events[0]
	assert.Equal(t, eventID, evt.EventID)
	assert.Len(t, evt.GroupID, 16)
	assert.Equal(t, "client", evt.Service)
	assert.Equal(t, "game-client@1.6.0", evt.Release)
	assert.Equal(t, "production", evt.Environment)
	assert.Equal(t, "SIGSEGV", evt.ExceptionType)
	assert.Equal(t, "Invalid read at 0x00000018", evt.ExceptionValue)
	assert.Equal(t, "SIGSEGV: Invalid read at 0x00000018", evt.Title)
	assert.Equal(t, "game.apply_damage", evt.Culprit)
	assert.NotContains(t, string(evt.RawPayload), "ip_address")
	assert.NotContains(t, string(evt.RawPayload), "{{auto}}")

	require.Len(t, decoded.Attachments, 2)
	assert.Equal(t, "bug_report.json", decoded.Attachments[0].Filename)
	assert.Equal(t, eventID, decoded.Attachments[0].EventID)
	assert.Equal(t, "application/json", decoded.Attachments[0].ContentType)
	assert.JSONEq(t, string(bugReportJSON), string(decoded.Attachments[0].Data))
	assert.Len(t, decoded.Attachments[0].Data, len(bugReportJSON))

	assert.Equal(t, "event.minidump", decoded.Attachments[1].Filename)
	assert.Equal(t, eventID, decoded.Attachments[1].EventID)
	assert.Equal(t, "event.minidump", decoded.Attachments[1].AttachmentType)
	assert.Equal(t, minidumpBytes, decoded.Attachments[1].Data)

	require.Len(t, decoded.Feedback, 2)
	assert.Equal(t, eventID, decoded.Feedback[0].AssociatedEventID)
	assert.Equal(t, "Arin", decoded.Feedback[0].Name)
	assert.Equal(t, "Fell through bridge near Town Square tavern", decoded.Feedback[0].Message)
	assert.Equal(t, "game-client@1.6.0", decoded.Feedback[0].Release)
	assert.Equal(t, "production", decoded.Feedback[0].Environment)
	assert.NotContains(t, string(decoded.Feedback[0].Payload), "198.51.100.22")

	assert.Equal(t, eventID, decoded.Feedback[1].AssociatedEventID)
	assert.Equal(t, "Arin", decoded.Feedback[1].Name)
	assert.Equal(t, "Legacy report comment", decoded.Feedback[1].Message)
	assert.NotContains(t, string(decoded.Feedback[1].Payload), "198.51.100.22")

	require.Len(t, decoded.Sessions, 1)
	assert.Equal(t, "crashed", decoded.Sessions[0].Status)
	assert.Equal(t, "game-client@1.6.0", decoded.Sessions[0].Release)
	assert.Equal(t, "production", decoded.Sessions[0].Environment)

	require.Len(t, decoded.ClientReports, 1)
	assert.Equal(t, model.ClientReportDiscard{
		ProjectID: project.ID,
		Reason:    "queue_overflow",
		Category:  "error",
		Quantity:  4,
	}, decoded.ClientReports[0])
}

func TestAttachmentSizeLimitAndFilenameSanitization(t *testing.T) {
	t.Parallel()

	project := testProject(nil)
	bigPayload := bytes.Repeat([]byte("x"), 2048)

	var env bytes.Buffer
	env.WriteString(`{"event_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}` + "\n")
	writeLengthItem(&env, map[string]any{
		"type":     "attachment",
		"filename": "event.minidump",
		"length":   len(bigPayload),
	}, bigPayload)

	_, err := DecodeEnvelope(project, env.Bytes(), "", config.DefaultMaxEnvelopeBytes, 1024)
	require.ErrorIs(t, err, ErrAttachmentTooLarge)

	assert.Equal(t, "passwd", SanitizeFilename("../../etc/passwd", "event.attachment"))
	assert.Equal(t, "evil.bin", SanitizeFilename(`C:\Users\..\..\evil.bin`, "event.attachment"))
	assert.Equal(t, "event.minidump", SanitizeFilename("..", "event.minidump"))
	assert.Equal(t, "attachment.bin", SanitizeFilename("\x00/../../../", "event.attachment"))
	assert.Equal(t, "telemetry.json", SanitizeFilename("telemetry\x00.json", "event.attachment"))
}

func TestReactBrowserGzipAndIPStripping(t *testing.T) {
	t.Parallel()

	websiteProject := config.ProjectConfig{
		ID:         "3",
		Slug:       "web-app",
		PublicKeys: []string{"webkey123"},
	}

	req := httptest.NewRequest(http.MethodPost, "/api/3/envelope/?sentry_key=webkey123&sentry_version=7", nil)
	assert.True(t, AuthenticateProject(websiteProject, ExtractPublicKey(req, "")))

	eventJSON := []byte(`{
		"event_id": "b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0",
		"timestamp": 1765119700.25,
		"level": "error",
		"release": "web-app@2.1.0",
		"environment": "production",
		"user": {
			"id": "u-1",
			"ip_address": "203.0.113.45"
		},
		"request": {
			"url": "https://example.com/play",
			"env": {
				"REMOTE_ADDR": "203.0.113.45",
				"SERVER_NAME": "example.com"
			},
			"headers": [
				["User-Agent", "Mozilla/5.0"],
				["X-Forwarded-For", "203.0.113.45, 10.0.0.1"],
				["X-Real-Ip", "203.0.113.45"],
				["CF-Connecting-IP", "203.0.113.45"]
			]
		},
		"tags": {
			"service": "website",
			"x-forwarded-for": "203.0.113.45"
		},
		"exception": {
			"values": [{
				"type": "TypeError",
				"value": "Cannot read properties of undefined (reading 'id')"
			}]
		}
	}`)

	var env bytes.Buffer
	env.WriteString(`{"event_id":"b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0"}` + "\n")
	writeLengthItem(&env, map[string]any{"type": "event", "length": len(eventJSON)}, eventJSON)

	decoded, err := DecodeEnvelope(websiteProject, gzipBytes(t, env.Bytes()), "gzip", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes)
	require.NoError(t, err)
	require.Len(t, decoded.Events, 1)

	rawStr := string(decoded.Events[0].RawPayload)
	assert.NotContains(t, rawStr, "203.0.113.45")
	assert.NotContains(t, rawStr, "REMOTE_ADDR")
	assert.NotContains(t, rawStr, "X-Forwarded-For")
	assert.NotContains(t, rawStr, "X-Real-Ip")
	assert.NotContains(t, rawStr, "CF-Connecting-IP")
	assert.Contains(t, rawStr, "Mozilla/5.0")
	assert.Contains(t, rawStr, "u-1")
	assert.NotContains(t, decoded.Events[0].Tags, "x-forwarded-for")

	// When strip_ip is explicitly false, IP fields are preserved.
	stripFalse := false
	keepProject := websiteProject
	keepProject.StripIP = &stripFalse
	decodedKeep, err := DecodeEnvelope(keepProject, gzipBytes(t, env.Bytes()), "gzip", config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes)
	require.NoError(t, err)
	assert.Contains(t, string(decodedKeep.Events[0].RawPayload), "203.0.113.45")
}

func TestDecodeStoreEvent(t *testing.T) {
	t.Parallel()

	project := testProject(nil)
	payload := []byte(`{
		"event_id": "c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1",
		"timestamp": "2026-12-07T15:10:00Z",
		"level": "warning",
		"logger": "example.com",
		"message": "player 550e8400-e29b-41d4-a716-446655440000 disconnected after 120s",
		"user": {"ip_address": "192.0.2.10"},
		"tags": {"service": "gameserver", "server_id": "node-1"}
	}`)

	decoded, err := DecodeStoreEvent(project, gzipBytes(t, payload), "gzip", config.DefaultMaxEnvelopeBytes)
	require.NoError(t, err)
	assert.Equal(t, project.ID, decoded.ProjectID)
	assert.Equal(t, "c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1", decoded.EventID)
	require.Len(t, decoded.Events, 1)

	evt := decoded.Events[0]
	assert.Equal(t, "warning", evt.Level)
	assert.Equal(t, "gameserver", evt.Service)
	assert.Equal(t, "node-1", evt.ServerID)
	assert.Equal(t, "example.com", evt.Culprit)
	assert.NotContains(t, string(evt.RawPayload), "192.0.2.10")
	assert.Equal(t, time.Date(2026, 12, 7, 15, 10, 0, 0, time.UTC), evt.Timestamp)
}

func TestFingerprintingStabilityAndPrecedence(t *testing.T) {
	t.Parallel()

	t.Run("explicit fingerprint without default overrides stack and message", func(t *testing.T) {
		t.Parallel()
		fpA := ComputeFingerprint(FingerprintInput{
			ProjectID:   "1",
			Fingerprint: []string{"db-timeout", "players"},
			Message:     "error one",
		})
		fpB := ComputeFingerprint(FingerprintInput{
			ProjectID:   "1",
			Fingerprint: []string{"db-timeout", "players"},
			Message:     "completely different error",
		})
		fpOtherProject := ComputeFingerprint(FingerprintInput{
			ProjectID:   "2",
			Fingerprint: []string{"db-timeout", "players"},
			Message:     "error one",
		})
		assert.Len(t, fpA, 16)
		assert.Equal(t, fpA, fpB)
		assert.NotEqual(t, fpA, fpOtherProject)
	})

	t.Run("explicit fingerprint with default augments default group", func(t *testing.T) {
		t.Parallel()
		base := ComputeFingerprint(FingerprintInput{
			ProjectID: "1",
			Logger:    "tick",
			Message:   "slow tick 55ms",
		})
		withDefaultOnly := ComputeFingerprint(FingerprintInput{
			ProjectID:   "1",
			Fingerprint: []string{"{{ default }}"},
			Logger:      "tick",
			Message:     "slow tick 88ms",
		})
		withExtra := ComputeFingerprint(FingerprintInput{
			ProjectID:   "1",
			Fingerprint: []string{"{{ default }}", "region-eu"},
			Logger:      "tick",
			Message:     "slow tick 55ms",
		})
		assert.Equal(t, base, withDefaultOnly)
		assert.NotEqual(t, base, withExtra)
	})

	t.Run("exception with top in-app frame", func(t *testing.T) {
		t.Parallel()
		fp1 := ComputeFingerprint(FingerprintInput{
			ProjectID: "1",
			Exceptions: []ExceptionInfo{{
				Type:  "*errors.errorString",
				Value: "player 101 failed",
				Frames: []StackFrame{
					{Module: "game/ecs", Filename: "world.go", Function: "Step", InApp: true},
					{Module: "game/combat", Filename: "hit.go", Function: "ResolveHit", InApp: true},
					{Module: "runtime", Filename: "panic.go", Function: "gopanic", InApp: false},
				},
			}},
		})
		fp2 := ComputeFingerprint(FingerprintInput{
			ProjectID: "1",
			Exceptions: []ExceptionInfo{{
				Type:  "*errors.errorString",
				Value: "player 999 failed differently",
				Frames: []StackFrame{
					{Module: "game/combat", Filename: "hit.go", Function: "ResolveHit", InApp: true},
					{Module: "net/http", Filename: "server.go", Function: "ServeHTTP", InApp: false},
				},
			}},
		})
		assert.Equal(t, fp1, fp2)
	})

	t.Run("exception without frames normalizes value", func(t *testing.T) {
		t.Parallel()
		fp1 := ComputeFingerprint(FingerprintInput{
			ProjectID: "1",
			Exceptions: []ExceptionInfo{{
				Type:  "TimeoutError",
				Value: "request 550e8400-e29b-41d4-a716-446655440000 addr 0xdeadbeef failed after 30.5s",
			}},
		})
		fp2 := ComputeFingerprint(FingerprintInput{
			ProjectID: "1",
			Exceptions: []ExceptionInfo{{
				Type:  "TimeoutError",
				Value: "request 123e4567-e89b-12d3-a456-426614174000 addr 0x1234abcd failed after 99.1s",
			}},
		})
		assert.Equal(t, fp1, fp2)
	})

	t.Run("message normalization handles UUID ULID hex and numbers", func(t *testing.T) {
		t.Parallel()
		msgA := "session 01ARZ3NDEKTSV4RRFFQ69G5FAV player 550e8400-e29b-41d4-a716-446655440000 trace 4bf92f3577b34da6a3ce929d0e0e4736 tick 42 took 52.3ms"
		msgB := "session 01BX5ZZKBKACTAV9WEVGEMMVRZ player 123e4567-e89b-12d3-a456-426614174000 trace a1b2c3d4e5f60718293a4b5c6d7e8f90 tick 999 took 61.8ms"
		assert.Equal(t, NormalizeMessage(msgA), NormalizeMessage(msgB))
		assert.Equal(t, "session <ulid> player <uuid> trace <hex> tick <num> took <num>ms", NormalizeMessage(msgA))

		fpA := ComputeFingerprint(FingerprintInput{ProjectID: "1", Logger: "gameserver", Message: msgA})
		fpB := ComputeFingerprint(FingerprintInput{ProjectID: "1", Logger: "gameserver", Message: msgB})
		assert.Equal(t, fpA, fpB)
	})
}

func writeLengthItem(buf *bytes.Buffer, header map[string]any, payload []byte) {
	headerBytes, err := json.Marshal(header)
	if err != nil {
		panic(err)
	}
	buf.Write(headerBytes)
	buf.WriteByte('\n')
	buf.Write(payload)
	buf.WriteByte('\n')
}
