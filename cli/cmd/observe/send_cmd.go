// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	mathrand "math/rand/v2"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

const (
	envObserveDSN = "OBSERVE_DSN"
	envSentryDSN  = "SENTRY_DSN"
)

type parsedDSN struct {
	EnvelopeURL string
	PublicKey   string
	SecretKey   string
	ProjectID   string
	Host        string
}

type sendCommonOptions struct {
	dsn     string
	service string
	server  string
	env     string
	release string
	traceID string
	timeout time.Duration
}

type outboundEnvelopeItem struct {
	Header  map[string]any
	Payload []byte
}

type sendResult struct {
	Kind      string `json:"kind"`
	ProjectID string `json:"project_id"`
	EventID   string `json:"event_id,omitempty"`
	TraceID   string `json:"trace_id,omitempty"`
	ItemsSent int    `json:"items_sent"`
	Status    string `json:"status"`
}

func (app *cliApp) newSendCommand() *cobra.Command {
	common := &sendCommonOptions{
		timeout: 10 * time.Second,
	}

	cmd := &cobra.Command{
		Use:   "send",
		Short: "Send metrics, logs, events, feedback, or demo telemetry to a Sentry/Observe DSN",
		Long: "Send telemetry envelopes directly to an Observe (or Sentry) ingest endpoint.\n" +
			"Configure the target with --dsn, OBSERVE_DSN, or SENTRY_DSN.\n\n" +
			"Useful for smoke-testing deployments, shipping shell/cron metrics, and seeding live demos.",
	}

	pflags := cmd.PersistentFlags()
	pflags.StringVar(&common.dsn, "dsn", "", "Sentry/Observe DSN (env: OBSERVE_DSN, fallback: SENTRY_DSN)")
	pflags.StringVar(&common.service, "service", "", "Service tag/attribute (e.g. gameserver, api)")
	pflags.StringVar(&common.server, "server", "", "Server ID tag/attribute (e.g. node-1)")
	pflags.StringVar(&common.env, "env", "", "Environment (e.g. production, dev)")
	pflags.StringVar(&common.release, "release", "", "Release identifier (e.g. game-server@0.14.2)")
	pflags.StringVar(&common.traceID, "trace", "", "Optional 32-hex trace ID for correlation")
	pflags.DurationVar(&common.timeout, "timeout", common.timeout, "HTTP request timeout")

	cmd.AddCommand(
		app.newSendMetricCommand(common),
		app.newSendLogCommand(common),
		app.newSendEventCommand(common),
		app.newSendFeedbackCommand(common),
		app.newSendDemoCommand(common),
	)
	return cmd
}

func (app *cliApp) resolveDSN(common *sendCommonOptions) (*parsedDSN, error) {
	raw := strings.TrimSpace(common.dsn)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv(envObserveDSN))
	}
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv(envSentryDSN))
	}
	if raw == "" {
		return nil, usageError("DSN is required: pass --dsn or set %s / %s", envObserveDSN, envSentryDSN)
	}
	return parseSentryDSN(raw)
}

func parseSentryDSN(raw string) (*parsedDSN, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, usageError("invalid --dsn: %v", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, usageError("invalid --dsn scheme %q: must be http or https", parsed.Scheme)
	}
	if parsed.Host == "" {
		return nil, usageError("invalid --dsn: host is required")
	}
	if parsed.User == nil || strings.TrimSpace(parsed.User.Username()) == "" {
		return nil, usageError("invalid --dsn: public key userinfo is required")
	}
	trimmedPath := strings.Trim(parsed.Path, "/")
	if trimmedPath == "" {
		return nil, usageError("invalid --dsn: project ID path is required")
	}
	parts := strings.Split(trimmedPath, "/")
	projectID := parts[len(parts)-1]
	prefix := ""
	if len(parts) > 1 {
		prefix = "/" + strings.Join(parts[:len(parts)-1], "/")
	}
	secret, _ := parsed.User.Password()
	envelopeURL := fmt.Sprintf("%s://%s%s/api/%s/envelope/", parsed.Scheme, parsed.Host, prefix, url.PathEscape(projectID))
	return &parsedDSN{
		EnvelopeURL: envelopeURL,
		PublicKey:   parsed.User.Username(),
		SecretKey:   secret,
		ProjectID:   projectID,
		Host:        parsed.Host,
	}, nil
}

