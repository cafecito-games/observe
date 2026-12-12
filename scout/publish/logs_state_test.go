// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package publish

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLogPublisherStateString(t *testing.T) {
	tests := []struct {
		name  string
		state LogPublisherState
		want  string
	}{
		{name: "queued", state: LogPublisherStateQueued, want: "queued"},
		{name: "flushing", state: LogPublisherStateFlushing, want: "flushing"},
		{name: "retrying", state: LogPublisherStateRetrying, want: "retrying"},
		{name: "delivered save pending", state: LogPublisherStateDeliveredSavePending, want: "delivered_save_pending"},
		{name: "closed", state: LogPublisherStateClosed, want: "closed"},
		{name: "unknown", state: LogPublisherState(99), want: "unknown(99)"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.state.String())
		})
	}
}

func TestIsValidLogPublisherTransition(t *testing.T) {
	allStates := []LogPublisherState{
		LogPublisherStateQueued,
		LogPublisherStateFlushing,
		LogPublisherStateRetrying,
		LogPublisherStateDeliveredSavePending,
		LogPublisherStateClosed,
	}

	allowed := map[LogPublisherState]map[LogPublisherState]bool{
		LogPublisherStateQueued: {
			LogPublisherStateQueued:   true,
			LogPublisherStateFlushing: true,
			LogPublisherStateRetrying: true,
			LogPublisherStateClosed:   true,
		},
		LogPublisherStateFlushing: {
			LogPublisherStateQueued:               true,
			LogPublisherStateFlushing:             true,
			LogPublisherStateRetrying:             true,
			LogPublisherStateDeliveredSavePending: true,
			LogPublisherStateClosed:               true,
		},
		LogPublisherStateRetrying: {
			LogPublisherStateQueued:               true,
			LogPublisherStateFlushing:             true,
			LogPublisherStateRetrying:             true,
			LogPublisherStateDeliveredSavePending: true,
			LogPublisherStateClosed:               true,
		},
		LogPublisherStateDeliveredSavePending: {
			LogPublisherStateQueued:               true,
			LogPublisherStateRetrying:             true,
			LogPublisherStateDeliveredSavePending: true,
			LogPublisherStateClosed:               true,
		},
		LogPublisherStateClosed: {
			LogPublisherStateClosed: true,
		},
	}

	for _, from := range allStates {
		for _, to := range allStates {
			name := fmt.Sprintf("%s_to_%s", from, to)
			t.Run(name, func(t *testing.T) {
				want := allowed[from][to]
				assert.Equal(t, want, isValidLogPublisherTransition(from, to))
			})
		}
	}

	t.Run("unknown_source_rejected", func(t *testing.T) {
		assert.False(t, isValidLogPublisherTransition(LogPublisherState(99), LogPublisherStateQueued))
	})
}

func TestClassifyFlushFailure(t *testing.T) {
	terminalErr := errors.New("http 503 service unavailable")
	wrappedDeadline := fmt.Errorf("sdk http request timed out: %w", context.DeadlineExceeded)
	wrappedCanceled := fmt.Errorf("flush wait canceled: %w", context.Canceled)

	tests := []struct {
		name       string
		callerErr  error
		waitCtxErr error
		err        error
		want       flushFailureKind
	}{
		{
			name:       "healthy contexts with non-context error is terminal",
			callerErr:  nil,
			waitCtxErr: nil,
			err:        terminalErr,
			want:       flushFailureTerminal,
		},
		{
			name:       "healthy contexts with sdk deadline error is terminal",
			callerErr:  nil,
			waitCtxErr: nil,
			err:        wrappedDeadline,
			want:       flushFailureTerminal,
		},
		{
			name:       "flush wait timeout matching wait context is wait error",
			callerErr:  nil,
			waitCtxErr: context.DeadlineExceeded,
			err:        wrappedDeadline,
			want:       flushFailureWait,
		},
		{
			name:       "caller cancel matching caller context is wait error",
			callerErr:  context.Canceled,
			waitCtxErr: context.Canceled,
			err:        wrappedCanceled,
			want:       flushFailureWait,
		},
		{
			name:       "terminal error racing with caller cancel stays terminal",
			callerErr:  context.Canceled,
			waitCtxErr: context.Canceled,
			err:        terminalErr,
			want:       flushFailureTerminal,
		},
		{
			name:       "wait context canceled while err is deadline exceeded stays terminal",
			callerErr:  context.Canceled,
			waitCtxErr: context.Canceled,
			err:        wrappedDeadline,
			want:       flushFailureTerminal,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, classifyFlushFailure(tc.callerErr, tc.waitCtxErr, tc.err))
		})
	}
}
