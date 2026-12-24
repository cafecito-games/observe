// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` lossless dashboard authoring session owning the single mutable
/// working ``DashboardDocumentDraft``, immutable ``DashboardEditBaseline``, ephemeral-UUID
/// selection, deterministic dirty tracking, and canonical JSON compilation.
///
/// Every Stage 4 authoring surface (palette, layout gestures, inspectors, YAML tab, local save,
/// and publish/conflict flows) operates on this session rather than mutating Stage 3 read models
/// or inventing parallel DTOs.
@MainActor
@Observable
public final class DashboardEditSession {
    /// Starter Markdown copy inserted into newly created dashboards.
    public nonisolated static let starterNoteMarkdown = "Add widgets from the palette."

    // MARK: - Observable State

    /// Immutable baseline captured at open, Save Local, Publish, or Reload Theirs.
    public internal(set) var baseline: DashboardEditBaseline
    /// Current mutable working draft with stable ephemeral SwiftUI UUIDs.
    public internal(set) var draft: DashboardDocumentDraft
    /// Currently selected edit entity keyed by ephemeral UUID.
    public internal(set) var selection: DashboardEditSelection
    /// `true` whenever the working document differs semantically from the baseline.
    public internal(set) var isDirty: Bool
    /// User-facing count of changed entities (each changed entity counted strictly once by identity).
    public internal(set) var changedItemCount: Int
    /// Deterministic structural breakdown suitable for Discard and Publish confirmations.
    public internal(set) var structuralSummary: DashboardEditStructuralSummary
    /// Most recent successfully compiled canonical snapshot, preserved across compilation failures.
    public internal(set) var lastCompiledSnapshot: DashboardCompiledSnapshot
    /// Most recent non-destructive compilation error, or `nil` when the working draft is compilable.
    public internal(set) var lastCompilationError: DashboardEditError?

    // MARK: - Derived Properties

    /// Origin provenance of the active baseline.
    public var origin: DashboardEditOrigin {
        baseline.origin
    }

    /// Server revision of the active baseline, or `nil` for local/built-in/new/duplicate boards.
    public var baselineRevision: Int64? {
        baseline.revision
    }

    /// Immutable storage identifier (`document.dashboard`) owned by this session.
    public var dashboardName: String {
        baseline.dashboardName
    }

    // MARK: - Designated Initializer

    /// Opens an edit session directly from standalone canonical or wire JSON bytes.
    public init(
        rawJSON: Data,
        revision: Int64? = nil,
        origin: DashboardEditOrigin,
        initialSelection: DashboardEditSelection = .board
    ) throws {
        let baselineDraft = try DashboardCanonicalCompiler.decodeDraft(from: rawJSON)
        let baselineSnapshot = try DashboardCanonicalCompiler.compile(baselineDraft)
        let resolvedSelection = Self.validatedSelection(initialSelection, in: baselineDraft)

        self.baseline = DashboardEditBaseline(
            origin: origin,
            revision: revision,
            draft: baselineDraft,
            snapshot: baselineSnapshot
        )
        self.draft = baselineDraft
        self.selection = resolvedSelection
        self.isDirty = false
        self.changedItemCount = 0
        self.structuralSummary = .empty
        self.lastCompiledSnapshot = baselineSnapshot
        self.lastCompilationError = nil
    }

    // MARK: - Selection & Entity Lookup

    /// Updates ``selection``, rejecting stale or nonexistent entity UUIDs without mutating state.
    public func select(_ newSelection: DashboardEditSelection) throws {
        guard isSelectionValid(newSelection) else {
            throw DashboardEditError.entityNotFound(entity: entityRef(for: newSelection))
        }
        selection = newSelection
    }

    /// Returns `true` when `candidate` resolves to an entity currently present in ``draft``.
    public func isSelectionValid(_ candidate: DashboardEditSelection) -> Bool {
        Self.isSelectionValid(candidate, in: draft)
    }

    public func variable(id: UUID) -> DashboardVariableDraft? {
        draft.variables.first { $0.id == id }
    }

    public func namedQuery(id: UUID) -> DashboardNamedQueryDraft? {
        draft.queries.first { $0.id == id }
    }

    public func namedFormula(id: UUID) -> DashboardNamedFormulaDraft? {
        draft.formulas.first { $0.id == id }
    }

    public func section(id: UUID) -> DashboardSectionDraft? {
        draft.sections.first { $0.id == id }
    }

    public func row(id: UUID) -> DashboardRowDraft? {
        for section in draft.sections {
            if let row = section.rows.first(where: { $0.id == id }) {
                return row
            }
        }
        return nil
    }

    public func widget(id: UUID) -> DashboardWidgetDraft? {
        for section in draft.sections {
            for row in section.rows {
                if let widget = row.widgets.first(where: { $0.id == id }) {
                    return widget
                }
            }
        }
        return nil
    }

    public func location(forRowID rowID: UUID) -> DashboardRowDraftLocation? {
        Self.location(forRowID: rowID, in: draft)
    }

    public func location(forWidgetID widgetID: UUID) -> DashboardWidgetDraftLocation? {
        Self.location(forWidgetID: widgetID, in: draft)
    }

