// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/cli/internal/dashboardspec"
	"github.com/cafecito-games/observe/sdk/go/client"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

type fakeDashboardServer struct {
	mu           sync.Mutex
	boards       map[string]client.StoredDashboard
	getCalls     int
	listCalls    int
	putCalls     map[string]int
	deleteCalls  map[string]int
	lastPutRevs  map[string]*int64
	putOverrides map[string]func(w http.ResponseWriter, r *http.Request)
}

func newFakeDashboardServer() *fakeDashboardServer {
	return &fakeDashboardServer{
		boards:       make(map[string]client.StoredDashboard),
		putCalls:     make(map[string]int),
		deleteCalls:  make(map[string]int),
		lastPutRevs:  make(map[string]*int64),
		putOverrides: make(map[string]func(w http.ResponseWriter, r *http.Request)),
	}
}

func (f *fakeDashboardServer) totalRequests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	total := f.getCalls + f.listCalls
	for _, n := range f.putCalls {
		total += n
	}
	for _, n := range f.deleteCalls {
		total += n
	}
	return total
}

func (f *fakeDashboardServer) seed(t *testing.T, name string, revision int64, updatedBy string, rawYAML []byte) {
	t.Helper()
	board, err := dashboardspec.ParseYAML(name+".yaml", rawYAML)
	require.NoError(t, err)
	compiled, err := dashboardspec.CompileJSON(board)
	require.NoError(t, err)

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.boards[name] = client.StoredDashboard{
		Name:      name,
		Revision:  revision,
		CreatedAt: now,
		UpdatedAt: now,
		UpdatedBy: updatedBy,
		Document:  json.RawMessage(compiled),
	}
}

