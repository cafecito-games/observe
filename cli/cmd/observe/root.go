// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	defaultQueryURL          = "http://127.0.0.1:8081"
	envObserveURL            = "OBSERVE_URL"
	envObserveToken          = "OBSERVE_TOKEN"
	envObserveAdminToken     = "OBSERVE_ADMIN_TOKEN"
	envObserveDIFUploadToken = "OBSERVE_DIF_UPLOAD_TOKEN"
	envObserveProfile        = "OBSERVE_PROFILE"

	exitCodeOK      = 0
	exitCodeFailure = 1
	exitCodeUsage   = 2
)

type cliError struct {
	exitCode int
	message  string
	err      error
}

func (e *cliError) Error() string {
	if e.message != "" {
		return e.message
	}
	if e.err != nil {
		return e.err.Error()
	}
	return "command failed"
}

func (e *cliError) Unwrap() error {
	return e.err
}

func usageError(format string, args ...any) error {
	return &cliError{
		exitCode: exitCodeUsage,
		message:  fmt.Sprintf(format, args...),
	}
}

func runtimeError(err error) error {
	if err == nil {
		return nil
	}
	var coded *cliError
	if errors.As(err, &coded) {
		return err
	}
	return &cliError{
		exitCode: exitCodeFailure,
		message:  err.Error(),
		err:      err,
	}
}

type cliApp struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	url                  string
	token                string
	adminToken           string
	debugFileUploadToken string
	profile              string
	jsonOutput           bool
	logLevel             string
	logFormat            string

	urlOverride                  bool
	tokenOverride                bool
	adminTokenOverride           bool
	debugFileUploadTokenOverride bool
	profileChosen                bool

	logger             *slog.Logger
	httpClient         *http.Client
	root               *cobra.Command
	now                func() time.Time
	enrollPollInterval time.Duration
	githubPollInterval time.Duration
	isColorTTY         func(io.Writer) bool
	isInputTTY         func(io.Reader) bool
	backendFactory     func(allowAdminTokenFallback bool) (cliBackend, error)
	browserOpener      func(rawURL string) error
}

func runCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	app := newCLIApp(stdin, stdout, stderr)
	return app.execute(ctx, args)
}

func newCLIApp(stdin io.Reader, stdout, stderr io.Writer) *cliApp {
	return &cliApp{
		stdin:     stdin,
		stdout:    stdout,
		stderr:    stderr,
		url:       defaultQueryURL,
		logLevel:  "warn",
		logFormat: "text",
	}
}

func (app *cliApp) execute(ctx context.Context, args []string) int {
	root := app.newRootCommand()
	app.root = root
	root.SetArgs(args)
	root.SetIn(app.stdin)
	root.SetOut(app.stdout)
	root.SetErr(app.stderr)

	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitCodeOK
	}

	var coded *cliError
	if errors.As(err, &coded) {
		_, _ = fmt.Fprintln(app.stderr, coded.Error())
		return coded.exitCode
	}

	_, _ = fmt.Fprintln(app.stderr, err.Error())
	return exitCodeUsage
}

