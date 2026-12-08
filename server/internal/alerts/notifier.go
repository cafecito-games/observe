// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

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

// VoxNotifier invokes the vox CLI to send Discord embed notifications.
type VoxNotifier struct {
	cfg     config.NotifierConfig
	timeout time.Duration
}

// NewVoxNotifier constructs a VoxNotifier from configuration.
func NewVoxNotifier(cfg config.NotifierConfig) *VoxNotifier {
	if cfg.VoxBin == "" {
		cfg.VoxBin = config.DefaultVoxBin
	}
	if cfg.Mode == "" {
		cfg.Mode = "webhook"
	}
	return &VoxNotifier{
		cfg:     cfg,
		timeout: defaultVoxTimeout,
	}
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
		return NewVoxNotifier(cfg)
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

// Notify formats a Discord JSON payload and pipes it to the vox CLI on stdin.
func (n *VoxNotifier) Notify(ctx context.Context, event Notification) error {
	payload, err := buildDiscordPayload(event)
	if err != nil {
		return fmt.Errorf("build discord payload: %w", err)
	}

	args, envKey, envVal, err := n.commandSpec()
	if err != nil {
		return err
	}

	execCtx, cancel := context.WithTimeout(ctx, n.timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, n.cfg.VoxBin, args...)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Env = withEnvVar(os.Environ(), envKey, envVal)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail != "" {
			return fmt.Errorf("vox %s failed: %w: %s", n.cfg.Mode, err, detail)
		}
		return fmt.Errorf("vox %s failed: %w", n.cfg.Mode, err)
	}
	return nil
}

func (n *VoxNotifier) commandSpec() (args []string, envKey, envVal string, err error) {
	switch n.cfg.Mode {
	case "", "webhook":
		webhookURL := strings.TrimSpace(n.cfg.WebhookURL)
		if webhookURL == "" && n.cfg.WebhookURLEnv != "" {
			webhookURL = strings.TrimSpace(os.Getenv(n.cfg.WebhookURLEnv))
		}
		if webhookURL == "" {
			webhookURL = strings.TrimSpace(os.Getenv("DISCORD_WEBHOOK_URL"))
		}
		if webhookURL == "" {
			return nil, "", "", errors.New("discord webhook url is not configured")
		}
		return []string{
			"webhook", "post",
			"--payload-file", "-",
			"--truncate",
			"--escape-fields",
			"--json",
		}, "DISCORD_WEBHOOK_URL", webhookURL, nil

	case "bot":
		channelID := strings.TrimSpace(n.cfg.ChannelID)
		if channelID == "" {
			return nil, "", "", errors.New("discord channel_id is required in bot mode")
		}
		botToken := strings.TrimSpace(n.cfg.BotToken)
		if botToken == "" && n.cfg.BotTokenEnv != "" {
			botToken = strings.TrimSpace(os.Getenv(n.cfg.BotTokenEnv))
		}
		if botToken == "" {
			botToken = strings.TrimSpace(os.Getenv("DISCORD_BOT_TOKEN"))
		}
		if botToken == "" {
			return nil, "", "", errors.New("discord bot token is not configured")
		}
		return []string{
			"message", "send", channelID,
			"--payload-file", "-",
			"--json",
		}, "DISCORD_BOT_TOKEN", botToken, nil

	default:
		return nil, "", "", fmt.Errorf("unsupported vox notifier mode %q", n.cfg.Mode)
	}
}

type discordPayload struct {
	Content         string                `json:"content,omitempty"`
	Embeds          []discordEmbed        `json:"embeds"`
	AllowedMentions discordAllowedMention `json:"allowed_mentions"`
}

type discordAllowedMention struct {
	Parse []string `json:"parse"`
	Roles []string `json:"roles,omitempty"`
}

type discordEmbed struct {
	Title       string              `json:"title"`
	Description string              `json:"description,omitempty"`
	Color       int                 `json:"color"`
	Fields      []discordEmbedField `json:"fields,omitempty"`
	Timestamp   string              `json:"timestamp,omitempty"`
	Footer      *discordEmbedFooter `json:"footer,omitempty"`
}

type discordEmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

type discordEmbedFooter struct {
	Text string `json:"text"`
}

func buildDiscordPayload(event Notification) ([]byte, error) {
	transition := strings.ToLower(strings.TrimSpace(event.Transition))
	if transition == "" {
		transition = TransitionFiring
	}
	severity := strings.ToLower(strings.TrimSpace(event.Severity))
	if severity == "" {
		severity = "info"
	}

	color := embedColor(transition, severity)
	title := embedTitle(transition, severity, event.RuleID)

	fields := make([]discordEmbedField, 0, 5)
	if event.Project != "" {
		fields = append(fields, discordEmbedField{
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
		fields = append(fields, discordEmbedField{
			Name:   "Rule",
			Value:  ruleLabel,
			Inline: true,
		})
	}

	target := event.GroupKey
	if target == "" {
		target = "all"
	}
	fields = append(fields, discordEmbedField{
		Name:   "Target",
		Value:  target,
		Inline: true,
	})

	if valueSummary := formatValueVsThreshold(event.ObservedValue, event.Operator, event.Threshold); valueSummary != "" {
		fields = append(fields, discordEmbedField{
			Name:   "Value vs Threshold",
			Value:  valueSummary,
			Inline: true,
		})
	}

	if event.TriageCommand != "" {
		fields = append(fields, discordEmbedField{
			Name:   "Quick Triage",
			Value:  "`" + event.TriageCommand + "`",
			Inline: false,
		})
	}

	ts := event.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	payload := discordPayload{
		Embeds: []discordEmbed{
			{
				Title:       title,
				Description: event.Summary,
				Color:       color,
				Fields:      fields,
				Timestamp:   ts.UTC().Format(time.RFC3339),
				Footer:      &discordEmbedFooter{Text: "Observe Alerts"},
			},
		},
		AllowedMentions: discordAllowedMention{
			Parse: []string{},
		},
	}

	roleID := strings.TrimSpace(event.MentionRoleID)
	if transition == TransitionFiring && roleID != "" {
		payload.Content = fmt.Sprintf("<@&%s>", roleID)
		payload.AllowedMentions.Roles = []string{roleID}
	}

	return json.Marshal(payload)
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

func withEnvVar(base []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, prefix+value)
	return out
}
