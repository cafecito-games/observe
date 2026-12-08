// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

private struct NowPresentationContext: Sendable {
    let now: Date
    let calendar: Calendar
    let timeZone: TimeZone
    let locale: Locale

    init(now: Date, calendar: Calendar, timeZone: TimeZone, locale: Locale) {
        var configuredCalendar = calendar
        configuredCalendar.timeZone = timeZone
        self.now = now
        self.calendar = configuredCalendar
        self.timeZone = timeZone
        self.locale = locale
    }
}

private struct NowSeverityLookup: Sendable {
    let byStateID: [String: AlertSeverity]
    let byRuleID: [String: AlertSeverity]

    init(states: [AlertState]) {
        var stateMap: [String: AlertSeverity] = [:]
        var ruleMap: [String: AlertSeverity] = [:]
        for state in states {
            stateMap[state.id] = state.severity
            ruleMap[state.ruleID] = ruleMap[state.ruleID].map { max($0, state.severity) } ?? state.severity
        }
        self.byStateID = stateMap
        self.byRuleID = ruleMap
    }

    func severity(ruleID: String, groupKey: String?) -> AlertSeverity {
        let key = groupKey.flatMap { $0.isEmpty ? nil : "\(ruleID):\($0)" } ?? ruleID
        return byStateID[key] ?? byRuleID[ruleID] ?? .warning
    }
}

