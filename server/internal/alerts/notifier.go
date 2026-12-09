// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	voxclient "github.com/cafecito-games/vox/pkg/vox"

	"github.com/cafecito-games/observe/server/internal/config"
)

const (
	// TransitionFiring indicates an alert entered or repeated in the firing state.
	TransitionFiring = "firing"
	// TransitionResolved indicates a previously firing alert returned to ok.
	TransitionResolved = "resolved"
	// TransitionTest indicates a synthetic test notification.
	TransitionTest = "test"

	colorCritical = 0xE53E3E
	colorWarning  = 0xDD6B20
	colorResolved = 0x38A169
	colorInfo     = 0x3182CE

	defaultVoxTimeout = 15 * time.Second
)

// Notification carries structured alert metadata delivered to a Notifier.
type Notification struct {
	RuleID        string
	RuleType      string
	Severity      string
	Project       string
	GroupKey      string
	Destination   string
	Transition    string // firing | resolved | test
	ObservedValue *float64
	Threshold     *float64
	Operator      string
	Summary       string
	TriageCommand string
	MentionRoleID string
	Timestamp     time.Time
	FiredAt       time.Time
	WindowFrom    time.Time
	WindowTo      time.Time
}

// Notifier delivers alert transition notifications.
type Notifier interface {
	Notify(ctx context.Context, event Notification) error
}

// NoopNotifier discards all notifications without error.
type NoopNotifier struct{}

// Notify implements Notifier as a no-op.
func (NoopNotifier) Notify(context.Context, Notification) error {
	return nil
}

// voxSender posts an already-built Discord message through the vox client library.
type voxSender interface {
	send(ctx context.Context, message voxclient.Message) error
	close(ctx context.Context)
}

// VoxOption configures optional dependencies for a VoxNotifier.
type VoxOption func(*voxNotifierOptions)

type voxNotifierOptions struct {
	httpClient *http.Client
}

// WithVoxHTTPClient overrides the HTTP client used for Discord REST delivery.
func WithVoxHTTPClient(httpClient *http.Client) VoxOption {
	return func(options *voxNotifierOptions) {
		if httpClient != nil {
			options.httpClient = httpClient
		}
	}
}

// VoxNotifier delivers Discord embed notifications for alert transitions.
//
// Delivery runs in this process over Discord's HTTP REST API through the vox
// client library, in both webhook and bot mode. Nothing is executed, so alerting
// works in the distroless release image, which ships no shell and no vox binary.
// The library also applies Discord's documented embed limits and escapes markdown
// in field values, which matters because summaries and group keys carry untrusted
// telemetry such as captured issue titles and label values.
type VoxNotifier struct {
	cfg    config.NotifierConfig
	sender voxSender
}

// NewVoxNotifier constructs a VoxNotifier from configuration.
//
// Credentials are resolved and validated here so that a misconfigured destination
// fails at startup instead of on every notification once an alert finally fires.
func NewVoxNotifier(cfg config.NotifierConfig, options ...VoxOption) (*VoxNotifier, error) {
	if cfg.Mode == "" {
		cfg.Mode = "webhook"
	}

	var resolved voxNotifierOptions
	for _, option := range options {
		if option != nil {
			option(&resolved)
		}
	}

	// Match the embed handling Observe has always relied on: clip to Discord's
	// limits and render untrusted field text literally.
	embedOptions := voxclient.EmbedOptions{
		Truncate:     true,
		EscapeFields: true,
	}

	switch cfg.Mode {
	case "webhook":
		webhookURL, err := resolveWebhookURL(cfg)
		if err != nil {
			return nil, err
		}
		clientOptions := []voxclient.WebhookOption{
			voxclient.WithWebhookEmbedOptions(embedOptions),
			voxclient.WithWebhookTimeout(defaultVoxTimeout),
		}
		if resolved.httpClient != nil {
			clientOptions = append(clientOptions, voxclient.WithWebhookHTTPClient(resolved.httpClient))
		}
		client, err := voxclient.NewWebhookClient(webhookURL, clientOptions...)
		if err != nil {
			// vox sentinel errors never embed the URL, so this is safe to return.
			return nil, fmt.Errorf("discord webhook url is invalid: %w", err)
		}
		return &VoxNotifier{cfg: cfg, sender: &voxWebhookSender{client: client}}, nil

	case "bot":
		channelID := strings.TrimSpace(cfg.ChannelID)
		if channelID == "" {
			return nil, errors.New("discord channel_id is required in bot mode")
		}
		botToken, err := resolveBotToken(cfg)
		if err != nil {
			return nil, err
		}
		clientOptions := []voxclient.BotOption{
			voxclient.WithEmbedOptions(embedOptions),
		}
		if resolved.httpClient != nil {
			clientOptions = append(clientOptions, voxclient.WithHTTPClient(resolved.httpClient))
		}
		client, err := voxclient.NewBotClient(botToken, clientOptions...)
		if err != nil {
			return nil, fmt.Errorf("discord bot token is invalid: %w", err)
		}
		return &VoxNotifier{
			cfg:    cfg,
			sender: &voxBotSender{client: client, channelID: channelID},
		}, nil

	default:
		return nil, fmt.Errorf("unsupported vox notifier mode %q", cfg.Mode)
	}
}

