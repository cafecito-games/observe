// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
)

const (
	defaultGitHubWaitTimeout  = 5 * time.Minute
	defaultGitHubPollInterval = time.Second
	loopbackShutdownTimeout   = 2 * time.Second
)

func (app *cliApp) newGitHubCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "github",
		Short: "Configure GitHub App integration, connect accounts, and link projects",
	}
	cmd.AddCommand(
		app.newGitHubSetupCommand(),
		app.newGitHubConnectCommand(),
		app.newGitHubStatusCommand(),
		app.newGitHubDisconnectCommand(),
		app.newGitHubReposCommand(),
		app.newGitHubLinkCommand(),
	)
	return cmd
}

func (app *cliApp) newGitHubSetupCommand() *cobra.Command {
	var (
		appName      string
		organization string
		noOpen       bool
		wait         bool
		noWait       bool
		timeoutRaw   string
	)

	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Bootstrap a private Observe GitHub App via the 1-click Manifest flow",
		Long: "Starts the self-hosted GitHub App Manifest setup flow on observe-server.\n" +
			"Opens the setup URL in your browser (unless --no-open is set) and waits for\n" +
			"GitHub to complete app creation unless --no-wait, --wait=false, or --json is set.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			shouldWait, timeout, err := app.resolveGitHubWaitOptions(cmd, wait, noWait, timeoutRaw)
			if err != nil {
				return err
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				var baseline client.GitHubStatus
				if shouldWait {
					current, statusErr := backend.GetGitHubStatus(cmd.Context())
					if statusErr != nil {
						return runtimeError(statusErr)
					}
					baseline = current
				}

				var (
					loopback  *githubLoopbackCallback
					returnURI string
				)
				if shouldWait {
					server, listenErr := startGitHubLoopbackCallback("GitHub App Setup")
					if listenErr != nil {
						if app.logger != nil {
							app.logger.Debug("github loopback callback listener unavailable; falling back to status polling", "error", listenErr)
						}
					} else {
						loopback = server
						returnURI = server.returnURI
						defer loopback.close()
					}
				}

				manifestResp, err := backend.StartGitHubManifest(cmd.Context(), client.GitHubManifestStartRequest{
					AppName:      strings.TrimSpace(appName),
					Organization: strings.TrimSpace(organization),
					ReturnURI:    returnURI,
				})
				if err != nil {
					if errors.Is(err, client.ErrAdminTokenRequired) {
						return usageError("admin token is required: pass --admin-token or set %s", envObserveAdminToken)
					}
					return runtimeError(err)
				}

				if !shouldWait {
					if !noOpen && !app.jsonOutput {
						app.tryOpenBrowser(cmd.ErrOrStderr(), manifestResp.SetupURL)
					}
					if app.jsonOutput {
						return app.writeJSON(cmd, manifestResp)
					}
					out := cmd.OutOrStdout()
					if _, writeErr := fmt.Fprintf(out, "Setup URL: %s\n", manifestResp.SetupURL); writeErr != nil {
						return runtimeError(writeErr)
					}
					if !manifestResp.ExpiresAt.IsZero() {
						if _, writeErr := fmt.Fprintf(out, "Expires:   %s\n", formatTimeShort(manifestResp.ExpiresAt)); writeErr != nil {
							return runtimeError(writeErr)
						}
					}
					return nil
				}

				promptOut := cmd.OutOrStdout()
				if app.jsonOutput {
					promptOut = cmd.ErrOrStderr()
				}
				if _, writeErr := fmt.Fprintf(promptOut, "Open this URL to create your Observe GitHub App:\n%s\n", manifestResp.SetupURL); writeErr != nil {
					return runtimeError(writeErr)
				}
				if !noOpen {
					app.tryOpenBrowser(cmd.ErrOrStderr(), manifestResp.SetupURL)
				}
				if _, writeErr := fmt.Fprintln(promptOut, "Waiting for GitHub App setup to complete..."); writeErr != nil {
					return runtimeError(writeErr)
				}

				finalStatus, err := app.waitForGitHubFlow(
					cmd.Context(),
					backend,
					loopback,
					"setup",
					timeout,
					manifestResp.ExpiresAt,
					func(status client.GitHubStatus) bool {
						if !status.AppConfigured {
							return false
						}
						if !baseline.AppConfigured {
							return true
						}
						return status.AppID != baseline.AppID || status.AppSlug != baseline.AppSlug
					},
				)
				if err != nil {
					return err
				}

				if app.jsonOutput {
					return app.writeJSON(cmd, finalStatus)
				}

				out := cmd.OutOrStdout()
				appLabel := formatGitHubAppDisplay(finalStatus)
				if _, writeErr := fmt.Fprintf(out, "GitHub App configured: %s\n", appLabel); writeErr != nil {
					return runtimeError(writeErr)
				}
				if finalStatus.AppHTMLURL != "" {
					if _, writeErr := fmt.Fprintf(out, "App URL: %s\n", finalStatus.AppHTMLURL); writeErr != nil {
						return runtimeError(writeErr)
					}
				}
				_, writeErr := fmt.Fprintln(out, "Next step: run 'observe github connect' to authorize your GitHub account.")
				return runtimeError(writeErr)
			})
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&appName, "app-name", "", "Optional custom GitHub App display name")
	flags.StringVar(&organization, "organization", "", "Optional GitHub organization login to own the app")
	flags.BoolVar(&noOpen, "no-open", false, "Do not automatically open the setup URL in a browser")
	flags.BoolVar(&wait, "wait", true, "Wait for GitHub App setup to complete")
	flags.BoolVar(&noWait, "no-wait", false, "Exit immediately after printing the setup URL without waiting")
	flags.StringVar(&timeoutRaw, "timeout", defaultGitHubWaitTimeout.String(), "Maximum time to wait for setup completion (e.g. 5m, 90s)")
	return cmd
}