func (app *cliApp) newSendMetricCommand(common *sendCommonOptions) *cobra.Command {
	var (
		metricType   string
		unit         string
		attrsRaw     []string
		timestampRaw string
	)

	cmd := &cobra.Command{
		Use:   "metric <name> <value>",
		Short: "Send a Sentry trace_metric (counter, gauge, or distribution)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dsn, err := app.resolveDSN(common)
			if err != nil {
				return err
			}
			name := strings.TrimSpace(args[0])
			if name == "" {
				return usageError("metric name cannot be empty")
			}
			value, err := strconv.ParseFloat(args[1], 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				return usageError("invalid metric value %q: must be a finite number", args[1])
			}
			metricTypeNorm := strings.ToLower(strings.TrimSpace(metricType))
			switch metricTypeNorm {
			case "counter", "gauge", "distribution":
			default:
				return usageError("invalid --type %q: must be counter, gauge, or distribution", metricType)
			}
			ts, err := resolveSendTimestamp(timestampRaw)
			if err != nil {
				return err
			}
			attrs, err := buildSentryAttributes(common, attrsRaw)
			if err != nil {
				return err
			}

			var wireValue any = value
			if metricTypeNorm == "counter" {
				wireValue = int64(math.Round(value))
			}

			metricItem := map[string]any{
				"timestamp":  ts.UTC().Format(time.RFC3339Nano),
				"type":       metricTypeNorm,
				"name":       name,
				"value":      wireValue,
				"attributes": attrs,
			}
			if unit != "" {
				metricItem["unit"] = unit
			}
			if common.traceID != "" {
				metricItem["trace_id"] = common.traceID
			}

			payload, err := json.Marshal(map[string]any{"items": []any{metricItem}})
			if err != nil {
				return runtimeError(err)
			}
			item := outboundEnvelopeItem{
				Header: map[string]any{
					"type":         "trace_metric",
					"item_count":   1,
					"content_type": "application/vnd.sentry.items.trace-metric+json",
				},
				Payload: payload,
			}
			if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, "", ts, []outboundEnvelopeItem{item}); err != nil {
				return runtimeError(err)
			}

			res := sendResult{
				Kind:      "metric",
				ProjectID: dsn.ProjectID,
				TraceID:   common.traceID,
				ItemsSent: 1,
				Status:    "accepted",
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Sent %s %s=%v to project %s (%s)\n", metricTypeNorm, name, wireValue, dsn.ProjectID, dsn.Host)
			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&metricType, "type", "gauge", "Metric type (counter, gauge, distribution)")
	flags.StringVar(&unit, "unit", "", "Metric unit (e.g. millisecond, byte, second)")
	flags.StringArrayVar(&attrsRaw, "attr", nil, "Structured attribute key=value (repeatable)")
	flags.StringVar(&timestampRaw, "timestamp", "", "Metric timestamp (RFC3339, default now)")
	return cmd
}

func (app *cliApp) newSendLogCommand(common *sendCommonOptions) *cobra.Command {
	var (
		level        string
		attrsRaw     []string
		timestampRaw string
	)

	cmd := &cobra.Command{
		Use:   "log <message>",
		Short: "Send a Sentry structured log record",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dsn, err := app.resolveDSN(common)
			if err != nil {
				return err
			}
			body := args[0]
			if strings.TrimSpace(body) == "" {
				return usageError("log message cannot be empty")
			}
			levelNorm, severity, err := parseSendLogLevel(level)
			if err != nil {
				return err
			}
			ts, err := resolveSendTimestamp(timestampRaw)
			if err != nil {
				return err
			}
			attrs, err := buildSentryAttributes(common, attrsRaw)
			if err != nil {
				return err
			}

			logItem := map[string]any{
				"timestamp":       ts.UTC().Format(time.RFC3339Nano),
				"level":           levelNorm,
				"severity_number": severity,
				"body":            body,
				"attributes":      attrs,
			}
			if common.traceID != "" {
				logItem["trace_id"] = common.traceID
			}

			payload, err := json.Marshal(map[string]any{"items": []any{logItem}})
			if err != nil {
				return runtimeError(err)
			}
			item := outboundEnvelopeItem{
				Header: map[string]any{
					"type":         "log",
					"item_count":   1,
					"content_type": "application/vnd.sentry.items.log+json",
				},
				Payload: payload,
			}
			if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, "", ts, []outboundEnvelopeItem{item}); err != nil {
				return runtimeError(err)
			}

			res := sendResult{
				Kind:      "log",
				ProjectID: dsn.ProjectID,
				TraceID:   common.traceID,
				ItemsSent: 1,
				Status:    "accepted",
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Sent %s log to project %s (%s)\n", levelNorm, dsn.ProjectID, dsn.Host)
			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&level, "level", "info", "Log level (trace, debug, info, warn, error, fatal)")
	flags.StringArrayVar(&attrsRaw, "attr", nil, "Structured attribute key=value (repeatable)")
	flags.StringVar(&timestampRaw, "timestamp", "", "Log timestamp (RFC3339, default now)")
	return cmd
}

