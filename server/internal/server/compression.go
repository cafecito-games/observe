// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"compress/gzip"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const defaultGzipMinBytes = 1024

type compressionDecision uint8

const (
	decisionPending compressionDecision = iota
	decisionCompress
	decisionBypass
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		writer, err := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		if err != nil {
			panic(err)
		}
		return writer
	},
}

func acquireGzipWriter(dst io.Writer) *gzip.Writer {
	writer := gzipWriterPool.Get().(*gzip.Writer)
	writer.Reset(dst)
	return writer
}

func releaseGzipWriter(writer *gzip.Writer) {
	if writer == nil {
		return
	}
	writer.Reset(io.Discard)
	gzipWriterPool.Put(writer)
}

func gzipResponseMiddleware(next http.Handler) http.Handler {
	return gzipResponseMiddlewareWithMinBytes(next, defaultGzipMinBytes)
}

func gzipResponseMiddlewareWithMinBytes(next http.Handler, minBytes int) http.Handler {
	if minBytes <= 0 {
		minBytes = defaultGzipMinBytes
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shouldBypassCompressionRequest(r) {
			next.ServeHTTP(w, r)
			return
		}

		ensureVaryAcceptEncoding(w.Header())

		if r.Method == http.MethodHead || !acceptsGzip(r.Header) {
			next.ServeHTTP(w, r)
			return
		}

		gzWriter := &gzipResponseWriter{
			ResponseWriter: w,
			minBytes:       minBytes,
		}
		defer gzWriter.release()

		next.ServeHTTP(gzWriter, r)
		gzWriter.finish()
	})
}

func shouldBypassCompressionRequest(r *http.Request) bool {
	if r == nil {
		return true
	}
	if strings.TrimSpace(r.Header.Get("Upgrade")) != "" {
		return true
	}
	if r.URL == nil {
		return false
	}
	switch r.URL.Path {
	case "/v1/logs/tail", "/loki/api/v1/tail":
		return true
	}
	return isAttachmentDownloadPath(r.URL.Path)
}

func isAttachmentDownloadPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/v1/events/")
	if !ok {
		return false
	}
	eventID, remainder, found := strings.Cut(rest, "/attachments/")
	return found && eventID != "" && remainder != "" && !strings.Contains(eventID, "/")
}

func acceptsGzip(header http.Header) bool {
	values := header.Values("Accept-Encoding")
	if len(values) == 0 {
		return false
	}

	gzipExplicit := false
	gzipQuality := 0.0
	wildcardExplicit := false
	wildcardQuality := 0.0

	for _, rawHeader := range values {
		for item := range strings.SplitSeq(rawHeader, ",") {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}

			coding, params, hasParams := strings.Cut(trimmed, ";")
			coding = strings.ToLower(strings.TrimSpace(coding))
			if coding != "gzip" && coding != "*" {
				continue
			}

			quality := 1.0
			if hasParams {
				parsedQuality, ok := parseAcceptEncodingQuality(params)
				if !ok {
					continue
				}
				quality = parsedQuality
			}

			if coding == "gzip" {
				gzipExplicit = true
				if quality > gzipQuality {
					gzipQuality = quality
				}
			} else {
				wildcardExplicit = true
				if quality > wildcardQuality {
					wildcardQuality = quality
				}
			}
		}
	}

	if gzipExplicit {
		return gzipQuality > 0
	}
	if wildcardExplicit {
		return wildcardQuality > 0
	}
	return false
}

func parseAcceptEncodingQuality(params string) (float64, bool) {
	quality := 1.0
	for part := range strings.SplitSeq(params, ";") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		key, rawValue, hasEquals := strings.Cut(trimmed, "=")
		if !hasEquals {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(key), "q") {
			continue
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(rawValue), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < 0 || parsed > 1 {
			return 0, false
		}
		quality = parsed
	}
	return quality, true
}

func ensureVaryAcceptEncoding(header http.Header) {
	for _, existing := range header.Values("Vary") {
		for token := range strings.SplitSeq(existing, ",") {
			trimmed := strings.TrimSpace(token)
			if strings.EqualFold(trimmed, "Accept-Encoding") || trimmed == "*" {
				return
			}
		}
	}
	header.Add("Vary", "Accept-Encoding")
}

func shouldBypassCompressionResponse(statusCode int, header http.Header) bool {
	if statusCode >= 100 && statusCode < 200 {
		return true
	}
	if statusCode == http.StatusNoContent || statusCode == http.StatusNotModified {
		return true
	}
	if strings.TrimSpace(header.Get("Content-Encoding")) != "" {
		return true
	}
	if isAttachmentDisposition(header.Get("Content-Disposition")) {
		return true
	}
	if contentType := strings.TrimSpace(header.Get("Content-Type")); contentType != "" {
		if isNonCompressibleContentType(contentType) {
			return true
		}
	}
	return false
}

func isAttachmentDisposition(disposition string) bool {
	trimmed := strings.TrimSpace(disposition)
	if trimmed == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(trimmed)
	if err == nil {
		return strings.EqualFold(mediaType, "attachment")
	}
	dispositionType, _, _ := strings.Cut(trimmed, ";")
	return strings.EqualFold(strings.TrimSpace(dispositionType), "attachment")
}