func (app *cliApp) newGitHubConnectCommand() *cobra.Command {
	var (
		mode       string
		noOpen     bool
		wait       bool
		noWait     bool
		timeoutRaw string
	)

	cmd := &cobra.Command{
		Use:   "connect",
		Short: "Connect your GitHub account and install the Observe GitHub App",
		Long: "Initiates the GitHub App installation or OAuth authorization flow on observe-server.\n" +
			"Opens the authorization URL in your browser (unless --no-open is set) and waits for\n" +
			"callback completion unless --no-wait, --wait=false, or --json is set.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			normalizedMode := strings.ToLower(strings.TrimSpace(mode))
			if normalizedMode != "" &&
				normalizedMode != client.GitHubConnectModeInstall &&
				normalizedMode != client.GitHubConnectModeAuthorize {
				return usageError("invalid --mode %q: must be install or authorize", mode)
			}

			shouldWait, timeout, err := app.resolveGitHubWaitOptions(cmd, wait, noWait, timeoutRaw)
			if err != nil {
				return err
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				var baseline client.GitHubStatus
				if shouldWait {
					current, statusErr := backend.GetGitHubStatus(cmd.Context())
					if statusErr != nil {
						return runtimeError(statusErr)
					}
					baseline = current
				}

				var (
					loopback  *githubLoopbackCallback
					returnURI string
				)
				if shouldWait {
					server, listenErr := startGitHubLoopbackCallback("GitHub Connection")
					if listenErr != nil {
						if app.logger != nil {
							app.logger.Debug("github loopback callback listener unavailable; falling back to status polling", "error", listenErr)
						}
					} else {
						loopback = server
						returnURI = server.returnURI
						defer loopback.close()
					}
				}

				connectResp, err := backend.ConnectGitHub(cmd.Context(), client.GitHubConnectRequest{
					ReturnURI: returnURI,
					Mode:      normalizedMode,
				})
				if err != nil {
					return runtimeError(err)
				}

				if !shouldWait {
					if !noOpen && !app.jsonOutput {
						app.tryOpenBrowser(cmd.ErrOrStderr(), connectResp.AuthorizeURL)
					}
					if app.jsonOutput {
						return app.writeJSON(cmd, connectResp)
					}
					out := cmd.OutOrStdout()
					if _, writeErr := fmt.Fprintf(out, "Authorize URL: %s\n", connectResp.AuthorizeURL); writeErr != nil {
						return runtimeError(writeErr)
					}
					if connectResp.Mode != "" {
						if _, writeErr := fmt.Fprintf(out, "Mode:          %s\n", connectResp.Mode); writeErr != nil {
							return runtimeError(writeErr)
						}
					}
					if !connectResp.ExpiresAt.IsZero() {
						if _, writeErr := fmt.Fprintf(out, "Expires:       %s\n", formatTimeShort(connectResp.ExpiresAt)); writeErr != nil {
							return runtimeError(writeErr)
						}
					}
					return nil
				}

				promptOut := cmd.OutOrStdout()
				if app.jsonOutput {
					promptOut = cmd.ErrOrStderr()
				}
				if _, writeErr := fmt.Fprintf(promptOut, "Open this URL to connect GitHub:\n%s\n", connectResp.AuthorizeURL); writeErr != nil {
					return runtimeError(writeErr)
				}
				if !noOpen {
					app.tryOpenBrowser(cmd.ErrOrStderr(), connectResp.AuthorizeURL)
				}
				if _, writeErr := fmt.Fprintln(promptOut, "Waiting for GitHub authorization to complete..."); writeErr != nil {
					return runtimeError(writeErr)
				}

				finalStatus, err := app.waitForGitHubFlow(
					cmd.Context(),
					backend,
					loopback,
					"connection",
					timeout,
					connectResp.ExpiresAt,
					func(status client.GitHubStatus) bool {
						if !status.Connected {
							return false
						}
						if !baseline.Connected {
							return true
						}
						if status.UserLogin != baseline.UserLogin || status.InstallationID != baseline.InstallationID {
							return true
						}
						if status.UpdatedAt != nil && (baseline.UpdatedAt == nil || status.UpdatedAt.After(*baseline.UpdatedAt)) {
							return true
						}
						return false
					},
				)
				if err != nil {
					return err
				}

				if app.jsonOutput {
					return app.writeJSON(cmd, finalStatus)
				}

				out := cmd.OutOrStdout()
				_, writeErr := fmt.Fprintln(out, formatGitHubConnectedSummary(finalStatus))
				return runtimeError(writeErr)
			})
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&mode, "mode", "", "Connection mode: install (default) or authorize")
	flags.BoolVar(&noOpen, "no-open", false, "Do not automatically open the authorization URL in a browser")
	flags.BoolVar(&wait, "wait", true, "Wait for GitHub authorization to complete")
	flags.BoolVar(&noWait, "no-wait", false, "Exit immediately after printing the authorization URL without waiting")
	flags.StringVar(&timeoutRaw, "timeout", defaultGitHubWaitTimeout.String(), "Maximum time to wait for authorization completion (e.g. 5m, 90s)")
	return cmd
}

