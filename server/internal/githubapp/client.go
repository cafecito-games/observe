// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package githubapp

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cafecito-games/observe/server/internal/config"
)

const (
	defaultHTTPTimeout    = 15 * time.Second
	maxGitHubBodyBytes    = 4 << 20 // 4 MiB
	maxGitHubErrorBytes   = 16 << 10
	maxGitHubMessageChars = 512
	maxGitHubIssueTitle   = 256
	githubAPIVersion      = "2022-11-28"
	githubUserAgent       = "observe-server"
	maxPaginationPages    = 1000
	defaultPaginationSize = 100
)

// Option configures a GitHub App HTTP client.
type Option func(*Client)

// WithAPIBaseURL overrides the GitHub REST API base URL (defaults to https://api.github.com).
func WithAPIBaseURL(baseURL string) Option {
	return func(c *Client) {
		if trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/"); trimmed != "" {
			c.apiBaseURL = trimmed
		}
	}
}

// WithWebBaseURL overrides the GitHub web base URL (defaults to https://github.com).
func WithWebBaseURL(baseURL string) Option {
	return func(c *Client) {
		if trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/"); trimmed != "" {
			c.webBaseURL = trimmed
		}
	}
}

// WithHTTPClient overrides the underlying HTTP client.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		if httpClient != nil {
			c.httpClient = httpClient
		}
	}
}

// WithClock overrides the clock used for JWT issuance and token expiration calculations.
func WithClock(clock func() time.Time) Option {
	return func(c *Client) {
		if clock != nil {
			c.nowFunc = clock
		}
	}
}

// APIError represents an upstream error returned by GitHub's HTTP APIs.
// It intentionally excludes credentials, tokens, and upstream URLs from error strings.
type APIError struct {
	StatusCode  int
	OAuthError  string
	Message     string
	RateLimited bool
	RetryAfter  int
}

// Error implements the error interface.
func (e *APIError) Error() string {
	switch {
	case e.OAuthError != "" && e.Message != "":
		return fmt.Sprintf("github oauth error (%s): %s", e.OAuthError, e.Message)
	case e.OAuthError != "":
		return fmt.Sprintf("github oauth error: %s", e.OAuthError)
	case e.Message != "":
		return fmt.Sprintf("github api error (status %d): %s", e.StatusCode, e.Message)
	default:
		return fmt.Sprintf("github api error (status %d): %s", e.StatusCode, http.StatusText(e.StatusCode))
	}
}

// OAuthTokenResponse holds user-to-server OAuth tokens returned by GitHub.
type OAuthTokenResponse struct {
	AccessToken           string     `json:"-"`
	TokenType             string     `json:"token_type"`
	Scope                 string     `json:"scope"`
	ExpiresIn             int64      `json:"expires_in"`
	AccessTokenExpiresAt  *time.Time `json:"-"`
	RefreshToken          string     `json:"-"`
	RefreshTokenExpiresIn int64      `json:"refresh_token_expires_in"`
	RefreshTokenExpiresAt *time.Time `json:"-"`
}

// InstallationToken holds a short-lived GitHub App installation access token.
type InstallationToken struct {
	Token     string    `json:"-"`
	ExpiresAt time.Time `json:"expires_at"`
}

// User holds basic identity metadata from GET /user.
type User struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name,omitempty"`
}

// InstallationAccount describes the user or organization owning an installation.
type InstallationAccount struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

// Installation describes a GitHub App installation returned by GET /user/installations.
type Installation struct {
	ID                  int64               `json:"id"`
	AppID               int64               `json:"app_id"`
	AppSlug             string              `json:"app_slug"`
	Account             InstallationAccount `json:"account"`
	RepositorySelection string              `json:"repository_selection"`
	HTMLURL             string              `json:"html_url"`
}

// Repository describes a GitHub repository accessible to an installation or PAT.
type Repository struct {
	FullName       string `json:"full_name"`
	Owner          string `json:"owner"`
	Name           string `json:"name"`
	Private        bool   `json:"private"`
	DefaultBranch  string `json:"default_branch,omitempty"`
	HTMLURL        string `json:"html_url,omitempty"`
	InstallationID int64  `json:"installation_id,omitempty"`
}

// CreateIssueRequest carries the payload sent to GitHub's POST /repos/{owner}/{repo}/issues endpoint.
type CreateIssueRequest struct {
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
}

