// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServiceGraphWidget(t *testing.T) {
	board := validBaseDashboard()
	widget := &board.Sections[0].Rows[0].Widgets[0]
	*widget = Widget{Type: "service_graph", Limit: 200}
	require.NoError(t, board.Validate())
	board.Project = ""
	require.ErrorContains(t, board.Validate(), "project")
	*widget = Widget{Type: "service_graph", Project: "api", Range: "10s"}
	require.NoError(t, board.Validate())
	widget.Limit = 201
	widget.Metric = "latency"
	widget.Formula = "A+B"
	widget.Agg = "avg"
	widget.Step = "1s"
	widget.GroupBy = []string{"service"}
	widget.Top = 5
	widget.Service = "api"
	widget.Where = map[string]string{"env": "dev"}
	err := board.Validate()
	for _, field := range []string{"limit", "metric", "formula", "agg", "step", "group_by", "top", "service", "where"} {
		require.ErrorContains(t, err, field)
	}
}
