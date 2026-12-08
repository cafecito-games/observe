// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/cafecito-games/observe/server/internal/server"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flagSet := flag.NewFlagSet("openapi-gen", flag.ContinueOnError)
	flagSet.SetOutput(stderr)

	outPath := flagSet.String("out", "", "Write generated OpenAPI YAML to path (use '-' for stdout)")
	checkPath := flagSet.String("check", "", "Verify that the OpenAPI YAML at path matches the generated output")

	if err := flagSet.Parse(args); err != nil {
		return 2
	}
	if flagSet.NArg() != 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected positional arguments: %s\n", strings.Join(flagSet.Args(), " "))
		return 2
	}
	if (*outPath == "" && *checkPath == "") || (*outPath != "" && *checkPath != "") {
		_, _ = fmt.Fprintln(stderr, "exactly one of -out or -check must be specified")
		return 2
	}

	generated, err := server.QueryOpenAPIYAML()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "generate OpenAPI YAML: %v\n", err)
		return 1
	}
	repeated, err := server.QueryOpenAPIYAML()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "verify OpenAPI YAML determinism: %v\n", err)
		return 1
	}
	if !bytes.Equal(generated, repeated) {
		_, _ = fmt.Fprintln(stderr, "generated OpenAPI YAML is non-deterministic across repeated invocations")
		return 1
	}

	if *outPath != "" {
		if *outPath == "-" {
			if _, writeErr := stdout.Write(generated); writeErr != nil {
				_, _ = fmt.Fprintf(stderr, "write OpenAPI YAML to stdout: %v\n", writeErr)
				return 1
			}
			return 0
		}
		if dir := filepath.Dir(*outPath); dir != "." && dir != "" {
			if mkdirErr := os.MkdirAll(dir, 0o755); mkdirErr != nil {
				_, _ = fmt.Fprintf(stderr, "create directory for %s: %v\n", *outPath, mkdirErr)
				return 1
			}
		}
		if writeErr := os.WriteFile(*outPath, generated, 0o644); writeErr != nil {
			_, _ = fmt.Fprintf(stderr, "write %s: %v\n", *outPath, writeErr)
			return 1
		}
		return 0
	}

	existing, err := os.ReadFile(*checkPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "read %s: %v\n", *checkPath, err)
		return 1
	}
	if !bytes.Equal(existing, generated) {
		_, _ = fmt.Fprintf(
			stderr,
			"%s is out of date with Huma Query API handlers; run `task openapi:gen` to regenerate\n%s",
			*checkPath,
			formatFirstLineDiff(existing, generated),
		)
		return 1
	}
	return 0
}

func formatFirstLineDiff(existing, generated []byte) string {
	existingLines := strings.Split(string(existing), "\n")
	generatedLines := strings.Split(string(generated), "\n")
	limit := min(len(existingLines), len(generatedLines))

	for index := range limit {
		if existingLines[index] != generatedLines[index] {
			return fmt.Sprintf(
				"first difference at line %d (existing %d bytes / %d lines, generated %d bytes / %d lines):\n- existing:  %s\n+ generated: %s\n",
				index+1,
				len(existing),
				len(existingLines),
				len(generated),
				len(generatedLines),
				existingLines[index],
				generatedLines[index],
			)
		}
	}

	return fmt.Sprintf(
		"content length differs at line %d (existing %d bytes / %d lines, generated %d bytes / %d lines)\n",
		limit+1,
		len(existing),
		len(existingLines),
		len(generated),
		len(generatedLines),
	)
}