extension NowSnapshotPresentation {
    /// Derives the complete Now screen presentation from an ``AlertsSnapshot`` and per-rule sparklines.
    public static func build(
        from snapshot: AlertsSnapshot,
        sparklines: [String: Loadable<[MetricSeries]>],
        now: Date,
        calendar: Calendar,
        timeZone: TimeZone,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> NowSnapshotPresentation {
        let context = NowPresentationContext(now: now, calendar: calendar, timeZone: timeZone, locale: locale)
        let counts = NowSummaryCounts(
            firing: snapshot.firingCount,
            pending: snapshot.pendingCount,
            healthy: snapshot.healthyCount
        )
        let firingItems = snapshot.states
            .filter { $0.status == .firing }
            .sorted(by: compareActiveStates)
            .map { makeRuleItem(from: $0, sparklineSeriesState: sparklines[$0.id], context: context) }
        let pendingItems = snapshot.states
            .filter { $0.status == .pending }
            .sorted(by: compareActiveStates)
            .map { makeRuleItem(from: $0, sparklineSeriesState: sparklines[$0.id], context: context) }
        let resolvedToday = deriveResolvedToday(from: snapshot, context: context)
        return NowSnapshotPresentation(
            counts: counts,
            firing: firingItems,
            pending: pendingItems,
            resolvedToday: resolvedToday
        )
    }

    /// Computes the alert time window carried into sparkline queries and Alert Detail navigation.
    public static func alertWindow(
        for state: AlertState,
        metadata: AlertRuleParsedMetadata,
        now: Date
    ) -> TimeRange {
        var requiredSeconds: TimeInterval = 60 * 60
        if state.status == .firing || state.status == .pending {
            requiredSeconds = max(requiredSeconds, max(0, now.timeIntervalSince(state.since)))
        }
        if let windowDuration = metadata.windowDuration, windowDuration.isFinite, windowDuration > 0 {
            requiredSeconds = max(requiredSeconds, windowDuration * 2)
        }
        return presetWindow(covering: requiredSeconds)
    }

    /// Computes the alert time window for a resolved transition when drilling into Alert Detail.
    public static func alertWindow(for transition: AlertTransition, now: Date) -> TimeRange {
        let elapsed = max(0, now.timeIntervalSince(transition.transitionedAt))
        return presetWindow(covering: max(60 * 60, elapsed + 30 * 60))
    }

    private static func presetWindow(covering durationSeconds: TimeInterval) -> TimeRange {
        if durationSeconds <= 60 * 60 {
            return .last1Hour
        }
        if durationSeconds <= 6 * 60 * 60 {
            return .last6Hours
        }
        if durationSeconds <= 24 * 60 * 60 {
            return .last24Hours
        }
        return .last7Days
    }

    private static func compareActiveStates(_ lhs: AlertState, _ rhs: AlertState) -> Bool {
        if lhs.severity != rhs.severity {
            return lhs.severity > rhs.severity
        }
        if lhs.since != rhs.since {
            return lhs.since > rhs.since
        }
        if lhs.lastEvaluatedAt != rhs.lastEvaluatedAt {
            return lhs.lastEvaluatedAt > rhs.lastEvaluatedAt
        }
        return lhs.id < rhs.id
    }

    private static func makeRuleItem(
        from state: AlertState,
        sparklineSeriesState: Loadable<[MetricSeries]>?,
        context: NowPresentationContext
    ) -> NowAlertRuleItem {
        let metadata = AlertRuleSummaryParser.parse(state: state)
        let window = alertWindow(for: state, metadata: metadata, now: context.now)
        let unit = resolvedUnitString(from: sparklineSeriesState?.value, inferredUnit: metadata.inferredUnit)
        let chartUnit = AlertRuleSummaryParser.chartUnit(for: unit)
        let chartScale = AlertRuleSummaryParser.chartValueScale(for: unit)
        let formattedValue = state.lastValue.map {
            ObserveMetricValueFormatter.format($0, unit: unit, locale: context.locale)
        }
        let multiple = makeThresholdMultipleLabel(
            value: state.lastValue,
            threshold: metadata.threshold,
            locale: context.locale
        )
        let elapsed = max(0, context.now.timeIntervalSince(state.since))
        let sparklineDataState = sparklineSeriesState?.map { seriesList in
            extractSparklineData(
                from: seriesList,
                preferredAggregation: metadata.aggregation,
                unit: chartUnit,
                scale: chartScale
            )
        }
        return NowAlertRuleItem(
            id: state.id,
            ruleID: state.ruleID,
            groupKey: state.groupKey,
            status: state.status,
            severity: state.severity,
            since: state.since,
            lastEvaluatedAt: state.lastEvaluatedAt,
            currentValue: state.lastValue,
            unit: unit,
            conditionSummary: buildConditionSubtitle(
                state: state, metadata: metadata, unit: unit, locale: context.locale),
            formattedValue: formattedValue,
            thresholdMultipleLabel: multiple,
            durationLabel: formatCompactDuration(seconds: elapsed, locale: context.locale),
            alertWindow: window,
            chartThreshold: makeChartThreshold(for: state, threshold: metadata.threshold, scale: chartScale),
            chartUnit: chartUnit,
            sparklineQuery: metadata.makeSparklineQuery(timeRange: window),
            sparklineState: sparklineDataState
        )
    }

    private static func deriveResolvedToday(
        from snapshot: AlertsSnapshot,
        context: NowPresentationContext
    ) -> [NowResolvedItem] {
        let severityLookup = NowSeverityLookup(states: snapshot.states)
        let latest = deduplicateResolvedTransitions(from: snapshot.history, context: context)
        return
            latest
            .map { makeResolvedItem(from: $0, severityLookup: severityLookup, context: context) }
            .sorted(by: compareResolvedItems)
    }

    private static func deduplicateResolvedTransitions(
        from history: [AlertTransition],
        context: NowPresentationContext
    ) -> [AlertTransition] {
        var latestByInstance: [String: AlertTransition] = [:]
        for transition in history {
            let isResolvedToday =
                transition.fromStatus == .firing
                && transition.toStatus == .ok
                && context.calendar.isDate(transition.transitionedAt, inSameDayAs: context.now)
            guard isResolvedToday else {
                continue
            }
            let key =
                transition.groupKey.flatMap { $0.isEmpty ? nil : "\(transition.ruleID):\($0)" } ?? transition.ruleID
            if let existing = latestByInstance[key] {
                let isNewer =
                    transition.transitionedAt > existing.transitionedAt
                    || (transition.transitionedAt == existing.transitionedAt && transition.id > existing.id)
                if isNewer {
                    latestByInstance[key] = transition
                }
            } else {
                latestByInstance[key] = transition
            }
        }
        return Array(latestByInstance.values)
    }

    private static func makeResolvedItem(
        from transition: AlertTransition,
        severityLookup: NowSeverityLookup,
        context: NowPresentationContext
    ) -> NowResolvedItem {
        let severity = severityLookup.severity(ruleID: transition.ruleID, groupKey: transition.groupKey)
        let metadata = AlertRuleSummaryParser.parse(transition: transition)
        let relativeLabel = ObserveRelativeTimestampFormatter.format(
            transition.transitionedAt,
            relativeTo: context.now,
            calendar: context.calendar,
            timeZone: context.timeZone,
            locale: context.locale
        )
        return NowResolvedItem(
            id: transition.id,
            ruleID: transition.ruleID,
            groupKey: transition.groupKey,
            severity: severity,
            transitionedAt: transition.transitionedAt,
            summaryTitle: buildResolvedTitle(transition: transition, metadata: metadata, locale: context.locale),
            relativeTimeLabel: relativeLabel,
            alertWindow: alertWindow(for: transition, now: context.now)
        )
    }

    private static func compareResolvedItems(_ lhs: NowResolvedItem, _ rhs: NowResolvedItem) -> Bool {
        if lhs.severity != rhs.severity {
            return lhs.severity > rhs.severity
        }
        if lhs.transitionedAt != rhs.transitionedAt {
            return lhs.transitionedAt > rhs.transitionedAt
        }
        return lhs.id > rhs.id
    }

    private static func makeThresholdMultipleLabel(
        value: Double?,
        threshold: AlertThresholdCondition?,
        locale: Locale
    ) -> String? {
        guard let value, let threshold else {
            return nil
        }
        return threshold.formattedMultiple(for: value, locale: locale)
    }

    private static func makeChartThreshold(
        for state: AlertState,
        threshold: AlertThresholdCondition?,
        scale: Double
    ) -> ObserveChartThreshold? {
        guard let threshold else {
            return nil
        }
        let severity = state.status == .pending ? .warning : observeSeverity(for: state.severity)
        return ObserveChartThreshold(
            value: threshold.value * scale,
            direction: threshold.comparison.chartDirection,
            severity: severity
        )
    }

    private static func resolvedUnitString(from seriesList: [MetricSeries]?, inferredUnit: String?) -> String? {
        let rawUnit = seriesList?.first?.unit?.trimmingCharacters(in: .whitespacesAndNewlines)
        return (rawUnit?.isEmpty == false) ? rawUnit : inferredUnit
    }

    private static func extractSparklineData(
        from seriesList: [MetricSeries],
        preferredAggregation: MetricAggregation?,
        unit: ObserveChartUnit,
        scale: Double
    ) -> NowSparklineData {
        guard let primarySeries = seriesList.first else {
            return NowSparklineData(points: [], unit: unit)
        }
        let sortedPoints = primarySeries.points.sorted { $0.timestamp < $1.timestamp }
        let chartPoints: [ObserveChartPoint] = sortedPoints.compactMap { point in
            guard let sampleValue = resolveSampleValue(from: point, preferredAggregation: preferredAggregation),
                sampleValue.isFinite
            else {
                return nil
            }
            return ObserveChartPoint(timestamp: point.timestamp, value: sampleValue * scale)
        }
        let firstDate = chartPoints.first?.timestamp
        let lastDate = chartPoints.last?.timestamp
        let dateRange: ClosedRange<Date>? =
            if let firstDate, let lastDate, firstDate < lastDate {
                firstDate...lastDate
            } else {
                nil
            }
        return NowSparklineData(points: chartPoints, unit: unit, timeRange: dateRange)
    }

    private static func resolveSampleValue(
        from point: MetricPoint,
        preferredAggregation: MetricAggregation?
    ) -> Double? {
        if let preferredAggregation, let matched = point.value(for: preferredAggregation) {
            return matched
        }
        if let avgValue = point.value(for: .avg) {
            return avgValue
        }
        guard let firstKey = point.values.keys.sorted().first else {
            return nil
        }
        return point.values[firstKey]
    }

    private static func buildConditionSubtitle(
        state: AlertState,
        metadata: AlertRuleParsedMetadata,
        unit: String?,
        locale: Locale
    ) -> String {
        var parts: [String] = []
        let trimmedGroup = state.groupKey?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !trimmedGroup.isEmpty {
            parts.append(trimmedGroup.replacingOccurrences(of: ",", with: " · "))
        }
        if let metricName = metadata.metricName, metricName != state.ruleID {
            let aggSuffix = metadata.aggregation.map { " (\($0.rawValue))" } ?? ""
            parts.append("\(metricName)\(aggSuffix)")
        }
        if let threshold = metadata.threshold {
            let formatted = ObserveMetricValueFormatter.format(threshold.value, unit: unit, locale: locale)
            var conditionText = "\(threshold.comparison.proseLabel) \(formatted)"
            if let windowDuration = metadata.windowDuration, windowDuration > 0 {
                conditionText += " over \(formatCompactDuration(seconds: windowDuration, locale: locale))"
            }
            parts.append(conditionText)
        } else {
            let trimmedMessage = state.lastMessage?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if !trimmedMessage.isEmpty {
                parts.append(trimmedMessage)
            }
        }
        return parts.isEmpty ? state.severity.rawValue.capitalized : parts.joined(separator: " · ")
    }

    private static func buildResolvedTitle(
        transition: AlertTransition,
        metadata: AlertRuleParsedMetadata,
        locale: Locale
    ) -> String {
        let baseName = metadata.metricName ?? transition.ruleID
        if let threshold = metadata.threshold {
            let formatted = ObserveMetricValueFormatter.format(
                threshold.value,
                unit: metadata.inferredUnit,
                locale: locale
            )
            return "\(baseName) \(threshold.comparison.proseLabel) \(formatted)"
        }
        let trimmedGroup = transition.groupKey?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmedGroup.isEmpty ? baseName : "\(baseName) · \(trimmedGroup)"
    }

    private static func observeSeverity(for alertSeverity: AlertSeverity) -> ObserveSeverity {
        switch alertSeverity {
        case .critical:
            return .critical
        case .warning:
            return .warning
        case .info:
            return .neutral
        }
    }

    private static func formatCompactDuration(seconds: TimeInterval, locale: Locale) -> String {
        let clamped = max(0, seconds)
        if clamped < 60 {
            return "\(Int(clamped.rounded(.down)))s"
        }
        return ObserveDurationFormatter.format(seconds: clamped, locale: locale)
    }
}
