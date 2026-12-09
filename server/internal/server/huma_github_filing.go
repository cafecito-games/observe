// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/diagnostics"
	"github.com/cafecito-games/observe/server/internal/githubapp"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const issueGitHubLinkPersistTimeout = 5 * time.Second

type createIssueGitHubIssueInput struct {
	GroupID string                               `path:"group_id" minLength:"1" doc:"Fingerprinted issue group identifier."`
	Body    *model.CreateIssueGitHubIssueRequest `required:"false"`
}

type createIssueGitHubIssueOutput struct {
	Body model.CreateIssueGitHubIssueResponse
}

func (s *Server) registerIssueGitHubFilingHumaOperations(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID:        "createIssueGitHubIssue",
		Method:             http.MethodPost,
		Path:               "/v1/issues/{group_id}/github-issue",
		Summary:            "File a GitHub issue for an Observe issue",
		Description:        "Assembles a scrubbed diagnostic Markdown report for the issue group, files a GitHub issue via the connected GitHub App (or headless PAT fallback), and persists the Observe-to-GitHub link in meta.db.",
		Tags:               []string{"Issues"},
		DefaultStatus:      http.StatusCreated,
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Middlewares: huma.Middlewares{
			s.humaGitHubAuth(api, model.DeviceGrantIssueStatus),
			s.humaOptionalStrictJSONBody(api, func() any { return &model.CreateIssueGitHubIssueRequest{} }),
		},
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound,
			http.StatusConflict,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
			http.StatusUnprocessableEntity,
			http.StatusTooManyRequests,
			http.StatusBadGateway,
		},
	}, s.humaCreateIssueGitHubIssue)
}

