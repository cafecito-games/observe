// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal struct SplitLogFilters {
        let service: String?
        let serverID: String?
        let environment: String?
        let release: String?
        let traceID: String?
        let attributes: [DashboardCanonicalFilter]
    }

    internal static func resolveMetricOrLogSource(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedSource {
        try validateSourceMutualExclusivity(widget)

        if let queryName = DashboardVariableResolver.normalizeOptionalRawString(widget.query) {
            return try resolveNamedSource(queryName: queryName, context: context)
        }

        let trimmedMetric = widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasInlineMetric = trimmedMetric?.isEmpty == false

        if let inlineSource = widget.source {
            return try resolveInlineSource(
                inlineSource,
                trimmedMetric: trimmedMetric,
                hasInlineMetric: hasInlineMetric
            )
        }
        if let metric = trimmedMetric, !metric.isEmpty {
            return ResolvedSource(querySource: .metrics, namedQuery: nil, metricName: metric)
        }
        throw .invalidDataSource(
            reason: "\(widgetType.rawValue) widget requires query, formula, or inline metric/source"
        )
    }

    private static func resolveNamedSource(
        queryName: String,
        context: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedSource {
        guard let namedQuery = context.document.queries[queryName] else {
            if context.document.formulas[queryName] != nil {
                throw .namedQueryIsFormula(name: queryName)
            }
            throw .missingNamedQuery(name: queryName)
        }
        let effectiveSource = namedQuery.source ?? .metrics
        guard effectiveSource == .metrics else {
            return ResolvedSource(querySource: .logs, namedQuery: namedQuery, metricName: nil)
        }
        guard let metric = namedQuery.metric?.trimmingCharacters(in: .whitespacesAndNewlines),
            !metric.isEmpty
        else {
            throw .invalidDataSource(reason: "named metric query '\(queryName)' is missing a metric name")
        }
        return ResolvedSource(querySource: .metrics, namedQuery: namedQuery, metricName: metric)
    }

    private static func resolveInlineSource(
        _ source: DashboardQuerySource,
        trimmedMetric: String?,
        hasInlineMetric: Bool
    ) throws(DashboardPlanningError) -> ResolvedSource {
        switch source {
        case .metrics:
            guard let metric = trimmedMetric, !metric.isEmpty else {
                throw .invalidDataSource(reason: "metric is required when source is metrics")
            }
            return ResolvedSource(querySource: .metrics, namedQuery: nil, metricName: metric)
        case .logs:
            guard !hasInlineMetric else {
                throw .invalidDataSource(reason: "metric cannot be set when source is logs")
            }
            return ResolvedSource(querySource: .logs, namedQuery: nil, metricName: nil)
        }
    }

    internal static func resolveLogOnlyNamedQuery(
        _ widget: DashboardWidget,
        widgetTypeName: String,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardNamedQuery? {
        if DashboardVariableResolver.normalizeOptionalRawString(widget.formula) != nil {
            throw .invalidDataSource(reason: "\(widgetTypeName) widget does not accept formula")
        }
        if let metric = widget.metric, !metric.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            throw .invalidDataSource(reason: "\(widgetTypeName) widget does not accept metric")
        }
        if let inlineSource = widget.source, inlineSource != .logs {
            throw .invalidDataSource(reason: "\(widgetTypeName) widget only supports source logs")
        }
        try validateSourceMutualExclusivity(widget)

        guard let queryName = DashboardVariableResolver.normalizeOptionalRawString(widget.query) else {
            return nil
        }
        guard let namedQuery = context.document.queries[queryName] else {
            if context.document.formulas[queryName] != nil {
                throw .namedQueryIsFormula(name: queryName)
            }
            throw .missingNamedQuery(name: queryName)
        }
        guard namedQuery.source == .logs else {
            throw .invalidDataSource(
                reason: "\(widgetTypeName) widget requires a log query, but '\(queryName)' is a metric query"
            )
        }
        return namedQuery
    }

    internal static func resolveEffectiveProject(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> String? {
        let rawProject =
            DashboardVariableResolver.normalizeOptionalRawString(widget.project)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.project)
            ?? DashboardVariableResolver.normalizeOptionalRawString(context.document.project)
        return try substituteOptionalString(rawProject, context: context)
    }

    internal static func resolveEffectiveWindow(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardAbsoluteWindow {
        let rawOverride =
            DashboardVariableResolver.normalizeOptionalRawString(widget.range)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.range)
        if let rawOverride {
            guard let seconds = DashboardDurationParser.parsePositiveDuration(rawOverride) else {
                throw .invalidDuration(field: "range", rawValue: rawOverride)
            }
            return DashboardAbsoluteWindow(
                from: context.compiledAt.addingTimeInterval(-seconds),
                to: context.compiledAt
            )
        }
        switch context.boardWindowResult {
        case .success(let window):
            return window
        case .failure(let error):
            throw error
        }
    }

    internal static func resolveEffectiveStep(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        window: DashboardAbsoluteWindow,
        now: Date
    ) throws(DashboardPlanningError) -> TimeInterval {
        let rawStep =
            DashboardVariableResolver.normalizeOptionalRawString(widget.step)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.step)
        let parsedOverride: TimeInterval?
        if let rawStep {
            guard let seconds = DashboardDurationParser.parsePositiveDuration(rawStep) else {
                throw .invalidDuration(field: "step", rawValue: rawStep)
            }
            parsedOverride = seconds
        } else {
            parsedOverride = nil
        }
        return window.timeRange.queryParameters(now: now, step: parsedOverride).step
    }

    internal static func resolveLogBucketStep(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        namedQuery: DashboardNamedQuery?,
        window: DashboardAbsoluteWindow,
        now: Date
    ) throws(DashboardPlanningError) -> TimeInterval? {
        let rawStep =
            DashboardVariableResolver.normalizeOptionalRawString(widget.step)
            ?? DashboardVariableResolver.normalizeOptionalRawString(namedQuery?.step)
        if let rawStep {
            guard let parsedStep = DashboardDurationParser.parsePositiveDuration(rawStep) else {
                throw .invalidDuration(field: "step", rawValue: rawStep)
            }
            return window.timeRange.queryParameters(now: now, step: parsedStep).step
        }
        if widgetType == .logVolume || widgetType == .timeseries || widgetType == .stackedArea {
            return window.timeRange.queryParameters(now: now, step: nil).step
        }
        return nil
    }

    internal static func resolveMergedWhereFilters(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> [DashboardCanonicalFilter] {
        if let namedQuery {
            for key in namedQuery.whereFilters.keys.sorted() {
                try validateFilterKey(key)
            }
        }
        for key in widget.whereFilters.keys.sorted() {
            try validateFilterKey(key)
        }

        var merged = namedQuery?.whereFilters ?? [:]
        for (key, value) in widget.whereFilters {
            merged[key] = value
        }

        var resolved: [DashboardCanonicalFilter] = []
        resolved.reserveCapacity(merged.count)
        for key in merged.keys.sorted() {
            let rawValue = merged[key] ?? ""
            let substituted = try substituteRequiredString(rawValue, context: context)
            resolved.append(DashboardCanonicalFilter(key: key, value: substituted))
        }
        return resolved
    }

    internal static func resolveLogWhereFilters(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> SplitLogFilters {
        let filters = try resolveMergedWhereFilters(widget: widget, namedQuery: namedQuery, context: context)
        return try splitLogWhereFilters(filters)
    }

    internal static func resolveNamedQueryLogWhereFilters(
        _ namedQuery: DashboardNamedQuery,
        context: BoardContext
    ) throws(DashboardPlanningError) -> SplitLogFilters {
        var resolved: [DashboardCanonicalFilter] = []
        resolved.reserveCapacity(namedQuery.whereFilters.count)
        for key in namedQuery.whereFilters.keys.sorted() {
            try validateFilterKey(key)
            let rawValue = namedQuery.whereFilters[key] ?? ""
            let substituted = try substituteRequiredString(rawValue, context: context)
            resolved.append(DashboardCanonicalFilter(key: key, value: substituted))
        }
        return try splitLogWhereFilters(resolved)
    }

    private static func splitLogWhereFilters(
        _ filters: [DashboardCanonicalFilter]
    ) throws(DashboardPlanningError) -> SplitLogFilters {
        var service: String?
        var serverID: String?
        var environment: String?
        var release: String?
        var traceID: String?
        var attributes: [DashboardCanonicalFilter] = []

        for filter in filters {
            switch filter.key {
            case "service":
                service = filter.value
            case "server_id":
                serverID = filter.value
            case "env", "environment":
                if let existing = environment, existing != filter.value {
                    throw .invalidFilter(
                        reason: "conflicting 'env' and 'environment' filters: '\(existing)' and '\(filter.value)'"
                    )
                }
                environment = filter.value
            case "release":
                release = filter.value
            case "trace_id":
                traceID = filter.value
            default:
                attributes.append(filter)
            }
        }

        return SplitLogFilters(
            service: service,
            serverID: serverID,
            environment: environment,
            release: release,
            traceID: traceID,
            attributes: attributes
        )
    }

    internal static func substituteOptionalString(
        _ raw: String?,
        context: BoardContext
    ) throws(DashboardPlanningError) -> String? {
        guard let raw, !raw.isEmpty else {
            return nil
        }
        let substituted = try substituteRequiredString(raw, context: context)
        guard !substituted.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw .invalidFilter(reason: "substituted filter value must not be empty")
        }
        return substituted
    }

    private static func substituteRequiredString(
        _ raw: String,
        context: BoardContext
    ) throws(DashboardPlanningError) -> String {
        switch DashboardVariableResolver.substitute(
            raw,
            selectedValues: context.variableResolution.selectedValues,
            declaredNames: context.variableResolution.declaredNames
        ) {
        case .resolved(let value):
            return value
        case .failure(let error):
            throw error
        }
    }

    private static func validateFilterKey(_ key: String) throws(DashboardPlanningError) {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw .invalidFilter(reason: "filter key must not be empty")
        }
        guard key == trimmed else {
            throw .invalidFilter(reason: "filter key '\(key)' must not have leading or trailing whitespace")
        }
        let hasControlCharacter = key.unicodeScalars.contains { CharacterSet.controlCharacters.contains($0) }
        guard !hasControlCharacter else {
            throw .invalidFilter(reason: "filter key '\(key)' must not contain control characters")
        }
    }
}