// CreatedIssue holds the GitHub issue metadata returned by POST /repos/{owner}/{repo}/issues.
type CreatedIssue struct {
	Number    int64     `json:"number"`
	HTMLURL   string    `json:"html_url"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	UserLogin string    `json:"user_login,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Client communicates with GitHub's App Manifest, OAuth 2.0, and REST APIs.
type Client struct {
	apiBaseURL string
	webBaseURL string
	httpClient *http.Client
	nowFunc    func() time.Time
}

// NewClient constructs a GitHub App client with optional endpoint/transport overrides.
func NewClient(opts ...Option) *Client {
	client := &Client{
		apiBaseURL: config.DefaultGitHubAPIBaseURL,
		webBaseURL: config.DefaultGitHubWebBaseURL,
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		nowFunc: func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(client)
		}
	}
	return client
}

// APIBaseURL returns the configured GitHub REST API base URL.
func (c *Client) APIBaseURL() string {
	return c.apiBaseURL
}

// WebBaseURL returns the configured GitHub web base URL.
func (c *Client) WebBaseURL() string {
	return c.webBaseURL
}

// ManifestNewURL returns the GitHub URL to which Observe posts the App Manifest form.
// When organization is non-empty, it targets the organization's App registration URL so
// private GitHub Apps can be owned by and installed on that organization.
func (c *Client) ManifestNewURL(state, organization string) string {
	query := url.Values{}
	query.Set("state", state)
	if trimmedOrg := strings.TrimSpace(organization); trimmedOrg != "" {
		return c.webBaseURL + "/organizations/" + url.PathEscape(trimmedOrg) + "/settings/apps/new?" + query.Encode()
	}
	return c.webBaseURL + "/settings/apps/new?" + query.Encode()
}

// InstallURL returns the GitHub App installation + OAuth URL for the given app slug and state.
func (c *Client) InstallURL(slug, state string) string {
	query := url.Values{}
	query.Set("state", state)
	return c.webBaseURL + "/apps/" + url.PathEscape(strings.TrimSpace(slug)) + "/installations/new?" + query.Encode()
}

// AuthorizeURL returns the GitHub OAuth 2.0 authorization URL with optional PKCE S256 challenge.
func (c *Client) AuthorizeURL(clientID, redirectURI, state, codeChallenge string) string {
	query := url.Values{}
	query.Set("client_id", strings.TrimSpace(clientID))
	if trimmedRedirect := strings.TrimSpace(redirectURI); trimmedRedirect != "" {
		query.Set("redirect_uri", trimmedRedirect)
	}
	query.Set("state", state)
	if trimmedChallenge := strings.TrimSpace(codeChallenge); trimmedChallenge != "" {
		query.Set("code_challenge", trimmedChallenge)
		query.Set("code_challenge_method", "S256")
	}
	return c.webBaseURL + "/login/oauth/authorize?" + query.Encode()
}

// ExchangeOAuthCode exchanges an OAuth authorization code for user-to-server tokens.
func (c *Client) ExchangeOAuthCode(
	ctx context.Context,
	clientID string,
	clientSecret string,
	code string,
	redirectURI string,
	codeVerifier string,
) (*OAuthTokenResponse, error) {
	if strings.TrimSpace(clientID) == "" || strings.TrimSpace(clientSecret) == "" {
		return nil, errors.New("github oauth client credentials are required")
	}
	if strings.TrimSpace(code) == "" {
		return nil, errors.New("github oauth code is required")
	}

	form := url.Values{}
	form.Set("client_id", strings.TrimSpace(clientID))
	form.Set("client_secret", strings.TrimSpace(clientSecret))
	form.Set("code", strings.TrimSpace(code))
	if trimmedRedirect := strings.TrimSpace(redirectURI); trimmedRedirect != "" {
		form.Set("redirect_uri", trimmedRedirect)
	}
	if trimmedVerifier := strings.TrimSpace(codeVerifier); trimmedVerifier != "" {
		form.Set("code_verifier", trimmedVerifier)
	}
	return c.postOAuthTokenForm(ctx, form)
}