// resolveWebhookURL resolves the Discord webhook URL from config or the environment.
func resolveWebhookURL(cfg config.NotifierConfig) (string, error) {
	webhookURL := strings.TrimSpace(cfg.WebhookURL)
	if webhookURL == "" && cfg.WebhookURLEnv != "" {
		webhookURL = strings.TrimSpace(os.Getenv(cfg.WebhookURLEnv))
	}
	if webhookURL == "" {
		webhookURL = strings.TrimSpace(os.Getenv("DISCORD_WEBHOOK_URL"))
	}
	if webhookURL == "" {
		return "", errors.New("discord webhook url is not configured")
	}
	return webhookURL, nil
}

// resolveBotToken resolves the Discord bot token from config or the environment.
func resolveBotToken(cfg config.NotifierConfig) (string, error) {
	botToken := strings.TrimSpace(cfg.BotToken)
	if botToken == "" && cfg.BotTokenEnv != "" {
		botToken = strings.TrimSpace(os.Getenv(cfg.BotTokenEnv))
	}
	if botToken == "" {
		botToken = strings.TrimSpace(os.Getenv("DISCORD_BOT_TOKEN"))
	}
	if botToken == "" {
		return "", errors.New("discord bot token is not configured")
	}
	return botToken, nil
}

type voxWebhookSender struct {
	client *voxclient.WebhookClient
}

func (s *voxWebhookSender) send(ctx context.Context, message voxclient.Message) error {
	_, err := s.client.Post(ctx, message)
	return err
}

func (s *voxWebhookSender) close(ctx context.Context) {
	s.client.Close(ctx)
}

type voxBotSender struct {
	client    *voxclient.BotClient
	channelID string
}

func (s *voxBotSender) send(ctx context.Context, message voxclient.Message) error {
	_, err := s.client.SendMessage(ctx, s.channelID, message)
	return err
}

func (s *voxBotSender) close(ctx context.Context) {
	s.client.Close(ctx)
}

type failingNotifier struct {
	err error
}

func (f failingNotifier) Notify(context.Context, Notification) error {
	return f.err
}

// NewNotifier creates the configured Notifier implementation.
func NewNotifier(cfg config.NotifierConfig) Notifier {
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "vox":
		notifier, err := NewVoxNotifier(cfg)
		if err != nil {
			return failingNotifier{err: err}
		}
		return notifier
	case "apns":
		notifier, err := NewAPNsNotifier(cfg)
		if err != nil {
			return failingNotifier{err: err}
		}
		return notifier
	default:
		return NoopNotifier{}
	}
}

// Notify builds the Discord embed for an alert transition and delivers it.
func (n *VoxNotifier) Notify(ctx context.Context, event Notification) error {
	message := buildDiscordMessage(event)

	execCtx, cancel := context.WithTimeout(ctx, defaultVoxTimeout)
	defer cancel()

	if err := n.sender.send(execCtx, message); err != nil {
		return fmt.Errorf("discord %s delivery failed: %w", n.cfg.Mode, err)
	}
	return nil
}

// Close releases the Discord client's HTTP and rate-limiter resources.
func (n *VoxNotifier) Close(ctx context.Context) error {
	if n == nil || n.sender == nil {
		return nil
	}
	n.sender.close(ctx)
	return nil
}

