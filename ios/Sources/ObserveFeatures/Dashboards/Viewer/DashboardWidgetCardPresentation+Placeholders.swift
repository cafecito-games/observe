// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetCardPresentation {
    internal static func placeholderPhaseAndCopy(
        widget: DashboardWidget,
        reason: DashboardPlaceholderReason
    ) -> (DashboardWidgetCardPhase, DashboardPlaceholderCopy) {
        switch reason {
        case .serverSupportRequired(let feature):
            return (.serverSupportRequired(feature), serverSupportPlaceholderCopy(for: feature, widget: widget))
        case .unsupportedWidgetType(let rawType):
            let trimmed = rawType.trimmingCharacters(in: .whitespacesAndNewlines)
            let safeType = trimmed.isEmpty ? "unknown" : trimmed
            return (
                .unknownWidget(rawType: safeType),
                DashboardPlaceholderCopy(
                    systemImage: "square.dashed",
                    badgeText: "UNSUPPORTED",
                    title: "Unsupported widget",
                    message: "Widget type '\(safeType)' is not supported in this version of Observe."
                )
            )
        }
    }

    private static func serverSupportPlaceholderCopy(
        for feature: DashboardServerSupportFeature,
        widget: DashboardWidget
    ) -> DashboardPlaceholderCopy {
        let spec: (image: String, message: String) =
            switch feature {
            case .formula:
                ("function", "Formula-backed widgets require server formula evaluation before they can render.")
            case .histogram:
                widget.kind == .known(.boxPlot)
                    ? (
                        "slider.horizontal.below.rectangle",
                        "Box plots require server distribution quartile support before they can render."
                    )
                    : (
                        "chart.bar.xaxis",
                        "Distribution histograms require server bucket distribution support before they can render."
                    )
            case .distributionHeatmap:
                (
                    "square.grid.3x3.fill",
                    "Time-sliced distribution heatmaps require a newer Observe server with sliced distribution support."
                )
            case .serviceGraph:
                (
                    "point.3.connected.trianglepath.dotted",
                    "Service dependency graphs require a server that supports GET /v1/traces/service-graph."
                )
            }
        return DashboardPlaceholderCopy(
            systemImage: spec.image,
            badgeText: "SERVER SUPPORT",
            title: "Needs server support",
            message: spec.message
        )
    }
}
