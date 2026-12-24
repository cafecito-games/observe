// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCommitController {
    // MARK: - Post-PUT Refetch & Ambiguous Timeout Reconciliation

    internal func refetchAndAdoptPublishedRecord(
        dashboardName: String,
        expectedMinimumRevision: Int64,
        outcome: DashboardSubmissionOutcome,
        sourceWasLocal: Bool,
        generation: UInt64
    ) async {
        do {
            await dashboardService.invalidateCache()
            let fetchedRecord = try await dashboardService.getDashboard(
                name: dashboardName,
                expectedRevision: outcome.revision
            )
            guard isCurrentCommitGeneration(generation) else { return }

            guard fetchedRecord.name == dashboardName,
                fetchedRecord.document.dashboard == dashboardName,
                fetchedRecord.revision >= expectedMinimumRevision
            else {
                failMalformedRefetch(
                    message:
                        "Published record returned unexpected identity or revision "
                        + "('\(fetchedRecord.name)' rev \(fetchedRecord.revision)). "
                        + "Your local working edits have been preserved."
                )
                return
            }

            try adoptVerifiedPublishedRecord(fetchedRecord, sourceWasLocal: sourceWasLocal)
        } catch {
            guard isCurrentCommitGeneration(generation) else { return }
            failMalformedRefetch(
                message:
                    "Server acknowledged publish, but refetching the stored record failed: "
                    + "\(error.localizedDescription) Your working edits remain intact."
            )
        }
    }

    internal func reconcileAmbiguousPublish(
        dashboardName: String,
        priorRevision: Int64?,
        candidateSnapshot: DashboardCompiledSnapshot,
        sourceWasLocal: Bool,
        generation: UInt64
    ) async {
        phase = .reconcilingAmbiguousPublish
        onAnnouncement?("Checking server to verify publish outcome.")

        do {
            await dashboardService.invalidateCache()
            let fetchedRecord = try await dashboardService.getDashboard(
                name: dashboardName,
                expectedRevision: nil
            )
            guard isCurrentCommitGeneration(generation) else { return }
            evaluateReconciledRecord(
                fetchedRecord,
                dashboardName: dashboardName,
                priorRevision: priorRevision,
                candidateSnapshot: candidateSnapshot,
                sourceWasLocal: sourceWasLocal
            )
        } catch {
            guard isCurrentCommitGeneration(generation) else { return }
            handleReconciliationFetchError(error)
        }
    }

    internal func adoptVerifiedPublishedRecord(
        _ record: DashboardRecord,
        sourceWasLocal: Bool
    ) throws {
        try session.replaceBaseline(with: record, selection: session.selection)
        guard catalogStore.adoptPublishedRecord(record) else {
            throw DashboardEditError.replacementFailed(
                message: "Refetched published record failed catalog identity validation."
            )
        }

        let publishedID = DashboardCatalogID(source: .published, stableID: record.name)
        activeCatalogID = publishedID
        onCatalogSelectionUpdated?(publishedID)
        findingNavigator.clear()
        publishTransportStatus = nil

        let byClause = record.updatedBy.isEmpty ? "" : " by \(record.updatedBy)"
        let localNote = sourceWasLocal ? " Your local copy remains on this \(ObserveDeviceNoun.current)." : ""
        let message = "Published rev \(record.revision)\(byClause).\(localNote)"
        let success = DashboardCommitSuccess.published(
            catalogID: publishedID,
            record: record,
            preservedLocalFork: sourceWasLocal,
            message: message
        )
        lastSuccessBanner = success
        phase = .succeeded(success)
        onAnnouncement?("Published revision \(record.revision).")
    }

    internal func handleSubmissionError(
        _ rawError: any Error,
        candidateSnapshot: DashboardCompiledSnapshot
    ) {
        let observeError = DashboardCatalogStore.classifyObserveError(rawError)
        switch observeError {
        case .cancelled:
            phase = .idle

        case .dashboardValidationFailed(let failure):
            findingNavigator.setFindings(failure.findings, in: session, selectFirst: true)
            phase = .validationFailed(failure)
            let count = failure.findings.count
            onAnnouncement?(
                count == 1 ? "1 server validation error found." : "\(count) server validation errors found."
            )

        case .dashboardConflict(let metadata):
            phase = .conflict(
                DashboardConflictResolutionState(
                    metadata: metadata,
                    candidateSnapshot: candidateSnapshot,
                    stage: .choosing
                )
            )
            onAnnouncement?("Conflict detected. Server is at revision \(metadata.currentRevision).")

        default:
            let failure = classifyTransportFailure(observeError)
            if failure.kind == .offline || failure.kind == .authRequired || failure.kind == .pinningMismatch {
                publishTransportStatus = failure
            }
            if observeError.requiresReenrollment {
                onReenrollmentRequired?(observeError)
            }
            phase = .failure(failure)
            onAnnouncement?("\(failure.title).")
        }
    }

    // MARK: - Private Reconciliation Helpers

    private func evaluateReconciledRecord(
        _ fetchedRecord: DashboardRecord,
        dashboardName: String,
        priorRevision: Int64?,
        candidateSnapshot: DashboardCompiledSnapshot,
        sourceWasLocal: Bool
    ) {
        guard fetchedRecord.name == dashboardName,
            fetchedRecord.document.dashboard == dashboardName
        else {
            failMalformedRefetch(
                message:
                    "Server reconciliation returned a mismatched dashboard record "
                    + "('\(fetchedRecord.name)'). Your working edits remain intact."
            )
            return
        }

        let canonicalMatches: Bool
        do {
            let refetchedDraft = try DashboardCanonicalCompiler.decodeDraft(from: fetchedRecord.rawDocumentJSON)
            let refetchedSnapshot = try DashboardCanonicalCompiler.compile(refetchedDraft)
            canonicalMatches = refetchedSnapshot.canonicalJSON == candidateSnapshot.canonicalJSON
        } catch {
            failMalformedRefetch(
                message: "Server reconciliation returned a malformed dashboard document: \(error.localizedDescription)"
            )
            return
        }

        let revisionAdvanced = priorRevision.map { fetchedRecord.revision > $0 } ?? true
        if canonicalMatches && revisionAdvanced {
            do {
                try adoptVerifiedPublishedRecord(fetchedRecord, sourceWasLocal: sourceWasLocal)
            } catch {
                failMalformedRefetch(message: error.localizedDescription)
            }
        } else {
            let bySuffix = fetchedRecord.updatedBy.isEmpty ? "" : " by \(fetchedRecord.updatedBy)"
            phase = .indeterminateOutcome(
                message:
                    "The publish timed out and the server currently holds revision "
                    + "\(fetchedRecord.revision)\(bySuffix), which differs from your candidate. "
                    + "Choose how to proceed; no request will be replayed automatically.",
                latestServerRecord: fetchedRecord
            )
            onAnnouncement?("Publish outcome indeterminate. Review options.")
        }
    }

    private func handleReconciliationFetchError(_ error: any Error) {
        let observeError = DashboardCatalogStore.classifyObserveError(error)
        if observeError.requiresReenrollment {
            let failure = classifyTransportFailure(observeError)
            publishTransportStatus = failure
            onReenrollmentRequired?(observeError)
            phase = .failure(failure)
            return
        }
        switch observeError {
        case .decodingFailed, .mappingFailed:
            failMalformedRefetch(message: observeError.localizedDescription)
        default:
            phase = .indeterminateOutcome(
                message:
                    "Could not verify whether your publish succeeded (\(observeError.localizedDescription)). "
                    + "Your edits are preserved and can be saved on this \(ObserveDeviceNoun.current).",
                latestServerRecord: nil
            )
            onAnnouncement?("Publish outcome indeterminate.")
        }
    }

    private func failMalformedRefetch(message: String) {
        phase = .failure(
            DashboardCommitFailure(
                kind: .malformedRefetch,
                title: "Could Not Verify Published Board",
                message: message,
                canSaveLocal: true
            )
        )
        onAnnouncement?("Could not verify published board.")
    }
}
