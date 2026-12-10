// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCommitController {
    // MARK: - 409 Conflict Branch 1: Reload Theirs

    /// Moves an active 409 conflict into the explicit confirmation step warning that the user's
    /// local working edits ("mine") will be discarded before refetching the server revision.
    public func requestReloadTheirs() {
        guard case .conflict(let state) = phase else { return }
        phase = .conflict(
            DashboardConflictResolutionState(
                metadata: state.metadata,
                candidateSnapshot: state.candidateSnapshot,
                stage: .confirmingReload
            )
        )
    }

    /// Cancels the reload confirmation step and returns to the two-choice conflict screen.
    public func cancelReloadConfirmation() {
        guard case .conflict(let state) = phase else { return }
        phase = .conflict(
            DashboardConflictResolutionState(
                metadata: state.metadata,
                candidateSnapshot: state.candidateSnapshot,
                stage: .choosing
            )
        )
    }

    /// After explicit confirmation, refetches the current published record and atomically replaces
    /// both session draft and baseline. If fetch or decode fails, preserves mine completely.
    public func confirmReloadTheirs() async {
        guard case .conflict(let state) = phase else { return }

        commitGeneration &+= 1
        let generation = commitGeneration
        activeTask?.cancel()
        phase = .conflict(
            DashboardConflictResolutionState(
                metadata: state.metadata,
                candidateSnapshot: state.candidateSnapshot,
                stage: .reloadingTheirs
            )
        )

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer { self.clearActiveCommitTaskIfCurrent(generation) }
            await self.runReloadTheirs(state: state, generation: generation)
        }
        activeTask = task
        await task.value
    }

    // MARK: - 409 Conflict Branch 2: Overwrite With Mine (Refetch -> Re-Dry-Run -> Confirm N)

    /// Begins the explicit "Overwrite with mine" flow: refetches the current server record, reruns
    /// `dry_run` of mine against that EXACT revision, and awaits a second explicit confirmation.
    /// Never issues a PUT here and never loops/retries silently if the revision moves again.
    public func beginOverwriteWithMine() async {
        guard case .conflict(let state) = phase else { return }

        commitGeneration &+= 1
        let generation = commitGeneration
        activeTask?.cancel()
        phase = .conflict(
            DashboardConflictResolutionState(
                metadata: state.metadata,
                candidateSnapshot: state.candidateSnapshot,
                stage: .fetchingForOverwrite
            )
        )

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer { self.clearActiveCommitTaskIfCurrent(generation) }
            await self.runPrepareOverwrite(state: state, generation: generation)
        }
        activeTask = task
        await task.value
    }

    /// Second explicit confirmation (`"Overwrite revision N"`): issues PUT with the exact freshly
    /// fetched revision. If another writer moved the revision again, returns to `.choosing` with
    /// the new 409 metadata without retrying.
    public func confirmOverwriteRevision() async {
        guard case .conflict(let state) = phase,
            case .awaitingOverwriteConfirmation(let overwritePreview) = state.stage
        else {
            return
        }

        guard session.lastCompiledSnapshot.canonicalJSON == overwritePreview.candidateSnapshot.canonicalJSON else {
            restoreConflictChoosing(
                state: state,
                errorMessage: "Your draft changed after dry-run. Review the conflict again before publishing."
            )
            return
        }

        await executeRealPublish(
            dashboardName: session.dashboardName,
            targetRevision: overwritePreview.targetRevision,
            candidateSnapshot: overwritePreview.candidateSnapshot,
            isOverwrite: true,
            sourceWasLocal: session.origin.source == .local
        )
    }

    /// Adopts a known server record from `.indeterminateOutcome` when the user explicitly chooses
    /// Reload Theirs after a timeout.
    public func adoptIndeterminateServerRecord() {
        guard case .indeterminateOutcome(_, let latestRecord?) = phase else { return }
        do {
            try applyReloadedServerRecord(latestRecord)
        } catch {
            phase = .failure(
                DashboardCommitFailure(
                    kind: .malformedRefetch,
                    title: "Could Not Reload Server Board",
                    message: error.localizedDescription,
                    canSaveLocal: true
                )
            )
        }
    }

    // MARK: - Private Conflict Helpers

    private func runReloadTheirs(
        state: DashboardConflictResolutionState,
        generation: UInt64
    ) async {
        let dashboardName = session.dashboardName
        do {
            await dashboardService.invalidateCache()
            let fetchedRecord = try await dashboardService.getDashboard(
                name: dashboardName,
                expectedRevision: state.metadata.currentRevision
            )
            guard isCurrentCommitGeneration(generation) else { return }

            guard fetchedRecord.name == dashboardName, fetchedRecord.document.dashboard == dashboardName else {
                restoreConflictChoosing(
                    state: state,
                    errorMessage:
                        "Server returned mismatched board '\(fetchedRecord.name)'. "
                        + "Your working edits were preserved."
                )
                return
            }
            try applyReloadedServerRecord(fetchedRecord)
        } catch {
            guard isCurrentCommitGeneration(generation) else { return }
            handleConflictFetchFailure(error, state: state, context: "reload latest revision")
        }
    }

    private func runPrepareOverwrite(
        state: DashboardConflictResolutionState,
        generation: UInt64
    ) async {
        guard let fetchedRecord = await fetchCurrentRecordForOverwrite(state: state, generation: generation) else {
            return
        }
        await runOverwriteDryRun(fetchedRecord: fetchedRecord, state: state, generation: generation)
    }

    private func fetchCurrentRecordForOverwrite(
        state: DashboardConflictResolutionState,
        generation: UInt64
    ) async -> DashboardRecord? {
        let dashboardName = session.dashboardName
        do {
            await dashboardService.invalidateCache()
            let fetchedRecord = try await dashboardService.getDashboard(
                name: dashboardName,
                expectedRevision: state.metadata.currentRevision
            )
            guard isCurrentCommitGeneration(generation) else { return nil }
            guard fetchedRecord.name == dashboardName, fetchedRecord.document.dashboard == dashboardName else {
                restoreConflictChoosing(
                    state: state,
                    errorMessage:
                        "Server returned mismatched board '\(fetchedRecord.name)'. "
                        + "No changes were published."
                )
                return nil
            }
            return fetchedRecord
        } catch {
            guard isCurrentCommitGeneration(generation) else { return nil }
            handleConflictFetchFailure(error, state: state, context: "fetch latest revision before overwrite")
            return nil
        }
    }

    private func runOverwriteDryRun(
        fetchedRecord: DashboardRecord,
        state: DashboardConflictResolutionState,
        generation: UInt64
    ) async {
        do {
            let outcome = try await dashboardService.dryRunDashboard(
                name: session.dashboardName,
                revision: fetchedRecord.revision,
                document: state.candidateSnapshot.canonicalJSON
            )
            guard isCurrentCommitGeneration(generation) else { return }

            let overwritePreview = DashboardOverwritePreview(
                fetchedRecord: fetchedRecord,
                dryRunOutcome: outcome,
                candidateSnapshot: state.candidateSnapshot
            )
            let updatedMetadata = DashboardConflictMetadata(
                message: state.metadata.message,
                currentRevision: fetchedRecord.revision,
                updatedAt: fetchedRecord.updatedAt,
                updatedBy: fetchedRecord.updatedBy
            )
            phase = .conflict(
                DashboardConflictResolutionState(
                    metadata: updatedMetadata,
                    candidateSnapshot: state.candidateSnapshot,
                    stage: .awaitingOverwriteConfirmation(overwritePreview)
                )
            )
        } catch {
            guard isCurrentCommitGeneration(generation) else { return }
            handleOverwriteDryRunError(error, fetchedRevision: fetchedRecord.revision, state: state)
        }
    }

    private func handleOverwriteDryRunError(
        _ error: any Error,
        fetchedRevision: Int64,
        state: DashboardConflictResolutionState
    ) {
        let observeError = DashboardCatalogStore.classifyObserveError(error)
        switch observeError {
        case .dashboardConflict(let newerMetadata):
            phase = .conflict(
                DashboardConflictResolutionState(
                    metadata: newerMetadata,
                    candidateSnapshot: state.candidateSnapshot,
                    stage: .choosing,
                    inlineErrorMessage:
                        "Revision moved again to rev \(newerMetadata.currentRevision). Choose how to proceed."
                )
            )
            onAnnouncement?("Revision changed again to \(newerMetadata.currentRevision).")
        case .dashboardValidationFailed(let failure):
            findingNavigator.setFindings(failure.findings, in: session, selectFirst: true)
            phase = .validationFailed(failure)
        default:
            handleConflictFetchFailure(
                observeError,
                state: state,
                context: "dry-run against revision \(fetchedRevision)"
            )
        }
    }

    private func handleConflictFetchFailure(
        _ error: any Error,
        state: DashboardConflictResolutionState,
        context: String
    ) {
        let observeError = DashboardCatalogStore.classifyObserveError(error)
        if observeError.requiresReenrollment {
            let failure = classifyTransportFailure(observeError)
            publishTransportStatus = failure
            onReenrollmentRequired?(observeError)
            phase = .failure(failure)
            return
        }
        restoreConflictChoosing(
            state: state,
            errorMessage:
                "Could not \(context): \(observeError.localizedDescription) Your working edits were preserved."
        )
    }

    private func applyReloadedServerRecord(_ fetchedRecord: DashboardRecord) throws {
        try session.replaceBaseline(with: fetchedRecord)
        _ = catalogStore.adoptPublishedRecord(fetchedRecord)
        let publishedID = DashboardCatalogID(source: .published, stableID: fetchedRecord.name)
        activeCatalogID = publishedID
        onCatalogSelectionUpdated?(publishedID)
        findingNavigator.clear()
        publishTransportStatus = nil

        let success = DashboardCommitSuccess.reloadedTheirs(
            catalogID: publishedID,
            record: fetchedRecord,
            message: "Reloaded server revision \(fetchedRecord.revision)."
        )
        lastSuccessBanner = success
        phase = .succeeded(success)
        onAnnouncement?("Reloaded revision \(fetchedRecord.revision).")
    }

    private func restoreConflictChoosing(
        state: DashboardConflictResolutionState,
        errorMessage: String
    ) {
        phase = .conflict(
            DashboardConflictResolutionState(
                metadata: state.metadata,
                candidateSnapshot: state.candidateSnapshot,
                stage: .choosing,
                inlineErrorMessage: errorMessage
            )
        )
    }
}
