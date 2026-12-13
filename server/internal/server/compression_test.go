// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestAcceptsGzip(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		headers  []string
		expected bool
	}{
		{
			name:     "missing header",
			headers:  nil,
			expected: false,
		},
		{
			name:     "empty header",
			headers:  []string{""},
			expected: false,
		},
		{
			name:     "simple gzip",
			headers:  []string{"gzip"},
			expected: true,
		},
		{
			name:     "case insensitive gzip",
			headers:  []string{"GZIP"},
			expected: true,
		},
		{
			name:     "comma separated list with gzip",
			headers:  []string{"deflate, gzip, br"},
			expected: true,
		},
		{
			name:     "gzip with positive quality",
			headers:  []string{"br;q=1.0, gzip; q=0.5"},
			expected: true,
		},
		{
			name:     "gzip with q=0 rejected",
			headers:  []string{"gzip;q=0"},
			expected: false,
		},
		{
			name:     "gzip with q=0.000 rejected",
			headers:  []string{"gzip; q=0.000"},
			expected: false,
		},
		{
			name:     "explicit gzip q=0 overrides wildcard",
			headers:  []string{"gzip;q=0, *;q=1"},
			expected: false,
		},
		{
			name:     "wildcard accepts gzip",
			headers:  []string{"br, *;q=0.5"},
			expected: true,
		},
		{
			name:     "wildcard q=0 rejects gzip",
			headers:  []string{"*;q=0"},
			expected: false,
		},
		{
			name:     "unsupported encodings only",
			headers:  []string{"br, deflate, zstd"},
			expected: false,
		},
		{
			name:     "invalid q value ignored",
			headers:  []string{"gzip;q=notanumber"},
			expected: false,
		},
		{
			name:     "out of range q value ignored",
			headers:  []string{"gzip;q=1.5"},
			expected: false,
		},
		{
			name:     "multiple header lines",
			headers:  []string{"br", "gzip;q=0.8"},
			expected: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			header := make(http.Header)
			for _, value := range testCase.headers {
				header.Add("Accept-Encoding", value)
			}
			assert.Equal(t, testCase.expected, acceptsGzip(header))
		})
	}
}

func TestGzipMiddlewareLargeJSONCompressed(t *testing.T) {
	t.Parallel()

	largePayload := strings.Repeat(`{"message":"hello observe query api","level":"info"},`, 40)
	largeJSON := "[" + strings.TrimSuffix(largePayload, ",") + "]"
	require.GreaterOrEqual(t, len(largeJSON), defaultGzipMinBytes)

	handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(largeJSON)))
		w.WriteHeader(http.StatusOK)
		// Write in two chunks crossing the threshold.
		midpoint := 500
		_, _ = w.Write([]byte(largeJSON[:midpoint]))
		_, _ = w.Write([]byte(largeJSON[midpoint:]))
	}))

	request := httptest.NewRequest(http.MethodGet, "/v1/logs", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "gzip", recorder.Header().Get("Content-Encoding"))
	assert.Equal(t, []string{"Accept-Encoding"}, recorder.Header().Values("Vary"))
	assert.Empty(t, recorder.Header().Get("Content-Length"))
	assert.Less(t, recorder.Body.Len(), len(largeJSON))

	reader, err := gzip.NewReader(bytes.NewReader(recorder.Body.Bytes()))
	require.NoError(t, err)
	defer func() { _ = reader.Close() }()

	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.JSONEq(t, largeJSON, string(decoded))
}

func TestGzipMiddlewareVaryNotDuplicated(t *testing.T) {
	t.Parallel()

	handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(strings.Repeat("a", 2048)))
	}))

	// Wrap with an outer middleware that already sets Vary: Accept-Encoding.
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Origin, Accept-Encoding")
		handler.ServeHTTP(w, r)
	})

	request := httptest.NewRequest(http.MethodGet, "/v1/logs", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()

	wrapped.ServeHTTP(recorder, request)

	assert.Equal(t, "gzip", recorder.Header().Get("Content-Encoding"))
	assert.Equal(t, []string{"Origin, Accept-Encoding"}, recorder.Header().Values("Vary"))
}

func TestGzipMiddlewareBelowThresholdUncompressed(t *testing.T) {
	t.Parallel()

	smallJSON := `{"status":"ok"}`
	handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(smallJSON)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(smallJSON))
	}))

	request := httptest.NewRequest(http.MethodGet, "/v1/healthz", nil)
	request.Header.Set("Accept-Encoding", "gzip")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Empty(t, recorder.Header().Get("Content-Encoding"))
	assert.Equal(t, "Accept-Encoding", recorder.Header().Get("Vary"))
	assert.Equal(t, strconv.Itoa(len(smallJSON)), recorder.Header().Get("Content-Length"))
	assert.JSONEq(t, smallJSON, recorder.Body.String())
}