func (app *cliApp) newGitHubStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show current GitHub App configuration and connection status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				status, err := backend.GetGitHubStatus(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, status)
				}

				out := cmd.OutOrStdout()
				modeValue := nonEmptyOrDash(status.Mode)
				userValue := "-"
				if strings.TrimSpace(status.UserLogin) != "" {
					userValue = "@" + status.UserLogin
				}
				installationValue := "-"
				if status.InstallationID > 0 {
					installationValue = strconv.FormatInt(status.InstallationID, 10)
				}
				accountValue := formatGitHubAccount(status.AccountLogin, status.AccountType)
				updatedValue := "-"
				if status.UpdatedAt != nil && !status.UpdatedAt.IsZero() {
					updatedValue = formatTimeShort(*status.UpdatedAt)
				}

				rows := [][]string{
					{"Mode", modeValue},
					{"App configured", strconv.FormatBool(status.AppConfigured)},
					{"App", formatGitHubAppDisplay(status)},
					{"App ID", formatPositiveInt64OrDash(status.AppID)},
					{"App URL", nonEmptyOrDash(status.AppHTMLURL)},
					{"Connected", strconv.FormatBool(status.Connected)},
					{"GitHub user", userValue},
					{"Installation ID", installationValue},
					{"Account", accountValue},
					{"Updated", updatedValue},
				}
				return runtimeError(writeTable(out, []string{"FIELD", "VALUE"}, rows))
			})
		},
	}
}

func (app *cliApp) newGitHubDisconnectCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "disconnect",
		Short: "Disconnect the stored GitHub OAuth connection",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				resp, err := backend.DisconnectGitHub(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, resp)
				}

				out := cmd.OutOrStdout()
				if resp.Disconnected {
					_, writeErr := fmt.Fprintln(out, "Disconnected GitHub account.")
					return runtimeError(writeErr)
				}
				_, writeErr := fmt.Fprintln(out, "No active GitHub connection found.")
				return runtimeError(writeErr)
			})
		},
	}
}