func (app *cliApp) newSendEventCommand(common *sendCommonOptions) *cobra.Command {
	var (
		level         string
		exceptionType string
		tagsRaw       []string
		attachPaths   []string
		userID        string
		timestampRaw  string
	)

	cmd := &cobra.Command{
		Use:   "event <message>",
		Short: "Send a Sentry error/message event with optional file attachments",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dsn, err := app.resolveDSN(common)
			if err != nil {
				return err
			}
			message := args[0]
			if strings.TrimSpace(message) == "" {
				return usageError("event message cannot be empty")
			}
			levelNorm := strings.ToLower(strings.TrimSpace(level))
			switch levelNorm {
			case "debug", "info", "warning", "warn", "error", "fatal":
				if levelNorm == "warn" {
					levelNorm = "warning"
				}
			default:
				return usageError("invalid --level %q: must be debug, info, warning, error, or fatal", level)
			}
			ts, err := resolveSendTimestamp(timestampRaw)
			if err != nil {
				return err
			}
			tags, err := parseKeyValueFlags(tagsRaw, "--tag")
			if err != nil {
				return err
			}
			if tags == nil {
				tags = make(map[string]string)
			}
			if common.service != "" {
				tags["service"] = common.service
			}
			if common.server != "" {
				tags["server_id"] = common.server
			}

			eventID := randomHex(16)
			eventBody := map[string]any{
				"event_id":  eventID,
				"timestamp": ts.UTC().Format(time.RFC3339Nano),
				"level":     levelNorm,
				"tags":      tags,
			}
			if common.env != "" {
				eventBody["environment"] = common.env
			}
			if common.release != "" {
				eventBody["release"] = common.release
			}
			if userID != "" {
				eventBody["user"] = map[string]any{"id": userID}
			}
			if common.traceID != "" {
				eventBody["contexts"] = map[string]any{
					"trace": map[string]any{
						"trace_id": common.traceID,
						"span_id":  randomHex(8),
					},
				}
			}
			if strings.TrimSpace(exceptionType) != "" {
				eventBody["exception"] = map[string]any{
					"values": []map[string]any{
						{
							"type":  strings.TrimSpace(exceptionType),
							"value": message,
						},
					},
				}
			} else {
				eventBody["message"] = message
			}

			eventPayload, err := json.Marshal(eventBody)
			if err != nil {
				return runtimeError(err)
			}
			items := []outboundEnvelopeItem{
				{
					Header:  map[string]any{"type": "event"},
					Payload: eventPayload,
				},
			}

			for _, path := range attachPaths {
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					return runtimeError(fmt.Errorf("read attachment %q: %w", path, readErr))
				}
				filename := filepath.Base(path)
				contentType := mime.TypeByExtension(filepath.Ext(filename))
				if contentType == "" {
					contentType = http.DetectContentType(data)
				}
				items = append(items, outboundEnvelopeItem{
					Header: map[string]any{
						"type":         "attachment",
						"filename":     filename,
						"content_type": contentType,
					},
					Payload: data,
				})
			}

			if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, eventID, ts, items); err != nil {
				return runtimeError(err)
			}

			res := sendResult{
				Kind:      "event",
				ProjectID: dsn.ProjectID,
				EventID:   eventID,
				TraceID:   common.traceID,
				ItemsSent: len(items),
				Status:    "accepted",
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Sent %s event %s (%d attachment(s)) to project %s (%s)\n", levelNorm, eventID, len(attachPaths), dsn.ProjectID, dsn.Host)
			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&level, "level", "error", "Event level (debug, info, warning, error, fatal)")
	flags.StringVar(&exceptionType, "exception-type", "", "Optional exception type (emits structured exception instead of plain message)")
	flags.StringArrayVar(&tagsRaw, "tag", nil, "Event tag key=value (repeatable)")
	flags.StringArrayVar(&attachPaths, "attach", nil, "Attach local file to the event (repeatable)")
	flags.StringVar(&userID, "user-id", "", "Optional user ID")
	flags.StringVar(&timestampRaw, "timestamp", "", "Event timestamp (RFC3339, default now)")
	return cmd
}