func (app *cliApp) newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "observe",
		Short: "Observe CLI and interactive TUI client",
		Long: "observe — CLI and interactive TUI for querying and managing an Observe server.\n\n" +
			"Connect to a running observe-server via a configured profile, --url/--token, or OBSERVE_URL/OBSERVE_TOKEN.\n\n" +
			"All command data is written strictly to stdout; structured logs and errors go to stderr.\n" +
			"Run `observe describe --json` for a machine-readable command and query schema.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			app.urlOverride = cmd.Flags().Changed("url")
			if !app.urlOverride {
				if envURL := strings.TrimSpace(os.Getenv(envObserveURL)); envURL != "" {
					app.url = envURL
					app.urlOverride = true
				}
			}
			app.tokenOverride = cmd.Flags().Changed("token")
			if !app.tokenOverride {
				if envToken := strings.TrimSpace(os.Getenv(envObserveToken)); envToken != "" {
					app.token = envToken
					app.tokenOverride = true
				}
			}
			app.adminTokenOverride = cmd.Flags().Changed("admin-token")
			if !app.adminTokenOverride {
				if envAdminToken := strings.TrimSpace(os.Getenv(envObserveAdminToken)); envAdminToken != "" {
					app.adminToken = envAdminToken
					app.adminTokenOverride = true
				}
			}
			if cmd.Flags().Lookup("upload-token") != nil {
				app.debugFileUploadTokenOverride = cmd.Flags().Changed("upload-token")
				if !app.debugFileUploadTokenOverride {
					if envUploadToken := strings.TrimSpace(os.Getenv(envObserveDIFUploadToken)); envUploadToken != "" {
						app.debugFileUploadToken = envUploadToken
						app.debugFileUploadTokenOverride = true
					}
				}
			}
			app.profileChosen = cmd.Flags().Changed("profile")
			if !app.profileChosen {
				if envProfile := strings.TrimSpace(os.Getenv(envObserveProfile)); envProfile != "" {
					app.profile = envProfile
					app.profileChosen = true
				}
			}
			return app.initLogger(cmd)
		},
	}

	flags := root.PersistentFlags()
	flags.StringVar(&app.url, "url", app.url, "Observe Query API base URL (env: OBSERVE_URL)")
	flags.StringVar(&app.token, "token", app.token, "Observe Query API Bearer token (env: OBSERVE_TOKEN)")
	flags.StringVar(&app.adminToken, "admin-token", app.adminToken, "Observe Query API admin Bearer token for write operations (env: OBSERVE_ADMIN_TOKEN)")
	flags.StringVar(&app.profile, "profile", app.profile, "Connection profile (env: OBSERVE_PROFILE)")
	flags.BoolVar(&app.jsonOutput, "json", false, "Emit deterministic machine-readable JSON output")
	flags.StringVar(&app.logLevel, "log-level", app.logLevel, "Structured log level on stderr (debug, info, warn, error)")
	flags.StringVar(&app.logFormat, "log-format", app.logFormat, "Structured log format on stderr (text, json)")

	root.AddCommand(
		app.newVersionCommand(),
		app.newConfigureCommand(),
		app.newDescribeCommand(),
		app.newTUICommand(),
		app.newTopCommand(),
		app.newStatsCommand(),
		app.newProjectsCommand(),
		app.newMetricsCommand(),
		app.newLogsCommand(),
		app.newIssuesCommand(),
		app.newEventsCommand(),
		app.newDifsCommand(),
		app.newFeedbackCommand(),
		app.newTracesCommand(),
		app.newSessionsCommand(),
		app.newAlertsCommand(),
		app.newDashboardsCommand(),
		app.newGitHubCommand(),
		app.newSendCommand(),
		app.newEnrollCommand(),
		app.newDevicesCommand(),
	)

	return root
}

func (app *cliApp) initLogger(cmd *cobra.Command) error {
	level, err := parseLogLevel(app.logLevel)
	if err != nil {
		return err
	}

	format := strings.ToLower(strings.TrimSpace(app.logFormat))
	opts := &slog.HandlerOptions{Level: level}
	errOut := cmd.ErrOrStderr()

	var handler slog.Handler
	switch format {
	case "", "text":
		handler = slog.NewTextHandler(errOut, opts)
	case "json":
		handler = slog.NewJSONHandler(errOut, opts)
	default:
		return usageError("invalid --log-format %q: must be text or json", app.logFormat)
	}

	app.logger = slog.New(handler)
	return nil
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "", "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelWarn, usageError("invalid --log-level %q: must be debug, info, warn, or error", raw)
	}
}

func (app *cliApp) writeJSON(cmd *cobra.Command, payload any) error {
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return runtimeError(fmt.Errorf("encode json output: %w", err))
	}
	return nil
}

func (app *cliApp) writeNDJSONLine(out io.Writer, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode ndjson record: %w", err)
	}
	data = append(data, '\n')
	_, err = out.Write(data)
	return err
}

func (app *cliApp) withBackend(cmd *cobra.Command, fn func(backend cliBackend) error) (retErr error) {
	return app.withBackendOptions(cmd, false, fn)
}

func (app *cliApp) withAlertReadBackend(cmd *cobra.Command, fn func(backend cliBackend) error) (retErr error) {
	return app.withBackendOptions(cmd, true, fn)
}

func (app *cliApp) withAuthenticatedBackend(_ *cobra.Command, fn func(backend cliBackend) error) (retErr error) {
	backend, err := app.openAuthenticatedBackend()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := backend.Close(); closeErr != nil {
			if app.logger != nil {
				app.logger.Error("close backend failed", "error", closeErr)
			}
			if retErr == nil {
				retErr = runtimeError(closeErr)
			}
		}
	}()

	return fn(backend)
}

func (app *cliApp) withDifsUploadBackend(_ *cobra.Command, fn func(backend cliBackend) error) (retErr error) {
	backend, err := app.openDifsUploadBackend()
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := backend.Close(); closeErr != nil {
			if app.logger != nil {
				app.logger.Error("close backend failed", "error", closeErr)
			}
			if retErr == nil {
				retErr = runtimeError(closeErr)
			}
		}
	}()

	return fn(backend)
}

func (app *cliApp) withBackendOptions(_ *cobra.Command, allowAdminTokenFallback bool, fn func(backend cliBackend) error) (retErr error) {
	backend, err := app.openBackend(allowAdminTokenFallback)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := backend.Close(); closeErr != nil {
			if app.logger != nil {
				app.logger.Error("close backend failed", "error", closeErr)
			}
			if retErr == nil {
				retErr = runtimeError(closeErr)
			}
		}
	}()

	return fn(backend)
}
