// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/publish"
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
	payload  any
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

type jsonErrorOutput struct {
	Error string `json:"error"`
}

type sdkClient interface {
	publish.MetricRecorder
	publish.LogClient
	Stats() observe.Stats
	Shutdown(ctx context.Context) error
}

type cliApp struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	jsonOutput bool

	// newClient is overridable in tests; defaults to observe.New.
	newClient func(cfg observe.Config) (sdkClient, error)

	// registry is overridable in tests; when nil, run builds a default registry
	// configured from the loaded YAML file.
	registry *collect.Registry
}

func runCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	app := newCLIApp(stdin, stdout, stderr)
	return app.execute(ctx, args)
}

func newCLIApp(stdin io.Reader, stdout, stderr io.Writer) *cliApp {
	return &cliApp{
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		newClient: func(cfg observe.Config) (sdkClient, error) {
			return observe.New(cfg)
		},
	}
}

func (app *cliApp) execute(ctx context.Context, args []string) int {
	root := app.newRootCommand()
	root.SetArgs(args)
	root.SetIn(app.stdin)
	root.SetOut(app.stdout)
	root.SetErr(app.stderr)

	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitCodeOK
	}

	jsonMode := app.jsonOutput || slices.Contains(args, "--json")

	var coded *cliError
	if errors.As(err, &coded) {
		if jsonMode {
			payload := coded.payload
			if payload == nil {
				payload = jsonErrorOutput{Error: coded.Error()}
			}
			_ = writeJSONTo(app.stdout, payload)
		}
		_, _ = fmt.Fprintln(app.stderr, coded.Error())
		return coded.exitCode
	}

	if jsonMode {
		_ = writeJSONTo(app.stdout, jsonErrorOutput{Error: err.Error()})
	}
	_, _ = fmt.Fprintln(app.stderr, err.Error())
	return exitCodeUsage
}

func (app *cliApp) newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "observe-scout",
		Short: "Linux host telemetry agent for Observe",
		Long: "observe-scout — Resident Linux host metrics and log tailing agent for Observe.\n\n" +
			"All command data is written strictly to stdout; diagnostics, warnings, and errors go to stderr.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.PersistentFlags().BoolVar(&app.jsonOutput, "json", false, "Emit deterministic machine-readable JSON output")

	root.AddCommand(
		app.newRunCommand(),
		app.newHealthCommand(),
		app.newScrapeCommand(),
		app.newValidateCommand(),
		app.newVersionCommand(),
	)

	return root
}

func (app *cliApp) writeJSON(cmd *cobra.Command, payload any) error {
	if err := writeJSONTo(cmd.OutOrStdout(), payload); err != nil {
		return runtimeError(fmt.Errorf("encode json output: %w", err))
	}
	return nil
}

func writeJSONTo(w io.Writer, payload any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(payload)
}