func (f *fakeDashboardServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/dashboards":
			f.mu.Lock()
			f.listCalls++
			summaries := make([]client.DashboardSummary, 0, len(f.boards))
			for _, stored := range f.boards {
				var doc dashboard.Dashboard
				_ = json.Unmarshal(stored.Document, &doc)
				summaries = append(summaries, client.DashboardSummary{
					Name:        stored.Name,
					Title:       doc.Title,
					Project:     doc.Project,
					Revision:    stored.Revision,
					UpdatedAt:   stored.UpdatedAt,
					UpdatedBy:   stored.UpdatedBy,
					WidgetCount: doc.WidgetCount(),
				})
			}
			f.mu.Unlock()
			slices.SortFunc(summaries, func(a, b client.DashboardSummary) int {
				return strings.Compare(a.Name, b.Name)
			})
			writeJSONResp(w, map[string]any{"dashboards": summaries})

		case strings.HasPrefix(r.URL.Path, "/v1/dashboards/"):
			name := strings.TrimPrefix(r.URL.Path, "/v1/dashboards/")
			switch r.Method {
			case http.MethodGet:
				f.mu.Lock()
				f.getCalls++
				stored, exists := f.boards[name]
				f.mu.Unlock()
				if !exists {
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"status": http.StatusNotFound,
						"detail": "dashboard not found",
					})
					return
				}
				writeJSONResp(w, stored)

			case http.MethodPut:
				f.mu.Lock()
				f.putCalls[name]++
				override := f.putOverrides[name]
				f.mu.Unlock()
				if override != nil {
					override(w, r)
					return
				}

				var payload struct {
					Revision *int64          `json:"revision,omitempty"`
					Document json.RawMessage `json:"document"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}

				dryRun := r.URL.Query().Get("dry_run") == "true"

				f.mu.Lock()
				var revCopy *int64
				if payload.Revision != nil {
					v := *payload.Revision
					revCopy = &v
				}
				f.lastPutRevs[name] = revCopy

				existing, exists := f.boards[name]
				if exists && (payload.Revision == nil || *payload.Revision != existing.Revision) {
					conflictRev := existing.Revision
					conflictAt := existing.UpdatedAt
					conflictBy := existing.UpdatedBy
					f.mu.Unlock()
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusConflict)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"status":     http.StatusConflict,
						"detail":     "dashboard revision conflict",
						"revision":   conflictRev,
						"updated_at": conflictAt,
						"updated_by": conflictBy,
					})
					return
				}

				var newDoc dashboard.Dashboard
				_ = json.Unmarshal(payload.Document, &newDoc)
				var oldDoc dashboard.Dashboard
				if exists {
					_ = json.Unmarshal(existing.Document, &oldDoc)
				}

				nextRev := int64(1)
				now := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
				createdAt := now
				if exists {
					nextRev = existing.Revision + 1
					createdAt = existing.CreatedAt
				}

				diff := computeFakeDashboardDiff(exists, oldDoc, newDoc)
				if !dryRun {
					f.boards[name] = client.StoredDashboard{
						Name:      name,
						Revision:  nextRev,
						CreatedAt: createdAt,
						UpdatedAt: now,
						UpdatedBy: "admin",
						Document:  bytes.Clone(payload.Document),
					}
				}
				f.mu.Unlock()

				writeJSONResp(w, client.DashboardPutResponse{
					Name:      name,
					Revision:  nextRev,
					DryRun:    dryRun,
					CreatedAt: createdAt,
					UpdatedAt: now,
					UpdatedBy: "admin",
					Diff:      diff,
				})

			case http.MethodDelete:
				f.mu.Lock()
				f.deleteCalls[name]++
				_, exists := f.boards[name]
				if exists {
					delete(f.boards, name)
				}
				f.mu.Unlock()
				if !exists {
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"status": http.StatusNotFound,
						"detail": "dashboard not found",
					})
					return
				}
				writeJSONResp(w, client.DashboardDeleteResponse{
					Name:    name,
					Deleted: true,
				})

			default:
				w.WriteHeader(http.StatusMethodNotAllowed)
			}

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func computeFakeDashboardDiff(exists bool, oldDoc, newDoc dashboard.Dashboard) client.DashboardDiff {
	diff := client.DashboardDiff{
		SectionsAdded:   []string{},
		SectionsRemoved: []string{},
		WidgetsAdded:    []client.DashboardWidgetChange{},
		WidgetsRemoved:  []client.DashboardWidgetChange{},
		WidgetsChanged:  []client.DashboardWidgetChange{},
	}
	if !exists {
		for _, sec := range newDoc.Sections {
			diff.SectionsAdded = append(diff.SectionsAdded, sec.ID)
			for rowIdx, row := range sec.Rows {
				for widgetIdx, widget := range row.Widgets {
					diff.WidgetsAdded = append(diff.WidgetsAdded, client.DashboardWidgetChange{
						Section: sec.ID,
						Row:     rowIdx,
						Widget:  widgetIdx,
						Type:    string(widget.Type),
						Title:   widget.Title,
					})
				}
			}
		}
		return diff
	}
	if oldDoc.Title != newDoc.Title && len(newDoc.Sections) > 0 && len(newDoc.Sections[0].Rows) > 0 && len(newDoc.Sections[0].Rows[0].Widgets) > 0 {
		w := newDoc.Sections[0].Rows[0].Widgets[0]
		diff.WidgetsChanged = append(diff.WidgetsChanged, client.DashboardWidgetChange{
			Section: newDoc.Sections[0].ID,
			Row:     0,
			Widget:  0,
			Type:    string(w.Type),
			Title:   w.Title,
		})
	}
	return diff
}

func execDashboardsCLI(t *testing.T, stdin string, configure func(*cliApp), args ...string) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	app := newCLIApp(strings.NewReader(stdin), &outBuf, &errBuf)
	if configure != nil {
		configure(app)
	}
	code := app.execute(context.Background(), args)
	return code, outBuf.String(), errBuf.String()
}

func sampleDashboardYAML(name, title string) []byte {
	return []byte(strings.Join([]string{
		"version: 1",
		"dashboard: " + name,
		"title: " + title,
		"project: checkout-api",
		"range: 1h",
		"refresh: 10s",
		"variables:",
		"  - name: env",
		"    values: [prod, staging]",
		"    default: prod",
		"queries:",
		"  latency:",
		"    metric: api.latency",
		"    where: {env: $env}",
		"sections:",
		"  - id: overview",
		"    title: Overview",
		"    rows:",
		"      - height: compact",
		"        widgets:",
		"          - type: stat",
		"            title: p99 latency",
		"            query: latency",
		"            agg: p99",
		"            unit: ms",
		"            threshold: {op: \">\", value: 500, label: SLO}",
		"          - type: note",
		"            markdown: |",
		"              Watch **p99** closely.",
		"",
	}, "\n"))
}

func TestDashboardsValidateCommandOffline(t *testing.T) {
	// Ensure validate never contacts a server or requires credentials/config.
	t.Setenv(envObserveURL, "http://127.0.0.1:1")
	t.Setenv(envObserveToken, "")
	t.Setenv(envObserveAdminToken, "")
	t.Setenv(envObserveConfigFile, filepath.Join(t.TempDir(), "nonexistent-config.yaml"))

	dir := t.TempDir()
	boardAPath := filepath.Join(dir, "a.yaml")
	boardBPath := filepath.Join(dir, "b.yaml")
	require.NoError(t, os.WriteFile(boardAPath, sampleDashboardYAML("checkout-health", "Checkout health"), 0o600))
	require.NoError(t, os.WriteFile(boardBPath, sampleDashboardYAML("payments-health", "Payments health"), 0o600))

	t.Run("valid single file text and json", func(t *testing.T) {
		code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", boardAPath)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "checkout-health")
		assert.Contains(t, stdout, "1 section, 2 widgets")

		code, stdout, stderr = execDashboardsCLI(t, "", nil, "dashboards", "validate", "-f", boardAPath, "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)

		var out dashboardValidateOutput
		require.NoError(t, json.Unmarshal([]byte(stdout), &out))
		assert.True(t, out.Valid)
		assert.Equal(t, boardAPath, out.Path)
		require.Len(t, out.Dashboards, 1)
		assert.Equal(t, "checkout-health", out.Dashboards[0].Dashboard)
		assert.Equal(t, 1, out.Dashboards[0].Sections)
		assert.Equal(t, 2, out.Dashboards[0].Widgets)
	})

	t.Run("valid directory text and json", func(t *testing.T) {
		code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", dir)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "checkout-health")
		assert.Contains(t, stdout, "payments-health")

		code, stdout, stderr = execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", dir, "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		var out dashboardValidateOutput
		require.NoError(t, json.Unmarshal([]byte(stdout), &out))
		assert.True(t, out.Valid)
		require.Len(t, out.Dashboards, 2)
		assert.Equal(t, "checkout-health", out.Dashboards[0].Dashboard)
		assert.Equal(t, "payments-health", out.Dashboards[1].Dashboard)
	})

	t.Run("malformed YAML reports file line and column", func(t *testing.T) {
		badFile := filepath.Join(t.TempDir(), "broken.yaml")
		require.NoError(t, os.WriteFile(badFile, []byte("version: 1\n\tdashboard: bad\n"), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", badFile)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, badFile)
		assert.Contains(t, stderr, "line 2")
		assert.Contains(t, stderr, "column 1")
	})

	t.Run("validation failure reports every error with file section row widget", func(t *testing.T) {
		badFile := filepath.Join(t.TempDir(), "invalid.yaml")
		content := strings.Join([]string{
			"version: 1",
			"dashboard: broken-board",
			"title: Broken",
			"sections:",
			"  - id: overview",
			"    title: Overview",
			"    rows:",
			"      - height: compact",
			"        widgets:",
			"          - type: stat",
			"            query: missing_query",
			"          - type: stacked_area",
			"            metric: api.latency",
			"            agg: p99",
		}, "\n")
		require.NoError(t, os.WriteFile(badFile, []byte(content), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", badFile)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, badFile+`: section "overview" row 0 widget 0 (query): references undeclared query "missing_query"`)
		assert.Contains(t, stderr, badFile+`: section "overview" row 0 widget 1 (agg): stacked_area does not allow percentile aggregation "p99"`)
	})

	t.Run("missing path and empty directory fail closed", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.yaml")
		code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", missing)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, missing)

		emptyDir := t.TempDir()
		code, stdout, stderr = execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", emptyDir)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "*.yaml")
	})

	t.Run("duplicate dashboard names in directory fail closed", func(t *testing.T) {
		dupDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dupDir, "one.yaml"), sampleDashboardYAML("dup-board", "One"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dupDir, "two.yaml"), sampleDashboardYAML("dup-board", "Two"), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", dupDir)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "duplicate dashboard name")
		assert.Contains(t, stderr, "dup-board")
	})
}

func TestDashboardsApplyListGetDeleteAndYAMLRoundTrip(t *testing.T) {
	fake := newFakeDashboardServer()
	srv := httptest.NewServer(fake.handler())
	defer srv.Close()

	workDir := t.TempDir()
	boardPath := filepath.Join(workDir, "checkout.yaml")
	require.NoError(t, os.WriteFile(boardPath, sampleDashboardYAML("checkout-health", "Checkout health"), 0o600))

	// 1. apply --dry-run (--json and text) persists nothing.
	code, stdout, stderr := execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "apply", "--file", boardPath, "--dry-run", "--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var dryRunOut dashboardApplyOutput
	require.NoError(t, json.Unmarshal([]byte(stdout), &dryRunOut))
	assert.True(t, dryRunOut.DryRun)
	require.Len(t, dryRunOut.Applied, 1)
	assert.Equal(t, "checkout-health", dryRunOut.Applied[0].Name)
	assert.Equal(t, int64(1), dryRunOut.Applied[0].Revision)
	assert.Equal(t, []string{"overview"}, dryRunOut.Applied[0].Diff.SectionsAdded)
	assert.Empty(t, fake.boards, "dry-run must not persist board")

	// 2. Real apply creates the board (revision nil on create) and asserts --json.
	code, stdout, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "apply", "--file", boardPath, "--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var applyOut dashboardApplyOutput
	require.NoError(t, json.Unmarshal([]byte(stdout), &applyOut))
	assert.False(t, applyOut.DryRun)
	require.Len(t, applyOut.Applied, 1)
	assert.Equal(t, int64(1), applyOut.Applied[0].Revision)
	assert.Nil(t, fake.lastPutRevs["checkout-health"], "create must omit revision")

	// 3. Updating existing board echoes current revision (1 -> 2).
	updatedPath := filepath.Join(workDir, "checkout-v2.yaml")
	require.NoError(t, os.WriteFile(updatedPath, sampleDashboardYAML("checkout-health", "Checkout health v2"), 0o600))
	code, stdout, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "apply", "--file", updatedPath,
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `Applied dashboard "checkout-health" (revision 2)`)
	require.NotNil(t, fake.lastPutRevs["checkout-health"])
	assert.Equal(t, int64(1), *fake.lastPutRevs["checkout-health"], "update must echo current revision 1")

	// 4. list (--json and text).
	code, stdout, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "list", "--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var listOut struct {
		Dashboards []client.DashboardSummary `json:"dashboards"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &listOut))
	require.Len(t, listOut.Dashboards, 1)
	assert.Equal(t, "checkout-health", listOut.Dashboards[0].Name)
	assert.Equal(t, int64(2), listOut.Dashboards[0].Revision)

	code, stdout, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "list",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "checkout-health")
	assert.Contains(t, stdout, "Checkout health v2")

	// 5. get (--json and text).
	code, stdout, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "get", "checkout-health", "--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var getOut client.StoredDashboard
	require.NoError(t, json.Unmarshal([]byte(stdout), &getOut))
	assert.Equal(t, "checkout-health", getOut.Name)
	assert.Equal(t, int64(2), getOut.Revision)
	storedDocBeforeRoundTrip := bytes.Clone(fake.boards["checkout-health"].Document)

	code, stdout, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "get", "checkout-health",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "Dashboard:  checkout-health")
	assert.Contains(t, stdout, "Revision:   2")

	// 6. get --yaml re-validates offline and re-applies to an identical stored document.
	code, yamlStdout, stderr := execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "get", "checkout-health", "--yaml",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, yamlStdout, "dashboard: checkout-health")

	projectedFile := filepath.Join(workDir, "projected.yaml")
	require.NoError(t, os.WriteFile(projectedFile, []byte(yamlStdout), 0o600))

	code, _, stderr = execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", projectedFile)
	require.Equal(t, exitCodeOK, code, "projected YAML must validate offline; stderr=%s", stderr)

	code, _, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "apply", "--file", projectedFile,
	)
	require.Equal(t, exitCodeOK, code, "projected YAML must re-apply; stderr=%s", stderr)
	assert.JSONEq(t, string(storedDocBeforeRoundTrip), string(fake.boards["checkout-health"].Document))
	if !bytes.Equal(storedDocBeforeRoundTrip, fake.boards["checkout-health"].Document) {
		t.Fatalf("re-applied document bytes differ:\nbefore: %s\nafter:  %s", storedDocBeforeRoundTrip, fake.boards["checkout-health"].Document)
	}

	// get --yaml --json is rejected as usage error.
	code, _, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "get", "checkout-health", "--yaml", "--json",
	)
	assert.Equal(t, exitCodeUsage, code)
	assert.Contains(t, stderr, "--yaml and --json")

	// 7. delete requires confirmation unless --yes is passed.
	code, _, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "delete", "checkout-health",
	)
	assert.Equal(t, exitCodeFailure, code)
	assert.Contains(t, stderr, "--yes")
	assert.Equal(t, 0, fake.deleteCalls["checkout-health"])

	// TTY decline aborts without calling DELETE.
	code, _, stderr = execDashboardsCLI(t, "n\n", func(app *cliApp) {
		app.isInputTTY = func(io.Reader) bool { return true }
	}, "--url", srv.URL, "--token", "tok", "dashboards", "delete", "checkout-health")
	assert.Equal(t, exitCodeFailure, code)
	assert.Contains(t, stderr, `Delete dashboard "checkout-health"?`)
	assert.Equal(t, 0, fake.deleteCalls["checkout-health"])

	// --yes deletes cleanly with --json.
	code, stdout, stderr = execDashboardsCLI(t, "", nil,
		"--url", srv.URL, "--token", "tok",
		"dashboards", "delete", "checkout-health", "--yes", "--json",
	)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var delResp client.DashboardDeleteResponse
	require.NoError(t, json.Unmarshal([]byte(stdout), &delResp))
	assert.True(t, delResp.Deleted)
	assert.Equal(t, "checkout-health", delResp.Name)
	assert.Empty(t, fake.boards)
}

