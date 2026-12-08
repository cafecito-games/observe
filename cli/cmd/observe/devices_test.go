// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func execDevicesCLI(
	t *testing.T,
	stdin string,
	configure func(*cliApp),
	args ...string,
) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	app := newCLIApp(strings.NewReader(stdin), &outBuf, &errBuf)
	if configure != nil {
		configure(app)
	}
	code := app.execute(context.Background(), args)
	return code, outBuf.String(), errBuf.String()
}

func TestFormatRelativeTime(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)

	assert.Equal(t, "never", formatRelativeTime(now, nil))
	zero := time.Time{}
	assert.Equal(t, "never", formatRelativeTime(now, &zero))

	cases := []struct {
		name   string
		offset time.Duration
		want   string
	}{
		{name: "slight future skew", offset: 2 * time.Second, want: "just now"},
		{name: "seconds ago", offset: -25 * time.Second, want: "just now"},
		{name: "minutes ago", offset: -5 * time.Minute, want: "5m ago"},
		{name: "hours ago", offset: -2 * time.Hour, want: "2h ago"},
		{name: "days ago", offset: -3 * 24 * time.Hour, want: "3d ago"},
	}

	for _, tc := range cases {
		timestamp := now.Add(tc.offset)
		assert.Equal(t, tc.want, formatRelativeTime(now, &timestamp), tc.name)
	}
}

func TestDevicesListTableJSONAndDescribe(t *testing.T) {
	resetEnrollTestEnv(t)

	const adminToken = "devices-list-admin-token"
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	seenJustNow := now.Add(-15 * time.Second)
	seenFiveMin := now.Add(-5 * time.Minute)
	seenTwoHours := now.Add(-2 * time.Hour)
	seenThreeDays := now.Add(-3 * 24 * time.Hour)
	revokedTime := now.Add(-1 * time.Hour)

	sampleDevices := []client.Device{
		{
			ID:          "dev_justnow",
			DisplayName: "On-Call iPhone",
			Grants:      client.DefaultDeviceGrants(),
			CreatedAt:   now.Add(-4 * 24 * time.Hour),
			LastSeenAt:  &seenJustNow,
		},
		{
			ID:          "dev_5m",
			DisplayName: "Field iPad",
			Grants:      []string{client.DeviceGrantQuery},
			CreatedAt:   now.Add(-2 * 24 * time.Hour),
			LastSeenAt:  &seenFiveMin,
		},
		{
			ID:          "dev_2h",
			DisplayName: "Backup Phone",
			Grants:      []string{client.DeviceGrantQuery, client.DeviceGrantAlertPush},
			CreatedAt:   now.Add(-24 * time.Hour),
			LastSeenAt:  &seenTwoHours,
		},
		{
			ID:          "dev_3d_revoked",
			DisplayName: "Old Phone",
			Grants:      client.DefaultDeviceGrants(),
			CreatedAt:   now.Add(-10 * 24 * time.Hour),
			LastSeenAt:  &seenThreeDays,
			RevokedAt:   &revokedTime,
		},
		{
			ID:          "dev_never",
			DisplayName: "Unused Tablet",
			Grants:      client.DefaultDeviceGrants(),
			CreatedAt:   now.Add(-time.Hour),
		},
	}

	var mu sync.Mutex
	returnEmpty := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+adminToken, r.Header.Get("Authorization"))
		if r.Method != http.MethodGet || r.URL.Path != "/v1/devices" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		mu.Lock()
		empty := returnEmpty
		mu.Unlock()
		if empty {
			writeJSONResp(w, map[string]any{"devices": []client.Device{}})
			return
		}
		writeJSONResp(w, map[string]any{"devices": sampleDevices})
	}))
	defer srv.Close()

	t.Run("table output", func(t *testing.T) {
		code, stdout, stderr := execDevicesCLI(t, "", func(app *cliApp) {
			app.now = func() time.Time { return now }
		}, "--url", srv.URL, "--admin-token", adminToken, "devices", "list")

		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "ID")
		assert.Contains(t, stdout, "DISPLAY_NAME")
		assert.Contains(t, stdout, "STATUS")
		assert.Contains(t, stdout, "GRANTS")
		assert.Contains(t, stdout, "LAST_SEEN")
		assert.Contains(t, stdout, "CREATED")
		assert.Contains(t, stdout, "dev_justnow")
		assert.Contains(t, stdout, "On-Call iPhone")
		assert.Contains(t, stdout, "active")
		assert.Contains(t, stdout, "revoked")
		assert.Contains(t, stdout, "query,issue-status,alert-push")
		assert.Contains(t, stdout, "just now")
		assert.Contains(t, stdout, "5m ago")
		assert.Contains(t, stdout, "2h ago")
		assert.Contains(t, stdout, "3d ago")
		assert.Contains(t, stdout, "never")
		assert.Contains(t, stdout, formatTimeShort(sampleDevices[0].CreatedAt))
	})

	t.Run("json output emits full device records on stdout only", func(t *testing.T) {
		code, stdout, stderr := execDevicesCLI(t, "", nil, "--url", srv.URL, "--admin-token", adminToken, "devices", "list", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)

		var got []client.Device
		require.NoError(t, json.Unmarshal([]byte(stdout), &got))
		require.Len(t, got, len(sampleDevices))
		assert.Equal(t, "dev_justnow", got[0].ID)
		assert.Equal(t, "On-Call iPhone", got[0].DisplayName)
		assert.Equal(t, client.DefaultDeviceGrants(), got[0].Grants)
		require.NotNil(t, got[3].RevokedAt)
		assert.True(t, revokedTime.Equal(*got[3].RevokedAt))
	})

	t.Run("empty state in table and json modes", func(t *testing.T) {
		mu.Lock()
		returnEmpty = true
		mu.Unlock()

		code, stdout, stderr := execDevicesCLI(t, "", nil, "--url", srv.URL, "--admin-token", adminToken, "devices", "list")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "No enrolled devices found.")

		code, stdout, stderr = execDevicesCLI(t, "", nil, "--url", srv.URL, "--admin-token", adminToken, "devices", "list", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, "[]\n", stdout)
	})

	t.Run("describe json includes devices command hierarchy", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, "describe", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)

		var schema describeSchema
		require.NoError(t, json.Unmarshal([]byte(stdout), &schema))

		var devicesCmd *commandSchema
		for index := range schema.Commands {
			if schema.Commands[index].Path == "devices" {
				devicesCmd = &schema.Commands[index]
				break
			}
		}
		require.NotNil(t, devicesCmd)
		require.Len(t, devicesCmd.Subcommands, 2)
		assert.Equal(t, "devices list", devicesCmd.Subcommands[0].Path)
		assert.Equal(t, "devices revoke", devicesCmd.Subcommands[1].Path)
		require.Len(t, devicesCmd.Subcommands[1].Flags, 1)
		assert.Equal(t, "yes", devicesCmd.Subcommands[1].Flags[0].Name)
		assert.Equal(t, "y", devicesCmd.Subcommands[1].Flags[0].Shorthand)
	})
}

