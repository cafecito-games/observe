// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func openTestGitHubStore(t *testing.T, clock func() time.Time) (*Store, string) {
	t.Helper()
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:       dataDir,
		RetentionDays: 7,
		FlushInterval: time.Hour,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"k1"}},
		{ID: "2", Slug: "game-client", PublicKeys: []string{"k2"}},
	})
	require.NoError(t, err)
	store.nowFunc = clock
	t.Cleanup(func() { _ = store.Close() })
	return store, dataDir
}

func TestStore_GitHubAppConfigEncryptedAtRest(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store, dataDir := openTestGitHubStore(t, func() time.Time { return now })
	ctx := context.Background()

	_, found, err := store.GetGitHubAppConfig(ctx)
	require.NoError(t, err)
	assert.False(t, found)

	secret := "super-secret-client-value"
	pemBody := "-----BEGIN RSA PRIVATE KEY-----\nSECRETKEYDATA\n-----END RSA PRIVATE KEY-----"
	require.NoError(t, store.SaveGitHubAppConfig(ctx, model.GitHubAppConfig{
		AppID:         123456,
		Slug:          "observe-app",
		Name:          "Observe App",
		ClientID:      "Iv1.client",
		ClientSecret:  secret,
		PrivateKeyPEM: pemBody,
		HTMLURL:       "https://github.com/apps/observe-app",
	}))

	loaded, found, err := store.GetGitHubAppConfig(ctx)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(123456), loaded.AppID)
	assert.Equal(t, "observe-app", loaded.Slug)
	assert.Equal(t, "Observe App", loaded.Name)
	assert.Equal(t, "Iv1.client", loaded.ClientID)
	assert.Equal(t, secret, loaded.ClientSecret)
	assert.Equal(t, pemBody, loaded.PrivateKeyPEM)

	// Verify secrets are encrypted in raw SQLite rows and key/meta.db have 0600 permissions.
	var rawSecret, rawPEM string
	require.NoError(t, store.metaReadDB.QueryRow(`SELECT client_secret, private_key_pem FROM github_app_config WHERE singleton_id = 1`).Scan(&rawSecret, &rawPEM))
	assert.NotEqual(t, secret, rawSecret)
	assert.NotContains(t, rawSecret, secret)
	assert.NotEqual(t, pemBody, rawPEM)
	assert.NotContains(t, rawPEM, "SECRETKEYDATA")

	keyInfo, err := os.Stat(filepath.Join(dataDir, githubSecretKeyFile))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), keyInfo.Mode().Perm())

	metaInfo, err := os.Stat(filepath.Join(dataDir, "meta.db"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), metaInfo.Mode().Perm())

	// Reopen store to confirm persistence across restarts.
	require.NoError(t, store.Close())
	reopened, err := Open(config.StorageConfig{
		DataDir:       dataDir,
		RetentionDays: 7,
		FlushInterval: time.Hour,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"k1"}},
	})
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()

	reloaded, found, err := reopened.GetGitHubAppConfig(ctx)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, secret, reloaded.ClientSecret)
	assert.Equal(t, pemBody, reloaded.PrivateKeyPEM)

	// Replacing the GitHub App with a different app_id atomically invalidates old connections,
	// pending OAuth states, and app-specific project installation IDs while keeping project repo links.
	require.NoError(t, reopened.SaveGitHubConnection(ctx, model.GitHubConnection{
		ActorKey:       model.GitHubActorServer,
		AppID:          123456,
		ClientID:       "Iv1.client",
		UserID:         42,
		UserLogin:      "octocat",
		InstallationID: 888,
		AccountLogin:   "cafecito-games",
		AccessToken:    "ghu_old_app_token",
	}))
	oauthState, err := reopened.CreateGitHubOAuthState(ctx, model.GitHubOAuthStateCreate{
		Kind:     model.GitHubStateKindOAuth,
		ActorKey: model.GitHubActorServer,
		AppID:    123456,
		ClientID: "Iv1.client",
		TTL:      10 * time.Minute,
	})
	require.NoError(t, err)
	_, err = reopened.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
		ProjectID:      "1",
		Repo:           "cafecito-games/observe",
		AppID:          123456,
		InstallationID: 888,
		DefaultLabels:  []string{"bug"},
	})
	require.NoError(t, err)

	require.NoError(t, reopened.SaveGitHubAppConfig(ctx, model.GitHubAppConfig{
		AppID:         999999,
		Slug:          "observe-app-v2",
		Name:          "Observe App v2",
		ClientID:      "Iv1.client-v2",
		ClientSecret:  "new-secret",
		PrivateKeyPEM: pemBody,
	}))

	_, connStillPresent, err := reopened.GetGitHubConnection(ctx, model.GitHubActorServer)
	require.NoError(t, err)
	assert.False(t, connStillPresent, "stale connections from previous app must be invalidated")

	_, err = reopened.LookupGitHubOAuthState(ctx, oauthState.State, model.GitHubStateKindOAuth)
	require.ErrorIs(t, err, ErrGitHubStateNotFound, "pending oauth states from previous app must be invalidated")

	linkAfterReplace, linked, err := reopened.GetProjectGitHubLink(ctx, "1")
	require.NoError(t, err)
	require.True(t, linked)
	assert.Equal(t, "cafecito-games/observe", linkAfterReplace.Repo)
	assert.Equal(t, int64(0), linkAfterReplace.InstallationID, "stale app-specific installation_id must be cleared")
	assert.Equal(t, []string{"bug"}, linkAfterReplace.DefaultLabels)
}