func (app *cliApp) newGitHubReposCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "repos",
		Short: "List GitHub repositories accessible to the connected integration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withBackend(cmd, func(backend cliBackend) error {
				repos, err := backend.ListGitHubRepositories(cmd.Context())
				if err != nil {
					return runtimeError(err)
				}
				if repos == nil {
					repos = []client.GitHubRepository{}
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, repos)
				}

				out := cmd.OutOrStdout()
				if len(repos) == 0 {
					_, writeErr := fmt.Fprintln(out, "No accessible GitHub repositories found.")
					return runtimeError(writeErr)
				}

				rows := make([][]string, 0, len(repos))
				for _, repo := range repos {
					rows = append(rows, []string{
						repo.FullName,
						strconv.FormatBool(repo.Private),
						nonEmptyOrDash(repo.DefaultBranch),
						formatPositiveInt64OrDash(repo.InstallationID),
					})
				}
				return runtimeError(writeTable(out, []string{"REPO", "PRIVATE", "DEFAULT_BRANCH", "INSTALLATION_ID"}, rows))
			})
		},
	}
}

func (app *cliApp) newGitHubLinkCommand() *cobra.Command {
	var (
		installationID int64
		labels         []string
		assignees      []string
		unlink         bool
	)

	cmd := &cobra.Command{
		Use:   "link <project> [owner/repo]",
		Short: "Inspect, set, or remove an Observe project's GitHub repository link",
		Long: "Inspect, bind, or remove the GitHub repository mapping for an Observe project.\n\n" +
			"  observe github link <project>                 Show current link\n" +
			"  observe github link <project> <owner/repo>    Bind project to repository\n" +
			"  observe github link <project> --unlink        Remove project link",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			project := strings.TrimSpace(args[0])
			if project == "" {
				return usageError("project is required")
			}

			hasWriteFlags := cmd.Flags().Changed("installation") ||
				cmd.Flags().Changed("label") ||
				cmd.Flags().Changed("assignee")

			if unlink {
				if len(args) > 1 {
					return usageError("--unlink cannot be combined with <owner/repo>")
				}
				if hasWriteFlags {
					return usageError("--unlink cannot be combined with --installation, --label, or --assignee")
				}
				return app.withBackend(cmd, func(backend cliBackend) error {
					resp, err := backend.DeleteProjectGitHubLink(cmd.Context(), project)
					if err != nil {
						return runtimeError(err)
					}
					if app.jsonOutput {
						return app.writeJSON(cmd, resp)
					}
					out := cmd.OutOrStdout()
					if resp.Unlinked {
						_, writeErr := fmt.Fprintf(out, "Unlinked GitHub repository from project %s\n", nonEmptyOrDash(resp.ProjectID))
						return runtimeError(writeErr)
					}
					_, writeErr := fmt.Fprintf(out, "Project %s had no linked GitHub repository.\n", nonEmptyOrDash(resp.ProjectID))
					return runtimeError(writeErr)
				})
			}

			if len(args) == 1 {
				if hasWriteFlags {
					return usageError("specify <owner/repo> when setting --installation, --label, or --assignee")
				}
				return app.withBackend(cmd, func(backend cliBackend) error {
					link, err := backend.GetProjectGitHubLink(cmd.Context(), project)
					if err != nil {
						return runtimeError(err)
					}
					if app.jsonOutput {
						return app.writeJSON(cmd, link)
					}
					return writeProjectGitHubLinkTable(cmd.OutOrStdout(), link)
				})
			}

			repo, err := validateGitHubRepoArg(args[1])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("installation") && installationID <= 0 {
				return usageError("--installation must be a positive integer")
			}
			normalizedLabels, err := normalizeNonEmptyFlagValues(labels, "--label")
			if err != nil {
				return err
			}
			normalizedAssignees, err := normalizeNonEmptyFlagValues(assignees, "--assignee")
			if err != nil {
				return err
			}

			return app.withBackend(cmd, func(backend cliBackend) error {
				link, err := backend.PutProjectGitHubLink(cmd.Context(), project, client.ProjectGitHubLinkRequest{
					Repo:             repo,
					InstallationID:   installationID,
					DefaultLabels:    normalizedLabels,
					DefaultAssignees: normalizedAssignees,
				})
				if err != nil {
					return runtimeError(err)
				}
				if app.jsonOutput {
					return app.writeJSON(cmd, link)
				}
				return writeProjectGitHubLinkTable(cmd.OutOrStdout(), link)
			})
		},
	}

	flags := cmd.Flags()
	flags.Int64Var(&installationID, "installation", 0, "Optional GitHub App installation ID for the repository")
	flags.StringArrayVar(&labels, "label", nil, "Default GitHub issue label for this project (repeatable)")
	flags.StringArrayVar(&assignees, "assignee", nil, "Default GitHub issue assignee login for this project (repeatable)")
	flags.BoolVar(&unlink, "unlink", false, "Remove the GitHub repository link from the project")
	return cmd
}

