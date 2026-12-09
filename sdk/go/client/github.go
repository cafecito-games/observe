// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Supported GitHub integration authentication modes reported by GET /v1/integrations/github/status.
const (
	GitHubAuthModeNone = "none"
	GitHubAuthModeApp  = "app"
	GitHubAuthModePAT  = "pat"
)

// Supported GitHub OAuth connection modes for POST /v1/integrations/github/connect.
const (
	GitHubConnectModeInstall   = "install"
	GitHubConnectModeAuthorize = "authorize"
)

// Supported GitHub filing credential types reported by POST /v1/issues/{group_id}/github-issue.
const (
	GitHubFilingAuthUserOAuth    = "user_oauth"
	GitHubFilingAuthInstallation = "installation"
	GitHubFilingAuthPAT          = "pat"
)

// GitHubManifestStartRequest configures a GitHub App Manifest setup session.
type GitHubManifestStartRequest struct {
	AppName      string `json:"app_name,omitempty"`
	Organization string `json:"organization,omitempty"`
	ReturnURI    string `json:"return_uri,omitempty"`
}

// GitHubManifestStartResponse returns the hosted Manifest setup URL and single-use state metadata.
type GitHubManifestStartResponse struct {
	SetupURL  string    `json:"setup_url"`
	State     string    `json:"state"`
	ExpiresAt time.Time `json:"expires_at"`
}

