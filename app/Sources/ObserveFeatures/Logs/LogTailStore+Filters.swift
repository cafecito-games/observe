// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension LogTailStore {
    /// Atomically replaces the canonical filter state, cancelling any stale history, tail, and
    /// facet work, incrementing session generation once, resetting pagination, and executing at
    /// most one history reload and one tail restart.
    public func applyFilterDraft(_ draft: LogFilterState) {
        let normalized = draft.normalized()
        guard normalized != filter else {
            cancelFacetDiscovery()
            return
        }
        filter = normalized
        reload()
    }

    /// Atomically inserts or replaces a single canonical predicate and triggers one reload.
    public func upsertPredicate(_ predicate: LogPredicate) {
        applyFilterDraft(filter.upsertingPredicate(predicate))
    }

    /// Atomically removes any predicate targeting `field` and triggers one reload.
    public func removePredicate(for field: LogPredicateField) {
        applyFilterDraft(filter.removingPredicate(for: field))
    }

    public func applyQueryText(_ queryText: String) {
        var draft = filter
        draft.queryText = queryText.trimmingCharacters(in: .whitespacesAndNewlines)
        applyFilterDraft(draft)
    }

    public func toggleLevel(_ level: LogLevel) {
        var draft = filter
        if draft.selectedLevels.contains(level) {
            draft.selectedLevels.remove(level)
        } else {
            draft.selectedLevels.insert(level)
        }
        applyFilterDraft(draft)
    }

    public func setService(_ service: String) {
        var draft = filter
        draft.service = service
        applyFilterDraft(draft)
    }

    public func setEnvironment(_ environment: String) {
        var draft = filter
        draft.environment = environment
        applyFilterDraft(draft)
    }

    public func setAttribute(key: String, value: String) {
        let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty, !value.isEmpty else {
            return
        }
        upsertPredicate(.equals(.attribute(trimmedKey), value))
    }

    public func toggleAttribute(key: String, value: String) {
        let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty, !value.isEmpty else {
            return
        }
        let field = LogPredicateField.attribute(trimmedKey)
        if filter.predicate(for: field) == .equals(field, value) {
            removePredicate(for: field)
        } else {
            upsertPredicate(.equals(field, value))
        }
    }

    public func removeAttribute(key: String) {
        let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty else {
            return
        }
        removePredicate(for: .attribute(trimmedKey))
    }

    public func clearTraceFilter() {
        guard filter.traceID != nil else {
            return
        }
        var draft = filter
        draft.traceID = nil
        applyFilterDraft(draft)
    }

    public func clearIssueFilter() {
        guard filter.issueGroupID != nil else {
            return
        }
        var draft = filter
        draft.issueGroupID = nil
        applyFilterDraft(draft)
    }

    public func setTimeRange(_ timeRange: TimeRange) {
        guard timeRange != filter.timeRange else {
            return
        }
        var draft = filter
        draft.timeRange = timeRange
        applyFilterDraft(draft)
    }

    public func clearAllFilters() {
        let resetFilter = LogFilterState(timeRange: filter.timeRange)
        applyFilterDraft(resetFilter)
    }
}
