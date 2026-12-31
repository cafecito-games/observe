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
	"os"
	"strings"

	"github.com/spf13/cobra"
)

const (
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
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	jsonOutput bool
	logLevel   string
	logFormat  string
	logger     *slog.Logger
}

func main() {
	os.Exit(runServerCLI(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func runServerCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	app := &cliApp{
		stdin:     stdin,
		stdout:    stdout,
		stderr:    stderr,
		logLevel:  "info",
		logFormat: "text",
	}

	root := app.newRootCommand()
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
		Use:           "observe-server",
		Short:         "Minimal Sentry-compatible observability server",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			logger, err := newLogger(app.stderr, app.logLevel, app.logFormat)
			if err != nil {
				return usageError("%v", err)
			}
			app.logger = logger
			return nil
		},
	}

	flags := root.PersistentFlags()
	flags.BoolVar(&app.jsonOutput, "json", false, "Emit machine-readable JSON to stdout")
	flags.StringVar(&app.logLevel, "log-level", "info", "Diagnostic log level on stderr (debug, info, warn, error)")
	flags.StringVar(&app.logFormat, "log-format", "text", "Diagnostic log format on stderr (text, json)")

	root.AddCommand(
		app.newServeCommand(),
		app.newArchiveCommand(),
		app.newRollupCommand(),
		app.newVersionCommand(),
	)

	return root
}

func (app *cliApp) writeJSON(cmd *cobra.Command, value any) error {
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return runtimeError(fmt.Errorf("encode json output: %w", err))
	}
	return nil
}

func newLogger(out io.Writer, levelStr, formatStr string) (*slog.Logger, error) {
	var level slog.Level
	switch strings.ToLower(strings.TrimSpace(levelStr)) {
	case "", "info":
		level = slog.LevelInfo
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		return nil, fmt.Errorf("invalid --log-level %q (want debug, info, warn, or error)", levelStr)
	}

	opts := &slog.HandlerOptions{Level: level}
	switch strings.ToLower(strings.TrimSpace(formatStr)) {
	case "", "text":
		return slog.New(slog.NewTextHandler(out, opts)), nil
	case "json":
		return slog.New(slog.NewJSONHandler(out, opts)), nil
	default:
		return nil, fmt.Errorf("invalid --log-format %q (want text or json)", formatStr)
	}
}