// GitHubConnectRequest configures a GitHub OAuth and installation linking flow.
type GitHubConnectRequest struct {
	ReturnURI string `json:"return_uri,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

// GitHubConnectResponse returns the GitHub install or OAuth authorization URL and state metadata.
type GitHubConnectResponse struct {
	AuthorizeURL string    `json:"authorize_url"`
	State        string    `json:"state"`
	Mode         string    `json:"mode"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// GitHubStatus describes the server's GitHub integration state without exposing any secrets.
type GitHubStatus struct {
	Mode           string     `json:"mode"`
	AppConfigured  bool       `json:"app_configured"`
	AppID          int64      `json:"app_id,omitempty"`
	AppSlug        string     `json:"app_slug,omitempty"`
	AppName        string     `json:"app_name,omitempty"`
	AppHTMLURL     string     `json:"app_html_url,omitempty"`
	Connected      bool       `json:"connected"`
	UserLogin      string     `json:"user_login,omitempty"`
	InstallationID int64      `json:"installation_id,omitempty"`
	AccountLogin   string     `json:"account_login,omitempty"`
	AccountType    string     `json:"account_type,omitempty"`
	UpdatedAt      *time.Time `json:"updated_at,omitempty"`
}

// GitHubDisconnectResponse confirms removal of a stored GitHub connection.
type GitHubDisconnectResponse struct {
	Disconnected bool `json:"disconnected"`
}

// GitHubRepository describes a GitHub repository accessible to the connected integration.
type GitHubRepository struct {
	FullName       string `json:"full_name"`
	Owner          string `json:"owner"`
	Name           string `json:"name"`
	Private        bool   `json:"private"`
	DefaultBranch  string `json:"default_branch,omitempty"`
	HTMLURL        string `json:"html_url,omitempty"`
	InstallationID int64  `json:"installation_id,omitempty"`
}

// ProjectGitHubLink describes the dynamic Observe project-to-GitHub repository mapping.
type ProjectGitHubLink struct {
	ProjectID        string    `json:"project_id"`
	Repo             string    `json:"repo"`
	InstallationID   int64     `json:"installation_id,omitempty"`
	DefaultLabels    []string  `json:"default_labels"`
	DefaultAssignees []string  `json:"default_assignees"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ProjectGitHubLinkRequest configures the GitHub repository mapping for an Observe project.
type ProjectGitHubLinkRequest struct {
	Repo             string   `json:"repo"`
	InstallationID   int64    `json:"installation_id,omitempty"`
	DefaultLabels    []string `json:"default_labels,omitempty"`
	DefaultAssignees []string `json:"default_assignees,omitempty"`
}

// ProjectGitHubLinkDeleteResponse confirms removal of a project's GitHub repository link.
type ProjectGitHubLinkDeleteResponse struct {
	ProjectID string `json:"project_id"`
	Unlinked  bool   `json:"unlinked"`
}

// IssueGitHubLink records a persisted link between an Observe issue group and a filed GitHub issue.
type IssueGitHubLink struct {
	ID             int64     `json:"id"`
	GroupID        string    `json:"group_id"`
	Repo           string    `json:"repo"`
	IssueNumber    int64     `json:"issue_number"`
	HTMLURL        string    `json:"html_url"`
	Title          string    `json:"title"`
	CreatedByLogin string    `json:"created_by_login,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// CreateIssueGitHubIssueRequest configures server-side GitHub issue filing via
// POST /v1/issues/{group_id}/github-issue.
// Leaving Labels or Assignees nil inherits project defaults; passing an empty
// non-nil slice ([]string{}) explicitly files with no labels or assignees.
type CreateIssueGitHubIssueRequest struct {
	Repo            string   `json:"repo,omitempty"`
	Title           string   `json:"title,omitempty"`
	Labels          []string `json:"labels,omitempty"`
	Assignees       []string `json:"assignees,omitempty"`
	AdditionalNotes string   `json:"additional_notes,omitempty"`
	AllowDuplicate  bool     `json:"allow_duplicate,omitempty"`
}

// MarshalJSON preserves explicit empty slices for Labels and Assignees while
// omitting nil slices so server-side project defaults apply.
func (r CreateIssueGitHubIssueRequest) MarshalJSON() ([]byte, error) {
	payload := struct {
		Repo            string    `json:"repo,omitempty"`
		Title           string    `json:"title,omitempty"`
		Labels          *[]string `json:"labels,omitempty"`
		Assignees       *[]string `json:"assignees,omitempty"`
		AdditionalNotes string    `json:"additional_notes,omitempty"`
		AllowDuplicate  bool      `json:"allow_duplicate,omitempty"`
	}{
		Repo:            r.Repo,
		Title:           r.Title,
		AdditionalNotes: r.AdditionalNotes,
		AllowDuplicate:  r.AllowDuplicate,
	}
	if r.Labels != nil {
		labels := r.Labels
		payload.Labels = &labels
	}
	if r.Assignees != nil {
		assignees := r.Assignees
		payload.Assignees = &assignees
	}
	return json.Marshal(payload)
}

// CreateIssueGitHubIssueResponse returns the persisted Observe-to-GitHub link metadata
// along with diagnostic filing metadata.
type CreateIssueGitHubIssueResponse struct {
	IssueGitHubLink
	AuthKind          string `json:"auth_kind"`
	Truncated         bool   `json:"truncated"`
	MarkdownLength    int    `json:"markdown_length"`
	RedactionsApplied int    `json:"redactions_applied"`
}

// StartGitHubManifest starts the self-hosted GitHub App Manifest setup flow via
// POST /v1/integrations/github/manifest/start authenticated with the configured admin token.
func (c *Client) StartGitHubManifest(ctx context.Context, req GitHubManifestStartRequest) (GitHubManifestStartResponse, error) {
	if c.adminToken == "" {
		return GitHubManifestStartResponse{}, ErrAdminTokenRequired
	}

	var bodyReader io.Reader
	if strings.TrimSpace(req.AppName) != "" || strings.TrimSpace(req.Organization) != "" || strings.TrimSpace(req.ReturnURI) != "" {
		payload, err := json.Marshal(req)
		if err != nil {
			return GitHubManifestStartResponse{}, fmt.Errorf("encode github manifest start request: %w", err)
		}
		bodyReader = bytes.NewReader(payload)
	}

	raw, err := c.doAdminReadAll(ctx, http.MethodPost, "/v1/integrations/github/manifest/start", nil, bodyReader)
	if err != nil {
		return GitHubManifestStartResponse{}, err
	}

	var response GitHubManifestStartResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return GitHubManifestStartResponse{}, fmt.Errorf("decode response /v1/integrations/github/manifest/start: %w", err)
	}
	return response, nil
}

// ConnectGitHub mints an OAuth state token and returns the GitHub install or authorize URL
// from POST /v1/integrations/github/connect.
func (c *Client) ConnectGitHub(ctx context.Context, req GitHubConnectRequest) (GitHubConnectResponse, error) {
	var bodyReader io.Reader
	if strings.TrimSpace(req.ReturnURI) != "" || strings.TrimSpace(req.Mode) != "" {
		payload, err := json.Marshal(req)
		if err != nil {
			return GitHubConnectResponse{}, fmt.Errorf("encode github connect request: %w", err)
		}
		bodyReader = bytes.NewReader(payload)
	}

	raw, err := c.doGitHubReadAll(ctx, http.MethodPost, "/v1/integrations/github/connect", nil, bodyReader)
	if err != nil {
		return GitHubConnectResponse{}, err
	}

	var response GitHubConnectResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return GitHubConnectResponse{}, fmt.Errorf("decode response /v1/integrations/github/connect: %w", err)
	}
	return response, nil
}

// GetGitHubStatus retrieves the current GitHub integration status from GET /v1/integrations/github/status.
func (c *Client) GetGitHubStatus(ctx context.Context) (GitHubStatus, error) {
	raw, err := c.doGitHubReadAll(ctx, http.MethodGet, "/v1/integrations/github/status", nil, nil)
	if err != nil {
		return GitHubStatus{}, err
	}
	var status GitHubStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		return GitHubStatus{}, fmt.Errorf("decode response /v1/integrations/github/status: %w", err)
	}
	return status, nil
}

// DisconnectGitHub removes the stored GitHub connection via DELETE /v1/integrations/github/connection.
func (c *Client) DisconnectGitHub(ctx context.Context) (GitHubDisconnectResponse, error) {
	raw, err := c.doGitHubReadAll(ctx, http.MethodDelete, "/v1/integrations/github/connection", nil, nil)
	if err != nil {
		return GitHubDisconnectResponse{}, err
	}

	var response GitHubDisconnectResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return GitHubDisconnectResponse{}, fmt.Errorf("decode response /v1/integrations/github/connection: %w", err)
	}
	return response, nil
}