// RefreshUserToken exchanges a GitHub user-to-server refresh token for a fresh access and refresh token pair.
func (c *Client) RefreshUserToken(
	ctx context.Context,
	clientID string,
	clientSecret string,
	refreshToken string,
) (*OAuthTokenResponse, error) {
	if strings.TrimSpace(clientID) == "" || strings.TrimSpace(clientSecret) == "" {
		return nil, errors.New("github oauth client credentials are required")
	}
	if strings.TrimSpace(refreshToken) == "" {
		return nil, errors.New("github oauth refresh token is required")
	}

	form := url.Values{}
	form.Set("client_id", strings.TrimSpace(clientID))
	form.Set("client_secret", strings.TrimSpace(clientSecret))
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", strings.TrimSpace(refreshToken))
	return c.postOAuthTokenForm(ctx, form)
}

func (c *Client) postOAuthTokenForm(ctx context.Context, form url.Values) (*OAuthTokenResponse, error) {
	endpoint := c.webBaseURL + "/login/oauth/access_token"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create github oauth token request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", githubUserAgent)

	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request github oauth token: %w", sanitizeTransportError(err))
	}
	defer func() { _ = response.Body.Close() }()

	rawBody, err := io.ReadAll(io.LimitReader(response.Body, maxGitHubBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read github oauth token response: %w", err)
	}
	if len(rawBody) > maxGitHubBodyBytes {
		return nil, errors.New("github oauth token response exceeded maximum size")
	}
	if response.StatusCode >= http.StatusBadRequest {
		return nil, parseGitHubAPIErrorResponse(response.StatusCode, response.Header, rawBody, c.currentTime())
	}

	var payload struct {
		AccessToken           string `json:"access_token"`
		TokenType             string `json:"token_type"`
		Scope                 string `json:"scope"`
		ExpiresIn             int64  `json:"expires_in"`
		RefreshToken          string `json:"refresh_token"`
		RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
		Error                 string `json:"error"`
		ErrorDescription      string `json:"error_description"`
	}
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return nil, fmt.Errorf("decode github oauth token response: %w", err)
	}
	if strings.TrimSpace(payload.Error) != "" {
		return nil, &APIError{
			StatusCode: response.StatusCode,
			OAuthError: strings.TrimSpace(payload.Error),
			Message:    strings.TrimSpace(payload.ErrorDescription),
		}
	}
	if strings.TrimSpace(payload.AccessToken) == "" {
		return nil, errors.New("github oauth token response missing access_token")
	}

	now := c.currentTime()
	result := &OAuthTokenResponse{
		AccessToken:           strings.TrimSpace(payload.AccessToken),
		TokenType:             strings.TrimSpace(payload.TokenType),
		Scope:                 strings.TrimSpace(payload.Scope),
		ExpiresIn:             payload.ExpiresIn,
		RefreshToken:          strings.TrimSpace(payload.RefreshToken),
		RefreshTokenExpiresIn: payload.RefreshTokenExpiresIn,
	}
	if payload.ExpiresIn > 0 {
		expiresAt := now.Add(time.Duration(payload.ExpiresIn) * time.Second)
		result.AccessTokenExpiresAt = &expiresAt
	}
	if payload.RefreshTokenExpiresIn > 0 {
		refreshExpiresAt := now.Add(time.Duration(payload.RefreshTokenExpiresIn) * time.Second)
		result.RefreshTokenExpiresAt = &refreshExpiresAt
	}
	return result, nil
}

// CreateInstallationToken mints a short-lived GitHub App installation access token using an RS256 App JWT.
func (c *Client) CreateInstallationToken(
	ctx context.Context,
	appID int64,
	privateKey *rsa.PrivateKey,
	installationID int64,
) (*InstallationToken, error) {
	if installationID <= 0 {
		return nil, errors.New("github installation_id must be positive")
	}
	appJWT, err := SignAppJWT(appID, privateKey, c.currentTime())
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/app/installations/%d/access_tokens", c.apiBaseURL, installationID)
	body, err := c.doAPIRequest(ctx, http.MethodPost, endpoint, appJWT, nil)
	if err != nil {
		return nil, err
	}

	var payload struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode github installation token response: %w", err)
	}
	if strings.TrimSpace(payload.Token) == "" {
		return nil, errors.New("github installation token response missing token")
	}
	return &InstallationToken{
		Token:     strings.TrimSpace(payload.Token),
		ExpiresAt: payload.ExpiresAt.UTC(),
	}, nil
}