func TestGzipMiddlewareAcceptEncodingRejectedOrMissing(t *testing.T) {
	t.Parallel()

	largeBody := strings.Repeat("compressible-payload-", 100)
	handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(largeBody))
	}))

	for _, acceptEncoding := range []string{"", "gzip;q=0", "br, deflate"} {
		t.Run("accept="+acceptEncoding, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequest(http.MethodGet, "/v1/logs", nil)
			if acceptEncoding != "" {
				request.Header.Set("Accept-Encoding", acceptEncoding)
			}
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			require.Equal(t, http.StatusOK, recorder.Code)
			assert.Empty(t, recorder.Header().Get("Content-Encoding"))
			assert.Equal(t, "Accept-Encoding", recorder.Header().Get("Vary"))
			assert.Equal(t, largeBody, recorder.Body.String())
		})
	}
}

func TestGzipMiddlewareBypassedMethodsStatusesAndPreEncoded(t *testing.T) {
	t.Parallel()

	t.Run("HEAD request bypassed", func(t *testing.T) {
		t.Parallel()
		handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "4096")
			w.WriteHeader(http.StatusOK)
		}))

		request := httptest.NewRequest(http.MethodHead, "/v1/logs", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		require.Equal(t, http.StatusOK, recorder.Code)
		assert.Empty(t, recorder.Header().Get("Content-Encoding"))
		assert.Equal(t, "4096", recorder.Header().Get("Content-Length"))
	})

	for _, statusCode := range []int{http.StatusNoContent, http.StatusNotModified} {
		t.Run(fmt.Sprintf("status %d bypassed", statusCode), func(t *testing.T) {
			t.Parallel()
			handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(statusCode)
			}))

			request := httptest.NewRequest(http.MethodGet, "/v1/logs", nil)
			request.Header.Set("Accept-Encoding", "gzip")
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			require.Equal(t, statusCode, recorder.Code)
			assert.Empty(t, recorder.Header().Get("Content-Encoding"))
			assert.Empty(t, recorder.Body.Bytes())
		})
	}

	t.Run("1xx informational response forwarded without breaking 200 compression", func(t *testing.T) {
		t.Parallel()
		largeJSON := `{"data":"` + strings.Repeat("a", 2048) + `"}`
		handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Add("Link", "</v1/stats>; rel=preload")
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(largeJSON))
		}))

		testServer := httptest.NewServer(handler)
		defer testServer.Close()

		rawClient := &http.Client{
			Transport: &http.Transport{DisableCompression: true},
			Timeout:   5 * time.Second,
		}
		defer rawClient.CloseIdleConnections()

		request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, testServer.URL+"/v1/logs", nil)
		require.NoError(t, err)
		request.Header.Set("Accept-Encoding", "gzip")

		response, err := rawClient.Do(request)
		require.NoError(t, err)
		defer func() { _ = response.Body.Close() }()

		require.Equal(t, http.StatusOK, response.StatusCode)
		assert.Equal(t, "gzip", response.Header.Get("Content-Encoding"))
		gzReader, err := gzip.NewReader(response.Body)
		require.NoError(t, err)
		defer func() { _ = gzReader.Close() }()
		decoded, err := io.ReadAll(gzReader)
		require.NoError(t, err)
		assert.JSONEq(t, largeJSON, string(decoded))
	})

	t.Run("pre-encoded response bypassed", func(t *testing.T) {
		t.Parallel()
		preEncoded := bytes.Repeat([]byte("z"), 2048)
		handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "br")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(preEncoded)
		}))

		request := httptest.NewRequest(http.MethodGet, "/v1/logs", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		require.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, "br", recorder.Header().Get("Content-Encoding"))
		assert.Equal(t, preEncoded, recorder.Body.Bytes())
	})
}

