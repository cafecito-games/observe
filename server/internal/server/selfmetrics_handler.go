// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"net/http"

	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

// handleSelfMetrics renders the in-process self-telemetry registry in
// Prometheus text exposition format 0.0.4. It is mounted on the Query listener
// behind the existing Query bearer token. In archive/offline mode the registry
// is empty and this handler returns HTTP 200 with an empty body.
func (s *Server) handleSelfMetrics(w http.ResponseWriter, _ *http.Request) {
	var buf bytes.Buffer
	if s != nil && s.selfMetrics != nil {
		if err := selfmetrics.WritePrometheusText(&buf, s.selfMetrics); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	w.Header().Set("Content-Type", selfmetrics.PrometheusTextContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if buf.Len() > 0 {
		_, _ = w.Write(buf.Bytes())
	}
}