func (app *cliApp) newSendFeedbackCommand(common *sendCommonOptions) *cobra.Command {
	var (
		name         string
		assocEventID string
		timestampRaw string
	)

	cmd := &cobra.Command{
		Use:   "feedback <message>",
		Short: "Send a Sentry v2 user feedback record",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dsn, err := app.resolveDSN(common)
			if err != nil {
				return err
			}
			message := args[0]
			if strings.TrimSpace(message) == "" {
				return usageError("feedback message cannot be empty")
			}
			ts, err := resolveSendTimestamp(timestampRaw)
			if err != nil {
				return err
			}

			eventID := randomHex(16)
			fb := map[string]any{
				"message": message,
			}
			if name != "" {
				fb["name"] = name
			}
			if assocEventID != "" {
				fb["associated_event_id"] = assocEventID
			}
			body := map[string]any{
				"event_id":  eventID,
				"timestamp": ts.UTC().Format(time.RFC3339Nano),
				"contexts": map[string]any{
					"feedback": fb,
				},
			}
			if common.env != "" {
				body["environment"] = common.env
			}
			if common.release != "" {
				body["release"] = common.release
			}
			payload, err := json.Marshal(body)
			if err != nil {
				return runtimeError(err)
			}
			item := outboundEnvelopeItem{
				Header:  map[string]any{"type": "feedback"},
				Payload: payload,
			}
			if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, eventID, ts, []outboundEnvelopeItem{item}); err != nil {
				return runtimeError(err)
			}

			res := sendResult{
				Kind:      "feedback",
				ProjectID: dsn.ProjectID,
				EventID:   eventID,
				ItemsSent: 1,
				Status:    "accepted",
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, res)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Sent feedback %s to project %s (%s)\n", eventID, dsn.ProjectID, dsn.Host)
			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&name, "name", "", "Reporter name (e.g. character name)")
	flags.StringVar(&assocEventID, "event-id", "", "Associated event ID")
	flags.StringVar(&timestampRaw, "timestamp", "", "Feedback timestamp (RFC3339, default now)")
	return cmd
}

type demoSummary struct {
	ProjectID      string `json:"project_id"`
	ServerID       string `json:"server_id"`
	Service        string `json:"service"`
	TraceID        string `json:"trace_id"`
	EventID        string `json:"event_id"`
	FeedbackID     string `json:"feedback_id"`
	MetricsSent    int    `json:"metrics_sent"`
	LogsSent       int    `json:"logs_sent"`
	EventsSent     int    `json:"events_sent"`
	SessionsSent   int    `json:"sessions_sent"`
	LiveTicksSent  int    `json:"live_ticks_sent,omitempty"`
	BackfillPoints int    `json:"backfill_points"`
}