func TestGzipMiddlewareBypassedStreamingBinaryAndUpgrade(t *testing.T) {
	t.Parallel()

	t.Run("text/event-stream bypassed and flushes", func(t *testing.T) {
		t.Parallel()
		flushed := false
		handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: " + strings.Repeat("x", 2048) + "\n\n"))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
				flushed = true
			}
		}))

		request := httptest.NewRequest(http.MethodGet, "/v1/custom-stream", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		assert.True(t, flushed)
		assert.True(t, recorder.Flushed)
		assert.Empty(t, recorder.Header().Get("Content-Encoding"))
		assert.Contains(t, recorder.Body.String(), "data: ")
	})

	t.Run("Content-Disposition attachment bypassed", func(t *testing.T) {
		t.Parallel()
		payload := strings.Repeat("raw-attachment-line\n", 100)
		handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", `attachment; filename="log.txt"`)
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(payload))
		}))

		request := httptest.NewRequest(http.MethodGet, "/v1/download", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		assert.Empty(t, recorder.Header().Get("Content-Encoding"))
		assert.Equal(t, strconv.Itoa(len(payload)), recorder.Header().Get("Content-Length"))
		assert.Equal(t, payload, recorder.Body.String())
	})

	binaryTypes := []string{
		"application/octet-stream",
		"image/png",
		"video/mp4",
		"audio/mpeg",
		"application/gzip",
		"application/zstd",
		"application/zip",
	}
	for _, contentType := range binaryTypes {
		t.Run("binary content type "+contentType, func(t *testing.T) {
			t.Parallel()
			payload := bytes.Repeat([]byte{0x01, 0x02, 0x03, 0x04}, 512)
			handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(payload)
			}))

			request := httptest.NewRequest(http.MethodGet, "/v1/blob", nil)
			request.Header.Set("Accept-Encoding", "gzip")
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, request)

			assert.Empty(t, recorder.Header().Get("Content-Encoding"))
			assert.Equal(t, payload, recorder.Body.Bytes())
		})
	}

	t.Run("sniffed binary without Content-Type bypassed and sniffed text compressed", func(t *testing.T) {
		t.Parallel()
		// PNG magic bytes followed by padding > threshold, without explicit Content-Type.
		pngPayload := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0x00}, 2048)...)
		pngHandler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(pngPayload)
		}))
		pngReq := httptest.NewRequest(http.MethodGet, "/v1/raw-image", nil)
		pngReq.Header.Set("Accept-Encoding", "gzip")
		pngRec := httptest.NewRecorder()
		pngHandler.ServeHTTP(pngRec, pngReq)
		assert.Empty(t, pngRec.Header().Get("Content-Encoding"))
		assert.Equal(t, pngPayload, pngRec.Body.Bytes())

		// Plain text without explicit Content-Type should be sniffed before gzip.
		textPayload := strings.Repeat("hello plain text response\n", 100)
		textHandler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(textPayload))
		}))
		textReq := httptest.NewRequest(http.MethodGet, "/v1/raw-text", nil)
		textReq.Header.Set("Accept-Encoding", "gzip")
		textRec := httptest.NewRecorder()
		textHandler.ServeHTTP(textRec, textReq)
		assert.Equal(t, "gzip", textRec.Header().Get("Content-Encoding"))
		assert.Equal(t, "text/plain; charset=utf-8", textRec.Header().Get("Content-Type"))
		gzReader, err := gzip.NewReader(bytes.NewReader(textRec.Body.Bytes()))
		require.NoError(t, err)
		defer func() { _ = gzReader.Close() }()
		decoded, err := io.ReadAll(gzReader)
		require.NoError(t, err)
		assert.Equal(t, textPayload, string(decoded))
	})

	t.Run("upgrade request bypasses wrapper preserving Hijacker", func(t *testing.T) {
		t.Parallel()
		sawHijacker := false
		handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, sawHijacker = w.(http.Hijacker)
			w.WriteHeader(http.StatusSwitchingProtocols)
		}))

		request := httptest.NewRequest(http.MethodGet, "/loki/api/v1/tail", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		request.Header.Set("Upgrade", "websocket")
		request.Header.Set("Connection", "Upgrade")

		hijackRecorder := &hijackableResponseWriter{ResponseRecorder: httptest.NewRecorder()}
		handler.ServeHTTP(hijackRecorder, request)

		assert.True(t, sawHijacker)
		assert.Empty(t, hijackRecorder.Header().Get("Content-Encoding"))
		assert.Empty(t, hijackRecorder.Header().Get("Vary"))
	})

	t.Run("ResponseController Unwrap works through gzipResponseWriter", func(t *testing.T) {
		t.Parallel()
		var flushErr error
		handler := gzipResponseMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			controller := http.NewResponseController(w)
			flushErr = controller.Flush()
			_, _ = w.Write([]byte(strings.Repeat("streamed", 200)))
		}))

		request := httptest.NewRequest(http.MethodGet, "/v1/logs", nil)
		request.Header.Set("Accept-Encoding", "gzip")
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		require.NoError(t, flushErr)
		assert.True(t, recorder.Flushed)
		assert.Empty(t, recorder.Header().Get("Content-Encoding"))
	})
}