// GetAuthenticatedUser fetches the authenticated GitHub user via GET /user.
func (c *Client) GetAuthenticatedUser(ctx context.Context, accessToken string) (*User, error) {
	if strings.TrimSpace(accessToken) == "" {
		return nil, errors.New("github access token is required")
	}
	body, err := c.doAPIRequest(ctx, http.MethodGet, c.apiBaseURL+"/user", accessToken, nil)
	if err != nil {
		return nil, err
	}
	var user User
	if err := json.Unmarshal(body, &user); err != nil {
		return nil, fmt.Errorf("decode github user response: %w", err)
	}
	user.Login = strings.TrimSpace(user.Login)
	if user.Login == "" {
		return nil, errors.New("github user response missing login")
	}
	return &user, nil
}

// ListUserInstallations lists GitHub App installations accessible to the authenticated user.
func (c *Client) ListUserInstallations(ctx context.Context, accessToken string) ([]Installation, error) {
	if strings.TrimSpace(accessToken) == "" {
		return nil, errors.New("github access token is required")
	}

	installations := []Installation{}
	for page := 1; ; page++ {
		if page > maxPaginationPages {
			return nil, errors.New("github user installations pagination exceeded safety limit")
		}
		endpoint := fmt.Sprintf("%s/user/installations?per_page=%d&page=%d", c.apiBaseURL, defaultPaginationSize, page)
		body, headers, err := c.doAPIRequestWithHeaders(ctx, http.MethodGet, endpoint, accessToken, nil)
		if err != nil {
			return nil, err
		}
		var envelope struct {
			TotalCount    int            `json:"total_count"`
			Installations []Installation `json:"installations"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, fmt.Errorf("decode github user installations: %w", err)
		}
		installations = append(installations, envelope.Installations...)
		if !hasNextGitHubPage(headers.Get("Link"), len(envelope.Installations), len(installations), envelope.TotalCount) {
			break
		}
	}
	return installations, nil
}

// ListUserInstallationRepositories lists repositories accessible to the authenticated user
// for the given GitHub App installation.
func (c *Client) ListUserInstallationRepositories(
	ctx context.Context,
	accessToken string,
	installationID int64,
) ([]Repository, error) {
	if strings.TrimSpace(accessToken) == "" {
		return nil, errors.New("github access token is required")
	}
	if installationID <= 0 {
		return nil, errors.New("github installation_id must be positive")
	}

	repositories := []Repository{}
	for page := 1; ; page++ {
		if page > maxPaginationPages {
			return nil, errors.New("github installation repositories pagination exceeded safety limit")
		}
		endpoint := fmt.Sprintf(
			"%s/user/installations/%d/repositories?per_page=%d&page=%d",
			c.apiBaseURL, installationID, defaultPaginationSize, page,
		)
		pageRepos, totalCount, linkHeader, err := c.fetchWrappedRepositoriesPage(ctx, endpoint, accessToken, installationID)
		if err != nil {
			return nil, err
		}
		repositories = append(repositories, pageRepos...)
		if !hasNextGitHubPage(linkHeader, len(pageRepos), len(repositories), totalCount) {
			break
		}
	}
	return repositories, nil
}

// ListInstallationRepositories lists repositories granted to an installation using an installation access token.
func (c *Client) ListInstallationRepositories(
	ctx context.Context,
	installationToken string,
	installationID int64,
) ([]Repository, error) {
	if strings.TrimSpace(installationToken) == "" {
		return nil, errors.New("github installation token is required")
	}

	repositories := []Repository{}
	for page := 1; ; page++ {
		if page > maxPaginationPages {
			return nil, errors.New("github installation repositories pagination exceeded safety limit")
		}
		endpoint := fmt.Sprintf(
			"%s/installation/repositories?per_page=%d&page=%d",
			c.apiBaseURL, defaultPaginationSize, page,
		)
		pageRepos, totalCount, linkHeader, err := c.fetchWrappedRepositoriesPage(ctx, endpoint, installationToken, installationID)
		if err != nil {
			return nil, err
		}
		repositories = append(repositories, pageRepos...)
		if !hasNextGitHubPage(linkHeader, len(pageRepos), len(repositories), totalCount) {
			break
		}
	}
	return repositories, nil
}

// ListPATRepositories lists repositories accessible to a Personal Access Token via GET /user/repos.
func (c *Client) ListPATRepositories(ctx context.Context, personalAccessToken string) ([]Repository, error) {
	if strings.TrimSpace(personalAccessToken) == "" {
		return nil, errors.New("github personal access token is required")
	}

	repositories := []Repository{}
	for page := 1; ; page++ {
		if page > maxPaginationPages {
			return nil, errors.New("github pat repositories pagination exceeded safety limit")
		}
		endpoint := fmt.Sprintf(
			"%s/user/repos?per_page=%d&sort=updated&page=%d",
			c.apiBaseURL, defaultPaginationSize, page,
		)
		body, headers, err := c.doAPIRequestWithHeaders(ctx, http.MethodGet, endpoint, personalAccessToken, nil)
		if err != nil {
			return nil, err
		}
		var rawRepos []githubRepositoryPayload
		if err := json.Unmarshal(body, &rawRepos); err != nil {
			return nil, fmt.Errorf("decode github pat repositories: %w", err)
		}
		for _, item := range rawRepos {
			repositories = append(repositories, item.toRepository(0))
		}
		if !hasNextGitHubPage(headers.Get("Link"), len(rawRepos), len(repositories), 0) {
			break
		}
	}
	return repositories, nil
}

// CreateIssue creates a GitHub issue via POST /repos/{owner}/{repo}/issues.
func (c *Client) CreateIssue(
	ctx context.Context,
	accessToken string,
	repoFullName string,
	req CreateIssueRequest,
) (*CreatedIssue, error) {
	if strings.TrimSpace(accessToken) == "" {
		return nil, errors.New("github access token is required")
	}
	owner, name, _, err := ValidateRepoFullName(repoFullName)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, errors.New("github issue title is required")
	}
	if strings.ContainsAny(title, "\r\n\x00") {
		return nil, errors.New("github issue title must not contain newlines or null characters")
	}
	if utf8.RuneCountInString(title) > maxGitHubIssueTitle {
		return nil, fmt.Errorf("github issue title exceeds %d characters", maxGitHubIssueTitle)
	}

	payload := CreateIssueRequest{
		Title: title,
		Body:  req.Body,
	}
	if len(req.Labels) > 0 {
		payload.Labels = req.Labels
	}
	if len(req.Assignees) > 0 {
		payload.Assignees = req.Assignees
	}

	encodedBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode github create issue request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/repos/%s/%s/issues", c.apiBaseURL, url.PathEscape(owner), url.PathEscape(name))
	responseBody, err := c.doAPIRequest(ctx, http.MethodPost, endpoint, accessToken, bytes.NewReader(encodedBody))
	if err != nil {
		return nil, err
	}

	var decoded struct {
		Number    int64     `json:"number"`
		HTMLURL   string    `json:"html_url"`
		Title     string    `json:"title"`
		State     string    `json:"state"`
		CreatedAt time.Time `json:"created_at"`
		User      *struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if err := json.Unmarshal(responseBody, &decoded); err != nil {
		return nil, fmt.Errorf("decode github create issue response: %w", err)
	}
	if decoded.Number <= 0 {
		return nil, errors.New("github create issue response missing valid issue number")
	}
	htmlURL := strings.TrimSpace(decoded.HTMLURL)
	if !isValidHTTPURL(htmlURL) {
		return nil, errors.New("github create issue response missing valid html_url")
	}

	createdTitle := strings.TrimSpace(decoded.Title)
	if createdTitle == "" {
		createdTitle = title
	}
	createdAt := decoded.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = c.currentTime()
	}
	userLogin := ""
	if decoded.User != nil {
		userLogin = strings.TrimSpace(decoded.User.Login)
	}

	return &CreatedIssue{
		Number:    decoded.Number,
		HTMLURL:   htmlURL,
		Title:     createdTitle,
		State:     strings.TrimSpace(decoded.State),
		UserLogin: userLogin,
		CreatedAt: createdAt,
	}, nil
}

type githubRepositoryPayload struct {
	FullName      string `json:"full_name"`
	Name          string `json:"name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	HTMLURL       string `json:"html_url"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (p githubRepositoryPayload) toRepository(installationID int64) Repository {
	owner := strings.TrimSpace(p.Owner.Login)
	name := strings.TrimSpace(p.Name)
	fullName := strings.TrimSpace(p.FullName)
	if fullName == "" && owner != "" && name != "" {
		fullName = owner + "/" + name
	}
	if owner == "" || name == "" {
		if splitOwner, splitName, found := strings.Cut(fullName, "/"); found {
			if owner == "" {
				owner = splitOwner
			}
			if name == "" {
				name = splitName
			}
		}
	}
	return Repository{
		FullName:       fullName,
		Owner:          owner,
		Name:           name,
		Private:        p.Private,
		DefaultBranch:  strings.TrimSpace(p.DefaultBranch),
		HTMLURL:        strings.TrimSpace(p.HTMLURL),
		InstallationID: installationID,
	}
}

func (c *Client) fetchWrappedRepositoriesPage(
	ctx context.Context,
	endpoint string,
	bearerToken string,
	installationID int64,
) ([]Repository, int, string, error) {
	body, headers, err := c.doAPIRequestWithHeaders(ctx, http.MethodGet, endpoint, bearerToken, nil)
	if err != nil {
		return nil, 0, "", err
	}
	var envelope struct {
		TotalCount   int                       `json:"total_count"`
		Repositories []githubRepositoryPayload `json:"repositories"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, 0, "", fmt.Errorf("decode github repositories: %w", err)
	}
	result := make([]Repository, 0, len(envelope.Repositories))
	for _, item := range envelope.Repositories {
		result = append(result, item.toRepository(installationID))
	}
	return result, envelope.TotalCount, headers.Get("Link"), nil
}

func hasNextGitHubPage(linkHeader string, pageCount, totalLoaded, totalCount int) bool {
	if pageCount <= 0 || pageCount < defaultPaginationSize {
		return false
	}
	if totalCount > 0 && totalLoaded >= totalCount {
		return false
	}
	if strings.TrimSpace(linkHeader) != "" {
		return linkHeaderHasNext(linkHeader)
	}
	return true
}

func linkHeaderHasNext(linkHeader string) bool {
	for part := range strings.SplitSeq(linkHeader, ",") {
		for segment := range strings.SplitSeq(part, ";") {
			if strings.EqualFold(strings.TrimSpace(segment), `rel="next"`) {
				return true
			}
		}
	}
	return false
}

func (c *Client) doAPIRequest(
	ctx context.Context,
	method string,
	endpoint string,
	bearerToken string,
	body io.Reader,
) ([]byte, error) {
	rawBody, _, err := c.doAPIRequestWithHeaders(ctx, method, endpoint, bearerToken, body)
	return rawBody, err
}

func (c *Client) doAPIRequestWithHeaders(
	ctx context.Context,
	method string,
	endpoint string,
	bearerToken string,
	body io.Reader,
) ([]byte, http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, nil, fmt.Errorf("create github request %s: %w", method, err)
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	request.Header.Set("User-Agent", githubUserAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if trimmedToken := strings.TrimSpace(bearerToken); trimmedToken != "" {
		request.Header.Set("Authorization", "Bearer "+trimmedToken)
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, nil, fmt.Errorf("github api request failed: %w", sanitizeTransportError(err))
	}
	defer func() { _ = response.Body.Close() }()

	rawBody, err := io.ReadAll(io.LimitReader(response.Body, maxGitHubBodyBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read github api response: %w", err)
	}
	if len(rawBody) > maxGitHubBodyBytes {
		return nil, nil, errors.New("github api response exceeded maximum size")
	}
	if response.StatusCode >= http.StatusBadRequest {
		return nil, nil, parseGitHubAPIErrorResponse(response.StatusCode, response.Header, rawBody, c.currentTime())
	}
	return rawBody, response.Header.Clone(), nil
}

func (c *Client) currentTime() time.Time {
	if c != nil && c.nowFunc != nil {
		return c.nowFunc().UTC()
	}
	return time.Now().UTC()
}

func parseGitHubAPIErrorResponse(statusCode int, headers http.Header, rawBody []byte, now time.Time) *APIError {
	if len(rawBody) > maxGitHubErrorBytes {
		rawBody = rawBody[:maxGitHubErrorBytes]
	}
	apiErr := &APIError{StatusCode: statusCode}
	var payload struct {
		Message          string `json:"message"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		Errors           []struct {
			Resource string `json:"resource"`
			Field    string `json:"field"`
			Code     string `json:"code"`
			Message  string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rawBody, &payload); err == nil {
		apiErr.OAuthError = sanitizeGitHubErrorText(payload.Error)
		if desc := sanitizeGitHubErrorText(payload.ErrorDescription); desc != "" {
			apiErr.Message = desc
		} else {
			apiErr.Message = sanitizeGitHubErrorText(payload.Message)
		}
		if len(payload.Errors) > 0 {
			details := make([]string, 0, min(len(payload.Errors), 4))
			for _, item := range payload.Errors {
				if len(details) >= 4 {
					break
				}
				field := sanitizeGitHubErrorText(item.Field)
				code := sanitizeGitHubErrorText(item.Code)
				itemMessage := sanitizeGitHubErrorText(item.Message)
				switch {
				case field != "" && itemMessage != "":
					details = append(details, field+": "+itemMessage)
				case field != "" && code != "":
					details = append(details, field+" ("+code+")")
				case itemMessage != "":
					details = append(details, itemMessage)
				case code != "":
					details = append(details, code)
				}
			}
			if len(details) > 0 {
				combined := strings.Join(details, "; ")
				if apiErr.Message != "" {
					apiErr.Message = sanitizeGitHubErrorText(apiErr.Message + ": " + combined)
				} else {
					apiErr.Message = sanitizeGitHubErrorText(combined)
				}
			}
		}
	}
	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(statusCode)
	}

	apiErr.RetryAfter = parseGitHubRetryAfter(headers, now)
	switch statusCode {
	case http.StatusTooManyRequests:
		apiErr.RateLimited = true
	case http.StatusForbidden:
		remaining := strings.TrimSpace(headers.Get("X-RateLimit-Remaining"))
		lowerMsg := strings.ToLower(apiErr.Message)
		if remaining == "0" || apiErr.RetryAfter > 0 || strings.Contains(lowerMsg, "rate limit") {
			apiErr.RateLimited = true
		}
	}
	return apiErr
}

func parseGitHubRetryAfter(headers http.Header, now time.Time) int {
	if headers == nil {
		return 0
	}
	if raw := strings.TrimSpace(headers.Get("Retry-After")); raw != "" {
		if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
			return seconds
		}
		if retryTime, err := http.ParseTime(raw); err == nil {
			if delta := int(retryTime.Sub(now).Seconds()); delta > 0 {
				return delta
			}
		}
	}
	if strings.TrimSpace(headers.Get("X-RateLimit-Remaining")) == "0" {
		if rawReset := strings.TrimSpace(headers.Get("X-RateLimit-Reset")); rawReset != "" {
			if resetEpoch, err := strconv.ParseInt(rawReset, 10, 64); err == nil {
				if delta := int(time.Unix(resetEpoch, 0).UTC().Sub(now).Seconds()); delta > 0 {
					return delta
				}
			}
		}
	}
	return 0
}

func sanitizeGitHubErrorText(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var builder strings.Builder
	builder.Grow(min(len(trimmed), maxGitHubMessageChars))
	lastSpace := false
	for _, r := range trimmed {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if !lastSpace {
				builder.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		builder.WriteRune(r)
		lastSpace = false
	}
	cleaned := strings.TrimSpace(builder.String())
	if cleaned == "" {
		return ""
	}
	// Strip URL tokens so upstream API or documentation URLs are never surfaced in error messages.
	words := strings.Fields(cleaned)
	filtered := make([]string, 0, len(words))
	for _, word := range words {
		lower := strings.ToLower(strings.Trim(word, "()[]<>.,;:\"'"))
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			continue
		}
		filtered = append(filtered, word)
	}
	cleaned = strings.TrimSpace(strings.Join(filtered, " "))
	if utf8.RuneCountInString(cleaned) > maxGitHubMessageChars {
		runes := []rune(cleaned)
		cleaned = strings.TrimSpace(string(runes[:maxGitHubMessageChars]))
	}
	return cleaned
}

func isValidHTTPURL(raw string) bool {
	if raw == "" || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return (scheme == "https" || scheme == "http") && parsed.Host != ""
}

func sanitizeTransportError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		if urlErr.Op != "" {
			return fmt.Errorf("%s failed: %w", urlErr.Op, urlErr.Err)
		}
		return urlErr.Err
	}
	return err
}

// FormatInt64 formats an int64 in base 10.
func FormatInt64(value int64) string {
	return strconv.FormatInt(value, 10)
}
