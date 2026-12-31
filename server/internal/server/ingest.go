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

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
)

const queueBackpressureRetrySeconds = 5

func (s *Server) ingestHandler() http.Handler {
	mux := http.NewServeMux()
	api := newQueryHumaAPI(mux)
	s.registerDebugFileUploadHumaOperations(api, huma.Middlewares{s.humaPublicDebugFileUploadAuth(api)})
	mux.HandleFunc("POST /api/{project_id}/envelope/", s.handleIngestEnvelope)
	mux.HandleFunc("POST /api/{project_id}/envelope", s.handleIngestEnvelope)
	mux.HandleFunc("OPTIONS /api/{project_id}/envelope/", s.handleIngestCORS)
	mux.HandleFunc("OPTIONS /api/{project_id}/envelope", s.handleIngestCORS)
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
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Sentry-Auth, Authorization")
	w.Header().Set("Access-Control-Max-Age", "86400")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleIngestEnvelope(w http.ResponseWriter, r *http.Request) {
	project, ok := s.cfg.FindProject(r.PathValue("project_id"))
	if !ok {
		if decision := s.ingressLimiter.allowInstanceRequest(); !decision.allowed {
			s.writeIngressRejection(w, "", knownContentLength(r.ContentLength), decision)
			return
		}
		s.recordIngestRejection("", rejectReasonUnknownProject, knownContentLength(r.ContentLength))
		writeJSONError(w, http.StatusNotFound, "project not found")
		return
	}
	if project.System {
		if decision := s.ingressLimiter.allowInstanceRequest(); !decision.allowed {
			s.writeIngressRejection(w, project.ID, knownContentLength(r.ContentLength), decision)
			return
		}
		s.recordIngestRejection(project.ID, rejectReasonUnauthorized, knownContentLength(r.ContentLength))
		writeJSONError(w, http.StatusUnauthorized, "invalid sentry dsn key")
		return
	}
	applyCORSResponseHeaders(w, r, project.AllowedOrigins)

	maxEnvelopeBytes := s.maxEnvelopeBytes()

	// A declared Content-Length over the limit is refused before the body is
	// read at all, so an oversized upload costs neither bandwidth nor time.
	// The streaming limit below still covers absent and dishonest lengths.
	if r.ContentLength > maxEnvelopeBytes {
		s.recordIngestRejection(project.ID, rejectReasonContentLength, knownContentLength(r.ContentLength))
		writeJSONError(w, http.StatusRequestEntityTooLarge, "envelope exceeds maximum allowed size")
		return
	}

	ingressAttempt, ingressDecision := s.ingressLimiter.beginRequest(r, project.ID, r.ContentLength)
	if !ingressDecision.allowed {
		s.writeIngressRejection(w, project.ID, knownContentLength(r.ContentLength), ingressDecision)
		return
	}
	defer ingressAttempt.finish()

	if pauseDecision, paused := s.incidentControl.checkProjectPaused(project.ID); paused {
		s.writeProjectPausedRejection(w, project.ID, knownContentLength(r.ContentLength), pauseDecision)
		return
	}

	mode := project.EffectiveIngestMode()
	var identity *VerifiedIngestIdentity
	if mode != config.IngestPolicyModePublic {
		var authErr *ingestAuthError
		identity, authErr = s.ingestAuth.authenticateHeader(project, r)
		if authErr != nil {
			s.writeIngestAuthError(w, project.ID, mode, knownContentLength(r.ContentLength), authErr)
			return
		}
		r = r.WithContext(ContextWithIngestIdentity(r.Context(), identity))

		if s.incidentControl.isSenderBlocked(project.ID, identity) {
			ingressAttempt.refundPreDecode()
			s.writeSenderBlockedRejection(w, project.ID, knownContentLength(r.ContentLength))
			return
		}
	}

	subjectAttempt, subjectDecision := s.subjectQuotas.beginRequest(project.ID, identity, r.ContentLength)
	if !subjectDecision.allowed {
		if subjectDecision.authError == nil {
			ingressAttempt.refundPreDecode()
		}
		s.writeSubjectQuotaRejection(w, project.ID, mode, knownContentLength(r.ContentLength), subjectDecision)
		return
	}
	defer subjectAttempt.finish()

	// The reservation is claimed as the body is read, not after, and is held
	// from here until storage has taken the envelope. Released on every
	// rejection path below, and otherwise handed to the ingest worker alongside
	// the decoded envelope.
	bodyReader := ingressAttempt.wrapBody(subjectAttempt.wrapBody(r.Body))
	rawBody, bytesRead, reservation, reason, err := s.readReservedBody(bodyReader, maxEnvelopeBytes, project.ID, r.ContentLength)
	if reason != "" {
		s.writeBudgetRejection(w, project.ID, reason, max(bytesRead, knownContentLength(r.ContentLength)))
		return
	}
	if err != nil {
		rejectedBytes := max(bytesRead, knownContentLength(r.ContentLength))
		var subjectErr *subjectQuotaLimitError
		var ingressErr *ingressLimitError
		switch {
		case errors.As(err, &subjectErr):
			s.writeSubjectQuotaRejection(w, project.ID, mode, max(rejectedBytes, subjectErr.bytesRead), subjectErr.decision)
		case errors.As(err, &ingressErr):
			s.writeIngressRejection(w, project.ID, max(rejectedBytes, ingressErr.bytesRead), ingressErr.decision)
		case errors.Is(err, protocol.ErrEnvelopeTooLarge):
			s.recordIngestRejection(project.ID, rejectReasonBodyTooLarge, rejectedBytes)
			writeJSONError(w, http.StatusRequestEntityTooLarge, "envelope exceeds maximum allowed size")
		case isReadDeadlineExceeded(err):
			s.recordIngestRejection(project.ID, rejectReasonBodyTimeout, rejectedBytes)
			writeJSONError(w, http.StatusRequestTimeout, "timed out reading request body")
		default:
			s.recordIngestRejection(project.ID, rejectReasonDecodeFailed, rejectedBytes)
			writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		}
		return
	}
	releaseReservation := true
	defer func() {
		if releaseReservation {
			reservation.release()
		}
	}()

	contentEncoding := r.Header.Get("Content-Encoding")
	body := rawBody
	decompressed := false

	if mode == config.IngestPolicyModePublic {
		publicKey := protocol.ExtractPublicKey(r, "")
		if publicKey == "" {
			// The DSN is only in the envelope header, so the payload must be
			// decompressed before the request can be authenticated.
			body, err = s.decompressForIngest(rawBody, contentEncoding, reservation, maxEnvelopeBytes)
			if err != nil {
				s.writeIngestDecodeError(w, project.ID, r.URL.Path, int64(len(rawBody)), err)
				return
			}
			decompressed = true
			publicKey = protocol.ExtractPublicKey(r, protocol.PeekEnvelopeDSN(body))
		}

		if !protocol.AuthenticateProject(project, publicKey) {
			s.recordIngestRejection(project.ID, rejectReasonUnauthorized, max(int64(len(rawBody)), int64(len(body))))
			writeJSONError(w, http.StatusUnauthorized, "invalid sentry dsn key")
			return
		}
		identity = s.ingestAuth.publicIdentity(project)
		r = r.WithContext(ContextWithIngestIdentity(r.Context(), identity))
	}

	// When authenticated via request headers (X-Sentry-Auth or Authorization),
	// decompression is deferred until after authentication so an
	// unauthenticated peer never pays for it.
	if !decompressed {
		body, err = s.decompressForIngest(rawBody, contentEncoding, reservation, maxEnvelopeBytes)
		if err != nil {
			s.writeIngestDecodeError(w, project.ID, r.URL.Path, int64(len(rawBody)), err)
			return
		}
	}

	envelopeBytes := max(int64(len(rawBody)), int64(len(body)))
	ingestNow := s.metricContractNow()
	decoded, err := protocol.DecodeEnvelopeWithCategoriesAt(
		project,
		body,
		"",
		maxEnvelopeBytes,
		s.maxAttachmentBytes(),
		s.envelopeShapeLimits(),
		s.categoryPolicies[project.ID],
		ingestNow,
	)
	if err != nil {
		s.writeIngestDecodeError(w, project.ID, r.URL.Path, envelopeBytes, err)
		return
	}

	if scopeErr := identity.checkEnvelopeScopes(decoded); scopeErr != nil {
		s.writeIngestAuthError(w, project.ID, mode, envelopeBytes, scopeErr)
		return
	}

	if violation := validateReservedMetricNamespace(decoded.Metrics); violation != nil {
		s.writeMetricContractRejection(w, project.ID, envelopeBytes, violation)
		return
	}

	if violation := s.metricContracts.validateSchema(project.ID, decoded.Metrics, ingestNow); violation != nil {
		s.writeMetricContractRejection(w, project.ID, envelopeBytes, violation)
		return
	}

	// Charged on the larger of wire and decompressed size, matching the
	// reservation. Charging only the decompressed size would let a peer evade
	// bytes_per_sec entirely: Go's zlib reader stops at the stream checksum
	// without requiring the underlying bytes to be consumed, so a tiny valid
	// stream followed by megabytes of trailing data decodes fine and would be
	// billed for the tiny part.
	s.admitWithAnomalyQuarantine(r.Context(), w, project, decoded, envelopeBytes, func() bool {
		admitted := false
		if violation := s.metricContracts.admitSeries(project.ID, decoded.Metrics, func() bool {
			if s.acceptDecodedEnvelope(w, project, identity, subjectAttempt, decoded, envelopeBytes, reservation) {
				releaseReservation = false
				admitted = true
				return true
			}
			return false
		}); violation != nil {
			s.writeMetricContractRejection(w, project.ID, envelopeBytes, violation)
			return false
		}
		return admitted
	})
}

// decompressForIngest decompresses a request body and raises the caller's byte
// reservation to the decompressed size, so a small compressed body cannot expand
// into unbudgeted memory.
func (s *Server) decompressForIngest(
	rawBody []byte,
	contentEncoding string,
	reservation *budgetReservation,
	maxEnvelopeBytes int64,
) ([]byte, error) {
	decompressed, err := protocol.DecompressBody(rawBody, contentEncoding, maxEnvelopeBytes)
	if err != nil {
		return nil, err
	}
	if reason := reservation.grow(int64(len(decompressed))); reason != "" {
		return nil, &budgetExceededError{
			reason: reason,
			bytes:  max(int64(len(rawBody)), int64(len(decompressed))),
		}
	}
	return decompressed, nil
}

// acceptDecodedEnvelope rate-limits and enqueues a decoded envelope. It reports
// whether ownership of reservation passed to the ingest pipeline; when it
// returns false the caller releases the reservation.
func (s *Server) acceptDecodedEnvelope(
	w http.ResponseWriter,
	project config.ProjectConfig,
	identity *VerifiedIngestIdentity,
	subjectAttempt *subjectQuotaAttempt,
	decoded *model.DecodedEnvelope,
	envelopeBytes int64,
	reservation *budgetReservation,
) bool {
	if s.diskBudgetExceeded() {
		s.droppedOnBackpressure.Add(1)
		s.recordIngestRejection(project.ID, rejectReasonDiskBudget, envelopeBytes)
		w.Header().Set("Retry-After", strconv.Itoa(diskBackpressureRetrySeconds))
		w.Header().Set("X-Sentry-Rate-Limits", strconv.Itoa(diskBackpressureRetrySeconds)+"::project")
		writeJSONError(w, http.StatusTooManyRequests, "disk budget exhausted")
		return false
	}

	isolationReservation, allowed := s.reserveProjectIsolation(w, project.ID, decoded, envelopeBytes)
	if !allowed {
		return false
	}
	releaseIsolation := true
	defer func() {
		if releaseIsolation {
			isolationReservation.release()
		}
	}()

	subjectDecision, sharedDecision := s.subjectQuotas.allowDecoded(
		project.ID,
		identity,
		subjectAttempt,
		decoded,
		func() rateLimitDecision {
			return s.limiter.allow(project.ID, decoded, envelopeBytes)
		},
	)
	if !subjectDecision.allowed {
		s.writeSubjectQuotaRejection(w, project.ID, project.EffectiveIngestMode(), envelopeBytes, subjectDecision)
		return false
	}
	if !sharedDecision.allowed {
		s.droppedOnBackpressure.Add(1)
		reason := rejectReasonRateLimit
		if sharedDecision.batchOversize {
			reason = rejectReasonRateLimitOversize
		}
		s.recordIngestRejection(project.ID, reason, envelopeBytes)
		w.Header().Set("Retry-After", strconv.Itoa(sharedDecision.retryAfter))
		w.Header().Set("X-Sentry-Rate-Limits", sharedDecision.sentryHeader())
		if sharedDecision.batchOversize {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "batch exceeds the project's rate limit burst capacity")
			return false
		}
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return false
	}

	if !s.enqueueEnvelope(queuedEnvelope{
		envelope:             decoded,
		reservation:          reservation,
		isolationReservation: isolationReservation,
	}) {
		s.droppedOnBackpressure.Add(1)
		s.recordIngestRejection(project.ID, rejectReasonQueueFull, envelopeBytes)
		w.Header().Set("Retry-After", strconv.Itoa(queueBackpressureRetrySeconds))
		w.Header().Set("X-Sentry-Rate-Limits", strconv.Itoa(queueBackpressureRetrySeconds)+"::project")
		writeJSONError(w, http.StatusTooManyRequests, "ingest queue full")
		return false
	}
	releaseIsolation = false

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
		return true
	}
	_, _ = w.Write([]byte("{}\n"))
	return true
}