// ListGitHubRepositories lists GitHub repositories accessible to the connected integration
// via GET /v1/integrations/github/repositories.
func (c *Client) ListGitHubRepositories(ctx context.Context) ([]GitHubRepository, error) {
	raw, err := c.doGitHubReadAll(ctx, http.MethodGet, "/v1/integrations/github/repositories", nil, nil)
	if err != nil {
		return nil, err
	}
	return decodeSlice[GitHubRepository](raw, "repositories", "items")
}

// GetProjectGitHubLink returns the GitHub repository link for an Observe project ID or slug
// from GET /v1/projects/{project}/github.
func (c *Client) GetProjectGitHubLink(ctx context.Context, project string) (ProjectGitHubLink, error) {
	trimmedProject := strings.TrimSpace(project)
	if trimmedProject == "" {
		return ProjectGitHubLink{}, errors.New("observe client: project is required")
	}
	path := "/v1/projects/" + url.PathEscape(trimmedProject) + "/github"
	raw, err := c.doGitHubReadAll(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return ProjectGitHubLink{}, err
	}
	var link ProjectGitHubLink
	if err := json.Unmarshal(raw, &link); err != nil {
		return ProjectGitHubLink{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return link, nil
}

// PutProjectGitHubLink binds an Observe project to a GitHub repository via PUT /v1/projects/{project}/github.
func (c *Client) PutProjectGitHubLink(ctx context.Context, project string, req ProjectGitHubLinkRequest) (ProjectGitHubLink, error) {
	trimmedProject := strings.TrimSpace(project)
	if trimmedProject == "" {
		return ProjectGitHubLink{}, errors.New("observe client: project is required")
	}
	if strings.TrimSpace(req.Repo) == "" {
		return ProjectGitHubLink{}, errors.New("observe client: repo is required")
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return ProjectGitHubLink{}, fmt.Errorf("encode project github link request: %w", err)
	}
	path := "/v1/projects/" + url.PathEscape(trimmedProject) + "/github"
	raw, err := c.doGitHubReadAll(ctx, http.MethodPut, path, nil, bytes.NewReader(payload))
	if err != nil {
		return ProjectGitHubLink{}, err
	}

	var link ProjectGitHubLink
	if err := json.Unmarshal(raw, &link); err != nil {
		return ProjectGitHubLink{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return link, nil
}

// DeleteProjectGitHubLink removes an Observe project's GitHub repository link via DELETE /v1/projects/{project}/github.
func (c *Client) DeleteProjectGitHubLink(ctx context.Context, project string) (ProjectGitHubLinkDeleteResponse, error) {
	trimmedProject := strings.TrimSpace(project)
	if trimmedProject == "" {
		return ProjectGitHubLinkDeleteResponse{}, errors.New("observe client: project is required")
	}
	path := "/v1/projects/" + url.PathEscape(trimmedProject) + "/github"
	raw, err := c.doGitHubReadAll(ctx, http.MethodDelete, path, nil, nil)
	if err != nil {
		return ProjectGitHubLinkDeleteResponse{}, err
	}

	var response ProjectGitHubLinkDeleteResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return ProjectGitHubLinkDeleteResponse{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return response, nil
}

// CreateIssueGitHubIssue files a GitHub issue for an Observe issue group via
// POST /v1/issues/{group_id}/github-issue and returns the persisted link metadata.
func (c *Client) CreateIssueGitHubIssue(
	ctx context.Context,
	groupID string,
	req CreateIssueGitHubIssueRequest,
) (CreateIssueGitHubIssueResponse, error) {
	trimmedGroupID := strings.TrimSpace(groupID)
	if trimmedGroupID == "" {
		return CreateIssueGitHubIssueResponse{}, errors.New("observe client: group_id is required")
	}

	var bodyReader io.Reader
	if strings.TrimSpace(req.Repo) != "" ||
		strings.TrimSpace(req.Title) != "" ||
		req.Labels != nil ||
		req.Assignees != nil ||
		strings.TrimSpace(req.AdditionalNotes) != "" ||
		req.AllowDuplicate {
		payload, err := json.Marshal(req)
		if err != nil {
			return CreateIssueGitHubIssueResponse{}, fmt.Errorf("encode create issue github issue request: %w", err)
		}
		bodyReader = bytes.NewReader(payload)
	}

	path := "/v1/issues/" + url.PathEscape(trimmedGroupID) + "/github-issue"
	raw, err := c.doGitHubReadAll(ctx, http.MethodPost, path, nil, bodyReader)
	if err != nil {
		return CreateIssueGitHubIssueResponse{}, err
	}

	var response CreateIssueGitHubIssueResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return CreateIssueGitHubIssueResponse{}, fmt.Errorf("decode response %s: %w", path, err)
	}
	return response, nil
}

func (c *Client) doGitHubReadAll(ctx context.Context, method, path string, params url.Values, body io.Reader) ([]byte, error) {
	token := c.token
	if token == "" {
		token = c.adminToken
	}
	return c.doReadAllWithToken(ctx, method, path, params, body, token)
}
