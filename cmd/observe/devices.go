// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/pkg/client"
)

const maxConfirmationInputBytes = 4096

func (app *cliApp) newDevicesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "devices",
		Short: "List and revoke enrolled client devices",
	}
	cmd.AddCommand(
		app.newDevicesListCommand(),
		app.newDevicesRevokeCommand(),
	)
	return cmd
}

func (app *cliApp) newDevicesListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List enrolled client devices",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.runDevicesList(cmd)
		},
	}
}

func (app *cliApp) newDevicesRevokeCommand() *cobra.Command {
	var yes bool

	cmd := &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke an enrolled client device",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			deviceID := strings.TrimSpace(args[0])
			if deviceID == "" {
				return usageError("device id is required")
			}
			return app.runDevicesRevoke(cmd, deviceID, yes)
		},
	}

	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip interactive confirmation prompt")
	return cmd
}

func (app *cliApp) runDevicesList(cmd *cobra.Command) error {
	apiClient, _, err := app.newAdminAPIClient("listing devices")
	if err != nil {
		return err
	}

	devices, err := apiClient.ListDevices(cmd.Context())
	if err != nil {
		return runtimeError(err)
	}
	if devices == nil {
		devices = []model.Device{}
	}

	if app.jsonOutput {
		return app.writeJSON(cmd, devices)
	}

	out := cmd.OutOrStdout()
	if len(devices) == 0 {
		_, writeErr := fmt.Fprintln(out, "No enrolled devices found.")
		return runtimeError(writeErr)
	}

	now := app.currentTime().UTC()
	rows := make([][]string, 0, len(devices))
	for _, device := range devices {
		status := "active"
		if device.RevokedAt != nil {
			status = "revoked"
		}
		rows = append(rows, []string{
			device.ID,
			nonEmptyOrDash(device.DisplayName),
			status,
			nonEmptyOrDash(strings.Join(device.Grants, ",")),
			formatRelativeTime(now, device.LastSeenAt),
			formatTimeShort(device.CreatedAt),
		})
	}
	return runtimeError(writeTable(out, []string{"ID", "DISPLAY_NAME", "STATUS", "GRANTS", "LAST_SEEN", "CREATED"}, rows))
}

func (app *cliApp) runDevicesRevoke(cmd *cobra.Command, deviceID string, yes bool) error {
	apiClient, _, err := app.newAdminAPIClient("revoking devices")
	if err != nil {
		return err
	}

	var targetDevice *model.Device
	if !yes {
		devices, listErr := apiClient.ListDevices(cmd.Context())
		if listErr != nil {
			return runtimeError(listErr)
		}
		for index := range devices {
			if devices[index].ID == deviceID {
				targetDevice = &devices[index]
				break
			}
		}
		if targetDevice == nil {
			return runtimeError(fmt.Errorf("device %q not found", deviceID))
		}

		lastSeen := formatRelativeTime(app.currentTime().UTC(), targetDevice.LastSeenAt)
		promptOut := cmd.ErrOrStderr()
		if _, writeErr := fmt.Fprintf(
			promptOut,
			"Revoke device %q (%s, last seen %s)? [y/N]: ",
			nonEmptyOrDash(targetDevice.DisplayName),
			targetDevice.ID,
			lastSeen,
		); writeErr != nil {
			return runtimeError(writeErr)
		}

		confirmed, confirmErr := readConfirmation(cmd.InOrStdin())
		if confirmErr != nil {
			return runtimeError(confirmErr)
		}
		if !confirmed {
			_, _ = fmt.Fprintln(promptOut)
			return runtimeError(errors.New("device revocation aborted"))
		}
	}

	if err := apiClient.RevokeDevice(cmd.Context(), deviceID); err != nil {
		return runtimeError(err)
	}

	if app.jsonOutput {
		return app.writeJSON(cmd, map[string]any{
			"ok":        true,
			"device_id": deviceID,
			"revoked":   true,
		})
	}

	if targetDevice != nil {
		_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Revoked device %q (%s)\n", nonEmptyOrDash(targetDevice.DisplayName), deviceID)
		return runtimeError(writeErr)
	}
	_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "Revoked device %s\n", deviceID)
	return runtimeError(writeErr)
}

func (app *cliApp) newAdminAPIClient(action string) (*client.Client, string, error) {
	if strings.TrimSpace(app.dbPath) != "" {
		return nil, "", runtimeError(fmt.Errorf("%s is not supported in offline --db mode", action))
	}
	if err := app.applyConnectionProfile(); err != nil {
		return nil, "", err
	}

	adminToken := strings.TrimSpace(app.adminToken)
	if adminToken == "" {
		return nil, "", usageError("admin token is required: pass --admin-token or set %s", envObserveAdminToken)
	}

	targetURL := strings.TrimSpace(app.url)
	if targetURL == "" {
		return nil, "", usageError("--url (or %s) is required when --db is not set", envObserveURL)
	}

	clientOpts := make([]client.Option, 0, 2)
	if app.httpClient != nil {
		clientOpts = append(clientOpts, client.WithHTTPClient(app.httpClient))
	}
	clientOpts = append(clientOpts, client.WithAdminToken(adminToken))
	return client.New(targetURL, strings.TrimSpace(app.token), clientOpts...), targetURL, nil
}

func readConfirmation(in io.Reader) (bool, error) {
	if in == nil {
		return false, nil
	}
	reader := bufio.NewReader(io.LimitReader(in, maxConfirmationInputBytes))
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read confirmation: %w", err)
	}
	answer := strings.TrimSpace(line)
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), nil
}

func formatRelativeTime(now time.Time, timestamp *time.Time) string {
	if timestamp == nil || timestamp.IsZero() {
		return "never"
	}
	elapsed := now.UTC().Sub(timestamp.UTC())
	if elapsed < time.Minute {
		return "just now"
	}
	if elapsed < time.Hour {
		return fmt.Sprintf("%dm ago", int(elapsed/time.Minute))
	}
	if elapsed < dayDuration {
		return fmt.Sprintf("%dh ago", int(elapsed/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(elapsed/dayDuration))
}
