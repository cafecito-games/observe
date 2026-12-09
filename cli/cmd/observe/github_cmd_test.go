// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

type mockCLIBackend struct {
	mu sync.Mutex

	projects []client.ProjectSummary
	issues   []client.IssueGroup
	detail   *client.IssueDetail

	manifestResp client.GitHubManifestStartResponse
	manifestErr  error
	manifestReqs []client.GitHubManifestStartRequest

	connectResp client.GitHubConnectResponse
	connectErr  error
	connectReqs []client.GitHubConnectRequest

	statusSeq   []client.GitHubStatus
	statusIdx   int
	statusErr   error
	statusCalls int

	disconnectResp client.GitHubDisconnectResponse
	disconnectErr  error

	repos    []client.GitHubRepository
	reposErr error

	projectLink        client.ProjectGitHubLink
	projectLinkErr     error
	lastPutProject     string
	lastPutLinkReq     client.ProjectGitHubLinkRequest
	deleteLinkResp     client.ProjectGitHubLinkDeleteResponse
	deleteLinkErr      error
	lastDeletedProject string

	bundleResp      *client.IssueDiagnosticBundle
	bundleErr       error
	lastBundleGroup string
	lastBundleOpts  *client.DiagnosticBundleOptions

	createIssueResp  client.CreateIssueGitHubIssueResponse
	createIssueErr   error
	lastFiledGroupID string
	lastFiledReq     client.CreateIssueGitHubIssueRequest

	onManifestStart func(req client.GitHubManifestStartRequest)
	onConnect       func(req client.GitHubConnectRequest)
}

func (m *mockCLIBackend) Stats(_ context.Context) (*client.ServerStats, error) {
	return &client.ServerStats{}, nil
}

func (m *mockCLIBackend) ListProjects(_ context.Context) ([]client.ProjectSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]client.ProjectSummary(nil), m.projects...), nil
}

func (m *mockCLIBackend) ListMetricNames(_ context.Context, _ string) ([]client.MetricNameInfo, error) {
	return nil, nil
}

func (m *mockCLIBackend) QueryMetrics(_ context.Context, _ client.MetricQuery) (*client.MetricQueryResult, error) {
	return &client.MetricQueryResult{}, nil
}

func (m *mockCLIBackend) QueryLogs(_ context.Context, _ client.LogQuery) (*client.LogPage, error) {
	return &client.LogPage{}, nil
}

func (m *mockCLIBackend) TailLogs(_ context.Context, _ client.LogQuery) (<-chan client.LogRecord, <-chan error) {
	records := make(chan client.LogRecord)
	errs := make(chan error)
	close(records)
	close(errs)
	return records, errs
}

func (m *mockCLIBackend) ListIssues(_ context.Context, _ client.IssueQuery) ([]client.IssueGroup, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]client.IssueGroup(nil), m.issues...), nil
}

func (m *mockCLIBackend) GetIssue(_ context.Context, _ string, _ int) (*client.IssueDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.detail == nil {
		return nil, errors.New("issue not found")
	}
	copyDetail := *m.detail
	return &copyDetail, nil
}

func (m *mockCLIBackend) UpdateIssueStatus(_ context.Context, _ string, _ client.IssueStatus) (*client.IssueGroup, error) {
	return &client.IssueGroup{}, nil
}

func (m *mockCLIBackend) GetEvent(_ context.Context, _ string) (*client.EventRecord, error) {
	return &client.EventRecord{}, nil
}

func (m *mockCLIBackend) GetAttachment(_ context.Context, _, _ string) (*client.AttachmentMeta, []byte, error) {
	return &client.AttachmentMeta{}, nil, nil
}

func (m *mockCLIBackend) QueryFeedback(_ context.Context, _ client.FeedbackQuery) ([]client.FeedbackRecord, error) {
	return nil, nil
}

func (m *mockCLIBackend) QueryTransactions(_ context.Context, _ client.TransactionQuery) ([]client.TransactionRecord, error) {
	return nil, nil
}

func (m *mockCLIBackend) GetTrace(_ context.Context, _ string) (*client.TraceBundle, error) {
	return &client.TraceBundle{}, nil
}

func (m *mockCLIBackend) QuerySessions(_ context.Context, _ client.SessionQuery) ([]client.SessionRollup, error) {
	return nil, nil
}

func (m *mockCLIBackend) GetAlerts(_ context.Context, _ int) (*client.AlertsSnapshot, error) {
	return &client.AlertsSnapshot{}, nil
}

func (m *mockCLIBackend) TestAlert(_ context.Context, _ string) error { return nil }

func (m *mockCLIBackend) ListAlertRuleSets(_ context.Context) ([]client.AlertRuleSet, error) {
	return nil, nil
}

