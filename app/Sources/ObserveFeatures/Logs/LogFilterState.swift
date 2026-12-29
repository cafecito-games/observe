// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Canonical filter state applied identically to paginated `GET /v1/logs` reads, contextual
/// `GET /v1/logs/facets` discovery, and live `GET /v1/logs/tail` SSE subscriptions.
public struct LogFilterState: Sendable, Hashable {
    public var project: String?
    public var queryText: String
    public var selectedLevels: Set<LogLevel>
    public var predicates: [LogPredicate] {
        didSet {
            predicates = Self.canonicalizePredicates(predicates)
        }
    }
    public var traceID: String?
    public var issueGroupID: String?
    public var timeRange: TimeRange

    /// Exact literal `service` equality filter backed by ``predicates`` for source compatibility.
    public var service: String {
        get {
            exactValue(for: .promoted(.service)) ?? ""
        }
        set {
            setExactValue(newValue, for: .promoted(.service), trimValue: true)
        }
    }

    /// Exact literal `environment` equality filter backed by ``predicates`` for source compatibility.
    public var environment: String {
        get {
            exactValue(for: .promoted(.environment)) ?? ""
        }
        set {
            setExactValue(newValue, for: .promoted(.environment), trimValue: true)
        }
    }

    /// Exact literal attribute equality filters backed by ``predicates`` for source compatibility.
    public var attributes: [String: String] {
        get {
            var pairs: [String: String] = [:]
            for predicate in predicates where predicate.operator == .equals {
                if case .attribute(let key) = predicate.field, let value = predicate.value {
                    pairs[key] = value
                }
            }
            return pairs
        }
        set {
            var retained = predicates.filter { predicate in
                if case .attribute = predicate.field, predicate.operator == .equals {
                    return false
                }
                return true
            }
            for key in newValue.keys.sorted() {
                let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !trimmedKey.isEmpty, let value = newValue[key], !value.isEmpty else {
                    continue
                }
                retained.append(.equals(.attribute(trimmedKey), value))
            }
            predicates = Self.canonicalizePredicates(retained)
        }
    }

    /// Canonical initializer accepting ordered ``LogPredicate`` entries directly.
    public init(
        timeRange: TimeRange = .last15Minutes,
        project: String? = nil,
        queryText: String = "",
        selectedLevels: Set<LogLevel> = [],
        predicates: [LogPredicate],
        traceID: String? = nil,
        issueGroupID: String? = nil
    ) {
        self.timeRange = timeRange
        self.project = Self.trimmedNonEmpty(project)
        self.queryText = queryText
        self.selectedLevels = selectedLevels
        self.predicates = Self.canonicalizePredicates(predicates)
        self.traceID = Self.trimmedNonEmpty(traceID)
        self.issueGroupID = Self.trimmedNonEmpty(issueGroupID)
    }

    /// Source-compatible initializer normalizing legacy exact service, environment, and attribute
    /// fields into canonical equality predicates.
    public init(
        timeRange: TimeRange = .last15Minutes,
        project: String? = nil,
        queryText: String = "",
        selectedLevels: Set<LogLevel> = [],
        service: String = "",
        environment: String = "",
        attributes: [String: String] = [:],
        traceID: String? = nil,
        issueGroupID: String? = nil
    ) {
        var initialPredicates: [LogPredicate] = []
        if let normalizedService = Self.trimmedNonEmpty(service) {
            initialPredicates.append(.equals(.promoted(.service), normalizedService))
        }
        if let normalizedEnvironment = Self.trimmedNonEmpty(environment) {
            initialPredicates.append(.equals(.promoted(.environment), normalizedEnvironment))
        }
        for key in attributes.keys.sorted() {
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedKey.isEmpty, let value = attributes[key], !value.isEmpty else {
                continue
            }
            initialPredicates.append(.equals(.attribute(trimmedKey), value))
        }

        self.init(
            timeRange: timeRange,
            project: project,
            queryText: queryText,
            selectedLevels: selectedLevels,
            predicates: initialPredicates,
            traceID: traceID,
            issueGroupID: issueGroupID
        )
    }

