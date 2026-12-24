// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension LogTailStore {
    /// Recallable saved filters for the active server profile (excludes corrupted or unsupported
    /// schema versions).
    public var savedFilters: [SavedLogFilterRecord] {
        savedFilterRecords.filter(\.isRecallable)
    }

    /// Persisted saved filter records whose payload version is unsupported or corrupted.
    /// Excluded from recall and surfaced with actionable errors and deletion controls.
    public var unreadableSavedFilters: [SavedLogFilterRecord] {
        savedFilterRecords.filter { !$0.isRecallable }
    }

    /// Total count of valid saved filters shown on the `Saved · N` control.
    public var savedFilterCount: Int {
        savedFilters.count
    }

    /// Whether the root Logs screen can currently save filters to durable storage.
    public var canSaveFilters: Bool {
        !isScoped
            && savedFilterStore != nil
            && activeServerID != nil
            && savedFiltersPersistenceError == nil
    }

    /// Concise default title suggested when saving the current filter state.
    public var suggestedSavedFilterTitle: String {
        filter.toSavedSnapshot().defaultTitle
    }

    /// Switches the active server namespace for saved filters and resets cached discovery state so
    /// no facet counts or saved filters leak across enrolled servers.
    public func switchServer(serverID: String) {
        guard !isScoped else {
            return
        }
        guard serverID != activeServerID else {
            return
        }
        activeServerID = serverID
        cancelFacetDiscovery()
        facetDiscovery = LogFacetDiscoveryState()
        wildcardPreview = LogWildcardPreviewState()
        savedFilterRecords = []
        savedFiltersPersistenceError = nil
        savedFilterStatusMessage = nil
        loadSavedFilters()
    }

    /// Reloads persisted saved filters strictly scoped to ``activeServerID``.
    public func loadSavedFilters() {
        guard !isScoped else {
            savedFilterRecords = []
            savedFiltersPersistenceError = nil
            return
        }
        guard let savedFilterStore, let serverID = activeServerID else {
            savedFilterRecords = []
            return
        }
        do {
            savedFilterRecords = try savedFilterStore.fetchFilters(forServerID: serverID)
            savedFiltersPersistenceError = nil
        } catch {
            savedFilterRecords = []
            savedFiltersPersistenceError = error.localizedDescription
        }
    }

    /// Persists the current canonical root Logs filter under `title` for ``activeServerID``.
    ///
    /// Fails closed on scoped stores or persistence errors without claiming success or mutating the
    /// active filter.
    @discardableResult
    public func saveCurrentFilter(title: String) -> SavedLogFilterRecord? {
        guard !isScoped else {
            savedFiltersPersistenceError = "Saved filters are unavailable in scoped drill-down views."
            savedFilterStatusMessage = nil
            return nil
        }
        guard let savedFilterStore, let serverID = activeServerID else {
            savedFiltersPersistenceError =
                SavedLogFilterStoreError.storageUnavailable(
                    message: "No durable saved-filter store is configured."
                ).localizedDescription
            savedFilterStatusMessage = nil
            return nil
        }

        let snapshot = filter.toSavedSnapshot()
        do {
            let record = try savedFilterStore.saveFilter(
                title: title,
                snapshot: snapshot,
                serverID: serverID,
                now: now()
            )
            savedFilterRecords = try savedFilterStore.fetchFilters(forServerID: serverID)
            savedFiltersPersistenceError = nil
            savedFilterStatusMessage = "Saved \"\(record.title)\""
            return record
        } catch {
            savedFiltersPersistenceError = error.localizedDescription
            savedFilterStatusMessage = nil
            return nil
        }
    }

    /// Renames an existing saved filter while preserving its creation timestamp and snapshot payload.
    @discardableResult
    public func renameSavedFilter(id: String, title: String) -> SavedLogFilterRecord? {
        guard !isScoped, let savedFilterStore, let serverID = activeServerID else {
            savedFiltersPersistenceError = "Saved filters cannot be modified in this context."
            return nil
        }
        do {
            let updated = try savedFilterStore.renameFilter(
                id: id,
                serverID: serverID,
                title: title,
                now: now()
            )
            savedFilterRecords = try savedFilterStore.fetchFilters(forServerID: serverID)
            savedFiltersPersistenceError = nil
            savedFilterStatusMessage = "Renamed to \"\(updated.title)\""
            return updated
        } catch {
            savedFiltersPersistenceError = error.localizedDescription
            savedFilterStatusMessage = nil
            return nil
        }
    }

    /// Recalls a valid saved filter as an explicit whole-state replacement on the root Logs screen.
    ///
    /// Preserves only the active server identity, restores query text, levels, time range, and
    /// canonical predicates, clears pagination cursor and transient UI state (pause/scroll/expanded),
    /// and performs exactly one reload/tail restart.
    @discardableResult
    public func recallSavedFilter(_ record: SavedLogFilterRecord) -> Bool {
        guard !isScoped else {
            savedFiltersPersistenceError = "Saved filters cannot be recalled in scoped drill-down views."
            return false
        }
        guard let activeServerID, record.serverID == activeServerID else {
            savedFiltersPersistenceError = "This saved filter belongs to a different server profile."
            return false
        }
        guard case .valid(let snapshot) = record.payloadState else {
            savedFiltersPersistenceError =
                record.payloadState.failureDescription ?? "This saved filter cannot be recalled."
            return false
        }

        isPaused = false
        isScrolledAwayFromLive = false
        pausedEntryBuffer.removeAll()
        pendingBufferedEntries.removeAll()
        expandedRecordIDs.removeAll()
        nextCursor = nil
        hasMoreHistory = false
        filter = LogFilterState(savedSnapshot: snapshot)
        savedFiltersPersistenceError = nil
        savedFilterStatusMessage = "Applied \"\(record.title)\""
        reload()
        return true
    }

    /// Deletes a saved filter (including corrupted or unsupported-version entries) scoped strictly
    /// to ``activeServerID``.
    public func deleteSavedFilter(id: String) {
        guard !isScoped, let savedFilterStore, let serverID = activeServerID else {
            return
        }
        do {
            try savedFilterStore.deleteFilter(id: id, serverID: serverID)
            savedFilterRecords = try savedFilterStore.fetchFilters(forServerID: serverID)
            savedFiltersPersistenceError = nil
        } catch {
            savedFiltersPersistenceError = error.localizedDescription
        }
    }

    /// Clears transient status toast copy after display.
    public func clearSavedFilterStatusMessage() {
        savedFilterStatusMessage = nil
    }
}