func TestStore_GitHubOAuthStateAtomicSingleUseAndExpiry(t *testing.T) {
	currentTime := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store, _ := openTestGitHubStore(t, func() time.Time { return currentTime })
	ctx := context.Background()

	issued, err := store.CreateGitHubOAuthState(ctx, model.GitHubOAuthStateCreate{
		Kind:         model.GitHubStateKindOAuth,
		ActorKey:     "dev_abc",
		ReturnURI:    "observe://github/callback",
		CodeVerifier: "pkce-secret-verifier",
		Mode:         model.GitHubConnectModeAuthorize,
		TTL:          15 * time.Minute,
	})
	require.NoError(t, err)
	assert.NotEmpty(t, issued.State)

	// Wrong kind must fail.
	_, err = store.LookupGitHubOAuthState(ctx, issued.State, model.GitHubStateKindManifest)
	require.ErrorIs(t, err, ErrGitHubStateNotFound)

	// Lookup succeeds without consuming.
	lookedUp, err := store.LookupGitHubOAuthState(ctx, issued.State, model.GitHubStateKindOAuth)
	require.NoError(t, err)
	assert.Equal(t, "dev_abc", lookedUp.ActorKey)
	assert.Equal(t, "pkce-secret-verifier", lookedUp.CodeVerifier)

	// Concurrent consumption: exactly one goroutine must succeed.
	const callers = 8
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		successes int
		consumed  int
	)
	for range callers {
		wg.Go(func() {
			rec, consumeErr := store.ConsumeGitHubOAuthState(ctx, issued.State, model.GitHubStateKindOAuth)
			mu.Lock()
			defer mu.Unlock()
			if consumeErr == nil {
				successes++
				assert.Equal(t, "pkce-secret-verifier", rec.CodeVerifier)
			} else if assert.ErrorIs(t, consumeErr, ErrGitHubStateConsumed) {
				consumed++
			}
		})
	}
	wg.Wait()
	assert.Equal(t, 1, successes)
	assert.Equal(t, callers-1, consumed)

	// Expired state cannot be consumed.
	expiring, err := store.CreateGitHubOAuthState(ctx, model.GitHubOAuthStateCreate{
		Kind:     model.GitHubStateKindManifest,
		ActorKey: model.GitHubActorAdmin,
		TTL:      5 * time.Minute,
	})
	require.NoError(t, err)
	currentTime = currentTime.Add(6 * time.Minute)
	_, err = store.ConsumeGitHubOAuthState(ctx, expiring.State, model.GitHubStateKindManifest)
	require.ErrorIs(t, err, ErrGitHubStateExpired)

	// Prune removes consumed and expired states.
	pruned, err := store.PruneExpiredGitHubOAuthStates(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(2), pruned)
}

