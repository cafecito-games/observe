// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

// Discord webhook URLs accepted by the vox client must be real discord.com URLs,
// so tests keep the credential shape and redirect transport to a local stub.
const (
	testWebhookURL   = "https://discord.com/api/webhooks/123456789012345678/test-webhook-token"
	testWebhookToken = "test-webhook-token"
)

// recordedRequest captures one in-process Discord REST delivery.
type recordedRequest struct {
	method        string
	path          string
	contentType   string
	authorization string
	body          []byte
	readErr       error
}

// discordStub stands in for Discord's REST API and records deliveries.
type discordStub struct {
	server *httptest.Server

	mu       sync.Mutex
	status   int
	response string
	requests []recordedRequest
}

// newDiscordStub starts a stub Discord REST API that confirms deliveries.
func newDiscordStub(t *testing.T) *discordStub {
	t.Helper()

	stub := &discordStub{
		status:   http.StatusOK,
		response: `{"id":"555555555555555555","channel_id":"666666666666666666"}`,
	}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read errors are recorded and asserted on the test goroutine; failing a
		// test from inside a handler is not safe.
		body, readErr := io.ReadAll(r.Body)

		stub.mu.Lock()
		stub.requests = append(stub.requests, recordedRequest{
			method:        r.Method,
			path:          r.URL.Path,
			contentType:   r.Header.Get("Content-Type"),
			authorization: r.Header.Get("Authorization"),
			body:          body,
			readErr:       readErr,
		})
		status, response := stub.status, stub.response
		stub.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

// replyWith makes subsequent deliveries return status and body.
func (s *discordStub) replyWith(status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
	s.response = body
}

// recorded returns the deliveries captured so far.
func (s *discordStub) recorded() []recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedRequest(nil), s.requests...)
}

// latestPayload decodes the most recent delivery's JSON body.
func (s *discordStub) latestPayload(t *testing.T) map[string]any {
	t.Helper()

	recorded := s.recorded()
	require.NotEmpty(t, recorded, "expected at least one Discord delivery")

	latest := recorded[len(recorded)-1]
	require.NoError(t, latest.readErr, "reading the recorded request body failed")

	var payload map[string]any
	require.NoError(t, json.Unmarshal(latest.body, &payload))
	return payload
}

// httpClient returns an HTTP client that routes discord.com requests to the stub.
func (s *discordStub) httpClient(t *testing.T) *http.Client {
	t.Helper()

	stubURL, err := url.Parse(s.server.URL)
	require.NoError(t, err)
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: &stubTransport{host: stubURL.Host, scheme: stubURL.Scheme},
	}
}

// stubTransport rewrites every request onto the local stub while preserving the
// compiled Discord path, so the production URL and credential handling is exercised.
type stubTransport struct {
	host   string
	scheme string
}

func (t *stubTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	routed := request.Clone(request.Context())
	routed.URL.Scheme = t.scheme
	routed.URL.Host = t.host
	routed.Host = t.host
	return http.DefaultTransport.RoundTrip(routed)
}

// firstEmbed returns the single embed from a recorded Discord payload.
func firstEmbed(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()

	embeds, ok := payload["embeds"].([]any)
	require.True(t, ok, "payload must carry embeds")
	require.Len(t, embeds, 1)
	embed, ok := embeds[0].(map[string]any)
	require.True(t, ok)
	return embed
}