    /// Recomputes the current wire ``DashboardWidgetPosition`` for `widgetID`.
    public func position(forWidgetID widgetID: UUID) -> DashboardWidgetPosition? {
        location(forWidgetID: widgetID)?.wirePosition
    }

    /// Resolves effective 12-column spans for `rowID` using Go's `ResolveRowSpans` semantics.
    public func resolveEffectiveSpans(forRowID rowID: UUID) throws -> [Int] {
        guard let rowLocation = location(forRowID: rowID) else {
            throw DashboardEditError.entityNotFound(
                entity: .row(id: rowID, sectionID: nil, rowIndex: nil, field: nil)
            )
        }
        let row = draft.sections[rowLocation.sectionIndex].rows[rowLocation.rowIndex]
        return try row.resolveEffectiveSpans(
            sectionID: rowLocation.sectionKey,
            rowIndex: rowLocation.rowIndex
        )
    }

    // MARK: - Internal Atomic Commit & Static Lookup Helpers

    internal func commitCandidate(
        _ candidate: DashboardDocumentDraft,
        preferredSelection: DashboardEditSelection? = nil
    ) throws {
        if candidate == draft {
            if let preferredSelection {
                selection = Self.validatedSelection(preferredSelection, in: draft)
            }
            return
        }

        let snapshot = try DashboardCanonicalCompiler.compile(candidate)
        let summary = DashboardEditChangeDiff.summarize(
            baseline: baseline.draft,
            current: candidate,
            baselineCanonicalJSON: baseline.canonicalJSON,
            currentCanonicalJSON: snapshot.canonicalJSON
        )
        let dirty = snapshot.canonicalJSON != baseline.canonicalJSON

        draft = candidate
        lastCompiledSnapshot = snapshot
        lastCompilationError = nil
        structuralSummary = summary
        isDirty = dirty
        changedItemCount = dirty ? max(1, summary.changedItemCount) : 0
        selection = Self.validatedSelection(preferredSelection ?? selection, in: candidate)
    }

    internal func installDraftForCompilationVerification(_ candidate: DashboardDocumentDraft) {
        draft = candidate
    }

    internal static func location(
        forRowID rowID: UUID,
        in draft: DashboardDocumentDraft
    ) -> DashboardRowDraftLocation? {
        for (sectionIndex, section) in draft.sections.enumerated() {
            for (rowIndex, row) in section.rows.enumerated() where row.id == rowID {
                return DashboardRowDraftLocation(
                    sectionID: section.id,
                    sectionKey: section.sectionID,
                    sectionIndex: sectionIndex,
                    rowID: row.id,
                    rowIndex: rowIndex
                )
            }
        }
        return nil
    }

    internal static func location(
        forWidgetID widgetID: UUID,
        in draft: DashboardDocumentDraft
    ) -> DashboardWidgetDraftLocation? {
        for (sectionIndex, section) in draft.sections.enumerated() {
            for (rowIndex, row) in section.rows.enumerated() {
                for (widgetIndex, widget) in row.widgets.enumerated() where widget.id == widgetID {
                    return DashboardWidgetDraftLocation(
                        sectionID: section.id,
                        sectionKey: section.sectionID,
                        sectionIndex: sectionIndex,
                        rowID: row.id,
                        rowIndex: rowIndex,
                        widgetID: widget.id,
                        widgetIndex: widgetIndex
                    )
                }
            }
        }
        return nil
    }

    internal static func isSelectionValid(
        _ candidate: DashboardEditSelection,
        in draft: DashboardDocumentDraft
    ) -> Bool {
        switch candidate {
        case .board:
            return true
        case .section(let id):
            return draft.sections.contains { $0.id == id }
        case .row(let id):
            return location(forRowID: id, in: draft) != nil
        case .widget(let id):
            return location(forWidgetID: id, in: draft) != nil
        case .variable(let id):
            return draft.variables.contains { $0.id == id }
        case .namedQuery(let id):
            return draft.queries.contains { $0.id == id }
        case .namedFormula(let id):
            return draft.formulas.contains { $0.id == id }
        }
    }

    internal static func validatedSelection(
        _ candidate: DashboardEditSelection,
        in draft: DashboardDocumentDraft
    ) -> DashboardEditSelection {
        isSelectionValid(candidate, in: draft) ? candidate : .board
    }

    private func entityRef(for selection: DashboardEditSelection) -> DashboardEditEntityRef {
        switch selection {
        case .board:
            return .board(field: nil)
        case .section(let id):
            return .section(id: id, sectionID: nil, field: nil)
        case .row(let id):
            return .row(id: id, sectionID: nil, rowIndex: nil, field: nil)
        case .widget(let id):
            return .widget(id: id, rawType: "unknown", field: nil)
        case .variable(let id):
            return .variable(id: id, name: nil, field: nil)
        case .namedQuery(let id):
            return .namedQuery(id: id, name: nil, field: nil)
        case .namedFormula(let id):
            return .namedFormula(id: id, name: nil, field: nil)
        }
    }
}