func buildDiscordMessage(event Notification) voxclient.Message {
	transition := strings.ToLower(strings.TrimSpace(event.Transition))
	if transition == "" {
		transition = TransitionFiring
	}
	severity := strings.ToLower(strings.TrimSpace(event.Severity))
	if severity == "" {
		severity = "info"
	}

	fields := make([]voxclient.EmbedField, 0, 5)
	if event.Project != "" {
		fields = append(fields, voxclient.EmbedField{
			Name:   "Project",
			Value:  event.Project,
			Inline: true,
		})
	}

	ruleLabel := event.RuleID
	if event.RuleType != "" {
		ruleLabel = fmt.Sprintf("%s (%s)", event.RuleID, event.RuleType)
	}
	if ruleLabel != "" {
		fields = append(fields, voxclient.EmbedField{
			Name:   "Rule",
			Value:  ruleLabel,
			Inline: true,
		})
	}

	target := event.GroupKey
	if target == "" {
		target = "all"
	}
	fields = append(fields, voxclient.EmbedField{
		Name:   "Target",
		Value:  target,
		Inline: true,
	})

	if valueSummary := formatValueVsThreshold(event.ObservedValue, event.Operator, event.Threshold); valueSummary != "" {
		fields = append(fields, voxclient.EmbedField{
			Name:   "Value vs Threshold",
			Value:  valueSummary,
			Inline: true,
		})
	}

	if event.TriageCommand != "" {
		fields = append(fields, voxclient.EmbedField{
			Name:   "Quick Triage",
			Value:  "`" + event.TriageCommand + "`",
			Inline: false,
		})
	}

	timestamp := event.Timestamp
	if timestamp.IsZero() {
		timestamp = time.Now().UTC()
	}

	message := voxclient.Message{
		Embeds: []voxclient.Embed{
			{
				Title: embedTitle(transition, severity, event.RuleID),
				// vox's EscapeFields option covers field names and values but not
				// the description, and summaries interpolate untrusted telemetry
				// such as captured issue titles, so escape it here.
				Description: voxclient.EscapeMarkdown(event.Summary),
				Color:       embedColor(transition, severity),
				Fields:      fields,
				Footer: &voxclient.EmbedFooter{
					Text: fmt.Sprintf("Observe Alerts · %s", timestamp.UTC().Format(time.RFC3339)),
				},
			},
		},
		AllowedMentions: &voxclient.AllowedMentions{
			Parse: []voxclient.MentionType{},
		},
	}

	roleID := strings.TrimSpace(event.MentionRoleID)
	if transition == TransitionFiring && roleID != "" {
		message.Content = fmt.Sprintf("<@&%s>", roleID)
		message.AllowedMentions.Roles = []string{roleID}
	}

	return message
}

func embedColor(transition, severity string) int {
	if transition == TransitionResolved {
		return colorResolved
	}
	switch severity {
	case "critical":
		return colorCritical
	case "warning":
		return colorWarning
	default:
		return colorInfo
	}
}

func embedTitle(transition, severity, ruleID string) string {
	switch transition {
	case TransitionResolved:
		return fmt.Sprintf("[RESOLVED] %s", ruleID)
	case TransitionTest:
		return fmt.Sprintf("[TEST] %s", ruleID)
	default:
		return fmt.Sprintf("[%s] FIRING: %s", strings.ToUpper(severity), ruleID)
	}
}

func formatValueVsThreshold(observed *float64, op string, threshold *float64) string {
	switch {
	case observed != nil && threshold != nil:
		obsStr := formatNumber(*observed)
		thrStr := formatNumber(*threshold)
		if op != "" {
			return fmt.Sprintf("%s (threshold %s %s)", obsStr, op, thrStr)
		}
		return fmt.Sprintf("%s vs %s", obsStr, thrStr)
	case observed != nil:
		return formatNumber(*observed)
	case threshold != nil:
		thrStr := formatNumber(*threshold)
		if op != "" {
			return fmt.Sprintf("threshold %s %s", op, thrStr)
		}
		return fmt.Sprintf("threshold %s", thrStr)
	default:
		return ""
	}
}

func formatNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