func (m *mockCLIBackend) GetAlertRuleSet(_ context.Context, _ string) (client.AlertRuleSet, error) {
	return client.AlertRuleSet{}, nil
}

func (m *mockCLIBackend) PutAlertRuleSet(_ context.Context, _ string, _ client.AlertRuleSetSubmission) (client.AlertRuleSetDiff, error) {
	return client.AlertRuleSetDiff{}, nil
}

func (m *mockCLIBackend) DeleteAlertRuleSet(_ context.Context, _ string) error { return nil }

func (m *mockCLIBackend) ListAlertNotifiers(_ context.Context) ([]client.AlertNotifierInfo, error) {
	return nil, nil
}
func (m *mockCLIBackend) ListDashboards(_ context.Context) ([]client.DashboardSummary, error) {
	return nil, nil
}
func (m *mockCLIBackend) GetDashboard(_ context.Context, _ string) (client.StoredDashboard, error) {
	return client.StoredDashboard{}, nil
}
func (m *mockCLIBackend) PutDashboard(_ context.Context, _ string, _ client.DashboardSubmission) (client.DashboardPutResponse, error) {
	return client.DashboardPutResponse{}, nil
}
func (m *mockCLIBackend) DeleteDashboard(_ context.Context, _ string) (client.DashboardDeleteResponse, error) {
	return client.DashboardDeleteResponse{}, nil
}

func (m *mockCLIBackend) StartGitHubManifest(_ context.Context, req client.GitHubManifestStartRequest) (client.GitHubManifestStartResponse, error) {
	m.mu.Lock()
	m.manifestReqs = append(m.manifestReqs, req)
	hook := m.onManifestStart
	resp := m.manifestResp
	err := m.manifestErr
	m.mu.Unlock()
	if err != nil {
		return client.GitHubManifestStartResponse{}, err
	}
	if hook != nil {
		hook(req)
	}
	return resp, nil
}

func (m *mockCLIBackend) ConnectGitHub(_ context.Context, req client.GitHubConnectRequest) (client.GitHubConnectResponse, error) {
	m.mu.Lock()
	m.connectReqs = append(m.connectReqs, req)
	hook := m.onConnect
	resp := m.connectResp
	err := m.connectErr
	m.mu.Unlock()
	if err != nil {
		return client.GitHubConnectResponse{}, err
	}
	if hook != nil {
		hook(req)
	}
	return resp, nil
}

func (m *mockCLIBackend) GetGitHubStatus(_ context.Context) (client.GitHubStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statusCalls++
	if m.statusErr != nil {
		return client.GitHubStatus{}, m.statusErr
	}
	if len(m.statusSeq) == 0 {
		return client.GitHubStatus{Mode: client.GitHubAuthModeNone}, nil
	}
	idx := m.statusIdx
	if idx >= len(m.statusSeq) {
		idx = len(m.statusSeq) - 1
	} else {
		m.statusIdx++
	}
	return m.statusSeq[idx], nil
}

func (m *mockCLIBackend) DisconnectGitHub(_ context.Context) (client.GitHubDisconnectResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.disconnectErr != nil {
		return client.GitHubDisconnectResponse{}, m.disconnectErr
	}
	return m.disconnectResp, nil
}

func (m *mockCLIBackend) ListGitHubRepositories(_ context.Context) ([]client.GitHubRepository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reposErr != nil {
		return nil, m.reposErr
	}
	return m.repos, nil
}

func (m *mockCLIBackend) GetProjectGitHubLink(_ context.Context, _ string) (client.ProjectGitHubLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.projectLinkErr != nil {
		return client.ProjectGitHubLink{}, m.projectLinkErr
	}
	return m.projectLink, nil
}

func (m *mockCLIBackend) PutProjectGitHubLink(_ context.Context, project string, req client.ProjectGitHubLinkRequest) (client.ProjectGitHubLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastPutProject = project
	m.lastPutLinkReq = req
	if m.projectLinkErr != nil {
		return client.ProjectGitHubLink{}, m.projectLinkErr
	}
	return m.projectLink, nil
}

func (m *mockCLIBackend) DeleteProjectGitHubLink(_ context.Context, project string) (client.ProjectGitHubLinkDeleteResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastDeletedProject = project
	if m.deleteLinkErr != nil {
		return client.ProjectGitHubLinkDeleteResponse{}, m.deleteLinkErr
	}
	return m.deleteLinkResp, nil
}

func (m *mockCLIBackend) GetIssueDiagnosticBundle(_ context.Context, groupID string, options *client.DiagnosticBundleOptions) (*client.IssueDiagnosticBundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastBundleGroup = groupID
	if options != nil {
		copyOpts := *options
		m.lastBundleOpts = &copyOpts
	}
	if m.bundleErr != nil {
		return nil, m.bundleErr
	}
	return m.bundleResp, nil
}