// budgetExceededError marks a failure caused by an exhausted ingest byte budget
// rather than by a malformed payload, so the handler answers 429 instead of 400.
type budgetExceededError struct {
	reason string
	bytes  int64
}

func (e *budgetExceededError) Error() string {
	return "ingest byte budget exhausted: " + e.reason
}

// writeIngestDecodeError answers a decompression or decoding failure, keeping
// budget exhaustion distinguishable from a client payload error.
func (s *Server) writeIngestDecodeError(w http.ResponseWriter, projectID, path string, rejectedBytes int64, err error) {
	var budgetErr *budgetExceededError
	if errors.As(err, &budgetErr) {
		s.writeBudgetRejection(w, projectID, budgetErr.reason, max(budgetErr.bytes, rejectedBytes))
		return
	}
	if errors.Is(err, protocol.ErrCategoryDisallowed) {
		s.recordIngestRejection(projectID, rejectReasonCategoryDisallowed, rejectedBytes)
		// Never log client IP addresses on ingest requests.
		s.logger.Debug("rejected sentry ingest payload due to category policy", "project_id", projectID, "path", path, "error", err)
		writeJSONError(w, http.StatusForbidden, protocol.ErrCategoryDisallowed.Error())
		return
	}
	if errors.Is(err, protocol.ErrMetricContractViolation) {
		s.logger.Debug("rejected metric contract payload", "project_id", projectID, "path", path, "error", err)
		s.recordIngestRejection(projectID, rejectReasonMetricContractViolation, rejectedBytes)
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordIngestRejection(projectID, rejectReasonDecodeFailed, rejectedBytes)
	s.writeProtocolError(w, projectID, path, err)
}

// writeBudgetRejection answers a request that could not be admitted because an
// ingest byte budget was exhausted.
func (s *Server) writeBudgetRejection(w http.ResponseWriter, projectID, reason string, rejectedBytes int64) {
	s.droppedOnBackpressure.Add(1)
	s.recordIngestRejection(projectID, reason, rejectedBytes)
	w.Header().Set("Retry-After", strconv.Itoa(queueBackpressureRetrySeconds))
	w.Header().Set("X-Sentry-Rate-Limits", strconv.Itoa(queueBackpressureRetrySeconds)+"::project")
	writeJSONError(w, http.StatusTooManyRequests, "ingest capacity exhausted")
}

func (s *Server) writeProtocolError(w http.ResponseWriter, projectID, path string, err error) {
	// Never log client IP addresses on ingest requests.
	s.logger.Debug("rejected sentry ingest payload", "project_id", projectID, "path", path, "error", err)

	switch {
	case errors.Is(err, protocol.ErrEnvelopeTooLarge),
		errors.Is(err, protocol.ErrAttachmentTooLarge),
		errors.Is(err, protocol.ErrAttachmentsTooLarge),
		errors.Is(err, protocol.ErrTooManyItems),
		errors.Is(err, protocol.ErrTooManyRecords),
		errors.Is(err, protocol.ErrTooManyJSONNodes):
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

// ingestReadChunkBytes is how much reservation the reader claims ahead of the
// bytes it is about to read. It bounds how far any single connection can run
// ahead of the admission budget.
const ingestReadChunkBytes = 64 << 10

// ingestInitialStreamReadBytes bounds the initial speculative wire-byte
// reservation for unknown-length (chunked) bodies so a small or stalled stream
// does not lock a full 64 KiB read chunk out of shared byte buckets. Active
// large streams ramp exponentially up to ingestReadChunkBytes as full reads
// arrive.
const ingestInitialStreamReadBytes = 4 << 10

func nextStreamReadWindow(currentWindow, requested int64) int64 {
	if currentWindow <= 0 {
		currentWindow = ingestInitialStreamReadBytes
	}
	return min(requested, currentWindow, int64(ingestReadChunkBytes))
}

func advanceStreamReadWindow(currentWindow, granted, bytesRead int64) int64 {
	if currentWindow <= 0 {
		currentWindow = ingestInitialStreamReadBytes
	}
	if bytesRead == granted && granted == currentWindow && currentWindow < int64(ingestReadChunkBytes) {
		return min(currentWindow*2, int64(ingestReadChunkBytes))
	}
	return currentWindow
}

// readReservedBody reads a request body while holding a byte reservation that
// grows to cover it, and returns that reservation to the caller.
//
// Reserving after the read would defeat the budget: the allocation it is meant
// to bound would already have happened, so concurrent peers could hold
// maxIngestConnections x maxEnvelopeBytes of bodies — orders of magnitude past
// the configured limit — before any of them was refused. The body is also read
// before the request can be authenticated, since a self-authenticated envelope
// carries its DSN in the payload, so these are bytes an unauthenticated peer
// can make the server allocate.
//
// A declared Content-Length is reserved up front, so a body that cannot fit is
// refused without reading any of it. Absent or dishonest lengths grow one chunk
// at a time, and the reservation is always claimed before the bytes it covers
// are read.
func (s *Server) readReservedBody(
	body io.Reader,
	maxBytes int64,
	projectID string,
	declaredLength int64,
) (rawBody []byte, bytesRead int64, reservation *budgetReservation, rejectReason string, err error) {
	if body == nil {
		reservation, rejectReason = s.budget.reserve(projectID, 0)
		return nil, 0, reservation, rejectReason, nil
	}

	// A declared length is reserved exactly, never rounded up. Config
	// validation permits max_envelope_bytes to equal the inflight budgets
	// precisely so an envelope at the size limit is servable, so reserving even
	// one byte more would refuse the largest envelope the configuration
	// explicitly allows. Overflow past the limit is instead detected with a
	// one-byte probe that needs no reservation at all.
	// Capped by maxBytes in both cases: a configuration with an envelope limit
	// below one chunk is valid, and reserving a whole chunk for an undeclared
	// length would refuse every chunked request on an idle server.
	initial := min(int64(ingestReadChunkBytes), maxBytes)
	if declaredLength > 0 {
		initial = min(declaredLength, maxBytes)
	}

	reservation, rejectReason = s.budget.reserve(projectID, initial)
	if rejectReason != "" {
		return nil, 0, nil, rejectReason, nil
	}

	reserved := initial
	buf := make([]byte, 0, initial)

	// A reader may legally return (0, nil); give up rather than spin if one
	// does so repeatedly.
	emptyReads := 0
	const maxEmptyReads = 128

	for {
		if int64(len(buf)) == reserved {
			// The reservation is full. Probe a single byte off-reservation to
			// learn whether the body actually continues before claiming more:
			// a body that ends exactly at its declared length must not reserve
			// past it, which is what lets max_envelope_bytes equal the inflight
			// budgets. One byte in flight per connection is not amplifiable.
			var probe [1]byte
			read, readErr := body.Read(probe[:])
			if read == 0 {
				if readErr != nil {
					if errors.Is(readErr, io.EOF) {
						break
					}
					reservation.release()
					return nil, int64(len(buf)), nil, "", readErr
				}
				emptyReads++
				if emptyReads >= maxEmptyReads {
					reservation.release()
					return nil, int64(len(buf)), nil, "", io.ErrNoProgress
				}
				continue
			}

			// The body continues, so it is either larger than it declared or
			// had no declared length at all.
			if reserved >= maxBytes {
				reservation.release()
				return nil, int64(len(buf)) + 1, nil, "", protocol.ErrEnvelopeTooLarge
			}
			want := min(reserved+ingestReadChunkBytes, maxBytes)
			if rejectReason = reservation.grow(want); rejectReason != "" {
				reservation.release()
				return nil, int64(len(buf)) + 1, nil, rejectReason, nil
			}
			reserved = want

			grown := make([]byte, len(buf), reserved)
			copy(grown, buf)
			buf = append(grown, probe[0])
			emptyReads = 0
			continue
		}

		read, readErr := body.Read(buf[len(buf):reserved])
		buf = buf[:int64(len(buf))+int64(read)]
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			reservation.release()
			return nil, int64(len(buf)), nil, "", readErr
		}
		if read == 0 {
			emptyReads++
			if emptyReads >= maxEmptyReads {
				reservation.release()
				return nil, int64(len(buf)), nil, "", io.ErrNoProgress
			}
			continue
		}
		emptyReads = 0
	}

	// Oversized bodies are caught by the probe above; this is a guard against a
	// reader that overfilled the buffer it was given.
	if int64(len(buf)) > maxBytes {
		reservation.release()
		return nil, int64(len(buf)), nil, "", protocol.ErrEnvelopeTooLarge
	}
	return buf, int64(len(buf)), reservation, "", nil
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
