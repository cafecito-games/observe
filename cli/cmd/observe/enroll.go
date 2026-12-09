// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/cli/internal/qr"
	"github.com/cafecito-games/observe/sdk/go/client"
)

const (
	defaultEnrollPollInterval = time.Second
	defaultEnrollFallbackTTL  = 5 * time.Minute
)

type reservedPrefixRule struct {
	prefix netip.Prefix
	label  string
}

var (
	limitedBroadcastAddr = netip.AddrFrom4([4]byte{255, 255, 255, 255})

	reservedNonRoutablePrefixes = []reservedPrefixRule{
		{prefix: netip.MustParsePrefix("0.0.0.0/8"), label: "unspecified \"this network\" range 0.0.0.0/8"},
		{prefix: netip.MustParsePrefix("192.0.0.0/24"), label: "IETF protocol assignment range 192.0.0.0/24"},
		{prefix: netip.MustParsePrefix("192.0.2.0/24"), label: "RFC 5737 documentation range 192.0.2.0/24"},
		{prefix: netip.MustParsePrefix("192.88.99.0/24"), label: "deprecated 6to4 relay anycast range 192.88.99.0/24"},
		{prefix: netip.MustParsePrefix("198.18.0.0/15"), label: "RFC 2544 benchmarking range 198.18.0.0/15"},
		{prefix: netip.MustParsePrefix("198.51.100.0/24"), label: "RFC 5737 documentation range 198.51.100.0/24"},
		{prefix: netip.MustParsePrefix("203.0.113.0/24"), label: "RFC 5737 documentation range 203.0.113.0/24"},
		{prefix: netip.MustParsePrefix("240.0.0.0/4"), label: "reserved Class E range 240.0.0.0/4"},
		{prefix: netip.MustParsePrefix("100::/64"), label: "RFC 6666 discard-only range 100::/64"},
		{prefix: netip.MustParsePrefix("64:ff9b:1::/48"), label: "RFC 8215 local-use translation range 64:ff9b:1::/48"},
		{prefix: netip.MustParsePrefix("2001:2::/48"), label: "RFC 5180 benchmarking range 2001:2::/48"},
		{prefix: netip.MustParsePrefix("2001:db8::/32"), label: "RFC 3849 documentation range 2001:db8::/32"},
	}
)