func (app *cliApp) resolveGitHubWaitOptions(cmd *cobra.Command, wait, noWait bool, timeoutRaw string) (bool, time.Duration, error) {
	waitChanged := cmd.Flags().Changed("wait")
	noWaitChanged := cmd.Flags().Changed("no-wait")
	if waitChanged && noWaitChanged && wait == noWait {
		return false, 0, usageError("--wait and --no-wait cannot be combined with conflicting values")
	}

	shouldWait := true
	switch {
	case noWait:
		shouldWait = false
	case waitChanged:
		shouldWait = wait
	case app.jsonOutput:
		shouldWait = false
	}

	timeout := defaultGitHubWaitTimeout
	if strings.TrimSpace(timeoutRaw) != "" {
		parsed, err := parseDuration(timeoutRaw)
		if err != nil {
			return false, 0, usageError("invalid --timeout %q: %v", timeoutRaw, err)
		}
		timeout = parsed
	}
	return shouldWait, timeout, nil
}

type githubCallbackResult struct {
	status         string
	errorCode      string
	appSlug        string
	appID          int64
	userLogin      string
	installationID int64
	accountLogin   string
}

type githubLoopbackCallback struct {
	returnURI string
	listener  net.Listener
	server    *http.Server
	results   chan githubCallbackResult
	once      sync.Once
}

func startGitHubLoopbackCallback(pageTitle string) (*githubLoopbackCallback, error) {
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, fmt.Errorf("generate callback nonce: %w", err)
	}
	nonce := hex.EncodeToString(nonceBytes)

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || tcpAddr.Port <= 0 {
		_ = listener.Close()
		return nil, errors.New("failed to determine loopback callback port")
	}

	callback := &githubLoopbackCallback{
		returnURI: fmt.Sprintf("http://127.0.0.1:%d/callback?nonce=%s", tcpAddr.Port, nonce),
		listener:  listener,
		results:   make(chan githubCallbackResult, 1),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		query := request.URL.Query()
		providedNonce := query.Get("nonce")
		if subtle.ConstantTimeCompare([]byte(providedNonce), []byte(nonce)) != 1 {
			http.Error(writer, "invalid callback nonce", http.StatusBadRequest)
			return
		}

		statusValue := strings.ToLower(strings.TrimSpace(query.Get("status")))
		errorCode := strings.TrimSpace(query.Get("error"))
		appID, _ := strconv.ParseInt(strings.TrimSpace(query.Get("app_id")), 10, 64)
		installationID, _ := strconv.ParseInt(strings.TrimSpace(query.Get("installation_id")), 10, 64)

		result := githubCallbackResult{
			status:         statusValue,
			errorCode:      errorCode,
			appSlug:        strings.TrimSpace(query.Get("app_slug")),
			appID:          appID,
			userLogin:      strings.TrimSpace(query.Get("user_login")),
			installationID: installationID,
			accountLogin:   strings.TrimSpace(query.Get("account_login")),
		}

		callback.once.Do(func() {
			callback.results <- result
		})

		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")

		heading := pageTitle + " Complete"
		body := "You can close this tab and return to your terminal."
		httpStatus := http.StatusOK
		if statusValue == "error" || errorCode != "" {
			heading = pageTitle + " Failed"
			if errorCode != "" {
				body = fmt.Sprintf("GitHub returned error %q. Return to your terminal for details.", errorCode)
			} else {
				body = "The GitHub flow did not complete. Return to your terminal for details."
			}
			httpStatus = http.StatusBadRequest
		}

		writer.WriteHeader(httpStatus)
		_, _ = fmt.Fprintf(
			writer,
			"<!DOCTYPE html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>%s</title></head><body><h1>%s</h1><p>%s</p></body></html>\n",
			html.EscapeString(heading),
			html.EscapeString(heading),
			html.EscapeString(body),
		)
	})

	callback.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		_ = callback.server.Serve(listener)
	}()

	return callback, nil
}

