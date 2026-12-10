// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetRendererRegistry {
    /// Returns a widget renderer registry registering all telemetry dashboard widgets:
    /// `log_volume`, `log_stream`, `transactions`, and `session_health`.
    public static func telemetryWidgets() -> DashboardWidgetRendererRegistry {
        var registry = DashboardWidgetRendererRegistry()

        registry.register(
            .logVolume,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    makeLogVolumeChrome(for: context)
                },
                makeBody: { context in
                    makeLogVolumeBody(for: context)
                }
            )
        )

        registry.register(
            .logStream,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    makeLogStreamChrome(for: context)
                },
                makeBody: { context in
                    makeLogStreamBody(for: context)
                }
            )
        )

        registry.register(
            .transactions,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    makeTransactionsChrome(for: context)
                },
                makeBody: { context in
                    makeTransactionsBody(for: context)
                }
            )
        )

        registry.register(
            .sessionHealth,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    makeSessionHealthChrome(for: context)
                },
                makeBody: { context in
                    makeSessionHealthBody(for: context)
                }
            )
        )

        return registry
    }

    // MARK: - log_volume

    private static func logVolumePresentation(
        for context: DashboardWidgetRenderContext
    ) -> DashboardLogVolumePresentation? {
        guard case .log(let page, _, let bucketStep) = context.data else {
            return nil
        }
        let window = DashboardTelemetryNavigation.resolvedWindow(for: context)
        let effectiveRange = DashboardTelemetryNavigation.effectiveTimeRange(for: context)
        let activeRange = window?.timeRange ?? effectiveRange
        let anchorNow = window?.to ?? context.now()
        let limit = DashboardTelemetryNavigation.resolvedLogLimit(for: context)
        return DashboardLogVolumeBuilder.build(
            page: page,
            timeRange: activeRange,
            displayTimeRange: effectiveRange,
            bucketStep: bucketStep,
            requestedLimit: limit,
            now: anchorNow
        )
    }

    private static func makeLogVolumeChrome(
        for context: DashboardWidgetRenderContext
    ) -> DashboardWidgetCardChrome {
        guard let presentation = logVolumePresentation(for: context) else {
            return DashboardWidgetCardChrome(accessibilityValue: "Unexpected log volume payload")
        }
        let scope = DashboardTelemetryNavigation.logScope(for: context)
        let onTap: (@MainActor () -> Void)?
        if let openLogs = context.navigation.openScopedLogs {
            onTap = { openLogs(scope) }
        } else {
            onTap = nil
        }
        return DashboardWidgetCardChrome(
            subtitle: presentation.subtitle,
            severity: .neutral,
            headerStatus: nil,
            accessibilityValue: presentation.accessibilitySummary,
            accessibilityHint: onTap != nil ? "Opens scoped Logs with this widget's filters and time range." : nil,
            onTap: onTap
        )
    }

    @ViewBuilder
    private static func makeLogVolumeBody(for context: DashboardWidgetRenderContext) -> some View {
        if let presentation = logVolumePresentation(for: context) {
            DashboardLogVolumeWidgetView(
                presentation: presentation,
                rowHeight: context.rowHeight,
                presentationMode: context.presentationMode
            )
        } else {
            DashboardWidgetFailureView(
                title: "Unexpected widget data",
                message: "Expected log volume results for this widget.",
                severity: .warning
            )
        }
    }

    // MARK: - log_stream

    private static func logStreamPresentation(
        for context: DashboardWidgetRenderContext
    ) -> DashboardLogStreamPresentation? {
        guard case .logStream(let snapshot) = context.data else {
            return nil
        }
        return DashboardLogStreamPresentation.make(snapshot: snapshot)
    }

    private static func makeLogStreamChrome(
        for context: DashboardWidgetRenderContext
    ) -> DashboardWidgetCardChrome {
        guard let presentation = logStreamPresentation(for: context) else {
            return DashboardWidgetCardChrome(accessibilityValue: "Unexpected live log stream payload")
        }
        let borderSeverity: ObserveSeverity
        switch presentation.status.phase {
        case .failed:
            borderSeverity = .critical
        case .reconnecting:
            borderSeverity = .warning
        case .idle, .connecting, .connected, .paused:
            borderSeverity = .neutral
        }
        return DashboardWidgetCardChrome(
            subtitle: presentation.subtitle,
            severity: borderSeverity,
            headerStatus: presentation.status.headerStatus,
            accessibilityValue: presentation.accessibilitySummary,
            accessibilityHint: nil,
            onTap: nil
        )
    }

    @ViewBuilder
    private static func makeLogStreamBody(for context: DashboardWidgetRenderContext) -> some View {
        if let presentation = logStreamPresentation(for: context) {
            let scope = DashboardTelemetryNavigation.logScope(for: context)
            let effectiveRange = DashboardTelemetryNavigation.effectiveTimeRange(for: context)
            DashboardLogStreamWidgetView(
                presentation: presentation,
                widgetTitle: DashboardWidgetDisplayTitle.resolve(for: context.widget),
                rowHeight: context.rowHeight,
                onOpenScopedLogs: makeOpenScopedLogsAction(for: context, scope: scope),
                onOpenTrace: makeOpenTraceAction(for: context, timeRange: effectiveRange)
            )
        } else {
            DashboardWidgetFailureView(
                title: "Unexpected widget data",
                message: "Expected live log stream data for this widget.",
                severity: .warning
            )
        }
    }

    // MARK: - transactions

    private static func transactionsPresentation(
        for context: DashboardWidgetRenderContext
    ) -> DashboardTransactionsPresentation? {
        guard case .transactions(let records) = context.data else {
            return nil
        }
        let windowDuration = DashboardTelemetryNavigation.resolvedWindow(for: context)?.duration
        let limit = DashboardTelemetryNavigation.resolvedTransactionLimit(for: context)
        return DashboardTransactionsBuilder.build(
            records: records,
            windowDurationSeconds: windowDuration,
            limit: limit
        )
    }

    private static func makeTransactionsChrome(
        for context: DashboardWidgetRenderContext
    ) -> DashboardWidgetCardChrome {
        guard let presentation = transactionsPresentation(for: context) else {
            return DashboardWidgetCardChrome(accessibilityValue: "Unexpected transactions payload")
        }
        return DashboardWidgetCardChrome(
            subtitle: presentation.subtitle,
            severity: presentation.hasOnlyInvalidRecords ? .warning : .neutral,
            headerStatus: nil,
            accessibilityValue: presentation.accessibilitySummary,
            accessibilityHint: nil,
            onTap: nil
        )
    }

    @ViewBuilder
    private static func makeTransactionsBody(for context: DashboardWidgetRenderContext) -> some View {
        if let presentation = transactionsPresentation(for: context) {
            let effectiveRange = DashboardTelemetryNavigation.effectiveTimeRange(for: context)
            DashboardTransactionsWidgetView(
                presentation: presentation,
                onOpenTrace: makeOpenTraceAction(for: context, timeRange: effectiveRange)
            )
        } else {
            DashboardWidgetFailureView(
                title: "Unexpected widget data",
                message: "Expected transaction records for this widget.",
                severity: .warning
            )
        }
    }

    private static func makeOpenScopedLogsAction(
        for context: DashboardWidgetRenderContext,
        scope: LogScope
    ) -> (@MainActor () -> Void)? {
        guard let openLogs = context.navigation.openScopedLogs else {
            return nil
        }
        return { openLogs(scope) }
    }

    private static func makeOpenTraceAction(
        for context: DashboardWidgetRenderContext,
        timeRange: TimeRange
    ) -> (@MainActor (String) -> Void)? {
        guard let openTrace = context.navigation.openTrace else {
            return nil
        }
        return { traceID in openTrace(traceID, timeRange) }
    }

    // MARK: - session_health

    private static func sessionHealthPresentation(
        for context: DashboardWidgetRenderContext
    ) -> DashboardSessionHealthPresentation? {
        guard case .sessions(let rollups) = context.data else {
            return nil
        }
        let filter = DashboardTelemetryNavigation.resolvedSessionFilter(for: context)
        let limit = context.widget.limit.flatMap { $0 > 0 ? $0 : nil }
        return DashboardSessionHealthBuilder.build(
            rollups: rollups,
            filter: filter,
            limit: limit
        )
    }

    private static func makeSessionHealthChrome(
        for context: DashboardWidgetRenderContext
    ) -> DashboardWidgetCardChrome {
        guard let presentation = sessionHealthPresentation(for: context) else {
            return DashboardWidgetCardChrome(accessibilityValue: "Unexpected session health payload")
        }
        let borderSeverity: ObserveSeverity
        if presentation.hasOnlyInvalidRollups {
            borderSeverity = .warning
        } else if presentation.overallSeverity == .critical {
            borderSeverity = .critical
        } else if presentation.overallSeverity == .warning {
            borderSeverity = .warning
        } else {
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
    private static func makeSessionHealthBody(for context: DashboardWidgetRenderContext) -> some View {
        if let presentation = sessionHealthPresentation(for: context) {
            DashboardSessionHealthWidgetView(presentation: presentation)
        } else {
            DashboardWidgetFailureView(
                title: "Unexpected widget data",
                message: "Expected session rollups for this widget.",
                severity: .warning
            )
        }
    }
}
