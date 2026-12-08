// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/storage"
)

const defaultEnrollCodeTTL = 5 * time.Minute

func (s *Server) handleCreateEnrollCode(w http.ResponseWriter, r *http.Request) {
	var payload model.EnrollRequest
	if !readStrictJSONBody(w, r, true, &payload) {
		return
	}

	created, err := s.store.CreateCode(r.Context(), payload.Label, model.DefaultDeviceGrants(), defaultEnrollCodeTTL)
	if err != nil {
		s.logger.Error("create enrollment code failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "failed to create enrollment code")
		return
	}

	grants := created.Grants
	if grants == nil {
		grants = []string{}
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, model.EnrollResponse{
		Code:            created.Code,
		Label:           created.Label,
		Grants:          grants,
		CreatedAt:       created.CreatedAt,
		ExpiresAt:       created.ExpiresAt,
		ServerURL:       s.advertisedURL,
		CertFingerprint: s.effectiveCertFingerprint(),
	})
}

func (s *Server) handleClaimEnrollCode(w http.ResponseWriter, r *http.Request) {
	if allowed, retryAfter := s.claimLimiter.allow(remoteIP(r)); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(max(retryAfter, 1)))
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}

	var payload model.EnrollClaimRequest
	if !readStrictJSONBody(w, r, false, &payload) {
		return
	}

	if strings.TrimSpace(payload.DisplayName) == "" {
		writeJSONError(w, http.StatusBadRequest, "display_name is required")
		return
	}
	if strings.TrimSpace(payload.Code) == "" {
		writeJSONError(w, http.StatusBadRequest, "code is required")
		return
	}

	claimed, err := s.store.ClaimCode(r.Context(), payload.Code, payload.DisplayName)
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrInvalidDisplayName):
			writeJSONError(w, http.StatusBadRequest, "display_name is required")
		case errors.Is(err, storage.ErrInvalidEnrollCode):
			writeJSONError(w, http.StatusBadRequest, "code is required")
		case errors.Is(err, storage.ErrEnrollCodeNotFound),
			errors.Is(err, storage.ErrEnrollCodeExpired),
			errors.Is(err, storage.ErrEnrollCodeClaimed):
			writeJSONError(w, http.StatusUnauthorized, "invalid or expired enrollment code")
		default:
			s.logger.Error("claim enrollment code failed", "error", err)
			writeJSONError(w, http.StatusInternalServerError, "failed to claim enrollment code")
		}
		return
	}

	grants := claimed.Device.Grants
	if grants == nil {
		grants = []string{}
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, model.EnrollClaimResponse{
		DeviceID:    claimed.Device.ID,
		DisplayName: claimed.Device.DisplayName,
		Token:       claimed.Token,
		Grants:      grants,
		CreatedAt:   claimed.Device.CreatedAt,
	})
}

func (s *Server) effectiveCertFingerprint() string {
	if s.configuredCertFingerprint != "" {
		return s.configuredCertFingerprint
	}
	return s.tlsCertFingerprint
}

func readStrictJSONBody(w http.ResponseWriter, r *http.Request, allowEmpty bool, target any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxQueryPatchBodyBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return false
	}
	if len(body) > maxQueryPatchBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		if allowEmpty {
			return true
		}
		writeJSONError(w, http.StatusBadRequest, "request body is required")
		return false
	}
	if bytes.Equal(trimmed, []byte("null")) {
		writeJSONError(w, http.StatusBadRequest, "invalid json payload: expected object")
		return false
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid json payload: %v", err))
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "invalid json payload: unexpected trailing data")
		return false
	}
	return true
}
