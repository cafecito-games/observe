// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    internal static func registerServiceGraphWidget(into registry: inout DashboardWidgetRendererRegistry) {
        registry.register(
            .serviceGraph,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    makeServiceGraphChrome(for: context)
                },
                makeBody: { context in
                    makeServiceGraphBody(for: context)
                }
            )
        )
    }

    private static func serviceGraphPresentation(
        for context: DashboardWidgetRenderContext
    ) -> DashboardServiceGraphPresentation? {
        guard case .serviceGraph(let graph) = context.data else {
            return nil
        }
        return DashboardServiceGraphBuilder.build(from: graph)
    }

    private static func makeServiceGraphChrome(
        for context: DashboardWidgetRenderContext
    ) -> DashboardWidgetCardChrome {
        guard let presentation = serviceGraphPresentation(for: context) else {
            return DashboardWidgetCardChrome(accessibilityValue: "Unexpected service graph payload")
        }
        let borderSeverity: ObserveSeverity
        switch presentation.overallSeverity {
        case .critical:
            borderSeverity = .critical
        case .warning:
            borderSeverity = .warning
        case .healthy, .neutral:
            borderSeverity = .neutral
        }
        return DashboardWidgetCardChrome(
            subtitle: presentation.subtitle,
            severity: borderSeverity,
            headerStatus: nil,
            accessibilityValue: presentation.accessibilitySummary,
            accessibilityHint: nil,
            onTap: nil
        )
    }

    @ViewBuilder
    private static func makeServiceGraphBody(for context: DashboardWidgetRenderContext) -> some View {
        if let presentation = serviceGraphPresentation(for: context) {
            DashboardServiceGraphWidgetView(
                presentation: presentation,
                widthMode: context.widthMode,
                columnSpan: context.columnSpan,
                presentationMode: context.presentationMode,
                onOpenExample: makeOpenServiceGraphExampleAction(for: context, graph: presentation.graph)
            )
        } else {
            DashboardWidgetFailureView(
                title: "Unexpected widget data",
                message: "Expected service dependency graph results for this widget.",
                severity: .warning
            )
        }
    }

    private static func makeOpenServiceGraphExampleAction(
        for context: DashboardWidgetRenderContext,
        graph: ServiceGraph
    ) -> (@MainActor (ServiceGraphExample) -> Void)? {
        if let openScopedTrace = context.navigation.openScopedTrace {
            return { example in
                openScopedTrace(
                    TraceScope(
                        traceID: example.traceID,
                        projectID: example.projectID,
                        timeRange: graph.timeRange
                    )
                )
            }
        }
        if let openTrace = context.navigation.openTrace {
            return { example in
                openTrace(example.traceID, graph.timeRange)
            }
        }
        return nil
    }
}
