// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command tools consolidates repository-local integration probes for sdk/go
// into a single internal CLI with zero third-party runtime dependencies.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	exitCodeOK      = 0
	exitCodeFailure = 1
	exitCodeUsage   = 2
)

type usageError struct {
	err error
}

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

type subcommand struct {
	name        string
	summary     string
	usageDetail string
	run         func(args []string, stdout, stderr io.Writer) error
}

func subcommands() []subcommand {
	return []subcommand{
		{
			name:        "integration",
			summary:     "Emit correlated SDK telemetry and print the JSON probe report",
			usageDetail: "Reads OBSERVE_PROBE_ENDPOINT, OBSERVE_PROBE_PROJECT_ID, and OBSERVE_PROBE_PROJECT_KEY.",
			run:         runIntegrationCommand,
		},
		{
			name:        "log",
			summary:     "Exercise sdk/go/client log predicates, SSE tail, and contextual facets",
			usageDetail: "Reads JSON configuration from OBSERVE_LOG_PROBE_CONFIG.",
			run:         runLogCommand,
		},
		{
			name:        "trace",
			summary:     "Exercise sdk/go/client trace summaries and contextual trace facets",
			usageDetail: "Reads JSON configuration from OBSERVE_TRACE_PROBE_CONFIG.",
			run:         runTraceCommand,
		},
		{
			name:        "delivery",
			summary:     "Exercise SDK delivery retries and cross-midnight log pagination",
			usageDetail: "Reads JSON configuration from OBSERVE_DELIVERY_PROBE_CONFIG.",
			run:         runDeliveryCommand,
		},
		{
			name:        "span-metrics",
			summary:     "Exercise observehttp http.route derivation into span.calls and span.duration",
			usageDetail: "Reads JSON configuration from OBSERVE_SPAN_METRICS_PROBE_CONFIG.",
			run:         runSpanMetricsCommand,
		},
	}
}

func main() {
	os.Exit(runToolsCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runToolsCLI(args []string, stdout, stderr io.Writer) int {
	rootFlags := flag.NewFlagSet("tools", flag.ContinueOnError)
	rootFlags.SetOutput(io.Discard)

	if err := rootFlags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeRootUsage(stdout)
			return exitCodeOK
		}
		_, _ = fmt.Fprintf(stderr, "tools: %v\n\n", err)
		writeRootUsage(stderr)
		return exitCodeUsage
	}

	rest := rootFlags.Args()
	if len(rest) == 0 {
		writeRootUsage(stderr)
		return exitCodeUsage
	}

	if rest[0] == "help" {
		switch len(rest) {
		case 1:
			writeRootUsage(stdout)
			return exitCodeOK
		case 2:
			sub, ok := findSubcommand(rest[1])
			if !ok {
				_, _ = fmt.Fprintf(stderr, "tools: unknown command %q\n\n", rest[1])
				writeRootUsage(stderr)
				return exitCodeUsage
			}
			writeSubcommandUsage(stdout, sub)
			return exitCodeOK
		default:
			_, _ = fmt.Fprintln(stderr, "tools: help accepts at most one command name")
			writeRootUsage(stderr)
			return exitCodeUsage
		}
	}

	sub, ok := findSubcommand(rest[0])
	if !ok {
		_, _ = fmt.Fprintf(stderr, "tools: unknown command %q\n\n", rest[0])
		writeRootUsage(stderr)
		return exitCodeUsage
	}

	err := sub.run(rest[1:], stdout, stderr)
	if err == nil {
		return exitCodeOK
	}

	var uErr usageError
	if errors.As(err, &uErr) {
		_, _ = fmt.Fprintf(stderr, "tools %s: %v\n\n", sub.name, uErr.err)
		writeSubcommandUsage(stderr, sub)
		return exitCodeUsage
	}

	_, _ = fmt.Fprintf(stderr, "tools %s: %v\n", sub.name, err)
	return exitCodeFailure
}

func findSubcommand(name string) (subcommand, bool) {
	for _, sub := range subcommands() {
		if sub.name == name {
			return sub, true
		}
	}
	return subcommand{}, false
}

func writeRootUsage(out io.Writer) {
	_, _ = fmt.Fprintln(out, "Usage: tools <command> [flags]")
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, "Repository-local SDK integration and verification tools.")
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, "Commands:")
	for _, sub := range subcommands() {
		_, _ = fmt.Fprintf(out, "  %-14s %s\n", sub.name, sub.summary)
	}
	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, "Run 'tools <command> --help' for command details.")
}

func writeSubcommandUsage(out io.Writer, sub subcommand) {
	_, _ = fmt.Fprintf(out, "Usage: tools %s\n\n%s\n", sub.name, sub.summary)
	if sub.usageDetail != "" {
		_, _ = fmt.Fprintf(out, "\n%s\n", sub.usageDetail)
	}
}

func parseSubcommandNoFlags(name string, args []string, stdout io.Writer) (bool, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			if sub, ok := findSubcommand(name); ok {
				writeSubcommandUsage(stdout, sub)
			}
			return true, nil
		}
		return false, usageError{err: err}
	}
	if fs.NArg() > 0 {
		return false, usageError{err: fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))}
	}
	return false, nil
}