func (callback *githubLoopbackCallback) close() {
	if callback == nil || callback.server == nil {
		return
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), loopbackShutdownTimeout)
	defer cancel()
	_ = callback.server.Shutdown(shutdownCtx)
}

func (app *cliApp) waitForGitHubFlow(
	ctx context.Context,
	backend cliBackend,
	loopback *githubLoopbackCallback,
	flowName string,
	timeout time.Duration,
	expiresAt time.Time,
	isComplete func(client.GitHubStatus) bool,
) (client.GitHubStatus, error) {
	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	now := app.currentTime()
	deadline := now.Add(timeout)
	if !expiresAt.IsZero() && expiresAt.After(now) && expiresAt.Before(deadline) {
		deadline = expiresAt
	}

	remaining := deadline.Sub(now)
	if remaining <= 0 {
		return client.GitHubStatus{}, runtimeError(fmt.Errorf("timed out waiting for GitHub %s to complete", flowName))
	}

	waitCtx, cancelWait := context.WithDeadline(sigCtx, deadline)
	defer cancelWait()

	pollInterval := app.githubWaitPollInterval()
	var callbackCh <-chan githubCallbackResult
	if loopback != nil {
		callbackCh = loopback.results
	}

	deadlineTimer := time.NewTimer(remaining)
	defer deadlineTimer.Stop()

	pollTimer := time.NewTimer(pollInterval)
	defer pollTimer.Stop()

	for {
		select {
		case <-deadlineTimer.C:
			return client.GitHubStatus{}, runtimeError(fmt.Errorf("timed out waiting for GitHub %s to complete", flowName))

		case <-sigCtx.Done():
			if ctx.Err() != nil {
				return client.GitHubStatus{}, runtimeError(ctx.Err())
			}
			return client.GitHubStatus{}, runtimeError(fmt.Errorf("cancelled while waiting for GitHub %s", flowName))

		case result := <-callbackCh:
			if result.status == "error" || result.errorCode != "" {
				code := result.errorCode
				if code == "" {
					code = "unknown_error"
				}
				return client.GitHubStatus{}, runtimeError(fmt.Errorf("GitHub %s failed: %s", flowName, code))
			}
			if result.status == "ok" {
				status, err := backend.GetGitHubStatus(waitCtx)
				if err != nil {
					if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
						return client.GitHubStatus{}, runtimeError(fmt.Errorf("timed out waiting for GitHub %s to complete", flowName))
					}
					return client.GitHubStatus{}, runtimeError(err)
				}
				return status, nil
			}
			return client.GitHubStatus{}, runtimeError(fmt.Errorf("GitHub %s returned unexpected callback status %q", flowName, result.status))

		case <-pollTimer.C:
			if !app.currentTime().Before(deadline) {
				return client.GitHubStatus{}, runtimeError(fmt.Errorf("timed out waiting for GitHub %s to complete", flowName))
			}
			status, err := backend.GetGitHubStatus(waitCtx)
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
					return client.GitHubStatus{}, runtimeError(fmt.Errorf("timed out waiting for GitHub %s to complete", flowName))
				}
				var apiErr *client.APIError
				if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
					return client.GitHubStatus{}, runtimeError(err)
				}
				if sigCtx.Err() != nil {
					if ctx.Err() != nil {
						return client.GitHubStatus{}, runtimeError(ctx.Err())
					}
					return client.GitHubStatus{}, runtimeError(fmt.Errorf("cancelled while waiting for GitHub %s", flowName))
				}
				if app.logger != nil {
					app.logger.Debug("github status poll failed; retrying", "flow", flowName, "error", err)
				}
			} else if isComplete(status) {
				return status, nil
			}

			remaining = deadline.Sub(app.currentTime())
			if remaining <= 0 {
				return client.GitHubStatus{}, runtimeError(fmt.Errorf("timed out waiting for GitHub %s to complete", flowName))
			}
			pollTimer.Reset(pollInterval)
		}
	}
}