func (m *mockCLIBackend) CreateIssueGitHubIssue(_ context.Context, groupID string, req client.CreateIssueGitHubIssueRequest) (client.CreateIssueGitHubIssueResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastFiledGroupID = groupID
	m.lastFiledReq = req
	if m.createIssueErr != nil {
		return client.CreateIssueGitHubIssueResponse{}, m.createIssueErr
	}
	return m.createIssueResp, nil
}

func (m *mockCLIBackend) ListDebugFiles(_ context.Context, _ client.DebugFileQuery) ([]client.DebugFile, error) {
	return nil, nil
}

func (m *mockCLIBackend) UploadDebugFileSymcache(_ context.Context, _ client.UploadDebugFileSymcacheRequest, _ io.Reader) (*client.UploadDebugFileSymcacheResult, error) {
	return nil, nil
}

func (m *mockCLIBackend) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (*client.PresignedDebugFileURL, error) {
	return nil, nil
}

func (m *mockCLIBackend) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (*client.PresignedDebugFileURL, error) {
	return nil, nil
}

func (m *mockCLIBackend) ConfirmDebugFileArchive(_ context.Context, _, _ string) (*client.DebugFile, error) {
	return nil, nil
}

func (m *mockCLIBackend) ResymbolicateEvents(_ context.Context, _ client.ResymbolicateEventsRequest) (*client.ResymbolicateEventsResult, error) {
	return nil, nil
}

func (m *mockCLIBackend) Offline() bool      { return false }
func (m *mockCLIBackend) ArchiveDay() string { return "" }
func (m *mockCLIBackend) Close() error       { return nil }

func execCLIWithMockBackend(t *testing.T, backend *mockCLIBackend, stdin string, configure func(*cliApp), args ...string) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	app := newCLIApp(strings.NewReader(stdin), &outBuf, &errBuf)
	app.backendFactory = func(_ bool) (cliBackend, error) {
		return backend, nil
	}
	app.githubPollInterval = 15 * time.Millisecond
	if configure != nil {
		configure(app)
	}
	code := app.execute(context.Background(), args)
	return code, outBuf.String(), errBuf.String()
}