func TestDashboardsApplyPruneRules(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.yaml"), sampleDashboardYAML("board-a", "Board A"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.yaml"), sampleDashboardYAML("board-b", "Board B"), 0o600))

	newSeededFake := func(t *testing.T) (*fakeDashboardServer, *httptest.Server) {
		t.Helper()
		fake := newFakeDashboardServer()
		fake.seed(t, "board-a", 1, "admin", sampleDashboardYAML("board-a", "Board A"))
		fake.seed(t, "obsolete-one", 1, "admin", sampleDashboardYAML("obsolete-one", "Obsolete 1"))
		fake.seed(t, "obsolete-two", 1, "admin", sampleDashboardYAML("obsolete-two", "Obsolete 2"))
		srv := httptest.NewServer(fake.handler())
		t.Cleanup(srv.Close)
		return fake, srv
	}

	t.Run("--prune --dry-run lists deletions and mutates nothing", func(t *testing.T) {
		fake, srv := newSeededFake(t)
		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", dir, "--prune", "--dry-run", "--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)

		var out dashboardApplyOutput
		require.NoError(t, json.Unmarshal([]byte(stdout), &out))
		assert.True(t, out.DryRun)
		assert.Len(t, out.Applied, 2)
		assert.Equal(t, []string{"obsolete-one", "obsolete-two"}, out.Pruned)
		assert.Empty(t, fake.deleteCalls)
		assert.Contains(t, fake.boards, "obsolete-one")
	})

	t.Run("--prune without --yes or --json lists deletions and refuses on non-TTY", func(t *testing.T) {
		fake, srv := newSeededFake(t)
		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", dir, "--prune",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "obsolete-one")
		assert.Contains(t, stderr, "obsolete-two")
		assert.Contains(t, stderr, "--yes")
		assert.Empty(t, fake.putCalls, "must abort before applying any board")
		assert.Empty(t, fake.deleteCalls, "must abort before deleting any board")
	})

	t.Run("--prune on TTY lists deletions first and honors decline/accept", func(t *testing.T) {
		fake, srv := newSeededFake(t)
		code, stdout, stderr := execDashboardsCLI(t, "n\n", func(app *cliApp) {
			app.isInputTTY = func(io.Reader) bool { return true }
		}, "--url", srv.URL, "--token", "tok", "dashboards", "apply", "--file", dir, "--prune")
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "obsolete-one")
		assert.Contains(t, stderr, "obsolete-two")
		assert.Empty(t, fake.putCalls)
		assert.Empty(t, fake.deleteCalls)

		code, stdout, stderr = execDashboardsCLI(t, "y\n", func(app *cliApp) {
			app.isInputTTY = func(io.Reader) bool { return true }
		}, "--url", srv.URL, "--token", "tok", "dashboards", "apply", "--file", dir, "--prune")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stderr, "obsolete-one")
		assert.Contains(t, stderr, "obsolete-two")
		assert.Contains(t, stdout, "Pruned 2 dashboards: obsolete-one, obsolete-two")
		assert.NotContains(t, fake.boards, "obsolete-one")
		assert.NotContains(t, fake.boards, "obsolete-two")
		assert.Contains(t, fake.boards, "board-a")
		assert.Contains(t, fake.boards, "board-b")
	})

	t.Run("--prune --yes lists deletions first and deletes", func(t *testing.T) {
		fake, srv := newSeededFake(t)
		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", dir, "--prune", "--yes",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		planPos := strings.Index(stdout, "Dashboards absent from the submission that will be deleted:")
		prunedPos := strings.Index(stdout, "Pruned 2 dashboards: obsolete-one, obsolete-two")
		assert.GreaterOrEqual(t, planPos, 0)
		assert.Greater(t, prunedPos, planPos, "deletion list must appear before final pruned summary")
		assert.NotContains(t, fake.boards, "obsolete-one")
		assert.NotContains(t, fake.boards, "obsolete-two")
	})

	t.Run("--prune --json implies acceptance without prompt", func(t *testing.T) {
		fake, srv := newSeededFake(t)
		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", dir, "--prune", "--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)

		var out dashboardApplyOutput
		require.NoError(t, json.Unmarshal([]byte(stdout), &out))
		assert.Len(t, out.Applied, 2)
		assert.Equal(t, []string{"obsolete-one", "obsolete-two"}, out.Pruned)
		assert.NotContains(t, fake.boards, "obsolete-one")
		assert.NotContains(t, fake.boards, "obsolete-two")
	})
}