func (app *cliApp) newSendDemoCommand(common *sendCommonOptions) *cobra.Command {
	var (
		points   int
		live     bool
		interval time.Duration
		seed     uint64
	)

	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Seed realistic game-server metrics, logs, errors, traces, feedback, and sessions",
		Long: "Generates realistic game-server telemetry (5 minutes of 10s tick latency with a >50ms\n" +
			"overrun spike, per-ECS-system latencies, gauges, correlated trace/spans/logs/error, player /bug\n" +
			"feedback with bug_report.json attachment, and release sessions) and sends it via Sentry envelopes.\n\n" +
			"Pass --live to continue streaming live ticks and logs until Ctrl+C (great alongside `observe top`).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dsn, err := app.resolveDSN(common)
			if err != nil {
				return err
			}
			if points < 1 {
				return usageError("--points must be at least 1")
			}
			if interval <= 0 {
				return usageError("--interval must be positive")
			}

			serverID := common.server
			if serverID == "" {
				serverID = "node-1"
			}
			service := common.service
			if service == "" {
				service = "gameserver"
			}
			env := common.env
			if env == "" {
				env = "production"
			}
			release := common.release
			if release == "" {
				release = "game-server@0.14.2"
			}

			rng := mathrand.New(mathrand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
			now := time.Now().UTC()
			traceID := common.traceID
			if traceID == "" {
				traceID = randomHex(16)
			}
			errorEventID := randomHex(16)
			bugEventID := randomHex(16)
			feedbackID := randomHex(16)

			systems := []struct {
				name   string
				baseMs float64
			}{
				{"ai.perception", 11.4},
				{"broadcast.finalize", 7.8},
				{"movement.plan", 5.2},
				{"combat.resolve", 3.6},
				{"persistence.flush", 2.9},
				{"physics.collision", 1.8},
			}

			baseAttrs := map[string]any{
				"service":            sentryAttr(service),
				"server_id":          sentryAttr(serverID),
				"sentry.environment": sentryAttr(env),
				"sentry.release":     sentryAttr(release),
			}

			var metrics []any
			spikeCenter := float64(points) * 0.7
			for step := range points {
				ts := now.Add(-time.Duration(points-1-step) * 10 * time.Second)
				tsStr := ts.Format(time.RFC3339Nano)
				diff := float64(step) - spikeCenter
				spike := 36.0 * math.Exp(-(diff*diff)/5.5)

				for range 12 {
					tickMs := 14.0 + spike + rng.NormFloat64()*3.2
					if rng.Float64() < 0.08 {
						tickMs += 12.0
					}
					if tickMs < 4.0 {
						tickMs = 4.0
					}
					metrics = append(metrics, map[string]any{
						"timestamp":  tsStr,
						"type":       "distribution",
						"name":       "game.tick.duration_ms",
						"value":      math.Round(tickMs*100) / 100,
						"unit":       "millisecond",
						"attributes": baseAttrs,
					})
				}

				for _, sys := range systems {
					val := sys.baseMs*(1.0+spike/22.0) + rng.NormFloat64()*0.8
					if val < 0.3 {
						val = 0.3
					}
					sysAttrs := cloneAnyMap(baseAttrs)
					sysAttrs["system"] = sentryAttr(sys.name)
					metrics = append(metrics, map[string]any{
						"timestamp":  tsStr,
						"type":       "distribution",
						"name":       "game.tick.system_ms",
						"value":      math.Round(val*100) / 100,
						"unit":       "millisecond",
						"attributes": sysAttrs,
					})
				}

				players := float64(142 + int(8*math.Sin(float64(step)/5.0)))
				memBytes := float64(312*1024*1024 + step*512*1024)
				queueDepth := float64(2 + int(spike/6.0))
				metrics = append(metrics,
					map[string]any{"timestamp": tsStr, "type": "gauge", "name": "game.players", "value": players, "attributes": baseAttrs},
					map[string]any{"timestamp": tsStr, "type": "gauge", "name": "game.ecs.memory_used_bytes", "value": memBytes, "unit": "byte", "attributes": baseAttrs},
					map[string]any{"timestamp": tsStr, "type": "gauge", "name": "game.input_queue.depth", "value": queueDepth, "attributes": baseAttrs},
					map[string]any{"timestamp": tsStr, "type": "counter", "name": "game.chat.messages", "value": int64(3 + rng.IntN(7)), "attributes": baseAttrs},
				)
			}

			// Send metrics in batches of 100 (matching sentry-go batchProcessor).
			for start := 0; start < len(metrics); start += 100 {
				end := min(start+100, len(metrics))
				payload, marshalErr := json.Marshal(map[string]any{"items": metrics[start:end]})
				if marshalErr != nil {
					return runtimeError(marshalErr)
				}
				item := outboundEnvelopeItem{
					Header: map[string]any{
						"type":         "trace_metric",
						"item_count":   end - start,
						"content_type": "application/vnd.sentry.items.trace-metric+json",
					},
					Payload: payload,
				}
				if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, "", now, []outboundEnvelopeItem{item}); err != nil {
					return runtimeError(err)
				}
			}

			// Send correlated structured logs.
			spikeTime := now.Add(-90 * time.Second)
			logItems := []any{
				map[string]any{
					"timestamp":       spikeTime.Format(time.RFC3339Nano),
					"trace_id":        traceID,
					"level":           "warn",
					"severity_number": 13,
					"body":            "slow tick: 61.4ms exceeded 50ms budget",
					"attributes": mergeAnyMaps(baseAttrs, map[string]any{
						"slowest_systems": sentryAttr("ai.perception=28.1ms,broadcast.finalize=14.3ms"),
					}),
				},
				map[string]any{
					"timestamp":       spikeTime.Add(3 * time.Second).Format(time.RFC3339Nano),
					"trace_id":        traceID,
					"level":           "error",
					"severity_number": 17,
					"body":            "milestone flush retry: apps/api returned 503",
					"attributes": mergeAnyMaps(baseAttrs, map[string]any{
						"queue_depth": sentryAttr(42),
					}),
				},
				map[string]any{
					"timestamp":       now.Add(-30 * time.Second).Format(time.RFC3339Nano),
					"level":           "warn",
					"severity_number": 13,
					"body":            "slow tick: 54.8ms exceeded 50ms budget",
					"attributes": mergeAnyMaps(baseAttrs, map[string]any{
						"players": sentryAttr(149),
					}),
				},
			}
			logsPayload, err := json.Marshal(map[string]any{"items": logItems})
			if err != nil {
				return runtimeError(err)
			}
			if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, "", now, []outboundEnvelopeItem{{
				Header: map[string]any{
					"type":         "log",
					"item_count":   len(logItems),
					"content_type": "application/vnd.sentry.items.log+json",
				},
				Payload: logsPayload,
			}}); err != nil {
				return runtimeError(err)
			}

			// Send correlated error event + performance transaction with child spans.
			rootSpanID := randomHex(8)
			errorEventPayload, err := json.Marshal(map[string]any{
				"event_id":    errorEventID,
				"timestamp":   spikeTime.Add(4 * time.Second).Format(time.RFC3339Nano),
				"level":       "error",
				"environment": env,
				"release":     release,
				"tags":        map[string]string{"service": service, "server_id": serverID},
				"contexts": map[string]any{
					"trace": map[string]any{"trace_id": traceID, "span_id": rootSpanID},
				},
				"exception": map[string]any{
					"values": []map[string]any{{
						"type":  "*gamestore.WriteConflictError",
						"value": "pebble batch commit timed out",
						"stacktrace": map[string]any{
							"frames": []map[string]any{{
								"filename": "internal/gamestore/pebble.go",
								"function": "FlushBatch",
								"lineno":   2985,
								"in_app":   true,
							}},
						},
					}},
				},
			})
			if err != nil {
				return runtimeError(err)
			}
			txStart := float64(spikeTime.UnixNano()) / 1e9
			txPayload, err := json.Marshal(map[string]any{
				"event_id":        randomHex(16),
				"transaction":     "world.tick.step",
				"start_timestamp": txStart,
				"timestamp":       txStart + 0.0614,
				"environment":     env,
				"release":         release,
				"tags":            map[string]string{"service": service, "server_id": serverID},
				"contexts": map[string]any{
					"trace": map[string]any{
						"trace_id": traceID,
						"span_id":  rootSpanID,
						"op":       "game.tick",
						"status":   "deadline_exceeded",
					},
				},
				"spans": []map[string]any{
					{
						"span_id":         randomHex(8),
						"parent_span_id":  rootSpanID,
						"op":              "ecs.ai.perception",
						"description":     "scan 480 mobs",
						"start_timestamp": txStart,
						"timestamp":       txStart + 0.0281,
						"status":          "ok",
					},
					{
						"span_id":         randomHex(8),
						"parent_span_id":  rootSpanID,
						"op":              "ecs.broadcast.finalize",
						"description":     "fanout snapshots",
						"start_timestamp": txStart + 0.0281,
						"timestamp":       txStart + 0.0424,
						"status":          "ok",
					},
				},
			})
			if err != nil {
				return runtimeError(err)
			}
			if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, errorEventID, now, []outboundEnvelopeItem{
				{Header: map[string]any{"type": "event"}, Payload: errorEventPayload},
				{Header: map[string]any{"type": "transaction"}, Payload: txPayload},
			}); err != nil {
				return runtimeError(err)
			}

			// Send /bug event + bug_report.json attachment + feedback + sessions.
			bugEventPayload, err := json.Marshal(map[string]any{
				"event_id":    bugEventID,
				"timestamp":   now.Add(-20 * time.Second).Format(time.RFC3339Nano),
				"level":       "info",
				"environment": env,
				"release":     release,
				"message":     "player.bug_report",
				"tags":        map[string]string{"zone": "town_square", "server_id": serverID, "tiles_agree": "false"},
			})
			if err != nil {
				return runtimeError(err)
			}
			bugAttachment, err := json.MarshalIndent(map[string]any{
				"zone":        "town_square",
				"server_id":   serverID,
				"client_tile": []int{14, 22},
				"server_tile": []int{15, 22},
				"tiles_agree": false,
			}, "", "  ")
			if err != nil {
				return runtimeError(err)
			}
			feedbackPayload, err := json.Marshal(map[string]any{
				"event_id":    feedbackID,
				"timestamp":   now.Add(-20 * time.Second).Format(time.RFC3339Nano),
				"environment": env,
				"release":     release,
				"contexts": map[string]any{
					"feedback": map[string]any{
						"associated_event_id": bugEventID,
						"name":                "PlayerOne",
						"message":             "Rubberbanded near the blacksmith fence!",
					},
				},
			})
			if err != nil {
				return runtimeError(err)
			}
			sessionOK, _ := json.Marshal(map[string]any{"status": "ok", "attrs": map[string]any{"release": release, "environment": env}})
			sessionCrashed, _ := json.Marshal(map[string]any{"status": "crashed", "attrs": map[string]any{"release": release, "environment": env}})

			if err := app.postEnvelope(cmd.Context(), dsn, common.timeout, bugEventID, now, []outboundEnvelopeItem{
				{Header: map[string]any{"type": "event"}, Payload: bugEventPayload},
				{Header: map[string]any{"type": "attachment", "filename": "bug_report.json", "content_type": "application/json"}, Payload: bugAttachment},
				{Header: map[string]any{"type": "feedback"}, Payload: feedbackPayload},
				{Header: map[string]any{"type": "session"}, Payload: sessionOK},
				{Header: map[string]any{"type": "session"}, Payload: sessionOK},
				{Header: map[string]any{"type": "session"}, Payload: sessionCrashed},
			}); err != nil {
				return runtimeError(err)
			}

			summary := demoSummary{
				ProjectID:      dsn.ProjectID,
				ServerID:       serverID,
				Service:        service,
				TraceID:        traceID,
				EventID:        errorEventID,
				FeedbackID:     feedbackID,
				MetricsSent:    len(metrics),
				LogsSent:       len(logItems),
				EventsSent:     2,
				SessionsSent:   3,
				BackfillPoints: points,
			}

			if live {
				liveCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
				defer stop()
				if !app.jsonOutput {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Seeded demo data for %s/%s. Streaming live every %s (Ctrl+C to stop)...\n", service, serverID, interval)
				}
				ticker := time.NewTicker(interval)
				defer ticker.Stop()

				tickNumber := 0
				for {
					select {
					case <-liveCtx.Done():
						goto done
					case tickTime := <-ticker.C:
						tickNumber++
						tsStr := tickTime.UTC().Format(time.RFC3339Nano)
						tickMs := 15.0 + 12.0*math.Abs(math.Sin(float64(tickNumber)/8.0)) + rng.NormFloat64()*3.0
						if tickNumber%15 == 0 {
							tickMs = 56.0 + rng.Float64()*12.0
						}
						if tickMs < 4.0 {
							tickMs = 4.0
						}
						tickMetrics := []any{
							map[string]any{
								"timestamp":  tsStr,
								"type":       "distribution",
								"name":       "game.tick.duration_ms",
								"value":      math.Round(tickMs*100) / 100,
								"unit":       "millisecond",
								"attributes": baseAttrs,
							},
							map[string]any{
								"timestamp":  tsStr,
								"type":       "gauge",
								"name":       "game.players",
								"value":      float64(145 + rng.IntN(10)),
								"attributes": baseAttrs,
							},
						}
						mp, _ := json.Marshal(map[string]any{"items": tickMetrics})
						envItems := []outboundEnvelopeItem{{
							Header: map[string]any{
								"type":         "trace_metric",
								"item_count":   len(tickMetrics),
								"content_type": "application/vnd.sentry.items.trace-metric+json",
							},
							Payload: mp,
						}}
						if tickMs > 50 {
							lp, _ := json.Marshal(map[string]any{
								"items": []any{map[string]any{
									"timestamp":       tsStr,
									"level":           "warn",
									"severity_number": 13,
									"body":            fmt.Sprintf("slow tick: %.1fms exceeded 50ms budget", tickMs),
									"attributes":      baseAttrs,
								}},
							})
							envItems = append(envItems, outboundEnvelopeItem{
								Header: map[string]any{
									"type":         "log",
									"item_count":   1,
									"content_type": "application/vnd.sentry.items.log+json",
								},
								Payload: lp,
							})
							summary.LogsSent++
						}
						if err := app.postEnvelope(liveCtx, dsn, common.timeout, "", tickTime.UTC(), envItems); err != nil {
							if liveCtx.Err() != nil {
								goto done
							}
							return runtimeError(err)
						}
						summary.LiveTicksSent++
						summary.MetricsSent += len(tickMetrics)
					}
				}
			}

		done:
			if app.jsonOutput {
				return app.writeJSON(cmd, summary)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(),
				"Sent demo telemetry to project %s (%s): %d metrics, %d logs, %d events, 1 feedback, %d sessions (trace=%s)\n",
				summary.ProjectID, dsn.Host, summary.MetricsSent, summary.LogsSent, summary.EventsSent, summary.SessionsSent, summary.TraceID,
			)
			return nil
		},
	}

	flags := cmd.Flags()
	flags.IntVar(&points, "points", 30, "Number of 10-second historical backfill intervals (30 = 5m)")
	flags.BoolVar(&live, "live", false, "Continue streaming live ticks and warn logs until Ctrl+C")
	flags.DurationVar(&interval, "interval", time.Second, "Emit interval when --live is enabled")
	flags.Uint64Var(&seed, "seed", 42, "Deterministic random seed for generated values")
	return cmd
}

