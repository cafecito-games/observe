// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCatalogStore {
    // MARK: - Local Persistence Primitives (Stage 4 Ready)

    /// Atomically validates and upserts a local dashboard (or built-in override) for the active
    /// server profile and updates the merged catalog.
    @discardableResult
    public func upsertLocalDashboard(
        stableID: String,
        rawJSON: Data,
        isBuiltInOverride: Bool = false
    ) throws -> LocalDashboardRecord {
        let repository = try requireOpenLocalRepository()
        let saved = try repository.upsertDashboard(
            serverProfileID: serverProfileID,
            stableID: stableID,
            rawJSON: rawJSON,
            isBuiltInOverride: isBuiltInOverride,
            now: now()
        )
        reloadLocalEntries()
        return saved
    }

    /// Atomically validates and upserts a decoded ``DashboardDocument`` locally and updates the catalog.
    @discardableResult
    public func upsertLocalDashboard(
        stableID: String,
        document: DashboardDocument,
        isBuiltInOverride: Bool = false
    ) throws -> LocalDashboardRecord {
        try upsertLocalDashboard(
            stableID: stableID,
            rawJSON: document.rawJSON,
            isBuiltInOverride: isBuiltInOverride
        )
    }

    /// Deletes an ordinary local dashboard from device storage and updates the catalog.
    ///
    /// Built-in boards can never be deleted and throw
    /// ``LocalDashboardRepositoryError/cannotDeleteBuiltIn(stableID:)``.
    public func deleteLocalDashboard(id: DashboardCatalogID) throws {
        switch id.source {
        case .builtIn:
            throw LocalDashboardRepositoryError.cannotDeleteBuiltIn(stableID: id.stableID)
        case .published:
            throw LocalDashboardRepositoryError.storageUnavailable(
                message: "Published dashboard '\(id.stableID)' cannot be deleted through local storage."
            )
        case .local:
            let repository = try requireOpenLocalRepository()
            try repository.deleteDashboard(
                serverProfileID: serverProfileID,
                stableID: id.stableID
            )
            reloadLocalEntries()
        }
    }

    /// Idempotently deletes only the device-local override for `builtInID` (defaulting to *On call*),
    /// revealing the shipped definition while leaving ordinary local and published boards untouched.
    @discardableResult
    public func resetBuiltInOverride(builtInID: String = BuiltInDashboards.onCallID) throws -> Bool {
        let repository = try requireOpenLocalRepository()
        let removed = try repository.resetBuiltInOverride(
            serverProfileID: serverProfileID,
            builtInID: builtInID
        )
        reloadLocalEntries()
        return removed
    }

    /// Deletes all persisted local dashboards for `removedServerProfileID`, and clears in-memory
    /// catalog state if `removedServerProfileID` matches the active profile.
    public func clearForRemovedServer(serverProfileID removedServerProfileID: String) throws {
        let repository = try requireOpenLocalRepository()
        try repository.deleteAllDashboards(forServerProfileID: removedServerProfileID)
        if removedServerProfileID == serverProfileID {
            cancelAllActiveWork()
            clearInMemoryCatalogState()
            catalogState = .idle
        }
    }

    // MARK: - Internal Storage & Task Helpers

    internal func requireOpenLocalRepository() throws -> any LocalDashboardRepository {
        if let localRepository {
            return localRepository
        }
        if let localRepositoryFactory {
            do {
                let opened = try localRepositoryFactory()
                localRepository = opened
                localStorageError = nil
                return opened
            } catch {
                failLocalStorage(with: error)
                throw error
            }
        }
        throw LocalDashboardRepositoryError.storageUnavailable(
            message: localStorageError?.localizedDescription ?? "Local dashboard store is not open."
        )
    }

    internal func ensureLocalRepositoryOpen() -> Bool {
        if localRepository != nil {
            return true
        }
        guard let localRepositoryFactory else {
            if let localStorageError {
                catalogState = .failed(localStorageError)
            }
            return false
        }
        do {
            localRepository = try localRepositoryFactory()
            localStorageError = nil
            return true
        } catch {
            failLocalStorage(with: error)
            return false
        }
    }

    internal func failLocalStorage(with error: any Error) {
        let storageError = Self.classifyStorageError(error)
        localStorageError = storageError
        catalogState = .failed(storageError)
    }

    internal func cancelAllActiveWork() {
        refreshGeneration &+= 1
        activeRefreshTask?.cancel()
        activeRefreshTask = nil
        for (name, task) in activeEntryHydrationTasks {
            perEntryHydrationGeneration[name, default: 0] &+= 1
            task.cancel()
        }
        activeEntryHydrationTasks.removeAll()
        isRefreshing = false
    }

    internal func clearInMemoryCatalogState() {
        cachedLocalRecords.removeAll()
        hasLoadedLocalRecords = false
        latestPublishedSummaries.removeAll()
        publishedEntryStates.removeAll()
        publishedRecordCache.removeAll()
        publishedListState = .idle
        publishedRefreshError = nil
    }
}