func (s *Server) humaCreateIssueGitHubIssue(
	ctx context.Context,
	input *createIssueGitHubIssueInput,
) (*createIssueGitHubIssueOutput, error) {
	if s == nil || s.store == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	groupID := strings.TrimSpace(input.GroupID)
	if groupID == "" {
		return nil, huma.Error400BadRequest("group_id is required")
	}

	var req model.CreateIssueGitHubIssueRequest
	if input != nil && input.Body != nil {
		req = *input.Body
	}

	repoOverride := ""
	if strings.TrimSpace(req.Repo) != "" {
		_, _, canonical, err := githubapp.ValidateRepoFullName(req.Repo)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		repoOverride = canonical
	}

	titleOverride := strings.TrimSpace(req.Title)
	if titleOverride != "" {
		if strings.ContainsAny(titleOverride, "\r\n\x00") {
			return nil, huma.Error400BadRequest("title must not contain newlines or control characters")
		}
		if utf8.RuneCountInString(titleOverride) > diagnostics.MaxGitHubTitleLength {
			return nil, huma.Error400BadRequest(fmt.Sprintf("title exceeds maximum length of %d characters", diagnostics.MaxGitHubTitleLength))
		}
	}

	if utf8.RuneCountInString(req.AdditionalNotes) > diagnostics.MaxQueryNoteChars {
		return nil, huma.Error400BadRequest(fmt.Sprintf("additional_notes exceeds maximum length of %d characters", diagnostics.MaxQueryNoteChars))
	}

	var (
		explicitLabels    []string
		hasExplicitLabels bool
	)
	if req.Labels != nil {
		normalizedLabels, err := normalizeGitHubLabelsField(req.Labels, "labels")
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		explicitLabels = normalizedLabels
		hasExplicitLabels = true
	}

	var (
		explicitAssignees    []string
		hasExplicitAssignees bool
	)
	if req.Assignees != nil {
		normalizedAssignees, err := normalizeGitHubAssigneesField(req.Assignees, "assignees")
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		explicitAssignees = normalizedAssignees
		hasExplicitAssignees = true
	}

	unlock := s.lockIssueFiling(groupID)
	defer unlock()

	detail, err := s.store.GetIssue(ctx, groupID, 1)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		if s.logger != nil {
			s.logger.Error("load issue for github filing failed", "group_id", groupID, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to load issue")
	}

	if len(detail.Issue.GitHubIssues) > 0 && !req.AllowDuplicate {
		return nil, issueGitHubDuplicateConflict(groupID, detail.Issue.GitHubIssues[0])
	}

	projectLink, hasProjectLink, err := s.GetProjectGitHubLink(ctx, detail.Issue.ProjectID)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("load project github link for filing failed", "project_id", detail.Issue.ProjectID, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to load project github link")
	}

	targetRepo := ""
	repoMatchesProjectLink := false
	switch {
	case repoOverride != "":
		if hasProjectLink && strings.EqualFold(repoOverride, projectLink.Repo) {
			targetRepo = projectLink.Repo
			repoMatchesProjectLink = true
		} else {
			targetRepo = repoOverride
		}
	case hasProjectLink && strings.TrimSpace(projectLink.Repo) != "":
		targetRepo = projectLink.Repo
		repoMatchesProjectLink = true
	default:
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("project %q has no linked github repository; link a repository via PUT /v1/projects/{project}/github or specify repo", detail.Issue.ProjectID),
		)
	}

	labels := explicitLabels
	if !hasExplicitLabels && hasProjectLink {
		labels = projectLink.DefaultLabels
	}
	assignees := explicitAssignees
	if !hasExplicitAssignees && hasProjectLink {
		assignees = projectLink.DefaultAssignees
	}

	actorKey := githubActorFromContext(ctx)
	filingAuth, err := s.ResolveGitHubFilingAuth(ctx, actorKey, detail.Issue.ProjectID)
	if err != nil {
		return nil, s.mapGitHubFilingAuthError(err)
	}

	if repoOverride != "" && !repoMatchesProjectLink {
		verifiedRepo, accessErr := s.verifyFilingRepoAccess(ctx, actorKey, filingAuth, targetRepo)
		if accessErr != nil {
			var apiErr *githubapp.APIError
			if errors.As(accessErr, &apiErr) && apiErr.RateLimited {
				return nil, githubRateLimitError(apiErr)
			}
			switch {
			case errors.Is(accessErr, ErrGitHubRepoNotAccessible):
				return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("repository %q is not accessible to the active github integration", targetRepo))
			case errors.Is(accessErr, ErrGitHubTokenExpired):
				return nil, huma.Error409Conflict("github connection expired; reconnect your github account")
			case errors.Is(accessErr, ErrGitHubNotConnected):
				return nil, huma.Error409Conflict("github is not connected; connect a github account first")
			default:
				if s.logger != nil {
					s.logger.Error("verify github repository access for filing failed", "group_id", groupID, "repo", targetRepo, "error", accessErr)
				}
				return nil, huma.Error502BadGateway("failed to verify github repository access")
			}
		}
		targetRepo = verifiedRepo
	}

	bundle, err := diagnostics.Build(ctx, s.store, groupID, diagnostics.Options{
		AdditionalNotes: req.AdditionalNotes,
	})
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		if s.logger != nil {
			s.logger.Error("build diagnostic bundle for github filing failed", "group_id", groupID, "error", err)
		}
		return nil, huma.Error500InternalServerError("failed to assemble diagnostic bundle")
	}

	issueTitle := titleOverride
	if issueTitle == "" {
		issueTitle = strings.TrimSpace(bundle.SuggestedTitle)
	}
	if issueTitle == "" {
		issueTitle = "Observe issue " + groupID
	}

	createdIssue, err := s.activeGitHubClient().CreateIssue(ctx, filingAuth.Token, targetRepo, githubapp.CreateIssueRequest{
		Title:     issueTitle,
		Body:      bundle.Markdown,
		Labels:    labels,
		Assignees: assignees,
	})
	if err != nil {
		return nil, s.mapGitHubCreateIssueError(groupID, targetRepo, filingAuth.AuthKind, err)
	}

	createdByLogin := strings.TrimSpace(createdIssue.UserLogin)
	if createdByLogin == "" {
		createdByLogin = strings.TrimSpace(filingAuth.UserLogin)
	}
	createdTitle := strings.TrimSpace(createdIssue.Title)
	if createdTitle == "" {
		createdTitle = issueTitle
	}

	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), issueGitHubLinkPersistTimeout)
	defer cancelPersist()

	savedLink, err := s.store.CreateIssueGitHubLink(persistCtx, model.IssueGitHubLink{
		GroupID:        groupID,
		Repo:           targetRepo,
		IssueNumber:    createdIssue.Number,
		HTMLURL:        createdIssue.HTMLURL,
		Title:          createdTitle,
		CreatedByLogin: createdByLogin,
		CreatedAt:      createdIssue.CreatedAt,
	}, req.AllowDuplicate)
	if err != nil {
		var existsErr *storage.IssueGitHubLinkExistsError
		if errors.As(err, &existsErr) {
			return nil, issueGitHubDuplicateConflict(groupID, existsErr.Existing)
		}
		if s.logger != nil {
			s.logger.Error(
				"persist issue github link failed after github issue creation",
				"group_id", groupID,
				"repo", targetRepo,
				"issue_number", createdIssue.Number,
				"html_url", createdIssue.HTMLURL,
				"error", err,
			)
		}
		return nil, huma.Error500InternalServerError("github issue was created but failed to persist link")
	}

	return &createIssueGitHubIssueOutput{
		Body: model.CreateIssueGitHubIssueResponse{
			IssueGitHubLink:   savedLink,
			AuthKind:          filingAuth.AuthKind,
			Truncated:         bundle.Truncated,
			MarkdownLength:    bundle.MarkdownLength,
			RedactionsApplied: bundle.Bundle.RedactionsApplied,
		},
	}, nil
}

