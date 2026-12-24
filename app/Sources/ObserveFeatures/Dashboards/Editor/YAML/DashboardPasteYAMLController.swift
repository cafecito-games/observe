// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` coordinator for the atomic Paste YAML workflow.
///
/// Executes the strict fail-closed pipeline in isolation before ever touching ``DashboardEditSession``:
/// 1. Safe bounded YAML parse/conversion into lossless JSON.
/// 2. Lossless dashboard decode and immutable storage-name verification.
/// 3. Local `#238` board and inline-widget formula diagnostics.
/// 4. Authoritative server `dry_run` with the session's baseline revision via `#240`.
/// 5. Explicit Replace confirmation that atomically installs the validated candidate via `#236`.
///
/// Any failure, cancellation, or edit to ``pastedText`` leaves the existing edit session completely
/// untouched while retaining the user's pasted text for correction and retry.
@MainActor
@Observable
public final class DashboardPasteYAMLController {
    internal let session: DashboardEditSession
    private let dashboardService: any DashboardService
    internal let limits: DashboardYAMLLimits

    /// User-editable pasted YAML candidate text. Never logged.
    public var pastedText: String {
        didSet {
            guard pastedText != oldValue else {
                return
            }
            invalidateValidationForEditedText()
        }
    }

    /// Current state of the atomic Paste YAML pipeline.
    public internal(set) var phase: DashboardPastePhase = .idle

    @ObservationIgnored private var validationGeneration: UInt64 = 0
    @ObservationIgnored private var activeValidationTask: Task<Void, Never>?

    /// Immutable storage identifier of the session being replaced.
    public var expectedDashboardName: String {
        session.dashboardName
    }

    /// Baseline server revision that will be sent to `dry_run`, or `nil` for local/new/built-in boards.
    public var baselineRevision: Int64? {
        session.baselineRevision
    }

    /// `true` only when the current ``pastedText`` has passed local checks and server `dry_run`
    /// against the session's current baseline revision.
    public var canConfirmReplace: Bool {
        guard case .validated(let candidate) = phase else {
            return false
        }
        return candidate.pastedText == pastedText
            && candidate.validatedBaselineRevision == session.baselineRevision
    }

    /// `true` when non-empty YAML text is present and no validation is currently in flight.
    public var canValidate: Bool {
        !pastedText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !phase.isValidating
    }

    public init(
        session: DashboardEditSession,
        dashboardService: any DashboardService,
        initialText: String = "",
        limits: DashboardYAMLLimits = .default
    ) {
        self.session = session
        self.dashboardService = dashboardService
        self.pastedText = initialText
        self.limits = limits
    }

    /// Runs the full isolated Paste YAML validation pipeline (local YAML -> lossless decode &
    /// identity -> local formula lint -> server `dry_run`) without mutating ``session``.
    public func validateCandidate() async {
        activeValidationTask?.cancel()
        validationGeneration &+= 1
        let generation = validationGeneration
        let candidateText = pastedText
        let expectedName = session.dashboardName
        let currentRevision = session.baselineRevision

        guard let localCandidate = runLocalChecks(candidateText: candidateText, expectedName: expectedName) else {
            return
        }

        phase = .validating
        let service = dashboardService
        let task = Task { [weak self] in
            do {
                let outcome = try await service.dryRunDashboard(
                    name: expectedName,
                    revision: currentRevision,
                    document: localCandidate.canonicalJSON
                )
                guard let self, self.isActiveGeneration(generation, matchingText: candidateText) else {
                    return
                }
                guard self.session.baselineRevision == currentRevision else {
                    self.phase = .serverFailure(
                        message: "Board baseline revision changed while validating. Validate again before replacing."
                    )
                    return
                }
                let validated = DashboardPasteValidatedCandidate(
                    pastedText: candidateText,
                    canonicalJSON: localCandidate.canonicalJSON,
                    document: localCandidate.document,
                    dryRunOutcome: outcome,
                    validatedBaselineRevision: currentRevision
                )
                self.phase = .validated(validated)
            } catch {
                guard let self, self.isActiveGeneration(generation, matchingText: candidateText) else {
                    return
                }
                self.handleDryRunError(error)
            }
        }
        activeValidationTask = task
        await task.value
    }

    /// Atomically installs the server-validated candidate into ``DashboardEditSession`` via `#236`.
    ///
    /// Fails closed if no validated candidate matches the current ``pastedText`` or baseline revision.
    public func confirmReplace() throws {
        guard case .validated(let candidate) = phase,
            candidate.pastedText == pastedText,
            candidate.validatedBaselineRevision == session.baselineRevision
        else {
            throw DashboardEditError.replacementFailed(
                message: "Paste YAML must pass server dry-run validation before replacing the board."
            )
        }
        try session.replaceWorkingDocument(with: candidate.canonicalJSON)
    }

    /// Cancels any in-flight validation without mutating the edit session and retains ``pastedText``.
    public func cancel() {
        activeValidationTask?.cancel()
        activeValidationTask = nil
        validationGeneration &+= 1
        if phase.isValidating {
            phase = .idle
        }
    }

    /// Replaces ``pastedText`` (for example, from a "Paste from Clipboard" action) and resets
    /// prior validation state.
    public func replacePastedText(_ text: String) {
        pastedText = text
    }

    private func invalidateValidationForEditedText() {
        activeValidationTask?.cancel()
        activeValidationTask = nil
        validationGeneration &+= 1
        phase = .idle
    }

    private func isActiveGeneration(_ generation: UInt64, matchingText candidateText: String) -> Bool {
        !Task.isCancelled && generation == validationGeneration && pastedText == candidateText
    }
}

extension DashboardPasteYAMLController: CustomStringConvertible, CustomDebugStringConvertible {
    public nonisolated var description: String {
        "DashboardPasteYAMLController(redacted)"
    }

    public nonisolated var debugDescription: String {
        "DashboardPasteYAMLController(redacted)"
    }
}
