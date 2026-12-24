// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Immutable value-type snapshot of the active or draft Traces tab filters.
///
/// Pagination cursor is intentionally excluded because it is transient execution state owned by
/// ``TracesListStore``. All network queries for `GET /v1/traces` and `GET /v1/traces/facets` are
/// derived exclusively from this snapshot via ``toSummaryQuery(limit:cursor:)`` and
/// ``toFacetQuery(fieldLimit:valueLimit:)``.
public struct TraceFilterState: Sendable, Hashable {
    public var timeRange: TimeRange
    public var project: String?
    public var queryText: String
    public var errorsOnly: Bool
    public var minimumDurationMilliseconds: Double?
    public var maximumDurationMilliseconds: Double?
    public var services: [String]
    public var environment: String?
    public var release: String?
    public var operations: [String]
    public var serverID: String?
    public var tags: [TraceTagPredicate]

    public init(
        timeRange: TimeRange = .last1Hour,
        project: String? = nil,
        queryText: String = "",
        errorsOnly: Bool = false,
        minimumDurationMilliseconds: Double? = nil,
        maximumDurationMilliseconds: Double? = nil,
        services: [String] = [],
        environment: String? = nil,
        release: String? = nil,
        operations: [String] = [],
        serverID: String? = nil,
        tags: [TraceTagPredicate] = []
    ) {
        self.timeRange = timeRange
        self.project = Self.optionalTrimmed(project)
        self.queryText = queryText
        self.errorsOnly = errorsOnly
        self.minimumDurationMilliseconds = minimumDurationMilliseconds
        self.maximumDurationMilliseconds = maximumDurationMilliseconds
        self.services = services
        self.environment = environment
        self.release = release
        self.operations = operations
        self.serverID = serverID
        self.tags = tags
    }

    /// Trimmed transaction-name search text, or `nil` when empty.
    public var trimmedQueryText: String? {
        Self.optionalTrimmed(queryText)
    }

    /// Whether any filter other than the global ``timeRange`` is active.
    public var hasActiveFilters: Bool {
        trimmedQueryText != nil || hasActiveNonSearchFilters
    }

    /// Whether any chip or sheet filter other than search text and ``timeRange`` is active.
    public var hasActiveNonSearchFilters: Bool {
        project != nil
            || errorsOnly
            || minimumDurationMilliseconds != nil
            || maximumDurationMilliseconds != nil
            || !services.isEmpty
            || Self.optionalTrimmed(environment) != nil
            || Self.optionalTrimmed(release) != nil
            || !operations.isEmpty
            || Self.optionalTrimmed(serverID) != nil
            || !tags.isEmpty
    }

    /// Number of active filters managed exclusively in the filter sheet (operations, release,
    /// server, and transaction tags).
    public var sheetOnlyActiveFilterCount: Int {
        operations.count
            + (Self.optionalTrimmed(release) != nil ? 1 : 0)
            + (Self.optionalTrimmed(serverID) != nil ? 1 : 0)
            + tags.count
    }

    /// Total active filter clauses excluding search text and global time range.
    public var activeNonSearchFilterCount: Int {
        var count = project == nil ? 0 : 1
        if errorsOnly { count += 1 }
        if minimumDurationMilliseconds != nil || maximumDurationMilliseconds != nil { count += 1 }
        count += services.count
        if Self.optionalTrimmed(environment) != nil { count += 1 }
        count += sheetOnlyActiveFilterCount
        return count
    }

    /// Returns a canonicalized snapshot with trimmed strings, sorted/deduplicated multi-values,
    /// and deterministic tag ordering. Invalid empty entries and conflicting duplicate tag keys
    /// are preserved so ``validate()`` fails closed without silently dropping user intent.
    public func normalized() -> TraceFilterState {
        TraceFilterState(
            timeRange: timeRange,
            project: project,
            queryText: queryText.trimmingCharacters(in: .whitespacesAndNewlines),
            errorsOnly: errorsOnly,
            minimumDurationMilliseconds: minimumDurationMilliseconds,
            maximumDurationMilliseconds: maximumDurationMilliseconds,
            services: Self.canonicalizeList(services),
            environment: Self.optionalTrimmed(environment),
            release: Self.optionalTrimmed(release),
            operations: Self.canonicalizeList(operations),
            serverID: Self.optionalTrimmed(serverID),
            tags: Self.canonicalizeTags(tags)
        )
    }

    /// Resets every filter clause while preserving the authoritative global ``timeRange``.
    public func clearingFiltersPreservingTimeRange() -> TraceFilterState {
        TraceFilterState(timeRange: timeRange)
    }

    /// Validates all duration, list, and tag constraints without mutating the snapshot.
    public func validate() -> TraceFilterValidation {
        let minError = validateDurationBound(minimumDurationMilliseconds, label: "Minimum duration")
        let maxError = validateDurationBound(maximumDurationMilliseconds, label: "Maximum duration")
        let rangeError = validateDurationRange(minError: minError, maxError: maxError)
        let serviceError =
            services.contains(where: { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty })
            ? "Service filter values cannot be empty."
            : nil
        let operationError =
            operations.contains(where: { $0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty })
            ? "Operation filter values cannot be empty."
            : nil

        return TraceFilterValidation(
            minimumDurationError: minError,
            maximumDurationError: maxError,
            durationRangeError: rangeError,
            serviceError: serviceError,
            operationError: operationError,
            tagError: validateTags()
        )
    }