// Webhook delivery must run in-process over Discord's REST API so that alerting
// works in the distroless release image, which ships no shell and no vox binary.
func TestVoxNotifierWebhookDeliversInProcess(t *testing.T) {
	stub := newDiscordStub(t)

	notifier, err := NewVoxNotifier(config.NotifierConfig{
		Type:       "vox",
		Mode:       "webhook",
		WebhookURL: testWebhookURL,
	}, WithVoxHTTPClient(stub.httpClient(t)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	observed := 52.5
	threshold := 45.0
	err = notifier.Notify(context.Background(), Notification{
		RuleID:        "gameserver-tick-overrun-p99",
		RuleType:      "metric_threshold",
		Severity:      "critical",
		Project:       "game-server",
		GroupKey:      "server_id=node-1",
		Transition:    TransitionFiring,
		ObservedValue: &observed,
		Threshold:     &threshold,
		Operator:      ">",
		Summary:       "Tick p99 exceeded 45ms",
		TriageCommand: "observe metrics query game.tick.duration_ms --project game-server --agg p99 --since 1h",
		MentionRoleID: "987654321098765432",
		Timestamp:     time.Date(2026, 12, 7, 15, 30, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	recorded := stub.recorded()
	require.Len(t, recorded, 1)
	assert.Equal(t, http.MethodPost, recorded[0].method)
	assert.Contains(t, recorded[0].path, "/webhooks/123456789012345678/"+testWebhookToken)
	assert.Contains(t, recorded[0].contentType, "application/json")
	assert.Empty(t, recorded[0].authorization, "webhook delivery must not send a bot token")

	payload := stub.latestPayload(t)
	assert.Equal(t, "<@&987654321098765432>", payload["content"])

	allowedMentions, ok := payload["allowed_mentions"].(map[string]any)
	require.True(t, ok)
	assert.Empty(t, allowedMentions["parse"])
	assert.Equal(t, []any{"987654321098765432"}, allowedMentions["roles"])

	embed := firstEmbed(t, payload)
	assert.Equal(t, colorCritical, int(embed["color"].(float64)))
	assert.Equal(t, "\\[CRITICAL\\] FIRING: gameserver-tick-overrun-p99", embed["title"])
	assert.Equal(t, "Tick p99 exceeded 45ms", embed["description"])
	assert.Equal(t, "Observe Alerts", embed["footer"].(map[string]any)["text"])

	// The alert time is delivered as Discord's native embed timestamp, which
	// renders localized, rather than as footer text.
	assert.Equal(t, "2026-12-07T15:30:00Z", embed["timestamp"])

	fields, ok := embed["fields"].([]any)
	require.True(t, ok)
	require.Len(t, fields, 5)
	assert.Equal(t, "Project", fields[0].(map[string]any)["name"])
	// Markdown escaping applies to every field value, including generated ones.
	assert.Equal(t, `52.5 \(threshold \> 45\)`, fields[3].(map[string]any)["value"])
}

// Bot mode must also deliver over REST, without a Gateway session or a subprocess.
func TestVoxNotifierBotModeDeliversInProcess(t *testing.T) {
	stub := newDiscordStub(t)

	notifier, err := NewVoxNotifier(config.NotifierConfig{
		Type:      "vox",
		Mode:      "bot",
		BotToken:  "bot-secret-token",
		ChannelID: "123456789012345678",
	}, WithVoxHTTPClient(stub.httpClient(t)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "bot-rule",
		Severity:   "info",
		Transition: TransitionTest,
		Summary:    "bot test",
	}))

	recorded := stub.recorded()
	require.Len(t, recorded, 1)
	assert.Equal(t, http.MethodPost, recorded[0].method)
	assert.Contains(t, recorded[0].path, "/channels/123456789012345678/messages")
	assert.Equal(t, "Bot bot-secret-token", recorded[0].authorization)

	embed := firstEmbed(t, stub.latestPayload(t))
	assert.Equal(t, "\\[TEST\\] bot-rule", embed["title"])
}

func TestVoxNotifierMentionSuppressionAndColors(t *testing.T) {
	stub := newDiscordStub(t)

	notifier, err := NewVoxNotifier(config.NotifierConfig{
		Type:       "vox",
		Mode:       "webhook",
		WebhookURL: testWebhookURL,
	}, WithVoxHTTPClient(stub.httpClient(t)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	cases := []struct {
		name       string
		transition string
		severity   string
		mention    string
		wantColor  int
	}{
		{
			name:       "warning firing without role suppresses mentions",
			transition: TransitionFiring,
			severity:   "warning",
			mention:    "",
			wantColor:  colorWarning,
		},
		{
			name:       "resolved suppresses role mention and uses green",
			transition: TransitionResolved,
			severity:   "critical",
			mention:    "987654321098765432",
			wantColor:  colorResolved,
		},
		{
			name:       "test notification suppresses role mention and uses info color",
			transition: TransitionTest,
			severity:   "info",
			mention:    "987654321098765432",
			wantColor:  colorInfo,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			require.NoError(t, notifier.Notify(context.Background(), Notification{
				RuleID:        "test-rule",
				RuleType:      "metric_threshold",
				Severity:      testCase.severity,
				Transition:    testCase.transition,
				MentionRoleID: testCase.mention,
				Summary:       "summary",
			}))

			payload := stub.latestPayload(t)
			_, hasContent := payload["content"]
			assert.False(t, hasContent, "only firing transitions may ping a role")

			allowed, ok := payload["allowed_mentions"].(map[string]any)
			require.True(t, ok)
			assert.Empty(t, allowed["parse"])
			assert.Empty(t, allowed["roles"])

			assert.Equal(t, testCase.wantColor, int(firstEmbed(t, payload)["color"].(float64)))
		})
	}
}

// Untrusted telemetry reaches embed fields (issue titles, label values), so the
// vox client must escape markdown rather than let it render or break out of a
// code span.
func TestVoxNotifierEscapesMarkdownInUntrustedFields(t *testing.T) {
	stub := newDiscordStub(t)

	notifier, err := NewVoxNotifier(config.NotifierConfig{
		Type:       "vox",
		Mode:       "webhook",
		WebhookURL: testWebhookURL,
	}, WithVoxHTTPClient(stub.httpClient(t)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "issue-rule",
		Transition: TransitionFiring,
		Severity:   "critical",
		GroupKey:   "server_id=`node-1` **owned**",
		Summary:    "Unresolved issue abc: [click](https://evil.example)",
	}))

	embed := firstEmbed(t, stub.latestPayload(t))
	fields, ok := embed["fields"].([]any)
	require.True(t, ok)

	target := ""
	for _, raw := range fields {
		field := raw.(map[string]any)
		if field["name"] == "Target" {
			target = field["value"].(string)
		}
	}
	require.NotEmpty(t, target)
	assert.Equal(t, "server\\_id=\\`node-1\\` \\*\\*owned\\*\\*", target)

	// The description carries the captured issue title, and vox escapes only
	// field names and values, so an unescaped link would render as a live link.
	description, ok := embed["description"].(string)
	require.True(t, ok)
	assert.NotContains(t, description, "[click](https://evil.example)")
	assert.Contains(t, description, "\\[click\\]")
	// vox escapes every embed text slot, so escaping here too would deliver
	// visible double backslashes.
	assert.NotContains(t, description, "\\\\[click")
}

// Discord rejects embeds past its documented limits, so an overlong summary must
// be clipped rather than turned into a failed delivery.
func TestVoxNotifierTruncatesOverlongEmbedText(t *testing.T) {
	stub := newDiscordStub(t)

	notifier, err := NewVoxNotifier(config.NotifierConfig{
		Type:       "vox",
		Mode:       "webhook",
		WebhookURL: testWebhookURL,
	}, WithVoxHTTPClient(stub.httpClient(t)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	require.NoError(t, notifier.Notify(context.Background(), Notification{
		RuleID:     "issue-rule",
		Transition: TransitionFiring,
		Severity:   "critical",
		Summary:    strings.Repeat("x", 9000),
	}))

	embed := firstEmbed(t, stub.latestPayload(t))
	description, ok := embed["description"].(string)
	require.True(t, ok)
	assert.LessOrEqual(t, len([]rune(description)), 4096, "description must respect Discord's embed limit")
	assert.True(t, strings.HasSuffix(description, "…"), "clipped text must be marked with an ellipsis")
}

// A rejected delivery must surface Discord's status without leaking the webhook
// URL, which is itself the notifier's credential.
func TestVoxNotifierWebhookRejectionDoesNotLeakCredential(t *testing.T) {
	stub := newDiscordStub(t)
	stub.replyWith(http.StatusUnauthorized, `{"message":"Invalid Webhook Token","code":50027}`)

	notifier, err := NewVoxNotifier(config.NotifierConfig{
		Type:       "vox",
		Mode:       "webhook",
		WebhookURL: testWebhookURL,
	}, WithVoxHTTPClient(stub.httpClient(t)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	err = notifier.Notify(context.Background(), Notification{RuleID: "rule", Transition: TransitionFiring})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")
	assert.NotContains(t, err.Error(), testWebhookToken)
	assert.NotContains(t, err.Error(), testWebhookURL)
}

// Misconfiguration must fail when the notifier is built, which is startup, rather
// than on every notification once an alert finally fires.
func TestNewVoxNotifierFailsClosedOnMisconfiguration(t *testing.T) {
	cases := []struct {
		name    string
		cfg     config.NotifierConfig
		wantErr string
	}{
		{
			name:    "missing webhook url",
			cfg:     config.NotifierConfig{Type: "vox", Mode: "webhook"},
			wantErr: "discord webhook url is not configured",
		},
		{
			name:    "webhook url is not a discord url",
			cfg:     config.NotifierConfig{Type: "vox", Mode: "webhook", WebhookURL: "https://evil.example/api/webhooks/1/2"},
			wantErr: "discord webhook url is invalid",
		},
		{
			name:    "webhook url is not https",
			cfg:     config.NotifierConfig{Type: "vox", Mode: "webhook", WebhookURL: "http://discord.com/api/webhooks/123456789012345678/token"},
			wantErr: "discord webhook url is invalid",
		},
		{
			name:    "bot mode without channel id",
			cfg:     config.NotifierConfig{Type: "vox", Mode: "bot", BotToken: "token"},
			wantErr: "channel_id is required",
		},
		{
			name:    "bot mode without token",
			cfg:     config.NotifierConfig{Type: "vox", Mode: "bot", ChannelID: "123456789012345678"},
			wantErr: "discord bot token is not configured",
		},
		{
			name:    "unsupported mode",
			cfg:     config.NotifierConfig{Type: "vox", Mode: "email"},
			wantErr: "unsupported vox notifier mode",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("DISCORD_WEBHOOK_URL", "")
			t.Setenv("DISCORD_BOT_TOKEN", "")

			notifier, err := NewVoxNotifier(testCase.cfg)
			require.Error(t, err)
			assert.Nil(t, notifier)
			assert.Contains(t, err.Error(), testCase.wantErr)
		})
	}
}

// NewNotifier has no error return, so a misconfigured destination must surface the
// failure on delivery rather than silently discarding notifications.
func TestNewNotifierSurfacesVoxMisconfiguration(t *testing.T) {
	t.Setenv("DISCORD_WEBHOOK_URL", "")

	notifier := NewNotifier(config.NotifierConfig{Type: "vox", Mode: "webhook"})
	err := notifier.Notify(context.Background(), Notification{RuleID: "rule"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "discord webhook url is not configured")

	noop := NewNotifier(config.NotifierConfig{Type: "noop"})
	require.NoError(t, noop.Notify(context.Background(), Notification{RuleID: "x"}))
}

func TestVoxNotifierResolvesCredentialsFromEnvironment(t *testing.T) {
	stub := newDiscordStub(t)
	t.Setenv("DISCORD_GAME_ALERTS_WEBHOOK", testWebhookURL)

	notifier, err := NewVoxNotifier(config.NotifierConfig{
		Type:          "vox",
		Mode:          "webhook",
		WebhookURLEnv: "DISCORD_GAME_ALERTS_WEBHOOK",
	}, WithVoxHTTPClient(stub.httpClient(t)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close(context.Background()) })

	require.NoError(t, notifier.Notify(context.Background(), Notification{RuleID: "rule", Transition: TransitionFiring}))
	assert.Len(t, stub.recorded(), 1)
}
