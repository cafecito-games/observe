// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure, deterministic compiler that translates a ``DashboardDocument``, ``DashboardViewerState``,
/// ``DashboardMetricDiscovery``, and a single injected compile timestamp into a bounded
/// ``DashboardQueryPlan``.
///
/// Planning performs zero I/O or mutation. Equal inputs and compile clock always produce an equal plan.
public enum DashboardQueryPlanner: Sendable {
    /// Maximum number of live SSE `log_stream` widgets permitted on a single board.
    public static let maxLogStreamWidgets = 2

    internal struct BoardContext: Sendable {
        let document: DashboardDocument
        let compiledAt: Date
        let boardWindowResult: Result<DashboardAbsoluteWindow, DashboardPlanningError>
        let variableResolution: DashboardVariableResolver.Resolution
        let boardFormulaReport: DashboardBoardFormulaReport
    }

    internal struct PlanAccumulator {
        var expandedSectionIDs: Set<String> = []
        var sectionPlans: [DashboardSectionPlan] = []
        var orderedRequests: [DashboardRequestKey] = []
        var seenRequests: Set<DashboardRequestKey> = []
        var dependentsByRequest: [DashboardRequestKey: [DashboardWidgetPosition]] = [:]
        var visibleLogStreamCount = 0

        mutating func recordDependencies(for widgetPlan: DashboardWidgetPlan) {
            for requestKey in widgetPlan.requestKeys {
                if seenRequests.insert(requestKey).inserted {
                    orderedRequests.append(requestKey)
                }
                dependentsByRequest[requestKey, default: []].append(widgetPlan.position)
            }
        }
    }

    /// Compiles `document` into a canonical ``DashboardQueryPlan`` anchored at one `now` instant.
    public static func compile(
        document: DashboardDocument,
        viewerState: DashboardViewerState = DashboardViewerState(),
        metricDiscovery: DashboardMetricDiscovery = DashboardMetricDiscovery(),
        now: Date
    ) -> DashboardQueryPlan {
        let rangeOutcome = resolveBoardRange(document: document, viewerState: viewerState, now: now)
        let refreshOutcome = resolveRefreshInterval(document: document)
        let variableResolution = DashboardVariableResolver.resolve(
            document: document,
            viewerState: viewerState,
            metricDiscovery: metricDiscovery
        )

        let boardContext = BoardContext(
            document: document,
            compiledAt: now,
            boardWindowResult: rangeOutcome.windowResult,
            variableResolution: variableResolution,
            boardFormulaReport: DashboardFormulaLinter.lintBoard(document)
        )

        var accumulator = PlanAccumulator()
        accumulator.sectionPlans.reserveCapacity(document.sections.count)
        for section in document.sections {
            compileSection(
                section,
                isExpanded: viewerState.isSectionExpanded(section),
                context: boardContext,
                accumulator: &accumulator
            )
        }
        coalesceFormulaBatches(in: &accumulator)

        return DashboardQueryPlan(
            dashboardID: document.dashboard,
            compiledAt: now,
            resolvedRange: rangeOutcome.resolvedRange,
            resolvedBoardWindow: try? rangeOutcome.windowResult.get(),
            rangeError: rangeOutcome.error,
            refreshInterval: refreshOutcome.interval,
            refreshError: refreshOutcome.error,
            variables: variableResolution.variables,
            selectedVariables: variableResolution.selectedValues,
            expandedSectionIDs: accumulator.expandedSectionIDs,
            sections: accumulator.sectionPlans,
            requests: accumulator.orderedRequests,
            dependentsByRequest: accumulator.dependentsByRequest
        )
    }

    /// Convenience overload accepting a flat ``MetricNameInfo`` array returned by `MetricService.fetchMetricNames`.
    public static func compile(
        document: DashboardDocument,
        viewerState: DashboardViewerState = DashboardViewerState(),
        metricNames: [MetricNameInfo],
        now: Date
    ) -> DashboardQueryPlan {
        compile(
            document: document,
            viewerState: viewerState,
            metricDiscovery: DashboardMetricDiscovery(metrics: metricNames),
            now: now
        )
    }

    /// Convenience overload accepting an injected ``ObserveClock`` called exactly once per compile.
    public static func compile(
        document: DashboardDocument,
        viewerState: DashboardViewerState = DashboardViewerState(),
        metricDiscovery: DashboardMetricDiscovery = DashboardMetricDiscovery(),
        clock: ObserveClock
    ) -> DashboardQueryPlan {
        compile(
            document: document,
            viewerState: viewerState,
            metricDiscovery: metricDiscovery,
            now: clock()
        )
    }