func isNonCompressibleContentType(rawContentType string) bool {
	mediaType, _, err := mime.ParseMediaType(rawContentType)
	if err != nil {
		beforeSemicolon, _, _ := strings.Cut(rawContentType, ";")
		mediaType = strings.ToLower(strings.TrimSpace(beforeSemicolon))
	}
	if mediaType == "" {
		return false
	}

	if strings.HasPrefix(mediaType, "image/") ||
		strings.HasPrefix(mediaType, "video/") ||
		strings.HasPrefix(mediaType, "audio/") {
		return true
	}

	switch mediaType {
	case "text/event-stream",
		"application/octet-stream",
		"application/gzip",
		"application/x-gzip",
		"application/zstd",
		"application/x-zstd",
		"application/zip",
		"application/x-zip-compressed",
		"application/x-bzip2",
		"application/x-xz",
		"application/x-7z-compressed",
		"application/x-rar-compressed",
		"application/br",
		"application/brotli",
		"application/pdf",
		"application/wasm",
		"font/woff",
		"font/woff2":
		return true
	default:
		return false
	}
}

func detectContentType(buffered, payload []byte) string {
	if len(buffered) == 0 {
		return http.DetectContentType(payload)
	}
	var sample [512]byte
	copied := copy(sample[:], buffered)
	if copied < len(sample) {
		copied += copy(sample[copied:], payload)
	}
	return http.DetectContentType(sample[:copied])
}

type gzipResponseWriter struct {
	http.ResponseWriter
	minBytes    int
	decision    compressionDecision
	statusCode  int
	wroteHeader bool
	buffer      []byte
	gzipWriter  *gzip.Writer
}

var _ http.Flusher = (*gzipResponseWriter)(nil)

func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *gzipResponseWriter) WriteHeader(statusCode int) {
	if statusCode >= 100 && statusCode < 200 {
		w.ResponseWriter.WriteHeader(statusCode)
		return
	}
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.statusCode = statusCode

	if w.decision == decisionBypass {
		w.ResponseWriter.WriteHeader(statusCode)
		return
	}
	if w.decision == decisionPending && shouldBypassCompressionResponse(statusCode, w.Header()) {
		w.decision = decisionBypass
		w.ResponseWriter.WriteHeader(statusCode)
	}
}

func (w *gzipResponseWriter) Write(payload []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}

	switch w.decision {
	case decisionBypass:
		return w.ResponseWriter.Write(payload)
	case decisionCompress:
		return w.gzipWriter.Write(payload)
	}

	if len(payload) == 0 {
		return 0, nil
	}

	if len(w.buffer)+len(payload) < w.minBytes {
		w.buffer = append(w.buffer, payload...)
		return len(payload), nil
	}

	if w.Header().Get("Content-Type") == "" {
		sniffed := detectContentType(w.buffer, payload)
		if isNonCompressibleContentType(sniffed) {
			if err := w.commitBypass(); err != nil {
				return 0, err
			}
			return w.ResponseWriter.Write(payload)
		}
		w.Header().Set("Content-Type", sniffed)
	}

	if err := w.commitCompress(); err != nil {
		return 0, err
	}
	return w.gzipWriter.Write(payload)
}

func (w *gzipResponseWriter) Flush() {
	switch w.decision {
	case decisionPending:
		_ = w.commitBypass()
		if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
			flusher.Flush()
		}
	case decisionBypass:
		if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
			flusher.Flush()
		}
	case decisionCompress:
		if w.gzipWriter != nil {
			_ = w.gzipWriter.Flush()
		}
		if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
			flusher.Flush()
		}
	}
}

func (w *gzipResponseWriter) commitBypass() error {
	if w.decision != decisionPending {
		return nil
	}
	w.decision = decisionBypass
	if w.wroteHeader {
		w.ResponseWriter.WriteHeader(w.statusCode)
	}
	if len(w.buffer) > 0 {
		buffered := w.buffer
		w.buffer = nil
		_, err := w.ResponseWriter.Write(buffered)
		return err
	}
	return nil
}

func (w *gzipResponseWriter) commitCompress() error {
	if w.decision != decisionPending {
		return nil
	}
	w.decision = decisionCompress
	header := w.Header()
	header.Del("Content-Length")
	header.Set("Content-Encoding", "gzip")
	ensureVaryAcceptEncoding(header)

	statusCode := w.statusCode
	if statusCode == 0 {
		statusCode = http.StatusOK
	}
	w.ResponseWriter.WriteHeader(statusCode)

	writer := acquireGzipWriter(w.ResponseWriter)
	w.gzipWriter = writer
	if len(w.buffer) > 0 {
		buffered := w.buffer
		w.buffer = nil
		if _, err := writer.Write(buffered); err != nil {
			return err
		}
	}
	return nil
}

func (w *gzipResponseWriter) finish() {
	switch w.decision {
	case decisionPending:
		_ = w.commitBypass()
	case decisionCompress:
		if w.gzipWriter != nil {
			_ = w.gzipWriter.Close()
			releaseGzipWriter(w.gzipWriter)
			w.gzipWriter = nil
		}
	}
}

func (w *gzipResponseWriter) release() {
	if w.gzipWriter != nil {
		releaseGzipWriter(w.gzipWriter)
		w.gzipWriter = nil
	}
}