func TestGitHubSetupCommand(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)

	t.Run("no-wait text and json", func(t *testing.T) {
		backend := &mockCLIBackend{
			manifestResp: client.GitHubManifestStartResponse{
				SetupURL:  "https://observe.example.com/v1/integrations/github/manifest/form?state=abc",
				State:     "abc",
				ExpiresAt: now.Add(10 * time.Minute),
			},
		}

		code, stdout, stderr := execCLIWithMockBackend(
			t, backend, "", nil,
			"github", "setup", "--organization", "cafecito-games", "--app-name", "Observe Prod", "--no-wait", "--no-open",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "Setup URL: https://observe.example.com/v1/integrations/github/manifest/form?state=abc")
		require.Len(t, backend.manifestReqs, 1)
		assert.Equal(t, "cafecito-games", backend.manifestReqs[0].Organization)
		assert.Equal(t, "Observe Prod", backend.manifestReqs[0].AppName)
		assert.Empty(t, backend.manifestReqs[0].ReturnURI)

		code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, "github", "setup", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var decoded client.GitHubManifestStartResponse
		require.NoError(t, json.Unmarshal([]byte(stdout), &decoded))
		assert.Equal(t, backend.manifestResp.SetupURL, decoded.SetupURL)
		assert.Equal(t, "abc", decoded.State)
	})

	t.Run("loopback callback completes setup and rejects invalid nonce", func(t *testing.T) {
		var openedURL string
		backend := &mockCLIBackend{
			manifestResp: client.GitHubManifestStartResponse{
				SetupURL:  "https://observe.example.com/v1/integrations/github/manifest/form?state=cb",
				State:     "cb",
				ExpiresAt: time.Now().Add(2 * time.Minute),
			},
			statusSeq: []client.GitHubStatus{
				{Mode: client.GitHubAuthModeNone, AppConfigured: false},
				{
					Mode:          client.GitHubAuthModeApp,
					AppConfigured: true,
					AppID:         555,
					AppSlug:       "observe-cafecito",
					AppName:       "Observe Cafecito",
					AppHTMLURL:    "https://github.com/apps/observe-cafecito",
				},
			},
		}
		backend.onManifestStart = func(req client.GitHubManifestStartRequest) {
			go func() {
				parsed, parseErr := url.Parse(req.ReturnURI)
				if parseErr != nil {
					return
				}
				// First attempt with wrong nonce must be rejected with 400 and ignored.
				badURL := *parsed
				badQuery := badURL.Query()
				badQuery.Set("nonce", "wrong-nonce")
				badQuery.Set("status", "error")
				badQuery.Set("error", "spoofed")
				badURL.RawQuery = badQuery.Encode()
				badResp, err := http.Get(badURL.String()) //nolint:gosec // local test loopback callback
				if err == nil {
					_ = badResp.Body.Close()
					assert.Equal(t, http.StatusBadRequest, badResp.StatusCode)
				}

				// Valid callback with original nonce completes the flow.
				okURL := *parsed
				okQuery := okURL.Query()
				okQuery.Set("status", "ok")
				okQuery.Set("app_slug", "observe-cafecito")
				okQuery.Set("app_id", "555")
				okURL.RawQuery = okQuery.Encode()
				okResp, err := http.Get(okURL.String()) //nolint:gosec // local test loopback callback
				if err == nil {
					body, _ := io.ReadAll(okResp.Body)
					_ = okResp.Body.Close()
					assert.Equal(t, http.StatusOK, okResp.StatusCode)
					assert.Contains(t, string(body), "GitHub App Setup Complete")
				}
			}()
		}

		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", func(app *cliApp) {
			app.githubPollInterval = time.Hour // force completion strictly via loopback callback
			app.browserOpener = func(rawURL string) error {
				openedURL = rawURL
				return nil
			}
		}, "github", "setup", "--timeout", "5s")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, backend.manifestResp.SetupURL, openedURL)
		assert.Contains(t, stdout, "GitHub App configured: Observe Cafecito (observe-cafecito)")
		assert.Contains(t, stdout, "https://github.com/apps/observe-cafecito")
		require.Len(t, backend.manifestReqs, 1)
		assert.True(t, strings.HasPrefix(backend.manifestReqs[0].ReturnURI, "http://127.0.0.1:"))
	})

	t.Run("polling fallback completes setup with json wait", func(t *testing.T) {
		backend := &mockCLIBackend{
			manifestResp: client.GitHubManifestStartResponse{
				SetupURL:  "https://observe.example.com/v1/integrations/github/manifest/form?state=poll",
				State:     "poll",
				ExpiresAt: time.Now().Add(2 * time.Minute),
			},
			statusSeq: []client.GitHubStatus{
				{Mode: client.GitHubAuthModeNone, AppConfigured: false},
				{Mode: client.GitHubAuthModeNone, AppConfigured: false},
				{
					Mode:          client.GitHubAuthModeApp,
					AppConfigured: true,
					AppID:         777,
					AppSlug:       "observe-polled",
					AppName:       "Observe Polled",
				},
			},
		}

		code, stdout, stderr := execCLIWithMockBackend(
			t, backend, "", nil,
			"github", "setup", "--json", "--wait", "--no-open", "--timeout", "2s",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stderr, "Open this URL")
		var status client.GitHubStatus
		require.NoError(t, json.Unmarshal([]byte(stdout), &status))
		assert.True(t, status.AppConfigured)
		assert.Equal(t, "observe-polled", status.AppSlug)
	})

	t.Run("missing admin token returns usage error", func(t *testing.T) {
		backend := &mockCLIBackend{manifestErr: client.ErrAdminTokenRequired}
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "setup", "--no-wait", "--no-open")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--admin-token")
		assert.Contains(t, stderr, envObserveAdminToken)
	})

	t.Run("baseline status error aborts setup wait cleanly", func(t *testing.T) {
		backend := &mockCLIBackend{
			statusErr: errors.New("server unavailable"),
		}
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "setup", "--no-open", "--timeout", "1s")
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "server unavailable")
		assert.Empty(t, backend.manifestReqs)
	})

	t.Run("conflicting wait flags fail with usage error", func(t *testing.T) {
		backend := &mockCLIBackend{}
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "setup", "--wait=true", "--no-wait=true")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--wait and --no-wait")
	})
}