func (app *cliApp) githubWaitPollInterval() time.Duration {
	if app.githubPollInterval > 0 {
		return app.githubPollInterval
	}
	return defaultGitHubPollInterval
}

func (app *cliApp) tryOpenBrowser(errOut io.Writer, rawURL string) {
	if err := app.openBrowser(rawURL); err != nil {
		if app.logger != nil {
			app.logger.Debug("failed to launch browser automatically", "error", err)
		}
		_, _ = fmt.Fprintln(errOut, "Could not open browser automatically; open the URL above manually.")
	}
}

func (app *cliApp) openBrowser(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("refusing to open non-http(s) URL %q", rawURL)
	}
	if app.browserOpener != nil {
		return app.browserOpener(rawURL)
	}

	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", rawURL)
	case "linux":
		command = exec.Command("xdg-open", rawURL)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		return fmt.Errorf("unsupported platform %q for browser launch", runtime.GOOS)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() {
		_ = command.Wait()
	}()
	return nil
}

func writeProjectGitHubLinkTable(out io.Writer, link client.ProjectGitHubLink) error {
	labelsValue := "-"
	if len(link.DefaultLabels) > 0 {
		labelsValue = strings.Join(link.DefaultLabels, ", ")
	}
	assigneesValue := "-"
	if len(link.DefaultAssignees) > 0 {
		assigneesValue = strings.Join(link.DefaultAssignees, ", ")
	}
	rows := [][]string{
		{"Project", nonEmptyOrDash(link.ProjectID)},
		{"Repository", nonEmptyOrDash(link.Repo)},
		{"Installation ID", formatPositiveInt64OrDash(link.InstallationID)},
		{"Default labels", labelsValue},
		{"Default assignees", assigneesValue},
		{"Updated", formatTimeShort(link.UpdatedAt)},
	}
	return runtimeError(writeTable(out, []string{"FIELD", "VALUE"}, rows))
}

func validateGitHubRepoArg(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", usageError("repository is required (expected owner/repo)")
	}
	if strings.ContainsFunc(trimmed, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "", usageError("invalid repository %q: must not contain whitespace or control characters", raw)
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", usageError("invalid repository %q: expected owner/repo", raw)
	}
	return trimmed, nil
}

func normalizeNonEmptyFlagValues(values []string, flagName string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			return nil, usageError("%s value must not be empty", flagName)
		}
		out = append(out, trimmed)
	}
	return out, nil
}

func formatGitHubAppDisplay(status client.GitHubStatus) string {
	if !status.AppConfigured {
		return "-"
	}
	name := strings.TrimSpace(status.AppName)
	slug := strings.TrimSpace(status.AppSlug)
	switch {
	case name != "" && slug != "" && name != slug:
		return fmt.Sprintf("%s (%s)", name, slug)
	case name != "":
		return name
	case slug != "":
		return slug
	case status.AppID > 0:
		return fmt.Sprintf("App #%d", status.AppID)
	default:
		return "configured"
	}
}

func formatGitHubAccount(login, accountType string) string {
	trimmedLogin := strings.TrimSpace(login)
	trimmedType := strings.TrimSpace(accountType)
	if trimmedLogin == "" {
		return "-"
	}
	if trimmedType != "" {
		return fmt.Sprintf("%s (%s)", trimmedLogin, trimmedType)
	}
	return trimmedLogin
}

func formatGitHubConnectedSummary(status client.GitHubStatus) string {
	user := strings.TrimSpace(status.UserLogin)
	account := strings.TrimSpace(status.AccountLogin)
	switch {
	case user != "" && status.InstallationID > 0 && account != "":
		return fmt.Sprintf("Connected to GitHub as @%s (installation %d on %s)", user, status.InstallationID, account)
	case user != "" && status.InstallationID > 0:
		return fmt.Sprintf("Connected to GitHub as @%s (installation %d)", user, status.InstallationID)
	case user != "":
		return fmt.Sprintf("Connected to GitHub as @%s", user)
	case status.InstallationID > 0:
		return fmt.Sprintf("Connected to GitHub (installation %d)", status.InstallationID)
	default:
		return "Connected to GitHub."
	}
}

func formatPositiveInt64OrDash(value int64) string {
	if value <= 0 {
		return "-"
	}
	return strconv.FormatInt(value, 10)
}
