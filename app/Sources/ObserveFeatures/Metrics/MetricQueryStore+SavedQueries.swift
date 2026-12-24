// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension MetricQueryStore {
    /// Reloads persisted saved queries for the active server profile.
    public func loadSavedQueries() {
        do {
            savedQueries = try savedQueryStore.fetchQueries(forServerID: serverID)
            persistenceErrorMessage = nil
        } catch {
            persistenceErrorMessage = error.localizedDescription
        }
    }

    /// Suggests a concise default name for saving the current query.
    public var suggestedSaveTitle: String {
        guard query.hasMetricName else {
            return "Metric Query"
        }
        let primaryAgg = query.primaryAggregation.rawValue
        if let firstGroup = query.groupBy.first {
            return "\(query.metricName) \(primaryAgg) by \(firstGroup)"
        }
        return "\(query.metricName) \(primaryAgg)"
    }

    /// Persists the current canonical ``query`` under `title` for the active server.
    @discardableResult
    public func saveCurrentQuery(title: String) -> SavedMetricQueryRecord? {
        guard query.hasMetricName else {
            return nil
        }
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTitle = trimmed.isEmpty ? suggestedSaveTitle : trimmed

        do {
            let record = try savedQueryStore.saveQuery(
                title: resolvedTitle,
                query: query,
                serverID: serverID,
                now: now()
            )
            savedQueries = try savedQueryStore.fetchQueries(forServerID: serverID)
            persistenceErrorMessage = nil
            return record
        } catch {
            persistenceErrorMessage = error.localizedDescription
            return nil
        }
    }

    /// Recalls a saved query directly into the store's canonical ``query`` and immediately executes it.
    public func recallSavedQuery(_ record: SavedMetricQueryRecord) async {
        var recalled = record.query
        if let matched = allMetricNames.first(where: { metric in
            if let project = recalled.project {
                return metric.name == recalled.metricName && metric.projectID == project
            }
            return metric.name == recalled.metricName
        }) {
            recalled = recalled.reconciled(for: matched.type)
        }
        query = recalled
        await executeCurrentQuery()
    }

    /// Deletes a persisted saved query by ID and refreshes the in-memory list.
    public func deleteSavedQuery(id: String) {
        do {
            try savedQueryStore.deleteQuery(id: id)
            savedQueries = try savedQueryStore.fetchQueries(forServerID: serverID)
            persistenceErrorMessage = nil
        } catch {
            persistenceErrorMessage = error.localizedDescription
        }
    }

    /// Composes an editable ``MetricAlertRuleDraft`` directly from the store's canonical
    /// ``query`` without issuing any network call.
    public func makeAlertRuleDraft() -> MetricAlertRuleDraft? {
        guard !needsAlertProject else { return nil }
        return MetricAlertRuleDraft.compose(
            from: query,
            metricInfo: selectedMetricInfo,
            result: queryResult.value,
            referenceDate: now()
        )
    }
}