    /// Converts this snapshot into the canonical ObserveKit ``TraceSummaryFilter``.
    public func toSummaryFilter() -> TraceSummaryFilter {
        let canonical = normalized()
        return TraceSummaryFilter(
            project: canonical.project,
            timeRange: canonical.timeRange,
            queryText: canonical.trimmedQueryText,
            services: canonical.services,
            environment: canonical.environment,
            release: canonical.release,
            operations: canonical.operations,
            serverID: canonical.serverID,
            errorsOnly: canonical.errorsOnly,
            minimumDurationMilliseconds: canonical.minimumDurationMilliseconds,
            maximumDurationMilliseconds: canonical.maximumDurationMilliseconds,
            tags: canonical.tags
        )
    }

    /// Converts this snapshot into a canonical ``TraceSummaryQuery`` for `GET /v1/traces`.
    public func toSummaryQuery(
        limit: Int? = nil,
        cursor: String? = nil,
        allowPartial: Bool = false
    ) -> TraceSummaryQuery {
        TraceSummaryQuery(
            filter: toSummaryFilter(),
            limit: limit,
            cursor: cursor,
            allowPartial: allowPartial
        )
    }

    /// Converts this snapshot into a canonical ``TraceFacetQuery`` for `GET /v1/traces/facets`.
    public func toFacetQuery(
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil,
        allowPartial: Bool = false
    ) -> TraceFacetQuery {
        TraceFacetQuery(
            filter: toSummaryFilter(),
            fieldLimit: fieldLimit,
            valueLimit: valueLimit,
            allowPartial: allowPartial
        )
    }

    /// Parses user-entered duration text into milliseconds (accepts bare numbers as ms, `"500 ms"`,
    /// or `"1.5 s"`). Fails closed on negative, non-finite, or unrecognized input.
    public static func parseDurationMilliseconds(_ raw: String) -> Result<Double?, TraceDurationInputError> {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return .success(nil)
        }

        let lowercased = trimmed.lowercased()
        let numberString: String
        let multiplier: Double

        if lowercased.hasSuffix("ms") {
            numberString = String(lowercased.dropLast(2)).trimmingCharacters(in: .whitespacesAndNewlines)
            multiplier = 1
        } else if lowercased.hasSuffix("s") {
            numberString = String(lowercased.dropLast(1)).trimmingCharacters(in: .whitespacesAndNewlines)
            multiplier = 1_000
        } else {
            numberString = lowercased
            multiplier = 1
        }

        guard let parsed = Double(numberString), parsed.isFinite else {
            return .failure(.invalidFormat(trimmed))
        }
        guard parsed >= 0 else {
            return .failure(.negativeValue)
        }
        let result = parsed * multiplier
        guard result.isFinite else {
            return .failure(.invalidFormat(trimmed))
        }
        return .success(result)
    }

    private func validateDurationBound(_ value: Double?, label: String) -> String? {
        guard let value else {
            return nil
        }
        guard value.isFinite, value >= 0 else {
            return "\(label) must be 0 ms or greater."
        }
        return nil
    }

    private func validateDurationRange(minError: String?, maxError: String?) -> String? {
        guard minError == nil, maxError == nil else {
            return nil
        }
        guard let minValue = minimumDurationMilliseconds, let maxValue = maximumDurationMilliseconds else {
            return nil
        }
        return minValue > maxValue ? "Minimum duration must not exceed maximum duration." : nil
    }

    private func validateTags() -> String? {
        var seenByKey: [String: String] = [:]
        for tag in tags {
            if tag.key.isEmpty {
                return "Tag key cannot be empty."
            }
            if tag.key.contains("=") {
                return "Tag key '\(tag.key)' cannot contain '='."
            }
            if tag.value.isEmpty {
                return "Tag value for '\(tag.key)' cannot be empty."
            }
            if let existing = seenByKey[tag.key], existing != tag.value {
                return "Tag '\(tag.key)' already has a different value ('\(existing)')."
            }
            seenByKey[tag.key] = tag.value
        }
        return nil
    }

    private static func optionalTrimmed(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }

    private static func canonicalizeList(_ values: [String]) -> [String] {
        var seen: Set<String> = []
        var canonical: [String] = []
        for value in values {
            let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
            if seen.insert(trimmed).inserted {
                canonical.append(trimmed)
            }
        }
        return canonical.sorted()
    }

    private static func canonicalizeTags(_ rawTags: [TraceTagPredicate]) -> [TraceTagPredicate] {
        var seen: Set<TraceTagPredicate> = []
        var canonical: [TraceTagPredicate] = []
        for tag in rawTags where seen.insert(tag).inserted {
            canonical.append(tag)
        }
        return canonical.sorted()
    }
}
