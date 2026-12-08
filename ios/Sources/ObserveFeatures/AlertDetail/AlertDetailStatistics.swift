// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure calculations for Alert Detail rule matching, series extraction, current/peak/baseline
/// statistics, and correlation selection.
public enum AlertDetailCalculator: Sendable {
    /// Resolves a single ``AlertRuleDetailSnapshot`` for `ruleID` from an ``AlertsSnapshot``.
    ///
    /// Supports both canonical `ruleID` values (selecting the highest-priority grouped instance if
    /// multiple exist) and composite `ruleID:groupKey` identifiers. Falls back to transition history
    /// when a rule has no active state entry in `snapshot.states`.
    public static func resolveRuleSnapshot(
        ruleID: String,
        from snapshot: AlertsSnapshot
    ) -> AlertRuleDetailSnapshot? {
        if let exactInstance = snapshot.states.first(where: { $0.id == ruleID }) {
            return makeDetailSnapshot(state: exactInstance, from: snapshot)
        }

        let matchingStates = snapshot.states.filter { $0.ruleID == ruleID }
        if let primaryState = matchingStates.sorted(by: compareStatePriority).first {
            return makeDetailSnapshot(state: primaryState, from: snapshot)
        }

        let matchingTransitions = snapshot.history
            .filter { transitionMatches(ruleID: ruleID, transition: $0) }
            .sorted(by: compareTransitionsChronologically)

        guard let latestTransition = matchingTransitions.last else {
            return nil
        }

        let targetGroup = normalizedGroupKey(latestTransition.groupKey)
        let scopedTransitions = matchingTransitions.filter {
            normalizedGroupKey($0.groupKey) == targetGroup
        }

        let metadata = AlertRuleSummaryParser.parse(transition: latestTransition)
        return AlertRuleDetailSnapshot(
            ruleID: latestTransition.ruleID,
            state: nil,
            metadata: metadata,
            transitions: scopedTransitions,
            status: latestTransition.toStatus,
            severity: .warning,
            since: latestTransition.transitionedAt,
            lastEvaluatedAt: latestTransition.transitionedAt,
            lastValue: latestTransition.value,
            groupKey: latestTransition.groupKey
        )
    }

    /// Extracts sorted raw `(timestamp, value)` samples from the primary metric series.
    public static func extractRawSamples(
        from seriesList: [MetricSeries],
        preferredAggregation: MetricAggregation?
    ) -> [(timestamp: Date, value: Double)] {
        guard let primarySeries = seriesList.first else {
            return []
        }
        return primarySeries.points
            .sorted { $0.timestamp < $1.timestamp }
            .compactMap { point in
                guard let value = resolveSampleValue(from: point, preferredAggregation: preferredAggregation),
                    value.isFinite
                else {
                    return nil
                }
                return (timestamp: point.timestamp, value: value)
            }
    }

    /// Evaluates whether `value` breaches `condition` according to its comparison operator.
    public static func isBreaching(_ value: Double, condition: AlertThresholdCondition) -> Bool {
        guard value.isFinite, condition.value.isFinite else {
            return false
        }
        switch condition.comparison {
        case .greaterThan:
            return value > condition.value
        case .greaterThanOrEqual:
            return value >= condition.value
        case .lessThan:
            return value < condition.value
        case .lessThanOrEqual:
            return value <= condition.value
        case .equal:
            return value == condition.value
        }
    }

    /// Computes exact statistical median of finite values, returning `nil` when `values` is empty.
    public static func median(of values: [Double]) -> Double? {
        let sorted = values.filter(\.isFinite).sorted()
        guard !sorted.isEmpty else {
            return nil
        }
        let midpoint = sorted.count / 2
        if sorted.count.isMultiple(of: 2) {
            return (sorted[midpoint - 1] + sorted[midpoint]) / 2.0
        }
        return sorted[midpoint]
    }

    /// Computes the explicitly defined baseline from `lookbackValues`: the median of non-breaching
    /// (quiet) samples when at least one quiet sample exists, otherwise the median of all samples.
    public static func computeBaseline(
        lookbackValues: [Double],
        threshold: AlertThresholdCondition?,
        lookbackLabel: String
    ) -> AlertDetailBaseline? {
        let finiteValues = lookbackValues.filter(\.isFinite)
        guard !finiteValues.isEmpty else {
            return nil
        }

        if let threshold {
            let quietValues = finiteValues.filter { !isBreaching($0, condition: threshold) }
            if let quietMedian = median(of: quietValues) {
                return AlertDetailBaseline(
                    value: quietMedian,
                    method: .quietPeriodMedian,
                    lookbackLabel: lookbackLabel,
                    sampleCount: quietValues.count
                )
            }
        }

        guard let allMedian = median(of: finiteValues) else {
            return nil
        }
        return AlertDetailBaseline(
            value: allMedian,
            method: .allSamplesMedian,
            lookbackLabel: lookbackLabel,
            sampleCount: finiteValues.count
        )
    }

