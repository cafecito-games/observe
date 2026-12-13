// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestFunnelWidgetYAML(t *testing.T) {
	t.Parallel()

	const validDocument = `version: 1
dashboard: checkout-conversion
title: Checkout conversion
project: checkout-api
variables:
  - name: env
    values: [prod, staging]
    default: prod
queries:
  checkout_cart:
    metric: checkout.stage.cart
    agg: sum
    where:
      env: "$env"
  checkout_shipping:
    metric: checkout.stage.shipping
    agg: sum
    where:
      env: "$env"
  checkout_paid:
    metric: checkout.stage.paid
    agg: sum
    where:
      env: "$env"
formulas:
  shipping_and_paid: "checkout_shipping + checkout_paid"
sections:
  - id: conversion
    title: Checkout conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            title: Checkout funnel
            unit: users
            funnel_layout: vertical
            steps:
              - id: cart
                label: Cart viewed
                query: checkout_cart
              - id: shipping
                label: Shipping entered
                query: checkout_shipping
              - id: paid
                label: Payment succeeded
                query: checkout_paid
              - label: Combined tail
                formula: shipping_and_paid
`

	board, err := ParseYAML("checkout-conversion.yaml", []byte(validDocument))
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("funnel") {
		require.Error(t, err)
		return
	}
	require.NoError(t, err)

	encoded, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"funnel"`)
	assert.Contains(t, string(encoded), `"funnel_layout":"vertical"`)
	assert.Contains(t, string(encoded), `"steps":[`)
	assert.Contains(t, string(encoded), `"label":"Cart viewed"`)

	projected, err := ProjectJSONToYAML(encoded)
	require.NoError(t, err)
	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)

	invalidCases := []struct {
		name      string
		yaml      string
		errSubstr string
	}{
		{
			name: "null funnel_layout",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
queries:
  a: { metric: a, agg: sum }
  b: { metric: b, agg: sum }
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            funnel_layout: null
            steps:
              - label: A
                query: a
              - label: B
                query: b
`,
			errSubstr: `section "conversion" row 0 widget 0 (funnel_layout)`,
		},
		{
			name: "empty funnel_layout string",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
queries:
  a: { metric: a, agg: sum }
  b: { metric: b, agg: sum }
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            funnel_layout: ""
            steps:
              - label: A
                query: a
              - label: B
                query: b
`,
			errSubstr: `section "conversion" row 0 widget 0 (funnel_layout)`,
		},
		{
			name: "null steps list",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            steps: null
`,
			errSubstr: `section "conversion" row 0 widget 0 (steps): steps must be a list, not null`,
		},
		{
			name: "bare empty steps scalar",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            steps:
`,
			errSubstr: `section "conversion" row 0 widget 0 (steps): steps must be a list, not null`,
		},
		{
			name: "null step entry",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            steps:
              - null
`,
			errSubstr: `section "conversion" row 0 widget 0 (steps[0]): funnel step must be a mapping, not null`,
		},
		{
			name: "null step agg via YAML merge key",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
queries:
  a: { metric: a, agg: sum }
  b: { metric: b, agg: sum }
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            steps:
              - &base
                agg: ~
                label: A
                query: a
              - <<: *base
                label: B
                query: b
`,
			errSubstr: `section "conversion" row 0 widget 0 (steps[0].agg): funnel step agg must be a non-empty string, not null`,
		},
		{
			name: "whitespace step id",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
queries:
  a: { metric: a, agg: sum }
  b: { metric: b, agg: sum }
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            steps:
              - id: "   "
                label: A
                query: a
              - label: B
                query: b
`,
			errSubstr: `section "conversion" row 0 widget 0 (steps[0].id): funnel step id must not be empty`,
		},
		{
			name: "unknown field in step",
			yaml: `version: 1
dashboard: bad-funnel
title: Bad
queries:
  a: { metric: a, agg: sum }
  b: { metric: b, agg: sum }
sections:
  - id: conversion
    title: Conversion
    rows:
      - height: medium
        widgets:
          - type: funnel
            steps:
              - label: A
                query: a
                bogus: 1
              - label: B
                query: b
`,
			errSubstr: "bogus",
		},
	}

	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseYAML("invalid.yaml", []byte(testCase.yaml))
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.errSubstr)
		})
	}
}
