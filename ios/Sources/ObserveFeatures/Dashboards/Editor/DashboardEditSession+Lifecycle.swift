// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardEditSession {
    /// Deterministically compiles ``draft`` into canonical JSON bytes and a verified ObserveKit
    /// ``DashboardDocument``.
    ///
    /// Failures are non-destructive: ``lastCompiledSnapshot`` remains available for preview and
    /// no partial payload is emitted.
    @discardableResult
    public func compile() throws -> DashboardCompiledSnapshot {
        do {
            let snapshot = try DashboardCanonicalCompiler.compile(draft)
            lastCompiledSnapshot = snapshot
            lastCompilationError = nil
            return snapshot
        } catch let editError as DashboardEditError {
            lastCompilationError = editError
            throw editError
        } catch {
            let wrapped = DashboardEditError.compilationFailed(
                entity: .board(field: nil),
                message: error.localizedDescription
            )
            lastCompilationError = wrapped
            throw wrapped
        }
    }

    /// Discards all unpublished working edits and restores the exact baseline draft, unknown
    /// fields, unsupported widgets, and canonical JSON semantics.
    public func discard() {
        draft = baseline.draft
        lastCompiledSnapshot = baseline.snapshot
        lastCompilationError = nil
        structuralSummary = .empty
        isDirty = false
        changedItemCount = 0
        selection = Self.validatedSelection(selection, in: baseline.draft)
    }

    /// Atomically replaces the working document from raw JSON bytes while retaining the current
    /// baseline and baseline revision (integration point for Paste YAML).
    ///
    /// Decodes, verifies immutable storage-name match, and compiles the candidate in isolation
    /// first. Any failure leaves the current draft, selection, baseline, and dirty state untouched.
    public func replaceWorkingDocument(
        with rawJSON: Data,
        selection newSelection: DashboardEditSelection = .board
    ) throws {
        let candidateDraft: DashboardDocumentDraft
        do {
            candidateDraft = try DashboardCanonicalCompiler.decodeDraft(
                from: rawJSON,
                matchingBaseline: baseline.draft
            )
        } catch let editError as DashboardEditError {
            throw DashboardEditError.replacementFailed(message: editError.localizedDescription)
        }

        guard candidateDraft.dashboard == baseline.dashboardName else {
            throw DashboardEditError.immutableDashboardName(
                expected: baseline.dashboardName,
                attempted: candidateDraft.dashboard
            )
        }

        let candidateSnapshot: DashboardCompiledSnapshot
        do {
            candidateSnapshot = try DashboardCanonicalCompiler.compile(candidateDraft)
        } catch let editError as DashboardEditError {
            throw DashboardEditError.replacementFailed(message: editError.localizedDescription)
        }

        let summary = DashboardEditChangeDiff.summarize(
            baseline: baseline.draft,
            current: candidateDraft,
            baselineCanonicalJSON: baseline.canonicalJSON,
            currentCanonicalJSON: candidateSnapshot.canonicalJSON
        )
        let dirty = candidateSnapshot.canonicalJSON != baseline.canonicalJSON

        draft = candidateDraft
        lastCompiledSnapshot = candidateSnapshot
        lastCompilationError = nil
        structuralSummary = summary
        isDirty = dirty
        changedItemCount = dirty ? max(1, summary.changedItemCount) : 0
        selection = Self.validatedSelection(newSelection, in: candidateDraft)
    }

    /// Atomically replaces both baseline and working document with a newly fetched published
    /// ``DashboardRecord`` (integration point for 409 "Reload theirs" and post-Publish refetch).
    public func replaceBaseline(
        with record: DashboardRecord,
        selection newSelection: DashboardEditSelection = .board
    ) throws {
        guard record.name == baseline.dashboardName else {
            throw DashboardEditError.immutableDashboardName(
                expected: baseline.dashboardName,
                attempted: record.name
            )
        }
        guard record.name == record.document.dashboard else {
            throw DashboardEditError.replacementFailed(
                message:
                    "Record name '\(record.name)' differs from document.dashboard "
                    + "'\(record.document.dashboard)'."
            )
        }
        try replaceBaselineRaw(
            rawJSON: record.rawDocumentJSON,
            revision: record.revision,
            origin: .published(record: record),
            selection: newSelection
        )
    }

    /// Atomically replaces both baseline and working document with a newly saved
    /// ``LocalDashboardRecord`` (integration point for post-Save Local baseline refresh).
    public func replaceBaseline(
        with localRecord: LocalDashboardRecord,
        selection newSelection: DashboardEditSelection = .board
    ) throws {
        let nextOrigin: DashboardEditOrigin =
            localRecord.isBuiltInOverride
            ? .builtIn(stableID: localRecord.stableID, isOverride: true)
            : .local(record: localRecord)
        try replaceBaselineRaw(
            rawJSON: localRecord.rawJSON,
            revision: nil,
            origin: nextOrigin,
            selection: newSelection
        )
    }

    /// Atomically replaces both baseline and working document from a standalone ``DashboardDocument``.
    public func replaceBaseline(
        with document: DashboardDocument,
        revision: Int64?,
        origin: DashboardEditOrigin? = nil,
        selection newSelection: DashboardEditSelection = .board
    ) throws {
        try replaceBaselineRaw(
            rawJSON: document.rawJSON,
            revision: revision,
            origin: origin ?? baseline.origin,
            selection: newSelection
        )
    }

    private func replaceBaselineRaw(
        rawJSON: Data,
        revision: Int64?,
        origin: DashboardEditOrigin,
        selection newSelection: DashboardEditSelection
    ) throws {
        let candidateDraft: DashboardDocumentDraft
        do {
            candidateDraft = try DashboardCanonicalCompiler.decodeDraft(from: rawJSON)
        } catch let editError as DashboardEditError {
            throw DashboardEditError.replacementFailed(message: editError.localizedDescription)
        }

        guard candidateDraft.dashboard == baseline.dashboardName else {
            throw DashboardEditError.immutableDashboardName(
                expected: baseline.dashboardName,
                attempted: candidateDraft.dashboard
            )
        }

        let candidateSnapshot: DashboardCompiledSnapshot
        do {
            candidateSnapshot = try DashboardCanonicalCompiler.compile(candidateDraft)
        } catch let editError as DashboardEditError {
            throw DashboardEditError.replacementFailed(message: editError.localizedDescription)
        }

        baseline = DashboardEditBaseline(
            origin: origin,
            revision: revision,
            draft: candidateDraft,
            snapshot: candidateSnapshot
        )
        draft = candidateDraft
        lastCompiledSnapshot = candidateSnapshot
        lastCompilationError = nil
        structuralSummary = .empty
        isDirty = false
        changedItemCount = 0
        selection = Self.validatedSelection(newSelection, in: candidateDraft)
    }
}
