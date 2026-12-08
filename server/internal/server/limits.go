// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// bodyMethods are the HTTP methods whose requests may carry a body that a
// handler reads. Read deadlines are applied only to these so that long-lived
// GET streams (SSE and the Loki tail WebSocket) are never interrupted.
var bodyMethods = map[string]bool{
	http.MethodPost:   true,
	http.MethodPut:    true,
	http.MethodPatch:  true,
	http.MethodDelete: true,
}

// withRequestBodyDeadline bounds how long a client may take to deliver a request
// body. http.Server's IdleTimeout applies between requests and ReadHeaderTimeout
// only to the request line and headers, so without this an unauthenticated peer
// can hold a connection open indefinitely by trickling a body that never exceeds
// the size limit.
//
// The deadline is a read deadline only: adding a write deadline here would break
// streaming responses. It is reset before the handler runs for requests that
// carry no body, so a request whose handler streams a response is unaffected.
func withRequestBodyDeadline(maxDuration time.Duration, next http.Handler) http.Handler {
	if maxDuration <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bodyMethods[r.Method] {
			// A failure here means the connection does not support deadlines
			// (an httptest in-memory pipe, for example); the handler's size
			// limits still apply, so serve the request rather than reject it.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(maxDuration))
		}
		next.ServeHTTP(w, r)
	})
}

// isReadDeadlineExceeded reports whether err is the read deadline installed by
// withRequestBodyDeadline firing, as opposed to a client disconnect or a
// malformed body.
func isReadDeadlineExceeded(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// limitListener caps the number of simultaneously accepted connections. Accept
// blocks once the cap is reached, which leaves further connections queued in the
// kernel backlog instead of each consuming a goroutine, a read buffer, and an
// ingest slot.
type limitListener struct {
	net.Listener
	semaphore chan struct{}
	closeOnce sync.Once
	closed    chan struct{}
}

// newLimitListener wraps listener so that at most maxConnections connections are
// served concurrently. A non-positive maxConnections returns listener unchanged.
func newLimitListener(listener net.Listener, maxConnections int) net.Listener {
	if maxConnections <= 0 {
		return listener
	}
	return &limitListener{
		Listener:  listener,
		semaphore: make(chan struct{}, maxConnections),
		closed:    make(chan struct{}),
	}
}

func (l *limitListener) Accept() (net.Conn, error) {
	select {
	case l.semaphore <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}

	conn, err := l.Listener.Accept()
	if err != nil {
		l.release()
		return nil, err
	}
	return &limitListenerConn{Conn: conn, release: l.release}, nil
}

func (l *limitListener) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

func (l *limitListener) release() {
	select {
	case <-l.semaphore:
	default:
	}
}

type limitListenerConn struct {
	net.Conn
	releaseOnce sync.Once
	release     func()
}

func (c *limitListenerConn) Close() error {
	err := c.Conn.Close()
	c.releaseOnce.Do(c.release)
	return err
}
