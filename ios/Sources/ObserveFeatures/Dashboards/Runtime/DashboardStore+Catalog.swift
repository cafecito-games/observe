// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    /// Pulls the latest entry for ``boardID`` from ``catalogStore`` and applies any revision or
    /// hydration update atomically while preserving the last-good document across refreshes and failures.
    public func syncFromCatalog(triggerExecutionIfChanged: Bool = true) {
        guard let entry = catalogStore.entry(for: boardID) else {
            applyMissingCatalogEntry()
            return
        }
        applyCatalogEntry(entry, triggerExecutionIfChanged: triggerExecutionIfChanged)
    }

    /// Refreshes the backing ``DashboardCatalogStore`` while continuing to render the last-good
    /// document, then atomically swaps in any decoded revision update (or attaches
    /// ``documentRefreshError`` on failure). Read-only viewing never produces or handles HTTP 409.
    public func refreshCatalogAndSync() async {
        let targetBoardID = boardID
        isDocumentRefreshing = true
        await catalogStore.refresh()
        guard boardID == targetBoardID else {
            return
        }
        syncFromCatalog(triggerExecutionIfChanged: true)
    }

    /// Atomically applies an updated ``DashboardCatalogEntry`` for the currently open board.
    ///
    /// - Entries belonging to a different ``DashboardCatalogID`` are ignored to prevent cross-board leaks.
    /// - While a replacement revision is hydrating, the last-good document and widget data remain active.
    /// - When a replacement revision fails to load or decode, the previous document and widget data stay
    ///   rendered and ``documentRefreshError`` records the typed failure.
    /// - When a new document or revision decodes cleanly, the store swaps atomically, replans, and executes.
    public func applyCatalogEntry(
        _ entry: DashboardCatalogEntry,
        triggerExecutionIfChanged: Bool = true
    ) {
        guard entry.id == boardID else {
            return
        }

        let previousDocument = activeDocument
        let previousRevision = catalogEntry?.revision

        if let nextDocument = entry.effectiveDocument {
            applyDecodedEntry(
                entry,
                nextDocument: nextDocument,
                previousDocument: previousDocument,
                previousRevision: previousRevision,
                triggerExecutionIfChanged: triggerExecutionIfChanged
            )
            return
        }

        applyUnavailableEntry(entry, previousDocument: previousDocument)
    }

    private func applyDecodedEntry(
        _ entry: DashboardCatalogEntry,
        nextDocument: DashboardDocument,
        previousDocument: DashboardDocument?,
        previousRevision: Int64?,
        triggerExecutionIfChanged: Bool
    ) {
        catalogEntry = entry
        activeDocument = nextDocument
        documentState = .loaded(nextDocument)
        isDocumentRefreshing = entry.isHydrating
        documentRefreshError = entry.refreshError

        if let error = entry.refreshError, error.requiresReenrollment {
            handleReenrollmentRequired(error)
            return
        }

        let documentChanged = previousDocument != nextDocument || previousRevision != entry.revision
        guard triggerExecutionIfChanged else {
            return
        }

        if documentChanged {
            tableSortOverrides.removeAll()
            if isExecutionActive {
                if previousDocument == nil {
                    startActiveSession(triggerImmediateRefresh: true, invalidateCaches: false)
                } else {
                    replanAndExecuteImmediately()
                }
            } else if previousDocument != nil {
                // Recompile offline metadata cleanly without starting network work while hidden.
                recompileWithoutExecuting()
            }
        }
    }

    private func applyUnavailableEntry(
        _ entry: DashboardCatalogEntry,
        previousDocument: DashboardDocument?
    ) {
        if let previousDocument {
            // Retain the last-good document and rendered data atomically while a replacement loads
            // or after a replacement revision fails to decode/fetch.
            isDocumentRefreshing = entry.isHydrating || entry.documentState.isLoading
            if let error = entry.refreshError ?? entry.documentState.error {
                documentRefreshError = error
                if error.requiresReenrollment {
                    handleReenrollmentRequired(error)
                }
            }
            documentState = .loaded(previousDocument)
            return
        }

        catalogEntry = entry
        isDocumentRefreshing = entry.isHydrating || entry.documentState.isLoading
        documentState = entry.documentState
        let surfacedError = entry.refreshError ?? entry.documentState.error
        documentRefreshError = surfacedError
        if let surfacedError, surfacedError.requiresReenrollment {
            handleReenrollmentRequired(surfacedError)
        }
    }

    private func applyMissingCatalogEntry() {
        if let previousDocument = activeDocument {
            // Preserve the last-good document while the catalog refreshes or fails transiently.
            isDocumentRefreshing = catalogStore.isRefreshing
            if let catalogError = catalogStore.publishedRefreshError ?? catalogStore.localStorageError {
                documentRefreshError = catalogError
                if catalogError.requiresReenrollment {
                    handleReenrollmentRequired(catalogError)
                }
            }
            documentState = .loaded(previousDocument)
            return
        }

        isDocumentRefreshing = catalogStore.isRefreshing
        switch catalogStore.catalogState {
        case .idle:
            documentState = .idle
        case .loading:
            documentState = .loading
        case .failed(let error):
            documentState = .failed(error)
            documentRefreshError = error
            if error.requiresReenrollment {
                handleReenrollmentRequired(error)
            }
        case .loaded:
            let notFound = ObserveError.notFound(message: "Dashboard '\(boardID.stableID)' is unavailable.")
            documentState = .failed(notFound)
            documentRefreshError = notFound
        }
    }
}