func TestGitHubConnectCommand(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 30, 0, 0, time.UTC)

	t.Run("authorize mode no-wait and invalid mode", func(t *testing.T) {
		backend := &mockCLIBackend{
			connectResp: client.GitHubConnectResponse{
				AuthorizeURL: "https://github.com/login/oauth/authorize?client_id=abc",
				State:        "state-1",
				Mode:         client.GitHubConnectModeAuthorize,
				ExpiresAt:    now.Add(10 * time.Minute),
			},
		}

		code, stdout, stderr := execCLIWithMockBackend(
			t, backend, "", nil,
			"github", "connect", "--mode", "authorize", "--no-wait", "--no-open",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "Authorize URL: https://github.com/login/oauth/authorize?client_id=abc")
		assert.Contains(t, stdout, "authorize")
		require.Len(t, backend.connectReqs, 1)
		assert.Equal(t, client.GitHubConnectModeAuthorize, backend.connectReqs[0].Mode)

		code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, "github", "connect", "--mode", "bogus")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "invalid --mode")
	})

	t.Run("loopback callback completes connection", func(t *testing.T) {
		backend := &mockCLIBackend{
			connectResp: client.GitHubConnectResponse{
				AuthorizeURL: "https://github.com/apps/observe-app/installations/new?state=s1",
				State:        "s1",
				Mode:         client.GitHubConnectModeInstall,
				ExpiresAt:    time.Now().Add(2 * time.Minute),
			},
			statusSeq: []client.GitHubStatus{
				{Mode: client.GitHubAuthModeApp, AppConfigured: true, Connected: false},
				{
					Mode:           client.GitHubAuthModeApp,
					AppConfigured:  true,
					Connected:      true,
					UserLogin:      "octocat",
					InstallationID: 4242,
					AccountLogin:   "cafecito-games",
					AccountType:    "Organization",
				},
			},
		}
		backend.onConnect = func(req client.GitHubConnectRequest) {
			go func() {
				parsed, err := url.Parse(req.ReturnURI)
				if err != nil {
					return
				}
				query := parsed.Query()
				query.Set("status", "ok")
				query.Set("user_login", "octocat")
				query.Set("installation_id", "4242")
				query.Set("account_login", "cafecito-games")
				parsed.RawQuery = query.Encode()
				resp, getErr := http.Get(parsed.String()) //nolint:gosec // local test loopback callback
				if getErr == nil {
					_ = resp.Body.Close()
				}
			}()
		}

		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", func(app *cliApp) {
			app.githubPollInterval = time.Hour
			app.browserOpener = func(_ string) error { return errors.New("headless") }
		}, "github", "connect", "--timeout", "5s")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stderr, "Could not open browser automatically")
		assert.Contains(t, stdout, "Connected to GitHub as @octocat (installation 4242 on cafecito-games)")
	})

	t.Run("loopback callback error surfaces cleanly", func(t *testing.T) {
		backend := &mockCLIBackend{
			connectResp: client.GitHubConnectResponse{
				AuthorizeURL: "https://github.com/apps/observe-app/installations/new?state=s2",
				State:        "s2",
				Mode:         client.GitHubConnectModeInstall,
				ExpiresAt:    time.Now().Add(2 * time.Minute),
			},
		}
		backend.onConnect = func(req client.GitHubConnectRequest) {
			go func() {
				parsed, err := url.Parse(req.ReturnURI)
				if err != nil {
					return
				}
				query := parsed.Query()
				query.Set("status", "error")
				query.Set("error", "installation_pending_approval")
				parsed.RawQuery = query.Encode()
				resp, getErr := http.Get(parsed.String()) //nolint:gosec // local test loopback callback
				if getErr == nil {
					_ = resp.Body.Close()
				}
			}()
		}

		code, _, stderr := execCLIWithMockBackend(t, backend, "", func(app *cliApp) {
			app.githubPollInterval = time.Hour
		}, "github", "connect", "--no-open", "--timeout", "5s")
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "installation_pending_approval")
	})

	t.Run("baseline status error aborts connect wait cleanly", func(t *testing.T) {
		backend := &mockCLIBackend{
			statusErr: errors.New("transient 500"),
		}
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "connect", "--no-open", "--timeout", "1s")
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "transient 500")
		assert.Empty(t, backend.connectReqs)
	})

	t.Run("short timeout fires before full poll interval", func(t *testing.T) {
		backend := &mockCLIBackend{
			connectResp: client.GitHubConnectResponse{
				AuthorizeURL: "https://github.com/apps/observe-app/installations/new?state=s4",
				State:        "s4",
				Mode:         client.GitHubConnectModeInstall,
				ExpiresAt:    time.Now().Add(2 * time.Minute),
			},
			statusSeq: []client.GitHubStatus{
				{Mode: client.GitHubAuthModeApp, AppConfigured: true, Connected: false},
				{Mode: client.GitHubAuthModeApp, AppConfigured: true, Connected: true, UserLogin: "late"},
			},
		}

		start := time.Now()
		code, _, stderr := execCLIWithMockBackend(t, backend, "", func(app *cliApp) {
			app.githubPollInterval = time.Second
		}, "github", "connect", "--no-open", "--timeout", "60ms")
		elapsed := time.Since(start)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "timed out waiting for GitHub connection")
		assert.Less(t, elapsed, 500*time.Millisecond)
		assert.Equal(t, 1, backend.statusCalls)
	})

	t.Run("timeout returns failure", func(t *testing.T) {
		backend := &mockCLIBackend{
			connectResp: client.GitHubConnectResponse{
				AuthorizeURL: "https://github.com/apps/observe-app/installations/new?state=s3",
				State:        "s3",
				Mode:         client.GitHubConnectModeInstall,
				ExpiresAt:    time.Now().Add(2 * time.Minute),
			},
			statusSeq: []client.GitHubStatus{
				{Mode: client.GitHubAuthModeApp, AppConfigured: true, Connected: false},
			},
		}

		code, _, stderr := execCLIWithMockBackend(
			t, backend, "", nil,
			"github", "connect", "--no-open", "--timeout", "40ms",
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Contains(t, stderr, "timed out waiting for GitHub connection")
	})
}