    /// Builds the complete ``AlertDetailSeriesState`` from a fetched metric query result and optional
    /// baseline lookback input.
    public static func buildSeriesState(
        detail: AlertRuleDetailSnapshot,
        window: AlertSeriesWindow,
        queryResult: MetricQueryResult,
        baselineInput: AlertBaselineInput? = nil
    ) -> AlertDetailSeriesState {
        let rawSamples = extractRawSamples(
            from: queryResult.series,
            preferredAggregation: detail.metadata.aggregation
        )
        let resolvedUnit = resolvedUnitString(
            from: queryResult.series,
            inferredUnit: detail.metadata.inferredUnit
        )
        let chartUnit = AlertRuleSummaryParser.chartUnit(for: resolvedUnit)
        let chartScale = AlertRuleSummaryParser.chartValueScale(for: resolvedUnit)

        let chartPoints = rawSamples.map { sample in
            ObserveChartPoint(timestamp: sample.timestamp, value: sample.value * chartScale)
        }
        let rawValues = rawSamples.map(\.value)
        let currentValue = rawValues.last ?? detail.lastValue
        let peakValue = rawValues.max()

        let effectiveBaselineValues = baselineInput?.samples ?? rawValues
        let effectiveBaselineLabel = baselineInput?.lookbackLabel ?? window.timeRange.shortLabel
        let baseline = computeBaseline(
            lookbackValues: effectiveBaselineValues,
            threshold: detail.metadata.threshold,
            lookbackLabel: effectiveBaselineLabel
        )

        let chartThreshold = makeChartThreshold(detail: detail, unit: resolvedUnit, scale: chartScale)

        return AlertDetailSeriesState(
            isMetricBacked: true,
            seriesName: detail.metadata.metricName ?? detail.displayTitle,
            timeRange: window.timeRange,
            windowBounds: window.bounds,
            step: window.step,
            points: chartPoints,
            threshold: chartThreshold,
            rawUnit: resolvedUnit,
            chartUnit: chartUnit,
            currentValue: currentValue,
            peakValue: peakValue,
            baseline: baseline
        )
    }

    /// Builds a series state for non-metric alert rules (such as log-rate or new-issue rules).
    public static func buildNonMetricSeriesState(
        detail: AlertRuleDetailSnapshot,
        window: AlertSeriesWindow
    ) -> AlertDetailSeriesState {
        let rawUnit = detail.metadata.inferredUnit
        return AlertDetailSeriesState(
            isMetricBacked: false,
            seriesName: detail.displayTitle,
            timeRange: window.timeRange,
            windowBounds: window.bounds,
            step: window.step,
            points: [],
            threshold: nil,
            rawUnit: rawUnit,
            chartUnit: AlertRuleSummaryParser.chartUnit(for: rawUnit),
            currentValue: detail.lastValue,
            peakValue: nil,
            baseline: nil
        )
    }

    /// Selects the highest-priority issue first seen inside `window`, if any.
    public static func selectIssueFirstSeen(
        from issues: [IssueGroup],
        in window: ClosedRange<Date>
    ) -> IssueGroup? {
        let matching = issues.filter { issue in
            issue.firstSeen >= window.lowerBound && issue.firstSeen <= window.upperBound
        }
        return matching.sorted(by: compareIssuePriority).first
    }

    /// Selects the slowest transaction with a valid `traceID` from the returned window transactions.
    public static func selectSlowestTrace(from transactions: [TransactionRecord]) -> AlertCorrelatedTrace? {
        let candidates = transactions.filter {
            !$0.traceID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        guard let slowest = candidates.sorted(by: compareSlowestTransaction).first else {
            return nil
        }
        return AlertCorrelatedTrace(transaction: slowest)
    }
}

extension AlertDetailCalculator {
    private static func makeDetailSnapshot(
        state: AlertState,
        from snapshot: AlertsSnapshot
    ) -> AlertRuleDetailSnapshot {
        let normalizedStateGroup = normalizedGroupKey(state.groupKey)
        let matchingTransitions = snapshot.history
            .filter { transition in
                transition.ruleID == state.ruleID
                    && normalizedGroupKey(transition.groupKey) == normalizedStateGroup
            }
            .sorted(by: compareTransitionsChronologically)

        let metadata = AlertRuleSummaryParser.parse(state: state)
        return AlertRuleDetailSnapshot(
            ruleID: state.ruleID,
            state: state,
            metadata: metadata,
            transitions: matchingTransitions,
            status: state.status,
            severity: state.severity,
            since: state.since,
            lastEvaluatedAt: state.lastEvaluatedAt,
            lastValue: state.lastValue,
            groupKey: state.groupKey
        )
    }

