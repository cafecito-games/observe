// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
)

func postEnrollCode(t *testing.T, mutate func(*config.Config)) *httptest.ResponseRecorder {
	t.Helper()
	_, _, handler := newEnrollTestServer(t, mutate)
	return doJSONRequest(t, handler, http.MethodPost, "/v1/enroll", "secret-admin-token", `{"label":"phone"}`)
}

func TestEnrollCodeRefusedForCleartextAdvertisedURL(t *testing.T) {
	t.Parallel()

	rec := postEnrollCode(t, func(cfg *config.Config) {
		// A LAN HTTP URL is exactly the case that appears to work and is not
		// private: an on-path observer reads the one-time code and the device
		// bearer token the claim returns.
		cfg.Server.AdvertiseURL = "http://192.168.1.50:8081"
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "requires https")
}

func TestEnrollCodeRefusedForCleartextLoopbackWithoutOptIn(t *testing.T) {
	t.Parallel()

	rec := postEnrollCode(t, func(cfg *config.Config) {
		cfg.Server.AdvertiseURL = "http://127.0.0.1:8081"
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestEnrollCodeAllowsCleartextLoopbackWithExplicitOptIn(t *testing.T) {
	t.Parallel()

	rec := postEnrollCode(t, func(cfg *config.Config) {
		cfg.Server.AdvertiseURL = "http://127.0.0.1:8081"
		cfg.Server.EnrollmentAllowInsecureLoopback = true
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "http://127.0.0.1:8081")
}

func TestEnrollCodeRefusesCleartextLANEvenWithLoopbackOptIn(t *testing.T) {
	t.Parallel()

	rec := postEnrollCode(t, func(cfg *config.Config) {
		// The opt-in is loopback-only on purpose: LAN HTTP stays refused.
		cfg.Server.AdvertiseURL = "http://10.0.0.7:8081"
		cfg.Server.EnrollmentAllowInsecureLoopback = true
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "loopback")
}

func TestEnrollCodeServedForHTTPSAdvertisedURL(t *testing.T) {
	t.Parallel()

	rec := postEnrollCode(t, func(cfg *config.Config) {
		cfg.Server.AdvertiseURL = "https://observe.example.com:8443"
	})
	require.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Body.String(), "https://observe.example.com:8443")
}

func TestNormalizeEnrollmentURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		raw             string
		allowLoopback   bool
		want            string
		wantErrContains string
	}{
		{name: "https is accepted", raw: "https://observe.example.com", want: "https://observe.example.com"},
		{name: "empty stays empty", raw: "", want: ""},
		{name: "http is refused", raw: "http://observe.example.com", wantErrContains: "requires https"},
		{name: "http loopback refused without opt-in", raw: "http://127.0.0.1:8081", wantErrContains: "requires https"},
		{name: "http loopback allowed with opt-in", raw: "http://127.0.0.1:8081", allowLoopback: true, want: "http://127.0.0.1:8081"},
		{name: "http localhost allowed with opt-in", raw: "http://localhost:8081", allowLoopback: true, want: "http://localhost:8081"},
		{name: "http ipv6 loopback allowed with opt-in", raw: "http://[::1]:8081", allowLoopback: true, want: "http://[::1]:8081"},
		{name: "http LAN refused with opt-in", raw: "http://192.168.0.2:8081", allowLoopback: true, wantErrContains: "loopback"},
		{name: "http mDNS name refused with opt-in", raw: "http://observe.local:8081", allowLoopback: true, wantErrContains: "loopback"},
		{name: "malformed is refused", raw: "not-a-url", wantErrContains: "scheme must be http or https"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			got, err := config.NormalizeEnrollmentURL(testCase.raw, testCase.allowLoopback)
			if testCase.wantErrContains != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErrContains)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, testCase.want, got)
		})
	}
}