func TestDashboardsApplyFailClosedTable(t *testing.T) {
	t.Run("missing path with --prune --yes fails closed with zero HTTP calls", func(t *testing.T) {
		fake := newFakeDashboardServer()
		fake.seed(t, "keep-me", 1, "admin", sampleDashboardYAML("keep-me", "Keep Me"))
		srv := httptest.NewServer(fake.handler())
		defer srv.Close()

		missing := filepath.Join(t.TempDir(), "does-not-exist")
		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", missing, "--prune", "--yes",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, missing)
		assert.Equal(t, 0, fake.totalRequests(), "missing path must fail before any HTTP call")
		assert.Contains(t, fake.boards, "keep-me", "must never prune on missing path")
	})

	t.Run("empty directory with --prune --yes fails closed with zero HTTP calls", func(t *testing.T) {
		fake := newFakeDashboardServer()
		fake.seed(t, "keep-me", 1, "admin", sampleDashboardYAML("keep-me", "Keep Me"))
		srv := httptest.NewServer(fake.handler())
		defer srv.Close()

		emptyDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(emptyDir, "README.md"), []byte("docs"), 0o600))
		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", emptyDir, "--prune", "--yes",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "*.yaml")
		assert.Equal(t, 0, fake.totalRequests())
		assert.Contains(t, fake.boards, "keep-me")
	})

	t.Run("duplicate dashboard names across files fail before submitting any", func(t *testing.T) {
		fake := newFakeDashboardServer()
		srv := httptest.NewServer(fake.handler())
		defer srv.Close()

		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "1.yaml"), sampleDashboardYAML("same-name", "One"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "2.yaml"), sampleDashboardYAML("same-name", "Two"), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", dir,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "duplicate dashboard name")
		assert.Equal(t, 0, fake.totalRequests())
	})

	t.Run("server returns 409 conflict without retrying", func(t *testing.T) {
		fake := newFakeDashboardServer()
		fake.seed(t, "checkout-health", 3, "device:ipad-pro", sampleDashboardYAML("checkout-health", "Checkout"))
		conflictAt := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
		fake.putOverrides["checkout-health"] = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":     http.StatusConflict,
				"detail":     "dashboard revision conflict",
				"revision":   4,
				"updated_at": conflictAt,
				"updated_by": "device:ipad-pro",
			})
		}
		srv := httptest.NewServer(fake.handler())
		defer srv.Close()

		file := filepath.Join(t.TempDir(), "checkout.yaml")
		require.NoError(t, os.WriteFile(file, sampleDashboardYAML("checkout-health", "Checkout"), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", file,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "changed on the server")
		assert.Contains(t, stderr, "current revision 4")
		assert.Contains(t, stderr, "device:ipad-pro")
		assert.Equal(t, 1, fake.putCalls["checkout-health"], "must never retry on 409")
	})

	t.Run("server returns 422 and prints full server error list", func(t *testing.T) {
		fake := newFakeDashboardServer()
		row0 := 0
		widget1 := 1
		fake.putOverrides["checkout-health"] = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": http.StatusUnprocessableEntity,
				"detail": "dashboard validation failed",
				"validation_errors": []client.DashboardValidationIssue{
					{
						SectionID:   "overview",
						RowIndex:    &row0,
						WidgetIndex: &widget1,
						Field:       "query",
						Message:     `references undeclared query "missing"`,
					},
					{
						Field:   "title",
						Message: "title rejected by server policy",
					},
				},
			})
		}
		srv := httptest.NewServer(fake.handler())
		defer srv.Close()

		file := filepath.Join(t.TempDir(), "checkout.yaml")
		require.NoError(t, os.WriteFile(file, sampleDashboardYAML("checkout-health", "Checkout"), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", file,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, `section "overview" row 0 widget 1 (query): references undeclared query "missing"`)
		assert.Contains(t, stderr, `title: title rejected by server policy`)
	})

	t.Run("directory apply failing partway reports applied and unapplied boards and skips prune", func(t *testing.T) {
		fake := newFakeDashboardServer()
		fake.seed(t, "old-board", 1, "admin", sampleDashboardYAML("old-board", "Old"))
		fake.putOverrides["board-b"] = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":     http.StatusConflict,
				"detail":     "dashboard revision conflict",
				"revision":   5,
				"updated_by": "device:ipad",
			})
		}
		srv := httptest.NewServer(fake.handler())
		defer srv.Close()

		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "01-a.yaml"), sampleDashboardYAML("board-a", "Board A"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "02-b.yaml"), sampleDashboardYAML("board-b", "Board B"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "03-c.yaml"), sampleDashboardYAML("board-c", "Board C"), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", dir, "--prune", "--yes",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "Applied boards: board-a (rev 1)")
		assert.Contains(t, stderr, "Unapplied boards: board-b, board-c")
		assert.Contains(t, stderr, "Prune skipped (not deleted): old-board")
		assert.Contains(t, fake.boards, "board-a")
		assert.NotContains(t, fake.boards, "board-c")
		assert.Contains(t, fake.boards, "old-board", "must not prune after partial apply failure")
	})

	t.Run("directory dry-run failing partway reports previewed boards without claiming mutations", func(t *testing.T) {
		fake := newFakeDashboardServer()
		fake.seed(t, "old-board", 1, "admin", sampleDashboardYAML("old-board", "Old"))
		fake.putOverrides["board-b"] = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":     http.StatusConflict,
				"detail":     "dashboard revision conflict",
				"revision":   5,
				"updated_by": "device:ipad",
			})
		}
		srv := httptest.NewServer(fake.handler())
		defer srv.Close()

		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "01-a.yaml"), sampleDashboardYAML("board-a", "Board A"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "02-b.yaml"), sampleDashboardYAML("board-b", "Board B"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "03-c.yaml"), sampleDashboardYAML("board-c", "Board C"), 0o600))

		code, stdout, stderr := execDashboardsCLI(t, "", nil,
			"--url", srv.URL, "--token", "tok",
			"dashboards", "apply", "--file", dir, "--dry-run", "--prune",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "Previewed boards (dry run — no changes applied): board-a (rev 1)")
		assert.Contains(t, stderr, "Unpreviewed boards: board-b, board-c")
		assert.Contains(t, stderr, "Prune preview skipped (not deleted): old-board")
		assert.NotContains(t, stderr, "Applied boards:")
		assert.NotContains(t, fake.boards, "board-a", "dry-run must persist nothing")
		assert.Contains(t, fake.boards, "old-board", "dry-run must delete nothing")
	})

	t.Run("help texts document projection and non-atomic directory apply", func(t *testing.T) {
		code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "get", "--help")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stdout, "projection")
		assert.Contains(t, stdout, "not a byte-for-byte round-trip")

		code, stdout, stderr = execDashboardsCLI(t, "", nil, "dashboards", "apply", "--help")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stdout, "NOT atomic")
	})
}