func TestStore_GitHubConnectionsAndProjectLinks(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store, _ := openTestGitHubStore(t, func() time.Time { return now })
	ctx := context.Background()

	accessExp := now.Add(8 * time.Hour)
	refreshExp := now.Add(30 * 24 * time.Hour)
	require.NoError(t, store.SaveGitHubConnection(ctx, model.GitHubConnection{
		ActorKey:              model.GitHubActorServer,
		UserID:                42,
		UserLogin:             "octocat",
		InstallationID:        9001,
		AccountLogin:          "cafecito-games",
		AccountType:           "Organization",
		AccessToken:           "ghu_secret_access",
		AccessTokenExpiresAt:  &accessExp,
		RefreshToken:          "ghr_secret_refresh",
		RefreshTokenExpiresAt: &refreshExp,
	}))

	conn, found, err := store.GetGitHubConnection(ctx, model.GitHubActorServer)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "octocat", conn.UserLogin)
	assert.Equal(t, int64(9001), conn.InstallationID)
	assert.Equal(t, "ghu_secret_access", conn.AccessToken)
	assert.Equal(t, "ghr_secret_refresh", conn.RefreshToken)
	require.NotNil(t, conn.AccessTokenExpiresAt)
	assert.Equal(t, accessExp, *conn.AccessTokenExpiresAt)

	deleted, err := store.DeleteGitHubConnection(ctx, model.GitHubActorServer)
	require.NoError(t, err)
	assert.True(t, deleted)

	_, found, err = store.GetGitHubConnection(ctx, model.GitHubActorServer)
	require.NoError(t, err)
	assert.False(t, found)

	// Project links and ListProjects enrichment.
	savedLink, err := store.PutProjectGitHubLink(ctx, model.ProjectGitHubLink{
		ProjectID:        "game-server", // slug resolves to canonical ID "1"
		Repo:             "cafecito-games/observe",
		InstallationID:   9001,
		DefaultLabels:    []string{"bug", "observe"},
		DefaultAssignees: []string{"octocat"},
	})
	require.NoError(t, err)
	assert.Equal(t, "1", savedLink.ProjectID)
	assert.Equal(t, "cafecito-games/observe", savedLink.Repo)

	gotLink, found, err := store.GetProjectGitHubLink(ctx, "1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, []string{"bug", "observe"}, gotLink.DefaultLabels)
	assert.Equal(t, []string{"octocat"}, gotLink.DefaultAssignees)

	projects, err := store.ListProjects(ctx)
	require.NoError(t, err)
	require.Len(t, projects, 2)
	assert.Equal(t, "cafecito-games/observe", projects[0].GitHubRepo)
	assert.True(t, projects[0].GitHubConfigured)
	assert.Empty(t, projects[1].GitHubRepo)
	assert.False(t, projects[1].GitHubConfigured)

	unlinked, err := store.DeleteProjectGitHubLink(ctx, "game-server")
	require.NoError(t, err)
	assert.True(t, unlinked)

	projectsAfter, err := store.ListProjects(ctx)
	require.NoError(t, err)
	assert.Empty(t, projectsAfter[0].GitHubRepo)
	assert.False(t, projectsAfter[0].GitHubConfigured)
}