func TestDevicesRevokeConfirmationAndFlags(t *testing.T) {
	resetEnrollTestEnv(t)

	const adminToken = "devices-revoke-admin-token"
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	lastSeen := now.Add(-5 * time.Minute)

	devices := []client.Device{
		{
			ID:          "dev_active",
			DisplayName: "On-Call iPhone",
			Grants:      client.DefaultDeviceGrants(),
			CreatedAt:   now.Add(-time.Hour),
			LastSeenAt:  &lastSeen,
		},
		{
			ID:          "dev_never",
			DisplayName: "Never Seen iPad",
			Grants:      []string{client.DeviceGrantQuery},
			CreatedAt:   now.Add(-2 * time.Hour),
		},
	}

	var (
		mu          sync.Mutex
		listCalls   int
		revokedIDs  []string
		missingByID = map[string]bool{"dev_missing": true}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+adminToken, r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/devices":
			mu.Lock()
			listCalls++
			mu.Unlock()
			writeJSONResp(w, map[string]any{"devices": devices})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/devices/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/devices/")
			mu.Lock()
			isMissing := missingByID[id]
			if !isMissing {
				revokedIDs = append(revokedIDs, id)
			}
			mu.Unlock()
			if isMissing {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"device not found"}`))
				return
			}
			writeJSONResp(w, map[string]any{"device_id": id, "revoked": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	resetCounts := func() {
		mu.Lock()
		listCalls = 0
		revokedIDs = nil
		mu.Unlock()
	}

	t.Run("prompts with name and relative last seen and revokes on y", func(t *testing.T) {
		resetCounts()
		code, stdout, stderr := execDevicesCLI(t, "y\n", func(app *cliApp) {
			app.now = func() time.Time { return now }
		}, "--url", srv.URL, "--admin-token", adminToken, "devices", "revoke", "dev_active")

		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stderr, `Revoke device "On-Call iPhone" (dev_active, last seen 5m ago)? [y/N]: `)
		assert.Contains(t, stdout, `Revoked device "On-Call iPhone" (dev_active)`)
		mu.Lock()
		assert.Equal(t, 1, listCalls)
		assert.Equal(t, []string{"dev_active"}, revokedIDs)
		mu.Unlock()
	})

	t.Run("interactive confirm with --json keeps stdout strictly JSON", func(t *testing.T) {
		resetCounts()
		code, stdout, stderr := execDevicesCLI(t, "yes\n", func(app *cliApp) {
			app.now = func() time.Time { return now }
		}, "--url", srv.URL, "--admin-token", adminToken, "devices", "revoke", "dev_never", "--json")

		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Contains(t, stderr, `Revoke device "Never Seen iPad" (dev_never, last seen never)? [y/N]: `)

		var resp map[string]any
		require.NoError(t, json.Unmarshal([]byte(stdout), &resp))
		assert.Equal(t, true, resp["ok"])
		assert.Equal(t, "dev_never", resp["device_id"])
		assert.Equal(t, true, resp["revoked"])
	})

	for _, tc := range []struct {
		name  string
		stdin string
	}{
		{name: "explicit n", stdin: "n\n"},
		{name: "explicit no", stdin: "no\n"},
		{name: "empty newline", stdin: "\n"},
		{name: "empty EOF", stdin: ""},
		{name: "unrelated text", stdin: "maybe\n"},
	} {
		t.Run("aborts without revoking on "+tc.name, func(t *testing.T) {
			resetCounts()
			code, stdout, stderr := execDevicesCLI(t, tc.stdin, func(app *cliApp) {
				app.now = func() time.Time { return now }
			}, "--url", srv.URL, "--admin-token", adminToken, "devices", "revoke", "dev_active")

			assert.Equal(t, exitCodeFailure, code)
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, `Revoke device "On-Call iPhone" (dev_active, last seen 5m ago)? [y/N]: `)
			assert.Contains(t, stderr, "aborted")
			mu.Lock()
			assert.Equal(t, 1, listCalls)
			assert.Empty(t, revokedIDs)
			mu.Unlock()
		})
	}

	t.Run("aborts before prompting when device is absent from ListDevices", func(t *testing.T) {
		resetCounts()
		code, stdout, stderr := execDevicesCLI(t, "y\n", nil, "--url", srv.URL, "--admin-token", adminToken, "devices", "revoke", "dev_missing")

		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.NotContains(t, stderr, "[y/N]")
		assert.Contains(t, stderr, "not found")
		mu.Lock()
		assert.Equal(t, 1, listCalls)
		assert.Empty(t, revokedIDs)
		mu.Unlock()
	})

	t.Run("--yes and -y skip prompt and revoke directly", func(t *testing.T) {
		resetCounts()
		code, stdout, stderr := execDevicesCLI(t, "", nil, "--url", srv.URL, "--admin-token", adminToken, "devices", "revoke", "dev_active", "--yes")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "Revoked device dev_active")

		code, stdout, stderr = execDevicesCLI(t, "", nil, "--url", srv.URL, "--admin-token", adminToken, "devices", "revoke", "dev_never", "-y", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var resp map[string]any
		require.NoError(t, json.Unmarshal([]byte(stdout), &resp))
		assert.Equal(t, "dev_never", resp["device_id"])
		assert.Equal(t, true, resp["revoked"])

		mu.Lock()
		assert.Equal(t, 0, listCalls)
		assert.Equal(t, []string{"dev_active", "dev_never"}, revokedIDs)
		mu.Unlock()
	})
}

func TestDevicesPreFlightFailures(t *testing.T) {
	resetEnrollTestEnv(t)

	var requestCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestCount.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	t.Run("missing admin token refuses before HTTP call", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", "query-only", "devices", "list")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--admin-token")
		assert.Contains(t, stderr, envObserveAdminToken)

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--token", "query-only", "devices", "revoke", "dev_123", "--yes")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--admin-token")
		assert.Equal(t, int32(0), requestCount.Load())
	})

	t.Run("missing profile refuses before HTTP call", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, "--profile", "missing", "--admin-token", "secret", "devices", "list")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, `profile "missing" is not configured`)
		assert.Equal(t, int32(0), requestCount.Load())
	})

	t.Run("blank device id fails with usage error", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--admin-token", "secret", "devices", "revoke", "   ", "--yes")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "device id is required")
		assert.Equal(t, int32(0), requestCount.Load())
	})
}
