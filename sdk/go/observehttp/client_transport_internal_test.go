// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observehttp

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

type internalRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn internalRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestNewTransportInjectFailureForwardsWithoutTraceparentAndReportsError(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewServer(t)
	client := recorder.Client(t)

	injectErr := errors.New("simulated inject failure")
	var reported []error
	var seenHeader http.Header
	expectedResponse := &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}

	roundTripper := NewTransport(client, &TransportOptions{
		Base: internalRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			seenHeader = request.Header.Clone()
			return expectedResponse, nil
		}),
		Propagate: func(_ *http.Request) bool { return true },
		OnError: func(err error) {
			reported = append(reported, err)
		},
	})

	traced, ok := roundTripper.(*clientTransport)
	require.True(t, ok, "NewTransport must return *clientTransport for non-nil client")
	traced.inject = func(_ context.Context, header http.Header) error {
		// Simulate partial write before failing to verify fail-closed cleanup.
		header.Set(traceparentHeader, "00-partial-value")
		return injectErr
	}

	ctx, rootSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "inject-fail"})
	require.NoError(t, err)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://internal.invalid/orders", nil)
	require.NoError(t, err)
	request.Header.Set(traceparentHeader, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")

	response, err := traced.RoundTrip(request)
	require.NoError(t, err)
	assert.Same(t, expectedResponse, response)

	require.NoError(t, rootSpan.End(observe.SpanStatusOK))

	require.Len(t, reported, 1)
	assert.ErrorIs(t, reported[0], injectErr)
	assert.Empty(t, seenHeader.Get(traceparentHeader), "outbound clone must not carry traceparent when injection fails")
	assert.Equal(t, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01", request.Header.Get(traceparentHeader),
		"caller request header must not be mutated")
}