func (app *cliApp) postEnvelope(ctx context.Context, dsn *parsedDSN, timeout time.Duration, eventID string, sentAt time.Time, items []outboundEnvelopeItem) error {
	var buf bytes.Buffer
	header := map[string]any{
		"sent_at": sentAt.UTC().Format(time.RFC3339Nano),
	}
	if eventID != "" {
		header["event_id"] = eventID
	}
	headerBytes, err := json.Marshal(header)
	if err != nil {
		return fmt.Errorf("marshal envelope header: %w", err)
	}
	buf.Write(headerBytes)
	buf.WriteByte('\n')

	for _, item := range items {
		itemHeader := cloneAnyMap(item.Header)
		itemHeader["length"] = len(item.Payload)
		ihBytes, marshalErr := json.Marshal(itemHeader)
		if marshalErr != nil {
			return fmt.Errorf("marshal item header: %w", marshalErr)
		}
		buf.Write(ihBytes)
		buf.WriteByte('\n')
		buf.Write(item.Payload)
		buf.WriteByte('\n')
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, dsn.EnvelopeURL, &buf)
	if err != nil {
		return fmt.Errorf("build ingest request: %w", err)
	}
	auth := fmt.Sprintf("Sentry sentry_version=7, sentry_client=observe-cli/%s, sentry_key=%s", version, dsn.PublicKey)
	if dsn.SecretKey != "" {
		auth += ", sentry_secret=" + dsn.SecretKey
	}
	req.Header.Set("X-Sentry-Auth", auth)
	req.Header.Set("Content-Type", "application/x-sentry-envelope")

	httpClient := app.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send envelope to %s: %w", dsn.Host, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("ingest returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

func resolveSendTimestamp(raw string) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return time.Now().UTC(), nil
	}
	return parseTimestamp(raw)
}