type hijackableResponseWriter struct {
	*httptest.ResponseRecorder
}

func (h *hijackableResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, nil
}

func TestQueryHandlerGzipEndToEndAndSDKClientCompatibility(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, store := startTestServer(t, cfg)

	now := time.Now().UTC()
	logs := make([]model.LogRecord, 0, 30)
	for index := range 30 {
		logs = append(logs, model.LogRecord{
			ProjectID:   "1",
			Timestamp:   now.Add(-time.Duration(index) * time.Second),
			Level:       "info",
			Body:        fmt.Sprintf("structured log payload number %02d with enough repeated text to compress well", index),
			Service:     "game-server",
			Environment: "production",
		})
	}
	attachmentPayload := bytes.Repeat([]byte("raw-attachment-payload-bytes-"), 100)
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		EventID:   "evt-gzip-1",
		SentAt:    now,
		Logs:      logs,
		Events: []model.EventRecord{
			{
				EventID:   "evt-gzip-1",
				GroupID:   "grp-gzip-1",
				ProjectID: "1",
				Timestamp: now,
				Level:     "error",
				Title:     "attachment test event",
			},
		},
		Attachments: []model.AttachmentInput{
			{
				EventID:     "evt-gzip-1",
				Filename:    "dump.txt",
				ContentType: "text/plain",
				Data:        attachmentPayload,
			},
		},
	}))
	require.NoError(t, store.Flush(context.Background()))

	baseURL := "http://" + srv.QueryAddr()
	rawClient := &http.Client{
		Transport: &http.Transport{
			DisableCompression: true,
		},
		Timeout: 5 * time.Second,
	}
	t.Cleanup(rawClient.CloseIdleConnections)

	t.Run("large GET /v1/logs response is gzip compressed on the wire", func(t *testing.T) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/v1/logs?limit=30", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		req.Header.Set("Accept-Encoding", "gzip")

		resp, err := rawClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
		assert.Equal(t, "Accept-Encoding", resp.Header.Get("Vary"))

		gzReader, err := gzip.NewReader(resp.Body)
		require.NoError(t, err)
		defer func() { _ = gzReader.Close() }()

		var page model.LogPage
		require.NoError(t, json.NewDecoder(gzReader).Decode(&page))
		assert.Len(t, page.Logs, 30)
	})

	t.Run("sdk/go/client transparently decodes gzipped Query API responses", func(t *testing.T) {
		apiClient := client.New(baseURL, cfg.Server.QueryToken)
		page, err := apiClient.QueryLogs(context.Background(), client.LogQuery{Limit: 30})
		require.NoError(t, err)
		assert.Len(t, page.Logs, 30)

		stats, err := apiClient.Stats(context.Background())
		require.NoError(t, err)
		assert.NotNil(t, stats)

		meta, data, err := apiClient.GetAttachment(context.Background(), "evt-gzip-1", "dump.txt")
		require.NoError(t, err)
		assert.Equal(t, "dump.txt", meta.Filename)
		assert.Equal(t, attachmentPayload, data)
	})

	t.Run("GET /v1/logs/tail SSE bypasses gzip compression", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/logs/tail", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		req.Header.Set("Accept-Encoding", "gzip")

		resp, err := rawClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
		assert.Empty(t, resp.Header.Get("Content-Encoding"))

		reader := bufio.NewReader(resp.Body)
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		assert.Equal(t, ": connected\n", line)
	})

	t.Run("GET /loki/api/v1/tail WebSocket upgrade bypasses gzip compression", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		wsURL := "ws://" + srv.QueryAddr() + `/loki/api/v1/tail?query=%7Bservice%3D%22game-server%22%7D`
		conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{
				"Authorization":   []string{"Bearer " + cfg.Server.QueryToken},
				"Accept-Encoding": []string{"gzip"},
			},
		})
		require.NoError(t, err)
		defer func() { _ = conn.CloseNow() }()

		require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
		assert.Empty(t, resp.Header.Get("Content-Encoding"))
	})

	t.Run("GET /v1/events/{id}/attachments/{name} bypasses gzip compression", func(t *testing.T) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, baseURL+"/v1/events/evt-gzip-1/attachments/dump.txt", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		req.Header.Set("Accept-Encoding", "gzip")

		resp, err := rawClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Empty(t, resp.Header.Get("Content-Encoding"))
		assert.Equal(t, strconv.Itoa(len(attachmentPayload)), resp.Header.Get("Content-Length"))

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, attachmentPayload, body)
	})
}
