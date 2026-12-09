// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"context"
	"time"
)

const (
	// GitHubAuthModeNone indicates neither a GitHub App nor a headless PAT is configured.
	GitHubAuthModeNone = "none"
	// GitHubAuthModeApp indicates a GitHub App (bootstrapped via Manifest or static YAML) is configured.
	GitHubAuthModeApp = "app"
	// GitHubAuthModePAT indicates a headless Personal Access Token fallback is configured.
	GitHubAuthModePAT = "pat"

	// GitHubStateKindManifest identifies a single-use state token for the GitHub App Manifest flow.
	GitHubStateKindManifest = "manifest"
	// GitHubStateKindOAuth identifies a single-use state token for the GitHub OAuth/installation flow.
	GitHubStateKindOAuth = "oauth"

	// GitHubConnectModeInstall directs the user to install/update the GitHub App and grant repository access.
	GitHubConnectModeInstall = "install"
	// GitHubConnectModeAuthorize directs the user through standard OAuth authorization for an existing installation.
	GitHubConnectModeAuthorize = "authorize"

	// GitHubActorAdmin is the actor key recorded for admin-initiated manifest setup states.
	GitHubActorAdmin = "admin"
	// GitHubActorServer is the shared server-level actor key used by query/admin token callers.
	GitHubActorServer = "server"

	// GitHubFilingAuthUserOAuth indicates filing uses a user-to-server OAuth access token.
	GitHubFilingAuthUserOAuth = "user_oauth"
	// GitHubFilingAuthInstallation indicates filing uses a short-lived GitHub App installation token.
	GitHubFilingAuthInstallation = "installation"
	// GitHubFilingAuthPAT indicates filing uses a headless Personal Access Token fallback.
	GitHubFilingAuthPAT = "pat"
)