    /// Initializes filter state directly from a navigation ``LogScope`` handed in by an alert,
    /// issue, or trace drill-down, normalizing exact fields into canonical equality predicates.
    public init(scope: LogScope) {
        var initialPredicates: [LogPredicate] = []
        if let normalizedService = Self.trimmedNonEmpty(scope.service) {
            initialPredicates.append(.equals(.promoted(.service), normalizedService))
        }
        if let normalizedServerID = Self.trimmedNonEmpty(scope.serverID) {
            initialPredicates.append(.equals(.promoted(.serverID), normalizedServerID))
        }
        if let normalizedEnvironment = Self.trimmedNonEmpty(scope.environment) {
            initialPredicates.append(.equals(.promoted(.environment), normalizedEnvironment))
        }
        if let normalizedRelease = Self.trimmedNonEmpty(scope.release) {
            initialPredicates.append(.equals(.promoted(.release), normalizedRelease))
        }
        for key in scope.attributes.keys.sorted() {
            let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedKey.isEmpty, let value = scope.attributes[key], !value.isEmpty else {
                continue
            }
            initialPredicates.append(.equals(.attribute(trimmedKey), value))
        }

        self.init(
            timeRange: scope.timeRange,
            project: scope.project,
            queryText: scope.query ?? "",
            selectedLevels: Set(scope.levels),
            predicates: initialPredicates,
            traceID: scope.traceID,
            issueGroupID: scope.issueGroupID
        )
    }

    /// Reconstructs root filter state strictly from a persisted ``SavedLogFilterSnapshot``,
    /// excluding scoped trace/issue identifiers and transient UI state.
    public init(savedSnapshot: SavedLogFilterSnapshot) {
        self.init(
            timeRange: savedSnapshot.timeRange,
            project: savedSnapshot.project,
            queryText: savedSnapshot.queryText,
            selectedLevels: Set(savedSnapshot.levels),
            predicates: savedSnapshot.predicates,
            traceID: nil,
            issueGroupID: nil
        )
    }

    /// Selected severity levels in deterministic canonical order.
    public var sortedLevels: [LogLevel] {
        LogLevel.allCases.filter { selectedLevels.contains($0) }
    }

    /// Canonical predicates sorted deterministically by promoted rank then attribute key.
    public var canonicalPredicates: [LogPredicate] {
        predicates
    }

    /// Sorted exact attribute filter pairs for deterministic compatibility access.
    public var sortedAttributes: [(key: String, value: String)] {
        let current = attributes
        return current.keys.sorted().compactMap { key in
            guard let value = current[key] else {
                return nil
            }
            return (key: key, value: value)
        }
    }

    /// `true` when any project, search text, level, predicate, trace, or issue filter is active.
    public var hasActiveFilters: Bool {
        project != nil
            || Self.trimmedNonEmpty(queryText) != nil
            || !selectedLevels.isEmpty
            || !predicates.isEmpty
            || Self.trimmedNonEmpty(traceID) != nil
            || Self.trimmedNonEmpty(issueGroupID) != nil
    }
}

extension LogFilterState {
    /// Returns the active predicate for `field`, if one exists.
    public func predicate(for field: LogPredicateField) -> LogPredicate? {
        predicates.first(where: { $0.field == field })
    }

    /// Reports whether `field` already has an active predicate in this filter.
    public func hasPredicate(for field: LogPredicateField) -> Bool {
        predicates.contains(where: { $0.field == field })
    }

    /// Pure draft operation inserting or replacing the predicate for `predicate.field`.
    public mutating func upsertPredicate(_ predicate: LogPredicate) {
        var updated = predicates.filter { $0.field != predicate.field }
        updated.append(predicate)
        predicates = Self.canonicalizePredicates(updated)
    }

    /// Pure copy returning a filter draft with `predicate` inserted or replaced.
    public func upsertingPredicate(_ predicate: LogPredicate) -> LogFilterState {
        var copy = self
        copy.upsertPredicate(predicate)
        return copy
    }

