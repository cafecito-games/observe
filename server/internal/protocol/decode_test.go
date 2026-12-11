// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestDecodeClientReportNormalizesDimensionsFailClosed(t *testing.T) {
	t.Parallel()

	project := config.ProjectConfig{
		ID:         "2",
		Slug:       "game-client",
		PublicKeys: []string{"abcdef0123456789abcdef0123456789"},
	}

	payload := `{"timestamp":"2026-12-11T12:00:00Z","discarded_events":[` +
		`{"reason":"  Sample_Rate  ","category":"\tTransaction\n","quantity":5},` +
		`{"reason":"QUEUE_OVERFLOW","category":"Log_Byte","quantity":4096},` +
		`{"reason":"totally_made_up_reason","category":"error","quantity":2},` +
		`{"reason":"network_error","category":"totally_made_up_category","quantity":3},` +
		`{"reason":"  ","category":"","quantity":1},` +
		`{"reason":"sample_rate","category":"span","quantity":0},` +
		`{"reason":"sample_rate","category":"span","quantity":-4}` +
		`]}`

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
	fmt.Fprintf(&envelope, `{"type":"client_report","length":%d}`+"\n", len(payload))
	envelope.WriteString(payload)
	envelope.WriteByte('\n')

	decoded, err := DecodeEnvelope(
		project,
		envelope.Bytes(),
		"identity",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		DefaultEnvelopeLimits(),
	)
	require.NoError(t, err)

	assert.Equal(t, []model.ClientReportDiscard{
		{ProjectID: "2", Reason: "sample_rate", Category: "transaction", Quantity: 5},
		{ProjectID: "2", Reason: "queue_overflow", Category: "log_byte", Quantity: 4096},
		{ProjectID: "2", Reason: "other", Category: "error", Quantity: 2},
		{ProjectID: "2", Reason: "network_error", Category: "other", Quantity: 3},
		{ProjectID: "2", Reason: "other", Category: "other", Quantity: 1},
	}, decoded.ClientReports)
}