// GitHubAppConfig stores bootstrapped GitHub App credentials in meta.db.
// Secret fields are marked json:"-" so they are never serialized into API responses.
type GitHubAppConfig struct {
	AppID         int64     `json:"app_id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	ClientID      string    `json:"client_id"`
	ClientSecret  string    `json:"-"`
	PrivateKeyPEM string    `json:"-"`
	HTMLURL       string    `json:"html_url"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// GitHubOAuthStateCreate specifies parameters for minting a single-use OAuth or manifest state token.
type GitHubOAuthStateCreate struct {
	Kind         string
	ActorKey     string
	AppID        int64
	ClientID     string
	ReturnURI    string
	CodeVerifier string
	Mode         string
	AppName      string
	Organization string
	TTL          time.Duration
}

// GitHubOAuthStateIssued returns the clear one-time state token and its expiration timestamp.
type GitHubOAuthStateIssued struct {
	State     string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// GitHubOAuthState holds the persisted state record retrieved during form rendering or callback consumption.
type GitHubOAuthState struct {
	Kind         string
	ActorKey     string
	AppID        int64
	ClientID     string
	ReturnURI    string
	CodeVerifier string
	Mode         string
	AppName      string
	Organization string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	ConsumedAt   *time.Time
}

// GitHubConnection persists a connected GitHub user and verified installation in meta.db.
// Secret token fields are marked json:"-" so they are never serialized into API responses.
type GitHubConnection struct {
	ActorKey              string     `json:"actor_key"`
	AppID                 int64      `json:"app_id,omitempty"`
	ClientID              string     `json:"-"`
	UserID                int64      `json:"user_id"`
	UserLogin             string     `json:"user_login"`
	InstallationID        int64      `json:"installation_id"`
	AccountLogin          string     `json:"account_login"`
	AccountType           string     `json:"account_type,omitempty"`
	AccessToken           string     `json:"-"`
	AccessTokenExpiresAt  *time.Time `json:"-"`
	RefreshToken          string     `json:"-"`
	RefreshTokenExpiresAt *time.Time `json:"-"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

// GitHubManifestStartRequest configures a GitHub App Manifest setup session.
type GitHubManifestStartRequest struct {
	AppName      string `json:"app_name,omitempty"`
	Organization string `json:"organization,omitempty"`
	ReturnURI    string `json:"return_uri,omitempty"`
}

// GitHubManifestStartResponse returns the hosted Manifest setup URL and state metadata.
type GitHubManifestStartResponse struct {
	SetupURL  string    `json:"setup_url"`
	State     string    `json:"state"`
	ExpiresAt time.Time `json:"expires_at"`
}

// GitHubConnectRequest configures a GitHub OAuth + installation linking flow.
type GitHubConnectRequest struct {
	ReturnURI string `json:"return_uri,omitempty"`
	Mode      string `json:"mode,omitempty" enum:"install,authorize"`
}

// GitHubConnectResponse returns the GitHub install/authorize URL and single-use state metadata.
type GitHubConnectResponse struct {
	AuthorizeURL string    `json:"authorize_url"`
	State        string    `json:"state"`
	Mode         string    `json:"mode" enum:"install,authorize"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// GitHubStatus reports the current GitHub integration state without exposing any secrets.
type GitHubStatus struct {
	Mode           string     `json:"mode" enum:"app,pat,none"`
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

// ProjectGitHubLink stores the dynamic Observe project-to-GitHub repository binding.
type ProjectGitHubLink struct {
	ProjectID        string    `json:"project_id"`
	Repo             string    `json:"repo"`
	AppID            int64     `json:"-"`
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

// GitHubFilingAuth carries resolved outbound GitHub credentials for server-side issue filing.
type GitHubFilingAuth struct {
	Token          string `json:"-"`
	AuthKind       string `json:"auth_kind"`
	UserLogin      string `json:"user_login,omitempty"`
	InstallationID int64  `json:"installation_id,omitempty"`
	APIBaseURL     string `json:"api_base_url"`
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

// CreateIssueGitHubIssueRequest configures server-side GitHub issue filing for an Observe issue group.
type CreateIssueGitHubIssueRequest struct {
	Repo            string   `json:"repo,omitempty" doc:"Optional target GitHub repository override in owner/name form (defaults to the project's linked repository)."`
	Title           string   `json:"title,omitempty" maxLength:"256" doc:"Optional GitHub issue title override (defaults to the diagnostic bundle's suggested title, bounded to 256 characters)."`
	Labels          []string `json:"labels,omitempty" doc:"Optional GitHub issue labels. When omitted, defaults to the project link's default_labels; pass an empty array to file with no labels."`
	Assignees       []string `json:"assignees,omitempty" doc:"Optional GitHub issue assignees. When omitted, defaults to the project link's default_assignees; pass an empty array to file with no assignees."`
	AdditionalNotes string   `json:"additional_notes,omitempty" maxLength:"8192" doc:"Optional human triage context prepended near the top of the GitHub issue body (scrubbed for secrets)."`
	AllowDuplicate  bool     `json:"allow_duplicate,omitempty" doc:"When true, creates a new GitHub issue even if one is already linked to this Observe issue group."`
}

// CreateIssueGitHubIssueResponse returns the persisted Observe-to-GitHub link metadata along with diagnostic filing metadata.
type CreateIssueGitHubIssueResponse struct {
	IssueGitHubLink
	AuthKind          string `json:"auth_kind" enum:"user_oauth,installation,pat" doc:"GitHub credential type used to file the issue."`
	Truncated         bool   `json:"truncated" doc:"Whether the diagnostic Markdown body was truncated to fit GitHub's size budget."`
	MarkdownLength    int    `json:"markdown_length" doc:"Byte length of the rendered diagnostic Markdown body filed to GitHub."`
	RedactionsApplied int    `json:"redactions_applied" doc:"Number of secret/PII redactions applied to the diagnostic report before filing."`
}

// GitHubStore persists GitHub App credentials, single-use OAuth states, connections, project links, and issue links in meta.db.
type GitHubStore interface {
	GetGitHubAppConfig(ctx context.Context) (GitHubAppConfig, bool, error)
	SaveGitHubAppConfig(ctx context.Context, cfg GitHubAppConfig) error
	DeleteGitHubAppConfig(ctx context.Context) error
	ReconcileGitHubAppIdentity(ctx context.Context, appID int64, clientID string) error
	CreateGitHubOAuthState(ctx context.Context, req GitHubOAuthStateCreate) (GitHubOAuthStateIssued, error)
	LookupGitHubOAuthState(ctx context.Context, state, expectedKind string) (GitHubOAuthState, error)
	ConsumeGitHubOAuthState(ctx context.Context, state, expectedKind string) (GitHubOAuthState, error)
	PruneExpiredGitHubOAuthStates(ctx context.Context) (int64, error)
	GetGitHubConnection(ctx context.Context, actorKey string) (GitHubConnection, bool, error)
	SaveGitHubConnection(ctx context.Context, conn GitHubConnection) error
	UpdateGitHubConnectionTokens(ctx context.Context, conn GitHubConnection) (bool, error)
	DeleteGitHubConnection(ctx context.Context, actorKey string) (bool, error)
	GetProjectGitHubLink(ctx context.Context, projectID string) (ProjectGitHubLink, bool, error)
	ListProjectGitHubLinks(ctx context.Context) ([]ProjectGitHubLink, error)
	PutProjectGitHubLink(ctx context.Context, link ProjectGitHubLink) (ProjectGitHubLink, error)
	DeleteProjectGitHubLink(ctx context.Context, projectID string) (bool, error)
	CreateIssueGitHubLink(ctx context.Context, link IssueGitHubLink, allowDuplicate bool) (IssueGitHubLink, error)
	ListIssueGitHubLinks(ctx context.Context, groupID string) ([]IssueGitHubLink, error)
	ListIssueGitHubLinksByGroupIDs(ctx context.Context, groupIDs []string) (map[string][]IssueGitHubLink, error)
}