    /// Returns the distinct project scopes that need `MetricService.fetchMetricNames(project:)`
    /// before compiling `document`. Empty when the board declares no `from: dimension` variables.
    public static func requiredMetricDiscoveryProjects(
        for document: DashboardDocument,
        viewerState: DashboardViewerState = DashboardViewerState()
    ) -> [String?] {
        DashboardVariableResolver.requiredDiscoveryProjects(
            for: document,
            viewerState: viewerState
        )
    }

    private static func compileSection(
        _ section: DashboardSection,
        isExpanded: Bool,
        context: BoardContext,
        accumulator: inout PlanAccumulator
    ) {
        if isExpanded {
            accumulator.expandedSectionIDs.insert(section.id)
        }

        var widgetPlans: [DashboardWidgetPlan] = []
        for row in section.rows {
            for widget in row.widgets {
                guard isExpanded else {
                    widgetPlans.append(
                        DashboardWidgetPlan(position: widget.position, kind: widget.kind, state: .collapsed)
                    )
                    continue
                }

                let state = compileWidget(
                    widget,
                    context: context,
                    visibleLogStreamCount: &accumulator.visibleLogStreamCount
                )
                let widgetPlan = DashboardWidgetPlan(position: widget.position, kind: widget.kind, state: state)
                widgetPlans.append(widgetPlan)
                accumulator.recordDependencies(for: widgetPlan)
            }
        }

        accumulator.sectionPlans.append(
            DashboardSectionPlan(sectionID: section.id, isExpanded: isExpanded, widgets: widgetPlans)
        )
    }
}

extension DashboardQueryPlanner {
    private struct BoardRangeOutcome {
        let resolvedRange: TimeRange?
        let windowResult: Result<DashboardAbsoluteWindow, DashboardPlanningError>
        let error: DashboardPlanningError?
    }

    private struct RefreshOutcome {
        let interval: TimeInterval?
        let error: DashboardPlanningError?
    }

    private static func resolveBoardRange(
        document: DashboardDocument,
        viewerState: DashboardViewerState,
        now: Date
    ) -> BoardRangeOutcome {
        if let overrideRange = viewerState.rangeOverride {
            switch validateAndResolveWindow(for: overrideRange, now: now) {
            case .success(let window):
                return BoardRangeOutcome(resolvedRange: overrideRange, windowResult: .success(window), error: nil)
            case .failure(let error):
                return BoardRangeOutcome(resolvedRange: nil, windowResult: .failure(error), error: error)
            }
        }

        let rawRange = document.range.isEmpty ? DashboardDocument.defaultRange : document.range
        guard let seconds = DashboardDurationParser.parsePositiveDuration(rawRange) else {
            let error = DashboardPlanningError.invalidDuration(field: "range", rawValue: rawRange)
            return BoardRangeOutcome(resolvedRange: nil, windowResult: .failure(error), error: error)
        }
        let range = TimeRange.relative(seconds)
        let window = DashboardAbsoluteWindow(from: now.addingTimeInterval(-seconds), to: now)
        return BoardRangeOutcome(resolvedRange: range, windowResult: .success(window), error: nil)
    }

    private static func validateAndResolveWindow(
        for range: TimeRange,
        now: Date
    ) -> Result<DashboardAbsoluteWindow, DashboardPlanningError> {
        guard now.timeIntervalSinceReferenceDate.isFinite else {
            return .failure(.invalidTimeRange(reason: "compile timestamp must be finite"))
        }
        switch range {
        case .relative(let duration):
            guard duration.isFinite, duration > 0 else {
                return .failure(.invalidTimeRange(reason: "relative range must be a finite positive duration"))
            }
            let from = now.addingTimeInterval(-duration)
            guard from.timeIntervalSinceReferenceDate.isFinite else {
                return .failure(.invalidTimeRange(reason: "resolved range start is non-finite"))
            }
            return .success(DashboardAbsoluteWindow(from: from, to: now))
        case .absolute(let from, let to):
            guard from.timeIntervalSinceReferenceDate.isFinite, to.timeIntervalSinceReferenceDate.isFinite else {
                return .failure(.invalidTimeRange(reason: "absolute range timestamps must be finite"))
            }
            let duration = to.timeIntervalSince(from)
            guard duration.isFinite, duration > 0 else {
                return .failure(.invalidTimeRange(reason: "absolute range end must be after start"))
            }
            return .success(DashboardAbsoluteWindow(from: from, to: to))
        }
    }

    private static func resolveRefreshInterval(document: DashboardDocument) -> RefreshOutcome {
        let rawRefresh = document.refresh.isEmpty ? DashboardDocument.defaultRefresh : document.refresh
        guard let seconds = DashboardDurationParser.parsePositiveDuration(rawRefresh) else {
            return RefreshOutcome(interval: nil, error: .invalidDuration(field: "refresh", rawValue: rawRefresh))
        }
        return RefreshOutcome(interval: seconds, error: nil)
    }
}