    /// Pure draft operation removing any predicate targeting `field`.
    @discardableResult
    public mutating func removePredicate(for field: LogPredicateField) -> Bool {
        let before = predicates.count
        predicates.removeAll { $0.field == field }
        return predicates.count != before
    }

    /// Pure copy returning a filter draft without any predicate targeting `field`.
    public func removingPredicate(for field: LogPredicateField) -> LogFilterState {
        var copy = self
        copy.removePredicate(for: field)
        return copy
    }

    /// Returns a normalized copy with trimmed query/trace/issue strings and canonicalized predicates.
    public func normalized() -> LogFilterState {
        LogFilterState(
            timeRange: timeRange,
            project: project,
            queryText: queryText.trimmingCharacters(in: .whitespacesAndNewlines),
            selectedLevels: selectedLevels,
            predicates: predicates,
            traceID: traceID,
            issueGroupID: issueGroupID
        )
    }

    /// Extracts a durable ``SavedLogFilterSnapshot`` containing ONLY reusable filter fields
    /// (project, query text, levels, time range, and canonical predicates without `trace_id` or `issueGroupID`).
    public func toSavedSnapshot() -> SavedLogFilterSnapshot {
        SavedLogFilterSnapshot(
            project: project,
            queryText: queryText,
            levels: sortedLevels,
            timeRange: timeRange,
            predicates: predicates
        )
    }

    /// Converts this filter state into an Observe Query API ``LogQuery``.
    public func toLogQuery(
        limit: Int? = nil,
        cursor: String? = nil,
        timeRangeOverride: TimeRange? = nil
    ) -> LogQuery {
        var effectivePredicates = predicates
        let hasTracePredicate = effectivePredicates.contains(where: { $0.field == .promoted(.traceID) })
        if let normalizedTraceID = Self.trimmedNonEmpty(traceID), !hasTracePredicate {
            effectivePredicates.append(.equals(.promoted(.traceID), normalizedTraceID))
        }

        return LogQuery(
            project: Self.trimmedNonEmpty(project),
            timeRange: timeRangeOverride ?? timeRange,
            search: Self.trimmedNonEmpty(queryText),
            levels: sortedLevels,
            predicates: effectivePredicates,
            limit: limit,
            cursor: cursor
        )
    }

    /// Converts this filter state into a contextual ``LogFacetQuery``, optionally excluding one
    /// field when editing an existing predicate so all candidate values for that field are discovered.
    public func toFacetQuery(
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil,
        excludingField: LogPredicateField? = nil
    ) -> LogFacetQuery {
        let effectiveState = excludingField.map { removingPredicate(for: $0) } ?? self
        return LogFacetQuery(
            logQuery: effectiveState.toLogQuery(),
            fieldLimit: fieldLimit,
            valueLimit: valueLimit
        )
    }

    /// Indicates whether live SSE tailing is appropriate for this filter's time window at `now`.
    public func supportsLiveTail(now: Date = Date()) -> Bool {
        switch timeRange {
        case .relative:
            return true
        case .absolute(_, let end):
            return end >= now
        }
    }

    private func exactValue(for field: LogPredicateField) -> String? {
        guard let predicate = predicate(for: field), predicate.operator == .equals else {
            return nil
        }
        return predicate.value
    }

    private mutating func setExactValue(
        _ rawValue: String,
        for field: LogPredicateField,
        trimValue: Bool
    ) {
        let resolved = trimValue ? rawValue.trimmingCharacters(in: .whitespacesAndNewlines) : rawValue
        if resolved.isEmpty {
            removePredicate(for: field)
        } else {
            upsertPredicate(.equals(field, resolved))
        }
    }

    private static func canonicalizePredicates(_ raw: [LogPredicate]) -> [LogPredicate] {
        var byField: [LogPredicateField: LogPredicate] = [:]
        for predicate in raw {
            byField[predicate.field] = predicate
        }
        return byField.values.sorted()
    }

    private static func trimmedNonEmpty(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
