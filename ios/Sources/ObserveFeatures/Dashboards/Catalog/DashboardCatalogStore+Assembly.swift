// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCatalogStore {
    // MARK: - Catalog Assembly

    internal func rebuildAndPublishCatalog() {
        var mergedEntries: [DashboardCatalogEntry] = []
        mergedEntries.reserveCapacity(1 + cachedLocalRecords.count + publishedEntryStates.count)

        let builtInOverride = cachedLocalRecords.first {
            $0.isBuiltInOverride && $0.stableID == BuiltInDashboards.onCallID
        }
        mergedEntries.append(buildOnCallEntry(overrideRecord: builtInOverride))

        for record in cachedLocalRecords where !record.isBuiltInOverride {
            mergedEntries.append(buildLocalEntry(from: record))
        }

        for entryState in publishedEntryStates.values {
            mergedEntries.append(buildPublishedEntry(from: entryState))
        }

        mergedEntries.sort(by: DashboardCatalogEntry.areInCatalogOrder)
        catalogState = .loaded(mergedEntries)
    }

    private func buildOnCallEntry(overrideRecord: LocalDashboardRecord?) -> DashboardCatalogEntry {
        if let overrideRecord {
            return buildOverriddenOnCallEntry(from: overrideRecord)
        }
        return buildShippedOnCallEntry()
    }

    private func buildOverriddenOnCallEntry(from record: LocalDashboardRecord) -> DashboardCatalogEntry {
        do {
            let document = try BuiltInDashboards.decodeOnCall(from: record.rawJSON)
            return DashboardCatalogEntry(
                id: .builtInOnCall,
                dashboardName: document.dashboard,
                title: document.title,
                project: document.project,
                widgetCount: document.widgetCount,
                updatedAt: record.updatedAt,
                hasBuiltInOverride: true,
                documentState: .loaded(document),
                lastGoodDocument: document,
                localRawJSON: record.rawJSON
            )
        } catch {
            // Corrupt local override: preserve bytes and surface unavailable built-in entry
            // rather than silently deleting the override or substituting the shipped default.
            let observeError = Self.classifyObserveError(error)
            let trimmedTitle = record.title.trimmingCharacters(in: .whitespacesAndNewlines)
            let fallbackTitle = trimmedTitle.isEmpty ? BuiltInDashboards.onCallTitle : trimmedTitle
            return DashboardCatalogEntry(
                id: .builtInOnCall,
                dashboardName: BuiltInDashboards.onCallID,
                title: fallbackTitle,
                updatedAt: record.updatedAt,
                hasBuiltInOverride: true,
                documentState: .failed(observeError),
                refreshError: observeError,
                localRawJSON: record.rawJSON
            )
        }
    }

    private func buildShippedOnCallEntry() -> DashboardCatalogEntry {
        do {
            let document = try BuiltInDashboards.decodeOnCall(from: builtInOnCallFixture())
            return DashboardCatalogEntry(
                id: .builtInOnCall,
                dashboardName: document.dashboard,
                title: document.title,
                project: document.project,
                widgetCount: document.widgetCount,
                hasBuiltInOverride: false,
                documentState: .loaded(document),
                lastGoodDocument: document
            )
        } catch {
            // Fail closed at runtime: surface an unavailable built-in entry rather than crashing.
            let observeError = Self.classifyObserveError(error)
            return DashboardCatalogEntry(
                id: .builtInOnCall,
                dashboardName: BuiltInDashboards.onCallID,
                title: BuiltInDashboards.onCallTitle,
                hasBuiltInOverride: false,
                documentState: .failed(observeError),
                refreshError: observeError
            )
        }
    }

    private func buildLocalEntry(from record: LocalDashboardRecord) -> DashboardCatalogEntry {
        let catalogID = DashboardCatalogID(source: .local, stableID: record.stableID)
        do {
            let document = try DashboardDecoder.decodeDocument(from: record.rawJSON)
            return DashboardCatalogEntry(
                id: catalogID,
                dashboardName: document.dashboard,
                title: document.title,
                project: document.project,
                widgetCount: document.widgetCount,
                updatedAt: record.updatedAt,
                documentState: .loaded(document),
                lastGoodDocument: document,
                localRawJSON: record.rawJSON
            )
        } catch {
            // Corrupt local row: remain visible as an unavailable LOCAL entry with raw bytes intact.
            let observeError = Self.classifyObserveError(error)
            let trimmedTitle = record.title.trimmingCharacters(in: .whitespacesAndNewlines)
            let trimmedName = record.dashboardName.trimmingCharacters(in: .whitespacesAndNewlines)
            let fallbackName = trimmedName.isEmpty ? record.stableID : trimmedName
            let fallbackTitle = trimmedTitle.isEmpty ? fallbackName : trimmedTitle
            return DashboardCatalogEntry(
                id: catalogID,
                dashboardName: fallbackName,
                title: fallbackTitle,
                updatedAt: record.updatedAt,
                documentState: .failed(observeError),
                refreshError: observeError,
                localRawJSON: record.rawJSON
            )
        }
    }

    private func buildPublishedEntry(from state: PublishedEntryState) -> DashboardCatalogEntry {
        let catalogID = DashboardCatalogID(source: .published, stableID: state.summary.name)

        // When a last-good record exists, keep its metadata and document mutually consistent until
        // a newer revision decodes and swaps in atomically.
        if let record = state.lastGoodRecord {
            return DashboardCatalogEntry(
                id: catalogID,
                dashboardName: record.name,
                title: record.document.title,
                project: record.document.project,
                widgetCount: record.document.widgetCount,
                revision: record.revision,
                updatedAt: record.updatedAt,
                updatedBy: record.updatedBy,
                documentState: .loaded(record.document),
                lastGoodDocument: record.document,
                refreshError: state.hydrationError,
                isHydrating: state.isHydrating,
                publishedRecord: record
            )
        }

        let documentState: Loadable<DashboardDocument>
        if state.isHydrating {
            documentState = .loading
        } else if let hydrationError = state.hydrationError {
            documentState = .failed(hydrationError)
        } else {
            documentState = .idle
        }

        return DashboardCatalogEntry(
            id: catalogID,
            dashboardName: state.summary.name,
            title: state.summary.title,
            project: state.summary.project,
            widgetCount: state.summary.widgetCount,
            revision: state.summary.revision,
            updatedAt: state.summary.updatedAt,
            updatedBy: state.summary.updatedBy,
            documentState: documentState,
            refreshError: state.hydrationError,
            isHydrating: state.isHydrating
        )
    }

    // MARK: - Error Classification

    internal nonisolated static func classifyObserveError(_ rawError: any Error) -> ObserveError {
        if let observeError = rawError as? ObserveError {
            return observeError
        }
        if rawError is CancellationError {
            return .cancelled
        }
        return .transport(message: rawError.localizedDescription)
    }

    internal nonisolated static func classifyStorageError(_ rawError: any Error) -> ObserveError {
        if let observeError = rawError as? ObserveError {
            return observeError
        }
        if let repositoryError = rawError as? LocalDashboardRepositoryError {
            return .transport(message: repositoryError.localizedDescription)
        }
        return .transport(
            message: "Local dashboard storage failed: \(rawError.localizedDescription)"
        )
    }
}
