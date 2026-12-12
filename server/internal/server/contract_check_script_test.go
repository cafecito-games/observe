// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunContractCheckScriptSurfacesFailuresAndReproCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("contract check wrapper script requires bash")
	}
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
	scriptPath := filepath.Join(repoRoot, ".github", "scripts", "run-contract-check.sh")

	t.Run("go-test failure surfaces leaf subtest, package, targeted repro, annotation, and summary", func(t *testing.T) {
		t.Parallel()

		summaryPath := filepath.Join(t.TempDir(), "summary.md")
		mockGoOutput := `=== RUN   TestSealedLiveVsRestoredArchiveQueryParity
=== RUN   TestSealedLiveVsRestoredArchiveQueryParity/CompressedZstdArchive
    archive_parity_test.go:120: log count mismatch
--- FAIL: TestSealedLiveVsRestoredArchiveQueryParity/CompressedZstdArchive (0.04s)
--- FAIL: TestSealedLiveVsRestoredArchiveQueryParity (0.12s)
FAIL	github.com/cafecito-games/observe/server/internal/storage	0.150s
`
		cmd := exec.Command("bash", scriptPath,
			"--name", "Bounded Go contract checks",
			"--kind", "go-test",
			"--go-dir", "server",
			"--go-env", "OBSERVE_SDK_INTEGRATION=1",
			"--repro", "task contracts:go",
			"--summary-file", summaryPath,
			"--", "bash", "-c", "printf '%s' \"$MOCK_OUT\"; exit 1",
		)
		cmd.Env = append(os.Environ(),
			"GITHUB_ACTIONS=true",
			"MOCK_OUT="+mockGoOutput,
		)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		err := cmd.Run()
		require.Error(t, err)

		// Stderr surfaces leaf subtest without duplicating parent test, plus top-level targeted and full repro commands.
		assert.Contains(t, stderr.String(), "CONTRACT CHECK FAILED: Bounded Go contract checks")
		assert.Contains(t, stderr.String(), "TestSealedLiveVsRestoredArchiveQueryParity/CompressedZstdArchive (./internal/storage)")
		assert.NotContains(t, stderr.String(), "- TestSealedLiveVsRestoredArchiveQueryParity (./internal/storage)")
		assert.Contains(t, stderr.String(), "cd server && OBSERVE_SDK_INTEGRATION=1 go test -v -count=1 -run '^TestSealedLiveVsRestoredArchiveQueryParity$' ./internal/storage")
		assert.Contains(t, stderr.String(), "task contracts:go")

		// GitHub Actions error annotation appears on stdout.
		assert.Contains(t, stdout.String(), "::error title=Contract check failed: Bounded Go contract checks::")
		assert.Contains(t, stdout.String(), "TestSealedLiveVsRestoredArchiveQueryParity/CompressedZstdArchive")

		// Step summary Markdown contains affected test and reproduction commands.
		summaryBytes, readErr := os.ReadFile(summaryPath)
		require.NoError(t, readErr)
		summary := string(summaryBytes)
		assert.Contains(t, summary, "### Contract Check Failed: Bounded Go contract checks")
		assert.Contains(t, summary, "TestSealedLiveVsRestoredArchiveQueryParity/CompressedZstdArchive (./internal/storage)")
		assert.Contains(t, summary, "cd server && OBSERVE_SDK_INTEGRATION=1 go test -v -count=1 -run '^TestSealedLiveVsRestoredArchiveQueryParity$' ./internal/storage")
		assert.Contains(t, summary, "task contracts:go")
	})

	t.Run("slash-containing stateful subtest reproduces via top-level test function", func(t *testing.T) {
		t.Parallel()

		summaryPath := filepath.Join(t.TempDir(), "summary.md")
		mockGoOutput := `=== RUN   TestOpenAPIContractLiveResponses
=== RUN   TestOpenAPIContractLiveResponses/GET_/v1/alerts/rulesets
    openapi_contract_test.go:2038: expected 3 rules, got 2
--- FAIL: TestOpenAPIContractLiveResponses/GET_/v1/alerts/rulesets (0.01s)
--- FAIL: TestOpenAPIContractLiveResponses (0.25s)
FAIL	github.com/cafecito-games/observe/server/internal/server	0.300s
`
		cmd := exec.Command("bash", scriptPath,
			"--name", "Go contract & archive parity tests",
			"--kind", "go-test",
			"--go-dir", "server",
			"--repro", "task contracts:go",
			"--summary-file", summaryPath,
			"--", "bash", "-c", "printf '%s' \"$MOCK_OUT\"; exit 1",
		)
		cmd.Env = append(os.Environ(), "MOCK_OUT="+mockGoOutput)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr

		require.Error(t, cmd.Run())
		assert.Contains(t, stderr.String(), "TestOpenAPIContractLiveResponses/GET_/v1/alerts/rulesets (./internal/server)")
		assert.Contains(t, stderr.String(), "cd server && go test -v -count=1 -run '^TestOpenAPIContractLiveResponses$' ./internal/server")
	})

	t.Run("swift-test failure surfaces failing Swift test name and task ios:test", func(t *testing.T) {
		t.Parallel()

		summaryPath := filepath.Join(t.TempDir(), "summary.md")
		mockSwiftOutput := `◇ Test "Midnight fixture cursor continuation preserves partition-local IDs" started.
✘ Test "Midnight fixture cursor continuation preserves partition-local IDs" failed after 0.012 seconds with 1 issue.
** TEST FAILED **
`
		cmd := exec.Command("bash", scriptPath,
			"--name", "iOS Swift contract tests",
			"--kind", "swift-test",
			"--repro", "task ios:test",
			"--summary-file", summaryPath,
			"--", "bash", "-c", "printf '%s' \"$MOCK_OUT\"; exit 65",
		)
		cmd.Env = append(os.Environ(), "MOCK_OUT="+mockSwiftOutput)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr

		err := cmd.Run()
		require.Error(t, err)
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, 65, exitErr.ExitCode())

		assert.Contains(t, stderr.String(), "Midnight fixture cursor continuation preserves partition-local IDs")
		assert.Contains(t, stderr.String(), "task ios:test")

		summaryBytes, readErr := os.ReadFile(summaryPath)
		require.NoError(t, readErr)
		assert.Contains(t, string(summaryBytes), "Midnight fixture cursor continuation preserves partition-local IDs")
		assert.Contains(t, string(summaryBytes), "task ios:test")
	})

	t.Run("drift command failure surfaces repro and remediation commands", func(t *testing.T) {
		t.Parallel()

		summaryPath := filepath.Join(t.TempDir(), "summary.md")
		cmd := exec.Command("bash", scriptPath,
			"--name", "OpenAPI specification drift check",
			"--kind", "command",
			"--repro", "task openapi:check",
			"--fix", "task openapi",
			"--summary-file", summaryPath,
			"--", "bash", "-c", "echo 'openapi.yaml is out of date' >&2; exit 1",
		)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr

		err := cmd.Run()
		require.Error(t, err)
		assert.Contains(t, stderr.String(), "task openapi:check")
		assert.Contains(t, stderr.String(), "task openapi")

		summaryBytes, readErr := os.ReadFile(summaryPath)
		require.NoError(t, readErr)
		assert.Contains(t, string(summaryBytes), "task openapi:check")
		assert.Contains(t, string(summaryBytes), "**Remediation**: `task openapi`")
	})

	t.Run("race-enabled go-test preserves -race in targeted repro and annotation", func(t *testing.T) {
		t.Parallel()

		summaryPath := filepath.Join(t.TempDir(), "summary.md")
		mockGoOutput := `=== RUN   TestScoutEndToEnd
WARNING: DATA RACE
--- FAIL: TestScoutEndToEnd (0.10s)
FAIL	github.com/cafecito-games/observe/server/internal/scoutintegration	0.200s
`
		cmd := exec.Command("bash", scriptPath,
			"--name", "Scout integration (black box)",
			"--kind", "go-test",
			"--go-dir", "server",
			"--go-env", "OBSERVE_SCOUT_INTEGRATION=1",
			"--repro", "task scout:integration",
			"--summary-file", summaryPath,
			"--", "bash", "-c", "printf '%s' \"$MOCK_OUT\"; exit 1", "unused", "-race",
		)
		cmd.Env = append(os.Environ(),
			"GITHUB_ACTIONS=true",
			"MOCK_OUT="+mockGoOutput,
		)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		err := cmd.Run()
		require.Error(t, err)

		expectedRepro := "cd server && OBSERVE_SCOUT_INTEGRATION=1 go test -race -v -count=1 -run '^TestScoutEndToEnd$' ./internal/scoutintegration"
		assert.Contains(t, stderr.String(), expectedRepro)
		assert.Contains(t, stdout.String(), expectedRepro)

		summaryBytes, readErr := os.ReadFile(summaryPath)
		require.NoError(t, readErr)
		assert.Contains(t, string(summaryBytes), expectedRepro)
	})

	t.Run("passing check exits zero and records pass summary", func(t *testing.T) {
		t.Parallel()

		summaryPath := filepath.Join(t.TempDir(), "summary.md")
		cmd := exec.Command("bash", scriptPath,
			"--name", "OpenAPI specification drift check",
			"--kind", "command",
			"--repro", "task openapi:check",
			"--summary-file", summaryPath,
			"--", "bash", "-c", "echo ok",
		)
		require.NoError(t, cmd.Run())

		summaryBytes, readErr := os.ReadFile(summaryPath)
		require.NoError(t, readErr)
		assert.Contains(t, string(summaryBytes), "**OpenAPI specification drift check**: PASSED")
	})
}