    private static func transitionMatches(ruleID: String, transition: AlertTransition) -> Bool {
        if transition.ruleID == ruleID {
            return true
        }
        if let groupKey = normalizedGroupKey(transition.groupKey), ruleID == "\(transition.ruleID):\(groupKey)" {
            return true
        }
        return false
    }

    private static func normalizedGroupKey(_ groupKey: String?) -> String? {
        guard let trimmed = groupKey?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }

    private static func compareStatePriority(_ lhs: AlertState, _ rhs: AlertState) -> Bool {
        let lhsRank = statusPriority(lhs.status)
        let rhsRank = statusPriority(rhs.status)
        if lhsRank != rhsRank {
            return lhsRank > rhsRank
        }
        if lhs.severity != rhs.severity {
            return lhs.severity > rhs.severity
        }
        if lhs.since != rhs.since {
            return lhs.since > rhs.since
        }
        return lhs.id < rhs.id
    }

    private static func statusPriority(_ status: AlertStatus) -> Int {
        switch status {
        case .firing:
            return 2
        case .pending:
            return 1
        case .ok:
            return 0
        }
    }

    private static func compareTransitionsChronologically(_ lhs: AlertTransition, _ rhs: AlertTransition) -> Bool {
        if lhs.transitionedAt != rhs.transitionedAt {
            return lhs.transitionedAt < rhs.transitionedAt
        }
        return lhs.id < rhs.id
    }

    private static func compareIssuePriority(_ lhs: IssueGroup, _ rhs: IssueGroup) -> Bool {
        let lhsUnresolved = lhs.status == .unresolved
        let rhsUnresolved = rhs.status == .unresolved
        if lhsUnresolved != rhsUnresolved {
            return lhsUnresolved
        }
        if lhs.level != rhs.level {
            return lhs.level > rhs.level
        }
        if lhs.firstSeen != rhs.firstSeen {
            return lhs.firstSeen > rhs.firstSeen
        }
        if lhs.eventCount != rhs.eventCount {
            return lhs.eventCount > rhs.eventCount
        }
        return lhs.groupID < rhs.groupID
    }

    private static func compareSlowestTransaction(_ lhs: TransactionRecord, _ rhs: TransactionRecord) -> Bool {
        if lhs.durationMilliseconds != rhs.durationMilliseconds {
            return lhs.durationMilliseconds > rhs.durationMilliseconds
        }
        if lhs.timestamp != rhs.timestamp {
            return lhs.timestamp > rhs.timestamp
        }
        return lhs.traceID < rhs.traceID
    }

    private static func resolvedUnitString(from seriesList: [MetricSeries], inferredUnit: String?) -> String? {
        let rawUnit = seriesList.first?.unit?.trimmingCharacters(in: .whitespacesAndNewlines)
        return (rawUnit?.isEmpty == false) ? rawUnit : inferredUnit
    }

    private static func resolveSampleValue(
        from point: MetricPoint,
        preferredAggregation: MetricAggregation?
    ) -> Double? {
        if let preferredAggregation, let matched = point.value(for: preferredAggregation) {
            return matched
        }
        if let averageValue = point.value(for: .avg) {
            return averageValue
        }
        guard let firstKey = point.values.keys.sorted().first else {
            return nil
        }
        return point.values[firstKey]
    }

    private static func makeChartThreshold(
        detail: AlertRuleDetailSnapshot,
        unit: String?,
        scale: Double
    ) -> ObserveChartThreshold? {
        guard let threshold = detail.metadata.threshold else {
            return nil
        }
        let formattedThreshold = ObserveMetricValueFormatter.format(threshold.value, unit: unit)
        let severity: ObserveSeverity =
            detail.status == .pending
            ? .warning
            : (detail.severity == .critical ? .critical : (detail.severity == .warning ? .warning : .neutral))
        return ObserveChartThreshold(
            value: threshold.value * scale,
            direction: threshold.comparison.chartDirection,
            label: "threshold \(formattedThreshold)",
            severity: severity
        )
    }
}
