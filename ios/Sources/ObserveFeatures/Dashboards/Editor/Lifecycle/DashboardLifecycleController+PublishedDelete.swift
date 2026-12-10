// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardLifecycleController {
    // MARK: - Delete Published Board (Refetch Revision -> Confirm -> Reconcile)

    /// Prepares a published delete confirmation by refetching the current dashboard list from the
    /// server immediately before presenting final confirmation so any revision drift is disclosed.
    public func preparePublishedDelete(
        entry: DashboardCatalogEntry,
        hasActiveDirtyEditSession: Bool = false
    ) async {
        guard validatePublishedDeletePreconditions(entry: entry, isDirty: hasActiveDirtyEditSession) else {
            return
        }

        deleteGeneration &+= 1
        let generation = deleteGeneration
        activeDeleteTask?.cancel()
        publishedDeletePhase = .checkingCurrentRevision(entry.id)

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer { self.clearActiveDeleteTaskIfCurrent(generation) }
            await self.runPreparePublishedDelete(entry: entry, generation: generation)
        }
        activeDeleteTask = task
        await task.value
    }

    /// Executes a confirmed published delete after re-verifying that the revision has not moved
    /// since `confirmation` was presented; reconciles ambiguous transport outcomes by list/get.
    @discardableResult
    public func confirmPublishedDelete(
        _ confirmation: DashboardDeleteConfirmationState
    ) async -> Bool {
        deleteGeneration &+= 1
        let generation = deleteGeneration
        activeDeleteTask?.cancel()
        publishedDeletePhase = .deleting(confirmation)

        var succeeded = false
        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer { self.clearActiveDeleteTaskIfCurrent(generation) }
            succeeded = await self.runConfirmedPublishedDelete(
                confirmation: confirmation,
                generation: generation
            )
        }
        activeDeleteTask = task
        await task.value
        return succeeded
    }

    // MARK: - Private Published Delete Helpers

    private func validatePublishedDeletePreconditions(
        entry: DashboardCatalogEntry,
        isDirty: Bool
    ) -> Bool {
        if isDirty {
            let message = DashboardLifecycleError.activeDirtyEditSession.localizedDescription
            lastErrorMessage = message
            publishedDeletePhase = .failed(nil, message: message, requiresReenrollment: false)
            return false
        }
        guard entry.source == .published else {
            let message =
                entry.source == .builtIn
                ? DashboardLifecycleError.builtInCannotBeDeleted.localizedDescription
                : "Use local delete for device-only dashboards."
            lastErrorMessage = message
            publishedDeletePhase = .failed(nil, message: message, requiresReenrollment: false)
            return false
        }
        return true
    }

    private func runPreparePublishedDelete(
        entry: DashboardCatalogEntry,
        generation: UInt64
    ) async {
        let seenRevision = entry.revision ?? entry.publishedRecord?.revision
        let hasOtherSource = catalogStore.entries.contains {
            $0.dashboardName == entry.dashboardName && $0.source != .published
        }
        do {
            await dashboardService.invalidateCache()
            let summaries = try await dashboardService.listDashboards()
            guard isCurrentDeleteGeneration(generation) else { return }

            guard let current = summaries.first(where: { $0.name == entry.dashboardName }) else {
                catalogStore.removePublishedEntry(named: entry.dashboardName)
                publishedDeletePhase = .alreadyDeleted(dashboardName: entry.dashboardName)
                return
            }

            let changed = seenRevision != nil && current.revision != seenRevision
            publishedDeletePhase = .awaitingConfirmation(
                DashboardDeleteConfirmationState(
                    catalogID: entry.id,
                    dashboardName: entry.dashboardName,
                    title: current.title,
                    seenRevision: seenRevision,
                    confirmedRevision: current.revision,
                    updatedBy: current.updatedBy,
                    updatedAt: current.updatedAt,
                    revisionChangedSinceSeen: changed,
                    hasSameNameOtherSource: hasOtherSource
                )
            )
        } catch {
            guard isCurrentDeleteGeneration(generation) else { return }
            recordPublishedDeleteFailure(error, confirmation: nil)
        }
    }

    private func runConfirmedPublishedDelete(
        confirmation: DashboardDeleteConfirmationState,
        generation: UInt64
    ) async -> Bool {
        let precheckResult = await reverifyPublishedRevisionBeforeDelete(
            confirmation: confirmation,
            generation: generation
        )
        switch precheckResult {
        case .alreadyDeleted:
            return true
        case .halt:
            return false
        case .proceed:
            break
        }

        do {
            _ = try await dashboardService.deleteDashboard(name: confirmation.dashboardName)
            guard isCurrentDeleteGeneration(generation) else { return false }
            catalogStore.removePublishedEntry(named: confirmation.dashboardName)
            publishedDeletePhase = .idle
            return true
        } catch {
            guard isCurrentDeleteGeneration(generation) else { return false }
            return await handlePublishedDeleteError(
                error,
                confirmation: confirmation,
                generation: generation
            )
        }
    }

    private enum DeletePrecheckResult {
        case proceed
        case alreadyDeleted
        case halt
    }

    private func reverifyPublishedRevisionBeforeDelete(
        confirmation: DashboardDeleteConfirmationState,
        generation: UInt64
    ) async -> DeletePrecheckResult {
        do {
            await dashboardService.invalidateCache()
            let latestSummaries = try await dashboardService.listDashboards()
            guard isCurrentDeleteGeneration(generation) else { return .halt }

            guard let latest = latestSummaries.first(where: { $0.name == confirmation.dashboardName }) else {
                catalogStore.removePublishedEntry(named: confirmation.dashboardName)
                publishedDeletePhase = .alreadyDeleted(dashboardName: confirmation.dashboardName)
                return .alreadyDeleted
            }
            if let expectedRev = confirmation.confirmedRevision, latest.revision != expectedRev {
                publishedDeletePhase = .awaitingConfirmation(
                    makeUpdatedConfirmation(from: confirmation, latestSummary: latest, priorRevision: expectedRev)
                )
                return .halt
            }
            return .proceed
        } catch {
            guard isCurrentDeleteGeneration(generation) else { return .halt }
            recordPublishedDeleteFailure(error, confirmation: confirmation)
            return .halt
        }
    }

    private func handlePublishedDeleteError(
        _ error: any Error,
        confirmation: DashboardDeleteConfirmationState,
        generation: UInt64
    ) async -> Bool {
        let observeError = DashboardCatalogStore.classifyObserveError(error)
        switch observeError {
        case .notFound:
            catalogStore.removePublishedEntry(named: confirmation.dashboardName)
            publishedDeletePhase = .alreadyDeleted(dashboardName: confirmation.dashboardName)
            return true
        case .indeterminateWriteOutcome, .unreachable, .transport, .serverError:
            return await reconcileAmbiguousDelete(confirmation: confirmation, generation: generation)
        default:
            recordPublishedDeleteFailure(observeError, confirmation: confirmation)
            return false
        }
    }

    private func reconcileAmbiguousDelete(
        confirmation: DashboardDeleteConfirmationState,
        generation: UInt64
    ) async -> Bool {
        publishedDeletePhase = .reconciling(confirmation)
        await dashboardService.invalidateCache()

        do {
            let summaries = try await dashboardService.listDashboards()
            guard isCurrentDeleteGeneration(generation) else { return false }

            if let existing = summaries.first(where: { $0.name == confirmation.dashboardName }) {
                let updated = makeUpdatedConfirmation(
                    from: confirmation,
                    latestSummary: existing,
                    priorRevision: confirmation.confirmedRevision ?? confirmation.seenRevision
                )
                publishedDeletePhase = .stillExistsAfterAmbiguousDelete(
                    updated,
                    message:
                        "Delete outcome was interrupted, and '\(confirmation.dashboardName)' "
                        + "(rev \(existing.revision)) is still on the server."
                )
                return false
            }
            return await confirmAbsentViaGet(confirmation: confirmation, generation: generation)
        } catch {
            guard isCurrentDeleteGeneration(generation) else { return false }
            let observeError = DashboardCatalogStore.classifyObserveError(error)
            if observeError.requiresReenrollment {
                onReenrollmentRequired?(observeError)
            }
            publishedDeletePhase = .indeterminate(
                confirmation,
                message:
                    "Could not verify delete outcome for '\(confirmation.dashboardName)': "
                    + "\(observeError.localizedDescription)"
            )
            return false
        }
    }

    private func confirmAbsentViaGet(
        confirmation: DashboardDeleteConfirmationState,
        generation: UInt64
    ) async -> Bool {
        do {
            let stillPresent = try await dashboardService.getDashboard(
                name: confirmation.dashboardName,
                expectedRevision: nil
            )
            guard isCurrentDeleteGeneration(generation) else { return false }
            catalogStore.adoptPublishedRecord(stillPresent)
            let updated = DashboardDeleteConfirmationState(
                catalogID: confirmation.catalogID,
                dashboardName: stillPresent.name,
                title: stillPresent.document.title,
                seenRevision: confirmation.confirmedRevision ?? confirmation.seenRevision,
                confirmedRevision: stillPresent.revision,
                updatedBy: stillPresent.updatedBy,
                updatedAt: stillPresent.updatedAt,
                revisionChangedSinceSeen: confirmation.confirmedRevision != nil
                    && stillPresent.revision != confirmation.confirmedRevision,
                hasSameNameOtherSource: confirmation.hasSameNameOtherSource
            )
            publishedDeletePhase = .stillExistsAfterAmbiguousDelete(
                updated,
                message:
                    "Delete outcome was interrupted, and '\(stillPresent.name)' "
                    + "(rev \(stillPresent.revision)) is still present on the server."
            )
            return false
        } catch let getError as ObserveError where isNotFound(getError) {
            guard isCurrentDeleteGeneration(generation) else { return false }
            catalogStore.removePublishedEntry(named: confirmation.dashboardName)
            publishedDeletePhase = .idle
            return true
        } catch {
            guard isCurrentDeleteGeneration(generation) else { return false }
            publishedDeletePhase = .indeterminate(
                confirmation,
                message:
                    "Could not verify whether '\(confirmation.dashboardName)' was deleted. "
                    + "Refresh dashboards to check server state."
            )
            return false
        }
    }

    private func makeUpdatedConfirmation(
        from confirmation: DashboardDeleteConfirmationState,
        latestSummary: DashboardSummary,
        priorRevision: Int64?
    ) -> DashboardDeleteConfirmationState {
        DashboardDeleteConfirmationState(
            catalogID: confirmation.catalogID,
            dashboardName: confirmation.dashboardName,
            title: latestSummary.title,
            seenRevision: priorRevision,
            confirmedRevision: latestSummary.revision,
            updatedBy: latestSummary.updatedBy,
            updatedAt: latestSummary.updatedAt,
            revisionChangedSinceSeen: priorRevision != nil && latestSummary.revision != priorRevision,
            hasSameNameOtherSource: confirmation.hasSameNameOtherSource
        )
    }

    private func recordPublishedDeleteFailure(
        _ rawError: any Error,
        confirmation: DashboardDeleteConfirmationState?
    ) {
        let observeError = DashboardCatalogStore.classifyObserveError(rawError)
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
        publishedDeletePhase = .failed(
            confirmation,
            message: observeError.localizedDescription,
            requiresReenrollment: observeError.requiresReenrollment
        )
    }

    private func isCurrentDeleteGeneration(_ generation: UInt64) -> Bool {
        !Task.isCancelled && deleteGeneration == generation
    }

    private func clearActiveDeleteTaskIfCurrent(_ generation: UInt64) {
        if deleteGeneration == generation {
            activeDeleteTask = nil
        }
    }

    private func isNotFound(_ error: ObserveError) -> Bool {
        if case .notFound = error {
            return true
        }
        return false
    }
}