func issueGitHubDuplicateConflict(groupID string, existing model.IssueGitHubLink) error {
	return huma.Error409Conflict(fmt.Sprintf(
		"github issue already linked for %s: %s#%d (%s); set allow_duplicate=true to file another issue",
		groupID,
		existing.Repo,
		existing.IssueNumber,
		existing.HTMLURL,
	))
}

func githubRateLimitError(apiErr *githubapp.APIError) error {
	statusErr := huma.Error429TooManyRequests("github api rate limit exceeded; retry later")
	if apiErr != nil && apiErr.RetryAfter > 0 {
		return huma.ErrorWithHeaders(statusErr, http.Header{
			"Retry-After": []string{strconv.Itoa(apiErr.RetryAfter)},
		})
	}
	return statusErr
}

func (s *Server) mapGitHubFilingAuthError(err error) error {
	var apiErr *githubapp.APIError
	if errors.As(err, &apiErr) && apiErr.RateLimited {
		return githubRateLimitError(apiErr)
	}
	switch {
	case errors.Is(err, ErrGitHubNotConnected):
		return huma.Error409Conflict("github is not connected; connect a github account or configure a github token first")
	case errors.Is(err, ErrGitHubTokenExpired):
		return huma.Error409Conflict("github connection expired; reconnect your github account")
	default:
		if s.logger != nil {
			s.logger.Error("resolve github filing credentials failed", "error", err)
		}
		return huma.Error502BadGateway("failed to resolve github filing credentials")
	}
}

func (s *Server) mapGitHubCreateIssueError(groupID, repo, authKind string, err error) error {
	var apiErr *githubapp.APIError
	if errors.As(err, &apiErr) {
		if apiErr.RateLimited {
			return githubRateLimitError(apiErr)
		}
		switch apiErr.StatusCode {
		case http.StatusUnauthorized:
			if authKind == model.GitHubFilingAuthUserOAuth {
				return huma.Error409Conflict("github credentials expired or revoked; reconnect your github account")
			}
			return huma.Error502BadGateway("github rejected filing credentials")
		case http.StatusForbidden:
			return huma.Error403Forbidden("github denied permission to create an issue in the target repository")
		case http.StatusNotFound:
			return huma.Error422UnprocessableEntity("target github repository was not found or is not accessible")
		case http.StatusGone:
			return huma.Error422UnprocessableEntity("issues are disabled on the target github repository")
		case http.StatusUnprocessableEntity:
			if apiErr.Message != "" {
				return huma.Error422UnprocessableEntity("github rejected issue payload: " + apiErr.Message)
			}
			return huma.Error422UnprocessableEntity("github rejected issue payload")
		}
	}

	if s.logger != nil {
		s.logger.Error("create github issue failed", "group_id", groupID, "repo", repo, "auth_kind", authKind, "error", err)
	}
	return huma.Error502BadGateway("failed to create github issue")
}
