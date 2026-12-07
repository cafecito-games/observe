// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/protocol"
)

const queueBackpressureRetrySeconds = 5

func (s *Server) ingestHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/{project_id}/envelope/", s.handleIngestEnvelope)
	mux.HandleFunc("POST /api/{project_id}/envelope", s.handleIngestEnvelope)
	mux.HandleFunc("OPTIONS /api/{project_id}/envelope/", s.handleIngestCORS)
	mux.HandleFunc("OPTIONS /api/{project_id}/envelope", s.handleIngestCORS)
	mux.HandleFunc("POST /api/{project_id}/store/", s.handleIngestStore)
	mux.HandleFunc("POST /api/{project_id}/store", s.handleIngestStore)
	mux.HandleFunc("OPTIONS /api/{project_id}/store/", s.handleIngestCORS)
	mux.HandleFunc("OPTIONS /api/{project_id}/store", s.handleIngestCORS)
	return mux
}

func (s *Server) handleIngestCORS(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.FindProject(r.PathValue("project_id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "project not found")
		return
	}

	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		w.Header().Set("Allow", "POST, OPTIONS")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	allowedOrigin, matched := matchAllowedOrigin(project.AllowedOrigins, origin)
	if !matched {
		writeJSONError(w, http.StatusForbidden, "origin not allowed")
		return
	}

	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Sentry-Auth")
	w.Header().Set("Access-Control-Max-Age", "86400")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleIngestEnvelope(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.FindProject(r.PathValue("project_id"))
	if !ok {
		s.store.RecordRejectedEnvelope()
		writeJSONError(w, http.StatusNotFound, "project not found")
		return
	}
	applyCORSResponseHeaders(w, r, project.AllowedOrigins)

	maxEnvelopeBytes := s.maxEnvelopeBytes()
	rawBody, err := readBoundedBody(r.Body, maxEnvelopeBytes)
	if err != nil {
		s.store.RecordRejectedEnvelope()
		if errors.Is(err, protocol.ErrEnvelopeTooLarge) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "envelope exceeds maximum allowed size")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	contentEncoding := r.Header.Get("Content-Encoding")
	bodyToDecode := rawBody
	encodingToPass := contentEncoding

	publicKey := protocol.ExtractPublicKey(r, "")
	if publicKey == "" {
		decompressed, decompErr := protocol.DecompressBody(rawBody, contentEncoding, maxEnvelopeBytes)
		if decompErr != nil {
			s.store.RecordRejectedEnvelope()
			s.writeProtocolError(w, project.ID, r.URL.Path, decompErr)
			return
		}
		bodyToDecode = decompressed
		encodingToPass = ""
		publicKey = protocol.ExtractPublicKey(r, protocol.PeekEnvelopeDSN(decompressed))
	}

	if !protocol.AuthenticateProject(project, publicKey) {
		s.store.RecordRejectedEnvelope()
		writeJSONError(w, http.StatusUnauthorized, "invalid sentry dsn key")
		return
	}

	decoded, err := protocol.DecodeEnvelope(
		project,
		bodyToDecode,
		encodingToPass,
		maxEnvelopeBytes,
		s.maxAttachmentBytes(),
	)
	if err != nil {
		s.store.RecordRejectedEnvelope()
		s.writeProtocolError(w, project.ID, r.URL.Path, err)
		return
	}

	s.acceptDecodedEnvelope(w, project, decoded)
}

func (s *Server) handleIngestStore(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.FindProject(r.PathValue("project_id"))
	if !ok {
		s.store.RecordRejectedEnvelope()
		writeJSONError(w, http.StatusNotFound, "project not found")
		return
	}
	applyCORSResponseHeaders(w, r, project.AllowedOrigins)

	publicKey := protocol.ExtractPublicKey(r, "")
	if !protocol.AuthenticateProject(project, publicKey) {
		s.store.RecordRejectedEnvelope()
		writeJSONError(w, http.StatusUnauthorized, "invalid sentry dsn key")
		return
	}

	maxEnvelopeBytes := s.maxEnvelopeBytes()
	rawBody, err := readBoundedBody(r.Body, maxEnvelopeBytes)
	if err != nil {
		s.store.RecordRejectedEnvelope()
		if errors.Is(err, protocol.ErrEnvelopeTooLarge) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "envelope exceeds maximum allowed size")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}

	decoded, err := protocol.DecodeStoreEvent(
		project,
		rawBody,
		r.Header.Get("Content-Encoding"),
		maxEnvelopeBytes,
	)
	if err != nil {
		s.store.RecordRejectedEnvelope()
		s.writeProtocolError(w, project.ID, r.URL.Path, err)
		return
	}

	s.acceptDecodedEnvelope(w, project, decoded)
}

func (s *Server) acceptDecodedEnvelope(w http.ResponseWriter, project config.ProjectConfig, decoded *model.DecodedEnvelope) {
	if decision := s.limiter.allow(project.ID, decoded); !decision.allowed {
		s.droppedOnBackpressure.Add(1)
		s.store.RecordRejectedEnvelope()
		w.Header().Set("Retry-After", strconv.Itoa(decision.retryAfter))
		w.Header().Set("X-Sentry-Rate-Limits", decision.sentryHeader())
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}

	if !s.enqueueEnvelope(decoded) {
		s.droppedOnBackpressure.Add(1)
		s.store.RecordRejectedEnvelope()
		w.Header().Set("Retry-After", strconv.Itoa(queueBackpressureRetrySeconds))
		w.Header().Set("X-Sentry-Rate-Limits", strconv.Itoa(queueBackpressureRetrySeconds)+"::project")
		writeJSONError(w, http.StatusTooManyRequests, "ingest queue full")
		return
	}

	if decoded.UnknownItems > 0 {
		s.logger.Debug(
			"ignored unknown sentry envelope items",
			"project_id", project.ID,
			"unknown_items", decoded.UnknownItems,
		)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if decoded.EventID != "" {
		_ = json.NewEncoder(w).Encode(struct {
			ID string `json:"id"`
		}{ID: decoded.EventID})
		return
	}
	_, _ = w.Write([]byte("{}\n"))
}

func (s *Server) writeProtocolError(w http.ResponseWriter, projectID, path string, err error) {
	// Never log client IP addresses on ingest requests.
	s.logger.Debug("rejected sentry ingest payload", "project_id", projectID, "path", path, "error", err)

	switch {
	case errors.Is(err, protocol.ErrEnvelopeTooLarge), errors.Is(err, protocol.ErrAttachmentTooLarge):
		writeJSONError(w, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, protocol.ErrUnsupportedEncoding):
		writeJSONError(w, http.StatusUnsupportedMediaType, err.Error())
	default:
		writeJSONError(w, http.StatusBadRequest, err.Error())
	}
}

func readBoundedBody(body io.Reader, maxBytes int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, protocol.ErrEnvelopeTooLarge
	}
	return data, nil
}

func applyCORSResponseHeaders(w http.ResponseWriter, r *http.Request, allowedOrigins []string) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return
	}
	if allowed, ok := matchAllowedOrigin(allowedOrigins, origin); ok {
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Origin", allowed)
	}
}

func matchAllowedOrigin(allowedOrigins []string, origin string) (string, bool) {
	for _, candidate := range allowedOrigins {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			continue
		}
		if trimmed == "*" {
			return "*", true
		}
		if strings.EqualFold(trimmed, origin) {
			return origin, true
		}
	}
	return "", false
}