func parseSendLogLevel(raw string) (string, int, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "trace":
		return "trace", 1, nil
	case "debug":
		return "debug", 5, nil
	case "", "info":
		return "info", 9, nil
	case "warn", "warning":
		return "warn", 13, nil
	case "error":
		return "error", 17, nil
	case "fatal":
		return "fatal", 21, nil
	default:
		return "", 0, usageError("invalid --level %q: must be trace, debug, info, warn, error, or fatal", raw)
	}
}

func buildSentryAttributes(common *sendCommonOptions, rawPairs []string) (map[string]any, error) {
	attrs := make(map[string]any)
	if common.service != "" {
		attrs["service"] = sentryAttr(common.service)
	}
	if common.server != "" {
		attrs["server_id"] = sentryAttr(common.server)
	}
	if common.env != "" {
		attrs["sentry.environment"] = sentryAttr(common.env)
	}
	if common.release != "" {
		attrs["sentry.release"] = sentryAttr(common.release)
	}
	parsed, err := parseKeyValueFlags(rawPairs, "--attr")
	if err != nil {
		return nil, err
	}
	for key, val := range parsed {
		attrs[key] = inferSentryAttr(val)
	}
	return attrs, nil
}

func sentryAttr(value any) map[string]any {
	switch typed := value.(type) {
	case bool:
		return map[string]any{"type": "boolean", "value": typed}
	case int:
		return map[string]any{"type": "integer", "value": int64(typed)}
	case int64:
		return map[string]any{"type": "integer", "value": typed}
	case float64:
		return map[string]any{"type": "double", "value": typed}
	default:
		return map[string]any{"type": "string", "value": fmt.Sprint(typed)}
	}
}

func inferSentryAttr(raw string) map[string]any {
	if raw == "true" || raw == "false" {
		return sentryAttr(raw == "true")
	}
	if intVal, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return sentryAttr(intVal)
	}
	if floatVal, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(floatVal) && !math.IsInf(floatVal, 0) {
		return sentryAttr(floatVal)
	}
	return sentryAttr(raw)
}

func cloneAnyMap(src map[string]any) map[string]any {
	dst := make(map[string]any, len(src))
	maps.Copy(dst, src)
	return dst
}

func mergeAnyMaps(base, extra map[string]any) map[string]any {
	merged := cloneAnyMap(base)
	maps.Copy(merged, extra)
	return merged
}

func randomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
