// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsReservedName(t *testing.T) {
	for _, name := range []string{"min", "max", "sum", "avg", "count", "rate", "abs", "clamp", "coalesce", "if", "quantile", "offset"} {
		assert.True(t, IsReservedName(name), "%q must be reserved for a future function", name)
	}
	for _, name := range []string{"MIN", "Max", "Sum"} {
		assert.True(t, IsReservedName(name), "%q must be reserved case-insensitively", name)
	}
	for _, name := range []string{"errors", "total", "error_rate", "requests", "p99_latency", "summary", "counter"} {
		assert.False(t, IsReservedName(name), "%q must remain usable as a query name", name)
	}
	assert.NotEmpty(t, ReservedNames())
	assert.Equal(t, ReservedNames(), slices.Sorted(slices.Values(ReservedNames())), "ReservedNames must be sorted for deterministic messages")
}