func TestGitHubStatusDisconnectReposAndLink(t *testing.T) {
	updatedAt := time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)
	backend := &mockCLIBackend{
		statusSeq: []client.GitHubStatus{
			{
				Mode:           client.GitHubAuthModeApp,
				AppConfigured:  true,
				AppID:          101,
				AppSlug:        "observe-app",
				AppName:        "Observe App",
				AppHTMLURL:     "https://github.com/apps/observe-app",
				Connected:      true,
				UserLogin:      "octocat",
				InstallationID: 88,
				AccountLogin:   "cafecito-games",
				AccountType:    "Organization",
				UpdatedAt:      &updatedAt,
			},
		},
		disconnectResp: client.GitHubDisconnectResponse{Disconnected: true},
		repos: []client.GitHubRepository{
			{
				FullName:       "cafecito-games/uzir",
				Owner:          "cafecito-games",
				Name:           "uzir",
				Private:        true,
				DefaultBranch:  "main",
				InstallationID: 88,
			},
		},
		projectLink: client.ProjectGitHubLink{
			ProjectID:        "game-server",
			Repo:             "cafecito-games/uzir",
			InstallationID:   88,
			DefaultLabels:    []string{"bug", "triage"},
			DefaultAssignees: []string{"octocat"},
			UpdatedAt:        updatedAt,
		},
		deleteLinkResp: client.ProjectGitHubLinkDeleteResponse{
			ProjectID: "game-server",
			Unlinked:  true,
		},
	}

	t.Run("status table and json", func(t *testing.T) {
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "status")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "Observe App (observe-app)")
		assert.Contains(t, stdout, "@octocat")
		assert.Contains(t, stdout, "cafecito-games (Organization)")
		assert.Contains(t, stdout, "88")

		code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, "github", "status", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var decoded client.GitHubStatus
		require.NoError(t, json.Unmarshal([]byte(stdout), &decoded))
		assert.Equal(t, "octocat", decoded.UserLogin)
		assert.Equal(t, int64(88), decoded.InstallationID)
	})

	t.Run("disconnect text and json", func(t *testing.T) {
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "disconnect")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "Disconnected GitHub account.")

		code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, "github", "disconnect", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		var decoded client.GitHubDisconnectResponse
		require.NoError(t, json.Unmarshal([]byte(stdout), &decoded))
		assert.True(t, decoded.Disconnected)
	})

	t.Run("repos table empty and json", func(t *testing.T) {
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "repos")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "REPO")
		assert.Contains(t, stdout, "cafecito-games/uzir")
		assert.Contains(t, stdout, "main")
		assert.Contains(t, stdout, "88")

		emptyBackend := &mockCLIBackend{}
		code, stdout, stderr = execCLIWithMockBackend(t, emptyBackend, "", nil, "github", "repos", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "[]\n", stdout)
	})

	t.Run("link get put unlink and validation", func(t *testing.T) {
		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "github", "link", "game-server")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "cafecito-games/uzir")
		assert.Contains(t, stdout, "bug, triage")
		assert.Contains(t, stdout, "octocat")

		code, stdout, stderr = execCLIWithMockBackend(
			t, backend, "", nil,
			"github", "link", "game-server", "cafecito-games/uzir",
			"--installation", "88",
			"--label", "bug", "--label", "triage",
			"--assignee", "octocat",
			"--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "game-server", backend.lastPutProject)
		assert.Equal(t, "cafecito-games/uzir", backend.lastPutLinkReq.Repo)
		assert.Equal(t, int64(88), backend.lastPutLinkReq.InstallationID)
		assert.Equal(t, []string{"bug", "triage"}, backend.lastPutLinkReq.DefaultLabels)
		assert.Equal(t, []string{"octocat"}, backend.lastPutLinkReq.DefaultAssignees)
		var decodedLink client.ProjectGitHubLink
		require.NoError(t, json.Unmarshal([]byte(stdout), &decodedLink))
		assert.Equal(t, "cafecito-games/uzir", decodedLink.Repo)

		code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, "github", "link", "game-server", "--unlink")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "game-server", backend.lastDeletedProject)
		assert.Contains(t, stdout, "Unlinked GitHub repository from project game-server")

		for _, badArgs := range [][]string{
			{"github", "link", "game-server", "invalid-repo"},
			{"github", "link", "game-server", "owner/repo", "--unlink"},
			{"github", "link", "game-server", "--unlink", "--label", "bug"},
			{"github", "link", "game-server", "--label", "bug"},
			{"github", "link", "game-server", "owner/repo", "--installation", "0"},
			{"github", "link", "game-server", "owner/repo", "--label", ""},
		} {
			code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, badArgs...)
			assert.Equal(t, exitCodeUsage, code, "args=%v", badArgs)
			assert.Empty(t, stdout, "args=%v", badArgs)
			assert.NotEmpty(t, stderr, "args=%v", badArgs)
		}
	})
}

