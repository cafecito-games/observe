// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCommitController {
    // MARK: - Step 1: Dry-Run Validation & Diff Preview

    /// Compiles the candidate canonical JSON and runs authoritative server `dry_run` before
    /// showing the server structural diff confirmation. Never writes to the server directly.
    public func beginPublish(
        uncommittedControlErrors: [DashboardEditSelection: String] = [:]
    ) async {
        guard !phase.isBusy else { return }
        guard let request = prepareDryRunRequest(uncommittedControlErrors: uncommittedControlErrors) else {
            return
        }

        commitGeneration &+= 1
        let generation = commitGeneration
        activeTask?.cancel()
        phase = .runningDryRun

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer { self.clearActiveCommitTaskIfCurrent(generation) }
            await self.runDryRunRequest(request, generation: generation)
        }
        activeTask = task
        await task.value
    }

    // MARK: - Step 2: Confirmed Real Publish PUT

    /// Issues the real `PUT /v1/dashboards/{name}` after explicit user confirmation of the
    /// dry-run structural diff, then refetches and adopts the stored server record.
    public func confirmPublish() async {
        guard case .awaitingPublishConfirmation(let preview) = phase else { return }
        guard session.lastCompiledSnapshot.canonicalJSON == preview.candidateSnapshot.canonicalJSON,
            session.baselineRevision == preview.expectedRevision
        else {
            phase = .failure(
                DashboardCommitFailure(
                    kind: .other,
                    title: "Draft Changed Since Dry-Run",
                    message: "The dashboard changed after dry-run preview. Run Publish again to revalidate.",
                    canSaveLocal: true
                )
            )
            return
        }

        await executeRealPublish(
            dashboardName: preview.dashboardName,
            targetRevision: preview.expectedRevision,
            candidateSnapshot: preview.candidateSnapshot,
            isOverwrite: false,
            sourceWasLocal: preview.sourceWasLocal
        )
    }

    internal func executeRealPublish(
        dashboardName: String,
        targetRevision: Int64?,
        candidateSnapshot: DashboardCompiledSnapshot,
        isOverwrite: Bool,
        sourceWasLocal: Bool
    ) async {
        commitGeneration &+= 1
        let generation = commitGeneration
        activeTask?.cancel()
        phase = .publishing(isOverwrite: isOverwrite, targetRevision: targetRevision)

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            defer { self.clearActiveCommitTaskIfCurrent(generation) }
            await self.runPublishPUT(
                dashboardName: dashboardName,
                targetRevision: targetRevision,
                candidateSnapshot: candidateSnapshot,
                sourceWasLocal: sourceWasLocal,
                generation: generation
            )
        }
        activeTask = task
        await task.value
    }

    // MARK: - Private Dry-Run & PUT Helpers

    private struct DryRunRequest {
        let dashboardName: String
        let title: String
        let expectedRevision: Int64?
        let snapshot: DashboardCompiledSnapshot
        let sourceWasLocal: Bool
    }

    private func prepareDryRunRequest(
        uncommittedControlErrors: [DashboardEditSelection: String]
    ) -> DryRunRequest? {
        guard isPublishSupportedForCurrentSource else {
            phase = .failure(
                DashboardCommitFailure(
                    kind: .builtInPublishBlocked,
                    title: "On call Cannot Be Published Directly",
                    message: DashboardLifecycleValidation.onCallPublishBlockedMessage,
                    canSaveLocal: true
                )
            )
            onAnnouncement?(DashboardLifecycleValidation.onCallPublishBlockedMessage)
            return nil
        }

        guard
            let snapshot = validateAndCompileForCommit(
                uncommittedControlErrors: uncommittedControlErrors,
                actionVerb: "Publishing"
            )
        else {
            return nil
        }

        guard let expectedRevision = resolveExpectedPublishRevision() else {
            return nil
        }

        return DryRunRequest(
            dashboardName: session.dashboardName,
            title: session.draft.title,
            expectedRevision: expectedRevision.value,
            snapshot: snapshot,
            sourceWasLocal: session.origin.source == .local
        )
    }

    private struct ResolvedRevision {
        let value: Int64?
    }

    private func resolveExpectedPublishRevision() -> ResolvedRevision? {
        switch session.origin {
        case .published(let record):
            guard record.revision > 0 else {
                phase = .failure(
                    DashboardCommitFailure(
                        kind: .other,
                        title: "Missing Baseline Revision",
                        message: "Published dashboard '\(session.dashboardName)' is missing a valid revision.",
                        canSaveLocal: true
                    )
                )
                return nil
            }
            return ResolvedRevision(value: record.revision)
        case .local, .newBoard, .duplicate:
            return ResolvedRevision(value: nil)
        case .builtIn:
            return nil
        }
    }

    private func runDryRunRequest(_ request: DryRunRequest, generation: UInt64) async {
        do {
            let outcome = try await dashboardService.dryRunDashboard(
                name: request.dashboardName,
                revision: request.expectedRevision,
                document: request.snapshot.canonicalJSON
            )
            guard isCurrentCommitGeneration(generation) else { return }
            findingNavigator.clear()
            publishTransportStatus = nil
            phase = .awaitingPublishConfirmation(
                DashboardPublishPreview(
                    dashboardName: request.dashboardName,
                    title: request.title,
                    expectedRevision: request.expectedRevision,
                    candidateSnapshot: request.snapshot,
                    dryRunOutcome: outcome,
                    sourceWasLocal: request.sourceWasLocal
                )
            )
        } catch {
            guard isCurrentCommitGeneration(generation) else { return }
            handleSubmissionError(error, candidateSnapshot: request.snapshot)
        }
    }

    private func runPublishPUT(
        dashboardName: String,
        targetRevision: Int64?,
        candidateSnapshot: DashboardCompiledSnapshot,
        sourceWasLocal: Bool,
        generation: UInt64
    ) async {
        do {
            let outcome = try await dashboardService.publishDashboard(
                name: dashboardName,
                revision: targetRevision,
                document: candidateSnapshot.canonicalJSON
            )
            guard isCurrentCommitGeneration(generation) else { return }
            await refetchAndAdoptPublishedRecord(
                dashboardName: dashboardName,
                expectedMinimumRevision: outcome.revision,
                outcome: outcome,
                sourceWasLocal: sourceWasLocal,
                generation: generation
            )
        } catch {
            guard isCurrentCommitGeneration(generation) else { return }
            let observeError = DashboardCatalogStore.classifyObserveError(error)
            if observeError.isIndeterminateWriteOutcome {
                await reconcileAmbiguousPublish(
                    dashboardName: dashboardName,
                    priorRevision: targetRevision,
                    candidateSnapshot: candidateSnapshot,
                    sourceWasLocal: sourceWasLocal,
                    generation: generation
                )
            } else {
                handleSubmissionError(observeError, candidateSnapshot: candidateSnapshot)
            }
        }
    }

    internal func isCurrentCommitGeneration(_ generation: UInt64) -> Bool {
        !Task.isCancelled && commitGeneration == generation
    }

    internal func clearActiveCommitTaskIfCurrent(_ generation: UInt64) {
        if commitGeneration == generation {
            activeTask = nil
        }
    }
}