type enrollJSONOutput struct {
	Code            string    `json:"code"`
	AdvertisedURL   string    `json:"advertised_url"`
	CertFingerprint string    `json:"cert_fingerprint"`
	EnrollURL       string    `json:"enroll_url"`
	Label           string    `json:"label,omitempty"`
	Grants          []string  `json:"grants"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
}

type enrollCommandOptions struct {
	qrMode                bool
	linkMode              bool
	advertiseURL          string
	advertiseURLOverride  bool
	allowInsecureLoopback bool
	noWait                bool
	label                 string
	labelOverride         bool
}

func (app *cliApp) newEnrollCommand() *cobra.Command {
	var opts enrollCommandOptions

	cmd := &cobra.Command{
		Use:   "enroll",
		Short: "Mint a single-use device enrollment code, QR code, or deep link",
		Long: "Mint a single-use enrollment code from the configured Observe server using\n" +
			"admin credentials, validate that the advertised server URL is reachable from\n" +
			"another device, and optionally render a scannable terminal QR code or an\n" +
			"observe://enroll deep link for one-tap iOS enrollment.\n\n" +
			"Unless --no-wait or --json is set, polls the server until a device claims\n" +
			"the code or the code expires.",
		Example: "  observe enroll --profile prod --qr\n" +
			"  observe enroll --profile prod --link\n" +
			"  observe enroll --profile prod --qr --advertise-url https://observe.example.com:8443\n" +
			"  observe enroll --profile prod --json\n" +
			"  observe enroll --url https://observe.example.com:8443 --admin-token \"$OBSERVE_ADMIN_TOKEN\" --qr --no-wait",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.advertiseURLOverride = cmd.Flags().Changed("advertise-url")
			opts.labelOverride = cmd.Flags().Changed("label")
			return app.runEnroll(cmd, opts)
		},
	}

	flags := cmd.Flags()
	flags.BoolVar(&opts.qrMode, "qr", false, "Render the enrollment payload as a scannable terminal QR code")
	flags.BoolVar(&opts.linkMode, "link", false, "Print an observe://enroll deep link for one-tap device enrollment")
	flags.StringVar(&opts.advertiseURL, "advertise-url", "", "Override the https:// server URL encoded for devices (bypasses reachability check)")
	flags.BoolVar(&opts.allowInsecureLoopback, "allow-insecure-loopback", false, "Development only: permit an http:// advertised URL on a loopback host")
	flags.BoolVar(&opts.noWait, "no-wait", false, "Exit immediately after printing enrollment output without waiting for a claim")
	flags.StringVar(&opts.label, "label", "", "Optional label for the enrollment code (defaults to the active profile name)")
	return cmd
}

func (app *cliApp) runEnroll(cmd *cobra.Command, opts enrollCommandOptions) error {
	var normalizedOverride string
	if opts.advertiseURLOverride {
		if strings.TrimSpace(opts.advertiseURL) == "" {
			return usageError("--advertise-url must not be empty")
		}
		var err error
		normalizedOverride, err = normalizeAdvertiseURL(opts.advertiseURL)
		if err != nil {
			return usageError("invalid --advertise-url: %v", err)
		}
	}

	apiClient, targetURL, err := app.newAdminAPIClient("enrolling devices")
	if err != nil {
		return err
	}

	label := strings.TrimSpace(opts.label)
	if !opts.labelOverride {
		activeProfile, profileErr := app.resolveActiveProfileName()
		if profileErr != nil {
			return profileErr
		}
		label = activeProfile
	}

	if app.logger != nil {
		app.logger.Debug("requesting enrollment code", "url", targetURL, "label", label)
	}

	fallbackEnrollTime := app.currentTime().UTC()
	enrollResp, err := apiClient.CreateEnrollCode(cmd.Context(), label)
	if err != nil {
		return runtimeError(err)
	}

	advertisedURL, err := resolveEnrollAdvertisedURL(normalizedOverride, opts.advertiseURLOverride, enrollResp.ServerURL, targetURL)
	if err != nil {
		return err
	}
	if err := requireHTTPSAdvertisedURL(advertisedURL, opts.allowInsecureLoopback); err != nil {
		return err
	}

	grants := enrollResp.Grants
	if grants == nil {
		grants = []string{}
	}

	enrollPayload := buildEnrollPayload(advertisedURL, enrollResp.Code, enrollResp.CertFingerprint, enrollResp.Label)

	if app.jsonOutput {
		return app.writeJSON(cmd, enrollJSONOutput{
			Code:            enrollResp.Code,
			AdvertisedURL:   advertisedURL,
			CertFingerprint: enrollResp.CertFingerprint,
			EnrollURL:       enrollPayload,
			Label:           enrollResp.Label,
			Grants:          grants,
			CreatedAt:       enrollResp.CreatedAt,
			ExpiresAt:       enrollResp.ExpiresAt,
		})
	}

	out := cmd.OutOrStdout()
	if opts.qrMode {
		qrCode, err := qr.EncodeString(enrollPayload, qr.LevelM)
		if err != nil {
			return runtimeError(fmt.Errorf("encode enrollment QR code: %w", err))
		}
		rendered := qr.Render(qrCode, qr.RenderOptions{
			QuietZone: qr.DefaultQuietZone,
			ASCII:     !qr.SupportsUnicode(),
			NoColor:   !app.shouldUseQRColor(out),
		})
		if _, err := fmt.Fprintf(out, "Scan with the Observe app:\n\n%s\n", rendered); err != nil {
			return runtimeError(err)
		}
	}

	if opts.linkMode {
		if _, err := fmt.Fprintf(
			out,
			"Open on an iOS device with Observe installed:\n\n%s\n\n"+
				"Warning: this link contains a single-use enrollment code valid for 5 minutes.\n"+
				"Share it only over a trusted channel (such as AirDrop or an encrypted message).\n\n",
			enrollPayload,
		); err != nil {
			return runtimeError(err)
		}
	}

	if err := writeEnrollSummary(out, advertisedURL, enrollResp, grants, !opts.qrMode && !opts.linkMode); err != nil {
		return runtimeError(err)
	}

	if opts.noWait {
		return nil
	}

	return app.waitForEnrollClaim(cmd.Context(), out, targetURL, strings.TrimSpace(app.adminToken), strings.TrimSpace(app.token), enrollResp, fallbackEnrollTime)
}

func (app *cliApp) resolveActiveProfileName() (string, error) {
	if app.profileChosen {
		return normalizeProfileName(app.profile)
	}
	if app.urlOverride {
		return "", nil
	}
	configPath, err := connectionConfigPath()
	if err != nil {
		return "", runtimeError(err)
	}
	cfg, err := loadConnectionConfig(configPath)
	if err != nil {
		return "", runtimeError(err)
	}
	if cfg.DefaultProfile == "" {
		return "", nil
	}
	if _, exists := cfg.Profiles[cfg.DefaultProfile]; !exists {
		return "", nil
	}
	return cfg.DefaultProfile, nil
}

func resolveEnrollAdvertisedURL(overrideURL string, overrideSet bool, serverURL, fallbackURL string) (string, error) {
	if overrideSet {
		return overrideURL, nil
	}

	candidate := strings.TrimSpace(serverURL)
	if candidate == "" {
		candidate = strings.TrimSpace(fallbackURL)
	}

	normalized, err := normalizeAdvertiseURL(candidate)
	if err != nil {
		return "", usageError(
			"resolved advertised URL %q is invalid (%v); pass --advertise-url <url> with a reachable http:// or https:// URL",
			candidate, err,
		)
	}
	if normalized == "" {
		return "", usageError(
			"cannot determine advertised URL; pass --advertise-url <url> with the address a device can reach",
		)
	}
	if err := validateReachableAdvertisedURL(normalized); err != nil {
		return "", err
	}
	return normalized, nil
}

func validateReachableAdvertisedURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return usageError(
			"resolved advertised URL %q is invalid (%v); pass --advertise-url <url> with a reachable http:// or https:// URL",
			rawURL, err,
		)
	}

	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if reason := unreachableHostReason(host); reason != "" {
		return usageError(
			"refusing to advertise unreachable URL %q: %s; pass --advertise-url <url> with the address a phone can reach or configure server.advertise_url",
			rawURL, reason,
		)
	}
	return nil
}

func unreachableHostReason(host string) string {
	if host == "" {
		return "URL has an empty host and cannot be reached from another device"
	}
	switch {
	case host == "localhost",
		host == "localhost.localdomain",
		host == "localhost6",
		host == "ip6-localhost",
		host == "ip6-loopback",
		strings.HasSuffix(host, ".localhost"):
		return fmt.Sprintf("loopback hostname %q refers to the phone itself, not your Observe server", host)
	case host == "local", strings.HasSuffix(host, ".local"):
		return fmt.Sprintf("mDNS hostname %q (.local) cannot be reliably reached from another device", host)
	case host == "internal", strings.HasSuffix(host, ".internal"):
		return fmt.Sprintf("internal hostname %q (.internal) is not reachable from another device", host)
	}

	if address, err := netip.ParseAddr(host); err == nil {
		address = address.Unmap()
		switch {
		case address.IsLoopback():
			return fmt.Sprintf("loopback address %q refers to the phone itself, not your Observe server", address.String())
		case address.IsUnspecified():
			return fmt.Sprintf("unspecified address %q is not reachable from another device", address.String())
		case address.IsLinkLocalUnicast(), address.IsLinkLocalMulticast():
			return fmt.Sprintf("link-local IP %q is not routable from another device", address.String())
		case address.IsMulticast(), address == limitedBroadcastAddr:
			return fmt.Sprintf("non-unicast address %q is not reachable from another device", address.String())
		case address.Zone() != "":
			return fmt.Sprintf("zone-scoped address %q is local to this host and not reachable from another device", address.String())
		}
		for _, rule := range reservedNonRoutablePrefixes {
			if rule.prefix.Contains(address) {
				return fmt.Sprintf("reserved address %q (%s) is not reachable from another device", address.String(), rule.label)
			}
		}
	}
	return ""
}

func buildEnrollPayload(advertisedURL, code, certFingerprint, label string) string {
	query := url.Values{}
	query.Set("url", advertisedURL)
	query.Set("code", code)
	if trimmedFingerprint := strings.TrimSpace(certFingerprint); trimmedFingerprint != "" {
		query.Set("fp", trimmedFingerprint)
	}
	if trimmedLabel := strings.TrimSpace(label); trimmedLabel != "" && !strings.ContainsFunc(trimmedLabel, unicode.IsControl) {
		query.Set("label", trimmedLabel)
	}
	return (&url.URL{
		Scheme:   "observe",
		Host:     "enroll",
		RawQuery: strings.ReplaceAll(query.Encode(), "+", "%20"),
	}).String()
}

func writeEnrollSummary(out io.Writer, advertisedURL string, resp client.EnrollResponse, grants []string, includeCode bool) error {
	if _, err := fmt.Fprintf(out, "Server:       %s\n", advertisedURL); err != nil {
		return err
	}
	if includeCode {
		if _, err := fmt.Fprintf(out, "Code:         %s\n", resp.Code); err != nil {
			return err
		}
	}
	if strings.TrimSpace(resp.Label) != "" {
		if _, err := fmt.Fprintf(out, "Label:        %s\n", resp.Label); err != nil {
			return err
		}
	}
	fingerprintText := "(none)"
	if strings.TrimSpace(resp.CertFingerprint) != "" {
		fingerprintText = resp.CertFingerprint
	}
	if _, err := fmt.Fprintf(out, "Fingerprint:  %s\n", fingerprintText); err != nil {
		return err
	}
	if len(grants) > 0 {
		if _, err := fmt.Fprintf(out, "Grants:       %s\n", strings.Join(grants, ", ")); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(out, "Expires:      %s\n", formatTimeShort(resp.ExpiresAt)); err != nil {
		return err
	}
	if includeCode {
		if _, err := fmt.Fprintln(out, "\nTip: pass --qr for a scannable QR code or --link for an observe://enroll deep link."); err != nil {
			return err
		}
	}
	return nil
}

func (app *cliApp) waitForEnrollClaim(
	ctx context.Context,
	out io.Writer,
	targetURL string,
	adminToken string,
	queryToken string,
	resp client.EnrollResponse,
	fallbackEnrollTime time.Time,
) error {
	if _, err := fmt.Fprintln(out, "\nWaiting for a device to claim this enrollment code..."); err != nil {
		return runtimeError(err)
	}

	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	enrollTime := resp.CreatedAt
	if enrollTime.IsZero() {
		enrollTime = fallbackEnrollTime
	}
	expiresAt := resp.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = enrollTime.Add(defaultEnrollFallbackTTL)
	}

	httpClient := app.httpClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	baseURL := strings.TrimRight(targetURL, "/")
	pollClient := client.New(
		baseURL,
		queryToken,
		client.WithHTTPClient(httpClient),
		client.WithAdminToken(adminToken),
	)
	pollInterval := app.pollInterval()

	for {
		if sigCtx.Err() != nil {
			if ctx.Err() != nil {
				return runtimeError(ctx.Err())
			}
			return nil
		}

		device, unsupported, pollErr := pollClaimedDevice(sigCtx, pollClient, httpClient, baseURL, adminToken, queryToken, enrollTime)
		if unsupported {
			if _, writeErr := fmt.Fprintln(out, "Server does not expose /v1/devices yet; skipping claim wait (pass --no-wait to suppress)."); writeErr != nil {
				return runtimeError(writeErr)
			}
			return nil
		}
		if pollErr != nil {
			var apiErr *client.APIError
			if errors.As(pollErr, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
				return runtimeError(pollErr)
			}
			if sigCtx.Err() != nil {
				if ctx.Err() != nil {
					return runtimeError(ctx.Err())
				}
				return nil
			}
			if app.logger != nil {
				app.logger.Debug("device claim poll failed; retrying", "error", pollErr)
			}
		} else if device != nil {
			_, writeErr := fmt.Fprintf(
				out,
				"\nEnrolled %q (device %s)\nRevoke anytime with: observe devices revoke %s\n",
				device.DisplayName,
				device.ID,
				device.ID,
			)
			return runtimeError(writeErr)
		}

		remaining := expiresAt.Sub(app.currentTime())
		if remaining <= 0 {
			return runtimeError(errors.New("enrollment code expired before a device claimed it"))
		}

		waitDuration := min(pollInterval, remaining)
		timer := time.NewTimer(waitDuration)
		select {
		case <-sigCtx.Done():
			timer.Stop()
			if ctx.Err() != nil {
				return runtimeError(ctx.Err())
			}
			return nil
		case <-timer.C:
		}
	}
}

func pollClaimedDevice(
	ctx context.Context,
	apiClient *client.Client,
	httpClient *http.Client,
	baseURL string,
	adminToken string,
	queryToken string,
	enrollTime time.Time,
) (*client.Device, bool, error) {
	devices, err := apiClient.ListDevices(ctx)
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) {
			if isUnsupportedDeviceEndpointStatus(apiErr.StatusCode) {
				return nil, true, nil
			}
			if apiErr.StatusCode == http.StatusUnauthorized && queryToken != "" && queryToken != adminToken {
				if probeUnsupportedWithQueryToken(ctx, httpClient, baseURL, queryToken) {
					return nil, true, nil
				}
			}
		}
		return nil, false, err
	}

	var candidates []client.Device
	for _, device := range devices {
		if strings.TrimSpace(device.ID) == "" || device.RevokedAt != nil {
			continue
		}
		if device.CreatedAt.Before(enrollTime) {
			continue
		}
		candidates = append(candidates, device)
	}
	if len(candidates) == 0 {
		return nil, false, nil
	}

	slices.SortFunc(candidates, func(a, b client.Device) int {
		if cmp := a.CreatedAt.Compare(b.CreatedAt); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.ID, b.ID)
	})
	matched := candidates[0]
	return &matched, false, nil
}

func isUnsupportedDeviceEndpointStatus(statusCode int) bool {
	return statusCode == http.StatusNotFound ||
		statusCode == http.StatusNotImplemented ||
		statusCode == http.StatusMethodNotAllowed
}

func probeUnsupportedWithQueryToken(ctx context.Context, httpClient *http.Client, baseURL, queryToken string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/devices", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+queryToken)

	resp, err := httpClient.Do(req)
	if err != nil {
		return false
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	return isUnsupportedDeviceEndpointStatus(resp.StatusCode)
}

func (app *cliApp) shouldUseQRColor(out io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") {
		return false
	}
	if app.isColorTTY != nil {
		return app.isColorTTY(out)
	}
	return qr.IsTerminalWriter(out)
}

func (app *cliApp) currentTime() time.Time {
	if app.now != nil {
		return app.now()
	}
	return time.Now()
}

func (app *cliApp) pollInterval() time.Duration {
	if app.enrollPollInterval > 0 {
		return app.enrollPollInterval
	}
	return defaultEnrollPollInterval
}

// requireHTTPSAdvertisedURL refuses a cleartext enrollment advertisement. A
// device claim carries the one-time enrollment code and returns a long-lived
// device bearer token, so over http:// an on-path observer learns both and an
// active attacker can race the claim.
//
// http:// is permitted only for a loopback host and only behind the explicit
// --allow-insecure-loopback flag; LAN HTTP is never permitted, because it is the
// case that looks like it works and is not private.
func requireHTTPSAdvertisedURL(rawURL string, allowInsecureLoopback bool) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return usageError("resolved advertised URL %q is invalid (%v)", rawURL, err)
	}
	if parsed.Scheme == "https" {
		return nil
	}

	if !allowInsecureLoopback {
		return usageError(
			"refusing to advertise %q for enrollment: device enrollment requires https, because the "+
				"enrollment code and the device token it returns would otherwise travel in cleartext; "+
				"serve the Query API over TLS and pass --advertise-url with an https:// URL",
			rawURL,
		)
	}
	if !isLoopbackEnrollHost(parsed.Hostname()) {
		return usageError(
			"refusing to advertise %q for enrollment: --allow-insecure-loopback permits http only on a "+
				"loopback host, and %q is not loopback; use an https:// URL",
			rawURL, parsed.Hostname(),
		)
	}
	return nil
}

// isLoopbackEnrollHost reports whether host is a loopback address or name.
func isLoopbackEnrollHost(host string) bool {
	trimmed := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if trimmed == "localhost" || strings.HasSuffix(trimmed, ".localhost") {
		return true
	}
	address, err := netip.ParseAddr(trimmed)
	if err != nil {
		return false
	}
	return address.Unmap().IsLoopback()
}

func normalizeAdvertiseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid url %q: %w", raw, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("invalid url %q: scheme must be http or https", raw)
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("invalid url %q: host is required", raw)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("invalid url %q: embedded userinfo is not allowed", raw)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(trimmed, "?#") {
		return "", fmt.Errorf("invalid url %q: query strings and fragments are not allowed", raw)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	return strings.TrimRight(parsed.String(), "/"), nil
}
