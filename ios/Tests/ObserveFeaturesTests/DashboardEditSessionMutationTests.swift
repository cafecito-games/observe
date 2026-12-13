// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("DashboardEditSession Mutations & Invariants")
@MainActor
struct DashboardEditSessionMutationTests {
    @Test("Ephemeral UUIDs and selection stay stable across insert, move, resize, and reorder")
    func ephemeralIdentityStabilityAcrossLayoutEdits() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        let section0 = session.draft.sections[0]
        let section1 = session.draft.sections[1]
        let row0 = section0.rows[0]
        let row1 = section0.rows[1]
        let targetWidgetID = row0.widgets[2].id
        let siblingWidgetID = row0.widgets[0].id
        try session.select(.widget(targetWidgetID))

        try session.moveWidget(id: targetWidgetID, toRow: row0.id, at: 0)
        #expect(session.selection == .widget(targetWidgetID))
        #expect(
            session.position(forWidgetID: targetWidgetID)
                == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        )
        #expect(
            session.position(forWidgetID: siblingWidgetID)
                == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1)
        )

        try session.resizeAdjacentWidgets(rowID: row0.id, leftWidgetID: targetWidgetID, deltaColumns: 1)
        #expect(session.selection == .widget(targetWidgetID))
        #expect(session.widget(id: targetWidgetID)?.span == 4)
        #expect(session.widget(id: siblingWidgetID)?.span == 2)

        let freshWidget = DashboardWidgetDraft.makeKnown(type: .note, span: 6, markdown: "Helper")
        let newRowID = try session.addRow(inSection: section1.id, height: .compact, widget: freshWidget)
        try session.moveWidget(id: targetWidgetID, toRow: newRowID, at: 0)
        #expect(session.selection == .widget(targetWidgetID))

        try session.moveSection(id: section1.id, toIndex: 0)
        #expect(session.selection == .widget(targetWidgetID))
        #expect(session.draft.sections[0].id == section1.id)
        #expect(session.location(forRowID: row1.id)?.sectionIndex == 1)
    }

    @Test("Repeated identical updates are idempotent and a move counts as one changed item")
    func dirtyCountIdempotencyAndSingleMoveAccounting() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        try session.setTitle("Updated Checkout")
        try session.setTitle("Updated Checkout")
        try session.setTitle("  Updated Checkout  ")
        #expect(session.isDirty)
        #expect(session.changedItemCount == 1)
        #expect(session.structuralSummary.changedBoardSettings == ["title"])

        try session.setTitle(record.document.title)
        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)

        let row0 = session.draft.sections[0].rows[0]
        let fourthWidgetID = row0.widgets[3].id
        try session.moveWidget(id: fourthWidgetID, toRow: row0.id, at: 0)
        #expect(session.changedItemCount == 1)
        #expect(session.structuralSummary.widgetsMoved == 1)
        #expect(session.structuralSummary.rowsModified == 0)

        // Editing the moved widget still counts it strictly once.
        try session.updateWidget(id: fourthWidgetID) { $0.setTitle("Moved and edited") }
        try session.updateWidget(id: fourthWidgetID) { $0.setTitle("Moved and edited") }
        #expect(session.changedItemCount == 1)
        #expect(session.structuralSummary.widgetsModified == 1)
        #expect(session.structuralSummary.widgetsMoved == 0)
    }

    @Test("Setting default range or refresh when omitted in baseline is an idempotent no-op")
    func omittedRangeAndRefreshIdempotency() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithUnknownFields()
        let session = try DashboardEditSession(publishedRecord: record)

        try session.setRange("1h")
        try session.setRefresh("30s")
        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)
        #expect(try session.compile().canonicalJSON == record.rawDocumentJSON)

        try session.setRange("6h")
        #expect(session.isDirty)
        #expect(session.changedItemCount == 1)

        try session.setRange(nil)
        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)
    }

    @Test("Omitted spans stay omitted on untouched rows and materialize only on non-zero resize")
    func omittedSpanPreservationAndResizeMaterialization() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        let deepDive = session.draft.sections[1]
        let omittedRow = deepDive.rows[0]
        let untouchedOmittedRow = deepDive.rows[1]
        #expect(try session.resolveEffectiveSpans(forRowID: omittedRow.id) == [4, 4, 4])

        try session.resizeAdjacentWidgets(
            rowID: omittedRow.id,
            leftWidgetID: omittedRow.widgets[0].id,
            deltaColumns: 0
        )
        #expect(!session.isDirty)
        #expect(session.row(id: omittedRow.id)?.widgets.allSatisfy { $0.span == nil } == true)

        try session.resizeAdjacentWidgets(
            rowID: omittedRow.id,
            leftWidgetID: omittedRow.widgets[0].id,
            deltaColumns: 2
        )
        let resizedWidgets = try #require(session.row(id: omittedRow.id)?.widgets)
        #expect(resizedWidgets.map(\.span) == [6, 2, 4])
        #expect(session.row(id: untouchedOmittedRow.id)?.widgets.allSatisfy { $0.span == nil } == true)

        #expect(throws: DashboardEditError.self) {
            try session.resizeAdjacentWidgets(
                rowID: omittedRow.id,
                leftWidgetID: resizedWidgets[0].id,
                deltaColumns: 2
            )
        }
        #expect(session.row(id: omittedRow.id)?.widgets.map(\.span) == [6, 2, 4])

        try session.setRowSpans(
            rowID: omittedRow.id,
            spans: [
                resizedWidgets[0].id: nil,
                resizedWidgets[1].id: nil,
                resizedWidgets[2].id: nil,
            ]
        )
        #expect(!session.isDirty)
        #expect(session.row(id: omittedRow.id)?.widgets.allSatisfy { $0.span == nil } == true)
    }

    @Test("Structural invariant violations fail closed without mutating session state")
    func failClosedStructuralMutations() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "ops-board", title: "Ops Board")
        let baselineSnapshot = session.lastCompiledSnapshot
        let onlySectionID = session.draft.sections[0].id
        let onlyRowID = session.draft.sections[0].rows[0].id
        let onlyWidgetID = session.draft.sections[0].rows[0].widgets[0].id

        #expect(
            throws: DashboardEditError.immutableDashboardName(
                expected: "ops-board",
                attempted: "renamed-board"
            )
        ) {
            try session.setDashboardName("renamed-board")
        }
        #expect(throws: DashboardEditError.self) { try session.removeWidget(id: onlyWidgetID) }
        #expect(throws: DashboardEditError.self) {
            try session.removeRow(rowID: onlyRowID, pruneEmptySection: true)
        }
        #expect(throws: DashboardEditError.self) { try session.removeSection(id: onlySectionID) }
        #expect(throws: DashboardEditError.self) {
            try session.insertWidget(
                DashboardWidgetDraft.makeKnown(type: .stat, title: "Overflow"),
                intoRow: onlyRowID
            )
        }
        #expect(throws: DashboardEditError.self) {
            try session.addSection(
                sectionID: "overview",
                title: "Duplicate",
                initialWidget: DashboardWidgetDraft.makeKnown(type: .note, markdown: "Hi")
            )
        }
        #expect(!session.isDirty)
        #expect(session.lastCompiledSnapshot == baselineSnapshot)
    }

    @Test("Non-finite numbers and out-of-range numeric bounds fail closed without mutating state")
    func failClosedNumericMutations() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "ops-board", title: "Ops Board")
        let onlyWidgetID = session.draft.sections[0].rows[0].widgets[0].id

        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { try $0.setSpan(13) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { try $0.setSpan(0) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { try $0.setOf(.nan) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { try $0.setOf(.infinity) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { try $0.setOf(0) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { try $0.setMinimumDurationMilliseconds(-1) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { try $0.setLimit(-5) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: onlyWidgetID) { widget in
                try widget.updateColourBy { try $0.setWarnAbove(.infinity) }
            }
        }
        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)
    }

    @Test("Histogram mode mutation toggles bars <-> cdf, clears to nil, and updates canonical JSON")
    func histogramModeMutationAndCanonicalJSON() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "hist-mut", title: "Histogram Mutations")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])

        let histogramID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .histogram), intoRow: rowID)
        #expect(session.widget(id: histogramID)?.histogramMode == nil)
        #expect(session.widget(id: histogramID)?.effectiveHistogramMode == .bars)

        try session.updateWidget(id: histogramID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.latency_ms")
            mutation.setHistogramMode(.cdf)
        }
        #expect(session.widget(id: histogramID)?.histogramMode == .cdf)
        #expect(session.widget(id: histogramID)?.rawObject["histogram_mode"] == .string("cdf"))
        let canonicalText = try #require(String(bytes: session.lastCompiledSnapshot.canonicalJSON, encoding: .utf8))
        #expect(canonicalText.contains(#""histogram_mode":"cdf""#))

        try session.updateWidget(id: histogramID) { $0.setHistogramMode(.bars) }
        #expect(session.widget(id: histogramID)?.histogramMode == .bars)
        #expect(session.widget(id: histogramID)?.rawObject["histogram_mode"] == .string("bars"))

        try session.updateWidget(id: histogramID) { $0.setHistogramMode(nil) }
        #expect(session.widget(id: histogramID)?.histogramMode == nil)
        #expect(session.widget(id: histogramID)?.effectiveHistogramMode == .bars)
        #expect(session.widget(id: histogramID)?.rawObject["histogram_mode"] == nil)

        session.discard()
        #expect(!session.isDirty)
    }
}
