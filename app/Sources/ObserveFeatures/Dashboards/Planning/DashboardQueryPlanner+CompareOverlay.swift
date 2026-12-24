// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func validateCompareOption(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        guard let compare = widget.compare else {
            return
        }
        switch widgetType {
        case .stat:
            guard compare == .previousWindow else {
                throw .invalidWidgetConfiguration(reason: "stat widgets only support compare: previous_window")
            }
        case .timeseries:
            if case .offset(let raw) = compare {
                guard DashboardDurationParser.parsePositiveDuration(raw) != nil else {
                    throw .invalidDuration(field: "compare", rawValue: raw)
                }
            }
        default:
            throw .invalidWidgetConfiguration(reason: "compare is only supported on stat and timeseries widgets")
        }
    }

    internal static func resolveTimeseriesComparisonOffset(
        compare: DashboardCompareMode?,
        window: DashboardAbsoluteWindow
    ) throws(DashboardPlanningError) -> TimeInterval? {
        guard let compare else {
            return nil
        }
        let offsetSeconds: TimeInterval
        switch compare {
        case .previousWindow:
            offsetSeconds = window.duration
        case .offset(let raw):
            guard let parsed = DashboardDurationParser.parsePositiveDuration(raw) else {
                throw .invalidDuration(field: "compare", rawValue: raw)
            }
            offsetSeconds = parsed
        }
        guard offsetSeconds.isFinite, offsetSeconds > 0 else {
            throw .invalidTimeRange(reason: "comparison offset must be a finite positive duration")
        }
        let shifted = window.shiftedBack(by: offsetSeconds)
        let minimumEpoch: TimeInterval = -62_135_596_800  // 0001-01-01T00:00:00Z
        guard shifted.from.timeIntervalSince1970.isFinite,
            shifted.to.timeIntervalSince1970.isFinite,
            shifted.from.timeIntervalSince1970 >= minimumEpoch,
            shifted.to > shifted.from,
            shifted.from < window.from,
            shifted.to < window.to
        else {
            throw .invalidTimeRange(reason: "comparison offset causes shifted timestamp underflow")
        }
        return offsetSeconds
    }

    internal static func finalizeMetricPlanState(
        primary: CanonicalMetricRequest,
        input: MetricExecutionInput,
        window: DashboardAbsoluteWindow,
        annotations: [DashboardAnnotationExecution] = []
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if input.widgetType == .timeseries {
            let offsetSeconds = try resolveTimeseriesComparisonOffset(compare: input.widget.compare, window: window)
            let previousKey = offsetSeconds.map { DashboardRequestKey.metric(primary.shiftedBack(by: $0)) }
            return .executable(
                DashboardWidgetExecution(
                    primaryRequest: .metric(primary),
                    previousWindowRequest: previousKey,
                    comparisonOffset: offsetSeconds,
                    allowsBaselineDegradation: offsetSeconds != nil,
                    annotations: annotations
                )
            )
        }
        let previousKey = try resolveMetricComparisonRequest(primary: primary, input: input, window: window)
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metric(primary),
                previousWindowRequest: previousKey,
                annotations: annotations
            )
        )
    }

    internal static func resolveMetricComparisonRequest(
        primary: CanonicalMetricRequest,
        input: MetricExecutionInput,
        window: DashboardAbsoluteWindow
    ) throws(DashboardPlanningError) -> DashboardRequestKey? {
        switch try resolveStatComparisonWindowPlan(for: input.widget, widgetType: input.widgetType, window: window) {
        case .none:
            return nil
        case .previousWindow:
            return .metric(primary.previousWindowRequest)
        case .shifted(let offsetSeconds):
            return .metric(primary.shiftedRequest(by: -offsetSeconds))
        }
    }

    internal static func validateLogExecutionInputs(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        namedQuery: DashboardNamedQuery?
    ) throws(DashboardPlanningError) {
        if let namedQuery {
            try validateNamedLogQuery(namedQuery)
        }
        if widgetType == .bar && widget.effectiveBarMode.isMultiSeries {
            let resolvedGroupBy = try validateGroupBy(widget.groupBy)
            try validateMultiSeriesBarDimensions(widget, effectiveGroupBy: resolvedGroupBy, isFormula: false)
        }
        if widgetType == .treemap {
            let resolvedGroupBy = try validateGroupBy(widget.groupBy)
            guard !resolvedGroupBy.isEmpty else {
                throw .invalidGroupBy(
                    reason: "treemap widget requires at least one group_by dimension to define hierarchy levels"
                )
            }
        }
    }

    internal struct LogWidgetPlanInput {
        let primary: CanonicalLogRequest
        let widget: DashboardWidget
        let widgetType: DashboardWidgetType
        let window: DashboardAbsoluteWindow
        let bucketStep: TimeInterval?
        let annotations: [DashboardAnnotationExecution]
    }

    internal static func buildLogWidgetPlanState(
        _ input: LogWidgetPlanInput
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        if input.widgetType == .timeseries {
            let offsetSeconds = try resolveTimeseriesComparisonOffset(
                compare: input.widget.compare,
                window: input.window
            )
            let previousKey = offsetSeconds.map { DashboardRequestKey.log(input.primary.shiftedBack(by: $0)) }
            return .executable(
                DashboardWidgetExecution(
                    primaryRequest: .log(input.primary),
                    previousWindowRequest: previousKey,
                    comparisonOffset: offsetSeconds,
                    allowsBaselineDegradation: offsetSeconds != nil,
                    logBucketStep: input.bucketStep,
                    annotations: input.annotations
                )
            )
        }
        let previousKey = try resolveLogComparisonRequest(
            primary: input.primary,
            widget: input.widget,
            widgetType: input.widgetType,
            window: input.window
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .log(input.primary),
                previousWindowRequest: previousKey,
                logBucketStep: input.bucketStep,
                annotations: input.annotations
            )
        )
    }

    internal static func makeFormulaExecutionPlan(
        batchRequest: CanonicalMetricBatchRequest,
        primaryName: String,
        sparklineName: String?,
        input: SingleWidgetBatchInput
    ) -> DashboardWidgetPlanState {
        let shiftedComparison = makeShiftedFormulaComparisonRequest(input: input, primaryName: primaryName)
        let semanticIdentity = FormulaWidgetSemanticIdentity(
            leafQueries: input.leaves.queries,
            helperFormulas: input.graph.helperFormulas,
            primarySpec: input.primarySpec,
            sparklineSpec: input.sparklineSpec,
            step: input.leaves.step
        )
        let timeseriesPreviousRequest = input.comparisonOffset.map {
            DashboardRequestKey.metricBatch(batchRequest.shiftedBack(by: $0))
        }
        let target = DashboardFormulaTarget(
            primaryFormulaName: primaryName,
            sparklineFormulaName: sparklineName,
            comparisonFormulaName: shiftedComparison?.formulaName,
            baselineFormulaName: input.comparisonOffset != nil ? primaryName : nil,
            effectiveAggregation: input.effectiveAggregation,
            groupedDimensions: input.leaves.groupedDimensions,
            top: input.resolvedTop,
            semanticIdentity: semanticIdentity
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metricBatch(batchRequest),
                previousWindowRequest: shiftedComparison?.request ?? timeseriesPreviousRequest,
                comparisonOffset: input.comparisonOffset,
                allowsBaselineDegradation: input.comparisonOffset != nil,
                formulaTarget: target,
                annotations: input.annotations
            )
        )
    }

    internal static func coalesceBaselineFormulaBatches(in accumulator: inout PlanAccumulator) {
        let entries = collectBaselineFormulaWidgetEntries(in: accumulator.sectionPlans)
        guard entries.count >= 2 else {
            return
        }

        var buckets: [FormulaBucket] = []
        for entry in entries {
            if let bucketIndex = buckets.firstIndex(where: { $0.canAccept(entry) }) {
                buckets[bucketIndex].append(entry)
            } else {
                var newBucket = FormulaBucket(window: entry.batchRequest.window, step: entry.batchRequest.step)
                newBucket.append(entry)
                buckets.append(newBucket)
            }
        }

        var updatedPlansByPosition: [DashboardWidgetPosition: DashboardWidgetPlan] = [:]
        for bucket in buckets {
            let finalized = bucket.buildFinalizedRequest()
            let baselineRequestKey = DashboardRequestKey.metricBatch(finalized.request)
            for entry in bucket.entries {
                guard let remapped = finalized.remappedTargets[.widget(entry.widgetPlan.position)] else {
                    continue
                }
                let updatedTarget = entry.target.remappingBaseline(
                    baselineFormulaName: remapped.primaryFormulaName
                )
                let updatedExecution = DashboardWidgetExecution(
                    primaryRequest: entry.execution.primaryRequest,
                    previousWindowRequest: baselineRequestKey,
                    comparisonOffset: entry.execution.comparisonOffset,
                    allowsBaselineDegradation: entry.execution.allowsBaselineDegradation,
                    alertFilter: entry.execution.alertFilter,
                    issueProjection: entry.execution.issueProjection,
                    logBucketStep: entry.execution.logBucketStep,
                    formulaTarget: updatedTarget,
                    annotations: entry.execution.annotations
                )
                updatedPlansByPosition[entry.widgetPlan.position] = DashboardWidgetPlan(
                    position: entry.widgetPlan.position,
                    kind: entry.widgetPlan.kind,
                    state: .executable(updatedExecution)
                )
            }
        }

        rebuildAccumulator(in: &accumulator, replacing: updatedPlansByPosition)
    }

    private static func collectBaselineFormulaWidgetEntries(
        in sections: [DashboardSectionPlan]
    ) -> [FormulaWidgetEntry] {
        var entries: [FormulaWidgetEntry] = []
        for (sectionIndex, section) in sections.enumerated() {
            for (widgetIndex, widgetPlan) in section.widgets.enumerated() {
                guard case .executable(let execution) = widgetPlan.state,
                    case .metricBatch(let baselineBatch) = execution.previousWindowRequest,
                    let target = execution.formulaTarget,
                    let baselineFormulaName = target.baselineFormulaName,
                    let identity = target.semanticIdentity
                else {
                    continue
                }
                let baselineIdentity = FormulaWidgetSemanticIdentity(
                    leafQueries: identity.leafQueries,
                    helperFormulas: identity.helperFormulas,
                    primarySpec: identity.primarySpec,
                    sparklineSpec: nil,
                    step: identity.step
                )
                entries.append(
                    FormulaWidgetEntry(
                        owner: .widget(widgetPlan.position),
                        sectionIndex: sectionIndex,
                        widgetIndex: widgetIndex,
                        widgetPlan: widgetPlan,
                        execution: execution,
                        batchRequest: baselineBatch,
                        target: target,
                        identity: baselineIdentity,
                        preferredPrimaryName: baselineFormulaName
                    )
                )
            }
        }
        return entries
    }
}