func TestStore_IssueGitHubLinks(t *testing.T) {
	now := time.Date(2026, 7, 1, 14, 0, 0, 0, time.UTC)
	store, _ := openTestGitHubStore(t, func() time.Time { return now })
	ctx := context.Background()

	// Ingest two distinct issue groups.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{
			{
				EventID:    "evt-1",
				GroupID:    "grp-1",
				Timestamp:  now,
				ProjectID:  "1",
				Level:      "error",
				Service:    "api",
				Title:      "nil pointer in handler",
				RawPayload: []byte(`{"message":"nil pointer"}`),
			},
			{
				EventID:    "evt-2",
				GroupID:    "grp-2",
				Timestamp:  now.Add(time.Minute),
				ProjectID:  "1",
				Level:      "error",
				Service:    "worker",
				Title:      "queue timeout",
				RawPayload: []byte(`{"message":"queue timeout"}`),
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Missing issue group fails with ErrNotFound.
	_, err := store.CreateIssueGitHubLink(ctx, model.IssueGitHubLink{
		GroupID:     "grp-does-not-exist",
		Repo:        "cafecito-games/observe",
		IssueNumber: 1,
		HTMLURL:     "https://github.com/cafecito-games/observe/issues/1",
		Title:       "Missing",
	}, false)
	require.ErrorIs(t, err, ErrNotFound)

	// Unlinked issues omit GitHubIssues.
	listedBefore, err := store.ListIssues(ctx, model.IssueQuery{Project: "1"})
	require.NoError(t, err)
	require.Len(t, listedBefore, 2)
	assert.Nil(t, listedBefore[0].GitHubIssues)
	assert.Nil(t, listedBefore[1].GitHubIssues)

	// Concurrent CreateIssueGitHubLink with allowDuplicate=false permits exactly one winner.
	const workers = 8
	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		successes   []model.IssueGitHubLink
		conflictErr int
	)
	for index := range workers {
		wg.Add(1)
		go func(issueNum int64) {
			defer wg.Done()
			saved, createErr := store.CreateIssueGitHubLink(ctx, model.IssueGitHubLink{
				GroupID:        "grp-1",
				Repo:           "cafecito-games/observe",
				IssueNumber:    issueNum,
				HTMLURL:        fmt.Sprintf("https://github.com/cafecito-games/observe/issues/%d", issueNum),
				Title:          "Concurrent link",
				CreatedByLogin: "octocat",
				CreatedAt:      now.Add(time.Duration(issueNum) * time.Second),
			}, false)
			mu.Lock()
			defer mu.Unlock()
			if createErr == nil {
				successes = append(successes, saved)
				return
			}
			var existsErr *IssueGitHubLinkExistsError
			if errors.As(createErr, &existsErr) && errors.Is(createErr, ErrIssueGitHubLinkExists) {
				conflictErr++
				assert.Equal(t, "grp-1", existsErr.Existing.GroupID)
			}
		}(int64(index + 1))
	}
	wg.Wait()
	require.Len(t, successes, 1)
	assert.Equal(t, workers-1, conflictErr)
	firstLink := successes[0]

	// allowDuplicate=true appends a second link ordered chronologically.
	secondLink, err := store.CreateIssueGitHubLink(ctx, model.IssueGitHubLink{
		GroupID:        "grp-1",
		Repo:           "cafecito-games/observe",
		IssueNumber:    99,
		HTMLURL:        "https://github.com/cafecito-games/observe/issues/99",
		Title:          "Follow-up issue",
		CreatedByLogin: "observe-bot",
		CreatedAt:      now.Add(10 * time.Minute),
	}, true)
	require.NoError(t, err)
	assert.Greater(t, secondLink.ID, firstLink.ID)

	// ListIssueGitHubLinks returns links ordered chronologically.
	links, err := store.ListIssueGitHubLinks(ctx, "grp-1")
	require.NoError(t, err)
	require.Len(t, links, 2)
	assert.Equal(t, firstLink.IssueNumber, links[0].IssueNumber)
	assert.Equal(t, int64(99), links[1].IssueNumber)
	assert.Equal(t, "observe-bot", links[1].CreatedByLogin)

	// ListIssues batch-loads links onto matching groups only.
	listedAfter, err := store.ListIssues(ctx, model.IssueQuery{Project: "1"})
	require.NoError(t, err)
	require.Len(t, listedAfter, 2)
	byGroup := map[string]model.IssueGroup{}
	for _, issue := range listedAfter {
		byGroup[issue.GroupID] = issue
	}
	require.Len(t, byGroup["grp-1"].GitHubIssues, 2)
	assert.Nil(t, byGroup["grp-2"].GitHubIssues)

	// GetIssue and UpdateIssueStatus also surface GitHubIssues.
	detail, err := store.GetIssue(ctx, "grp-1", 10)
	require.NoError(t, err)
	require.Len(t, detail.Issue.GitHubIssues, 2)
	assert.Equal(t, int64(99), detail.Issue.GitHubIssues[1].IssueNumber)

	updated, err := store.UpdateIssueStatus(ctx, "grp-1", model.IssueStatusResolved)
	require.NoError(t, err)
	require.Len(t, updated.GitHubIssues, 2)
}