func TestIssuesGitHubCommandAndVisibility(t *testing.T) {
	now := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)

	t.Run("preview dry-run markdown and json with note-file", func(t *testing.T) {
		notePath := filepath.Join(t.TempDir(), "triage.md")
		require.NoError(t, os.WriteFile(notePath, []byte("Reproduced on EU node-2."), 0o600))

		backend := &mockCLIBackend{
			bundleResp: &client.IssueDiagnosticBundle{
				SuggestedTitle: "nil pointer dereference in combat",
				Markdown:       "## Summary\n\nReproduced on EU node-2.\n",
				MarkdownLength: 38,
			},
		}

		code, stdout, stderr := execCLIWithMockBackend(
			t, backend, "", nil,
			"issues", "github", "grp-123", "--preview", "--events", "10", "--note-file", notePath,
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "## Summary\n\nReproduced on EU node-2.\n", stdout)
		assert.Equal(t, "grp-123", backend.lastBundleGroup)
		require.NotNil(t, backend.lastBundleOpts)
		assert.Equal(t, 10, backend.lastBundleOpts.EventLimit)
		assert.Equal(t, "Reproduced on EU node-2.", backend.lastBundleOpts.Note)

		code, stdout, stderr = execCLIWithMockBackend(
			t, backend, "Note from stdin", nil,
			"issues", "github", "grp-123", "--dry-run", "--note-file", "-", "--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "Note from stdin", backend.lastBundleOpts.Note)
		var decoded client.IssueDiagnosticBundle
		require.NoError(t, json.Unmarshal([]byte(stdout), &decoded))
		assert.Equal(t, "nil pointer dereference in combat", decoded.SuggestedTitle)
	})

	t.Run("file issue success text json and defaults", func(t *testing.T) {
		backend := &mockCLIBackend{
			createIssueResp: client.CreateIssueGitHubIssueResponse{
				IssueGitHubLink: client.IssueGitHubLink{
					ID:          7,
					GroupID:     "grp-123",
					Repo:        "cafecito-games/uzir",
					IssueNumber: 42,
					HTMLURL:     "https://github.com/cafecito-games/uzir/issues/42",
					Title:       "Custom Title",
					CreatedAt:   now,
				},
				AuthKind:       client.GitHubFilingAuthUserOAuth,
				MarkdownLength: 1024,
			},
		}

		// Without --label / --assignee, nil slices preserve server-side project defaults.
		code, stdout, stderr := execCLIWithMockBackend(
			t, backend, "", nil,
			"issues", "github", "grp-123", "--note", "Happens after boss phase 2",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "Filed GitHub issue cafecito-games/uzir#42\nhttps://github.com/cafecito-games/uzir/issues/42\n", stdout)
		assert.Equal(t, "grp-123", backend.lastFiledGroupID)
		assert.Nil(t, backend.lastFiledReq.Labels)
		assert.Nil(t, backend.lastFiledReq.Assignees)
		assert.Equal(t, "Happens after boss phase 2", backend.lastFiledReq.AdditionalNotes)

		// With explicit flags + --json.
		code, stdout, stderr = execCLIWithMockBackend(
			t, backend, "", nil,
			"issues", "github", "grp-123",
			"--repo", "cafecito-games/uzir",
			"--title", "Custom Title",
			"--label", "bug", "--label", "p1",
			"--assignee", "octocat",
			"--allow-duplicate",
			"--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "cafecito-games/uzir", backend.lastFiledReq.Repo)
		assert.Equal(t, "Custom Title", backend.lastFiledReq.Title)
		assert.Equal(t, []string{"bug", "p1"}, backend.lastFiledReq.Labels)
		assert.Equal(t, []string{"octocat"}, backend.lastFiledReq.Assignees)
		assert.True(t, backend.lastFiledReq.AllowDuplicate)

		var decoded client.CreateIssueGitHubIssueResponse
		require.NoError(t, json.Unmarshal([]byte(stdout), &decoded))
		assert.Equal(t, int64(42), decoded.IssueNumber)
		assert.Equal(t, "https://github.com/cafecito-games/uzir/issues/42", decoded.HTMLURL)
	})

	t.Run("409 duplicate and auth conflicts surface actionable errors", func(t *testing.T) {
		dupBackend := &mockCLIBackend{
			createIssueErr: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "github issue already linked for grp-123: cafecito-games/uzir#42 (https://github.com/cafecito-games/uzir/issues/42); set allow_duplicate=true to file another issue",
			},
		}

		code, stdout, stderr := execCLIWithMockBackend(t, dupBackend, "", nil, "issues", "github", "grp-123")
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "https://github.com/cafecito-games/uzir/issues/42")
		assert.Contains(t, stderr, "--allow-duplicate")

		authBackend := &mockCLIBackend{
			createIssueErr: &client.APIError{
				StatusCode: http.StatusConflict,
				Message:    "github is not connected; connect a github account or configure a github token first",
			},
		}
		code, stdout, stderr = execCLIWithMockBackend(t, authBackend, "", nil, "issues", "github", "grp-123")
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "observe github connect")
	})

	t.Run("validation errors", func(t *testing.T) {
		badUTF8 := filepath.Join(t.TempDir(), "binary.bin")
		require.NoError(t, os.WriteFile(badUTF8, []byte{0xff, 0xfe, 0xfd}, 0o600))
		backend := &mockCLIBackend{}

		for _, badArgs := range [][]string{
			{"issues", "github", "grp-123", "--note", "a", "--note-file", badUTF8},
			{"issues", "github", "grp-123", "--note-file", badUTF8},
			{"issues", "github", "grp-123", "--events", "5"},
			{"issues", "github", "grp-123", "--repo", "not-a-repo"},
		} {
			code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, badArgs...)
			assert.Equal(t, exitCodeUsage, code, "args=%v", badArgs)
			assert.Empty(t, stdout, "args=%v", badArgs)
			assert.NotEmpty(t, stderr, "args=%v", badArgs)
		}
	})

	t.Run("linked issues displayed in issues list, issues get, and projects", func(t *testing.T) {
		backend := &mockCLIBackend{
			projects: []client.ProjectSummary{
				{ID: "1", Slug: "game-server", StripIP: true, GitHubRepo: "cafecito-games/uzir", GitHubConfigured: true},
				{ID: "2", Slug: "game-client", StripIP: true},
			},
			issues: []client.IssueGroup{
				{
					GroupID:    "grp-1",
					ProjectID:  "1",
					Status:     client.IssueStatusUnresolved,
					Level:      "error",
					Title:      "nil pointer in combat",
					Service:    "gameserver",
					LastSeen:   now,
					EventCount: 5,
					GitHubIssues: []client.IssueGitHubLink{
						{Repo: "cafecito-games/uzir", IssueNumber: 42, HTMLURL: "https://github.com/cafecito-games/uzir/issues/42"},
						{Repo: "cafecito-games/uzir", IssueNumber: 43, HTMLURL: "https://github.com/cafecito-games/uzir/issues/43"},
					},
				},
				{
					GroupID:    "grp-2",
					ProjectID:  "1",
					Status:     client.IssueStatusUnresolved,
					Level:      "warn",
					Title:      "unlinked warning",
					Service:    "gameserver",
					LastSeen:   now,
					EventCount: 1,
				},
			},
			detail: &client.IssueDetail{
				Issue: client.IssueGroup{
					GroupID:    "grp-1",
					ProjectID:  "1",
					Status:     client.IssueStatusUnresolved,
					Level:      "error",
					Title:      "nil pointer in combat",
					FirstSeen:  now.Add(-time.Hour),
					LastSeen:   now,
					EventCount: 5,
					GitHubIssues: []client.IssueGitHubLink{
						{Repo: "cafecito-games/uzir", IssueNumber: 42, HTMLURL: "https://github.com/cafecito-games/uzir/issues/42"},
					},
				},
			},
		}

		code, stdout, stderr := execCLIWithMockBackend(t, backend, "", nil, "issues", "list")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "GITHUB")
		assert.Contains(t, stdout, "cafecito-games/uzir#42 (+1)")

		code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, "issues", "get", "grp-1")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "GitHub")
		assert.Contains(t, stdout, "cafecito-games/uzir#42 (https://github.com/cafecito-games/uzir/issues/42)")

		code, stdout, stderr = execCLIWithMockBackend(t, backend, "", nil, "projects")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "GITHUB_REPO")
		assert.Contains(t, stdout, "cafecito-games/uzir")
	})
}
