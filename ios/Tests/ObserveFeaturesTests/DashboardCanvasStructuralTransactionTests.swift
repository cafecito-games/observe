// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Canvas Structural Transactions, Invariants & Opaque Widgets")
@MainActor
struct DashboardCanvasStructureTests {
    @Test("Drag payloads carry ephemeral IDs only and line targets suppress full/no-op slots")
    func dragPayloadRoundTripAndLineTargetSuppression() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "targets", title: "Targets")
        let row0ID = session.draft.sections[0].rows[0].id
        let section0ID = session.draft.sections[0].id
        let firstWidgetID = session.draft.sections[0].rows[0].widgets[0].id

        // Payload encodes strictly ephemeral UUIDs or widget type, never paths/documents.
        let payload = DashboardEditDragPayload.widget(firstWidgetID)
        let encoded = try JSONEncoder().encode(payload)
        let decoded = try JSONDecoder().decode(DashboardEditDragPayload.self, from: encoded)
        #expect(decoded == payload)
        let encodedString = try #require(String(data: encoded, encoding: .utf8))
        #expect(encodedString.contains(firstWidgetID.uuidString))
        #expect(!encodedString.contains("overview"))

        // Fill row0 to 12 one-column widgets.
        try session.select(.widget(firstWidgetID))
        for _ in 0..<11 {
            _ = try session.tapAddPaletteWidget(.note)
        }
        #expect(session.draft.sections[0].rows[0].widgets.count == 12)

        // Palette drag sees ZERO in-row carets on the 12-widget row, but still sees new-row rules!
        let paletteTargets = DashboardDropTargetEvaluator.validTargets(
            for: .paletteWidget(.stat),
            in: session.draft
        )
        let inRowPaletteTargets = paletteTargets.filter {
            if case .inRowWidgetSlot = $0 { return true }
            return false
        }
        #expect(inRowPaletteTargets.isEmpty)
        #expect(paletteTargets.contains(.newRow(sectionID: section0ID, rowInsertionIndex: 0)))
        #expect(paletteTargets.contains(.newRow(sectionID: section0ID, rowInsertionIndex: 1)))

        // Same-row widget drag on 12-widget row STILL permits reorder (excluding self-adjacent 0 & 1).
        let widgetTargets = DashboardDropTargetEvaluator.validTargets(
            for: .widget(firstWidgetID),
            in: session.draft
        )
        #expect(!widgetTargets.contains(.inRowWidgetSlot(sectionID: section0ID, rowID: row0ID, insertionIndex: 0)))
        #expect(!widgetTargets.contains(.inRowWidgetSlot(sectionID: section0ID, rowID: row0ID, insertionIndex: 1)))
        #expect(widgetTargets.contains(.inRowWidgetSlot(sectionID: section0ID, rowID: row0ID, insertionIndex: 5)))

        // Stale drag UUID produces zero valid targets.
        let staleTargets = DashboardDropTargetEvaluator.validTargets(
            for: .widget(UUID()),
            in: session.draft
        )
        #expect(staleTargets.isEmpty)
    }

    @Test("Cross-row move is atomic, prunes empty source section, and rolls back when destination is full")
    func crossRowMoveAtomicityAndRollback() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "cross-move", title: "Cross Move")
        let row0ID = session.draft.sections[0].rows[0].id
        let section0ID = session.draft.sections[0].id
        let (_, sec1WidgetID) = try session.createSectionWithInitialWidget(
            sectionID: "sec-two",
            title: "Section Two",
            initialWidgetType: .issueList
        )
        #expect(session.draft.sections.count == 2)

        // Move the only widget from section 1 into section 0's row 0 -> section 1 pruned atomically.
        try session.moveWidgetAtomically(
            id: sec1WidgetID,
            onto: .inRowWidgetSlot(sectionID: section0ID, rowID: row0ID, insertionIndex: 1)
        )
        #expect(session.draft.sections.count == 1)
        #expect(session.draft.sections[0].rows[0].widgets.count == 2)
        #expect(session.draft.sections[0].rows[0].widgets.map(\.span) == [1, 11])
        #expect(session.selection == .widget(sec1WidgetID))

        // Fill row0 to 12 one-column widgets, add row1, and verify cross-row move into full row0 fails closed.
        try session.select(.widget(sec1WidgetID))
        for _ in 0..<10 {
            _ = try session.tapAddPaletteWidget(.note)
        }
        let row1WidgetID = try session.tapAddPaletteWidget(.alertStatus)
        let snapshotBefore = session.draft

        #expect(throws: DashboardEditError.self) {
            try session.moveWidgetAtomically(
                id: row1WidgetID,
                onto: .inRowWidgetSlot(sectionID: section0ID, rowID: row0ID, insertionIndex: 0)
            )
        }
        #expect(session.draft == snapshotBefore)
    }
}

@Suite("Dashboard Canvas Opaque Widgets, Limits & Section Guards")
@MainActor
struct DashboardCanvasBoundaryTests {
    @Test("Fixed-span opaque widgets preserve raw fields and reject underfilled new rows")
    func opaqueFixedSpanWidgetStructuralOperations() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        let session = try DashboardEditSession(publishedRecord: record)

        let foundUnsupported = session.draft.sections.flatMap(\.rows).flatMap(\.widgets)
            .first(where: \.isUnsupported)
        let unsupported = try #require(foundUnsupported)
        let originalRaw = unsupported.rawObject
        let originalLoc = try #require(session.location(forWidgetID: unsupported.id))
        #expect(unsupported.span == 6)

        // Row is [3, 6, 3] (4 donor cols < 6), and fixed span 6 cannot sit alone in a 12-col row.
        let dragTargets = DashboardDropTargetEvaluator.validTargets(for: .widget(unsupported.id), in: session.draft)
        let hasNewRowTarget = dragTargets.contains {
            if case .newRow = $0 { return true }
            return false
        }
        #expect(!hasNewRowTarget)
        #expect(!session.duplicateWidgetAvailability(id: unsupported.id).isEnabled)
        #expect(!session.moveWidgetToNewRowAvailability(id: unsupported.id).isEnabled)
        let snapshotBefore = session.draft
        #expect(throws: DashboardEditError.self) {
            _ = try session.duplicateWidgetWithAllocation(id: unsupported.id)
        }
        #expect(throws: DashboardEditError.self) {
            try session.moveWidgetAtomically(
                id: unsupported.id,
                onto: .newRow(sectionID: originalLoc.sectionID, rowInsertionIndex: 0)
            )
        }
        #expect(session.draft == snapshotBefore)

        // Move fixed-span-6 unsupported widget into a fresh [12] row (11 donor cols >= 6).
        try session.select(.board)
        let hostWidgetID = try session.tapAddPaletteWidget(.note)
        let hostRowID = try #require(session.location(forWidgetID: hostWidgetID)?.rowID)
        try session.moveWidgetAtomically(
            id: unsupported.id,
            onto: .inRowWidgetSlot(sectionID: originalLoc.sectionID, rowID: hostRowID, insertionIndex: 1)
        )
        #expect(session.widget(id: unsupported.id)?.rawObject == originalRaw)
        #expect(session.row(id: hostRowID)?.widgets.map(\.span) == [6, 6])
        #expect(session.row(id: originalLoc.rowID)?.widgets.map(\.span) == [9, 3])
        #expect(throws: DashboardEditError.self) {
            try session.commitDividerResize(
                rowID: hostRowID, leftWidgetID: hostWidgetID, rightWidgetID: unsupported.id, proposedDelta: 1
            )
        }
        try session.removeWidgetWithRedistribution(id: unsupported.id)
        #expect(session.widget(id: unsupported.id) == nil)
        #expect(session.row(id: hostRowID)?.widgets.map(\.span) == [12])
    }

    @Test("Omitted-span opaque widget duplicates cleanly into a 12-column new row")
    func opaqueOmittedSpanWidgetDuplicatesIntoNewRow() throws {
        let omittedUnsupportedJSON = Data(
            """
            {
              "version": 1,
              "dashboard": "opaque-omitted",
              "title": "Opaque Omitted",
              "sections": [{
                "id": "s1",
                "title": "Section 1",
                "rows": [{
                  "height": "medium",
                  "widgets": [
                    {"type": "note", "markdown": "A"},
                    {"type": "future_graph", "title": "Future", "custom_cfg": {"depth": 3}}
                  ]
                }]
              }]
            }
            """.utf8
        )
        let session = try DashboardEditSession(rawJSON: omittedUnsupportedJSON, origin: .newBoard)
        let opaque = session.draft.sections[0].rows[0].widgets[1]
        let copyID = try session.duplicateWidgetWithAllocation(id: opaque.id)
        let copy = try #require(session.widget(id: copyID))
        #expect(copy.id != opaque.id)
        #expect(copy.rawObject == opaque.rawObject)
        #expect(session.draft.sections[0].rows.count == 2)
        let newRowID = session.draft.sections[0].rows[1].id
        #expect(session.rowGeometryHealth(forRowID: newRowID) == .valid(effectiveWidths: [12]))
    }

    @Test("Max 2 log_stream limit is enforced across palette, duplicate, section create, and drops")
    func maxTwoLogStreamLimitEnforcedAcrossAllCreationPaths() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "log-limit", title: "Log Limit")
        let controller = DashboardCanvasEditController(session: session, haptics: NoOpDashboardEditHaptics())
        let section0ID = session.draft.sections[0].id

        let stream1 = try session.tapAddPaletteWidget(.logStream)
        let stream2 = try session.tapAddPaletteWidget(.logStream)
        #expect(session.logStreamWidgetCount == 2)

        // Adding a 3rd log_stream is disabled everywhere (palette, drop targets, duplicate, section create).
        #expect(!session.addPaletteWidgetAvailability(.logStream).isEnabled)
        #expect(!session.duplicateWidgetAvailability(id: stream1).isEnabled)
        #expect(!controller.beginDrag(.paletteWidget(.logStream)))
        #expect(
            DashboardDropTargetEvaluator.validTargets(
                for: .paletteWidget(.logStream),
                in: session.draft
            ).isEmpty
        )

        let before = session.draft
        #expect(throws: DashboardEditError.self) {
            _ = try session.tapAddPaletteWidget(.logStream)
        }
        #expect(throws: DashboardEditError.self) {
            _ = try session.duplicateWidgetWithAllocation(id: stream2)
        }
        #expect(throws: DashboardEditError.self) {
            _ = try session.createSectionWithInitialWidget(
                sectionID: "logs",
                title: "Logs",
                initialWidgetType: .logStream
            )
        }
        #expect(session.draft == before)

        // Moving an existing log_stream remains permitted and preserves count == 2.
        try session.moveWidgetAtomically(
            id: stream2,
            onto: .newRow(sectionID: section0ID, rowInsertionIndex: 0)
        )
        #expect(session.logStreamWidgetCount == 2)

        // Deleting one log_stream re-enables adding another.
        try session.removeWidgetWithRedistribution(id: stream1)
        #expect(session.logStreamWidgetCount == 1)
        #expect(session.addPaletteWidgetAvailability(.logStream).isEnabled)
    }

    @Test("Section create, rename, reorder, stored vs authoring collapse, and last-item guards")
    func sectionLifecycleAndLastItemBoundaryGuards() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "sections", title: "Sections")
        let controller = DashboardCanvasEditController(session: session, haptics: NoOpDashboardEditHaptics())
        let sec0ID = session.draft.sections[0].id
        let onlyWidgetID = session.draft.sections[0].rows[0].widgets[0].id

        // Last widget and last section deletes are disabled with user-facing explanations.
        let widgetAvail = session.deleteWidgetAvailability(id: onlyWidgetID)
        #expect(!widgetAvail.isEnabled && widgetAvail.disabledReason != nil)
        let sectionAvail = session.deleteSectionAvailability(id: sec0ID)
        #expect(!sectionAvail.isEnabled && sectionAvail.disabledReason != nil)
        #expect(!controller.deleteWidget(id: onlyWidgetID))
        #expect(!controller.deleteSection(id: sec0ID))
        #expect(!session.isDirty)

        // Authoring collapse hides rows in UI WITHOUT dirtying session or changing stored `collapsed`.
        controller.toggleAuthoringCollapse(sectionID: sec0ID)
        #expect(controller.isAuthoringCollapsed(sec0ID))
        #expect(!session.draft.sections[0].collapsed)
        #expect(!session.isDirty)
        controller.toggleAuthoringCollapse(sectionID: sec0ID)

        // Explicit stored `collapsed` toggle mutates the wire field.
        controller.setSectionStoredCollapsed(sectionID: sec0ID, collapsed: true)
        #expect(session.draft.sections[0].collapsed)
        #expect(session.isDirty)

        // Create section rejects invalid ID and duplicate ID before mutating.
        #expect(throws: DashboardEditError.self) {
            _ = try session.createSectionWithInitialWidget(
                sectionID: "Invalid Space!",
                title: "Bad",
                initialWidgetType: .stat
            )
        }
        #expect(throws: DashboardEditError.self) {
            _ = try session.createSectionWithInitialWidget(
                sectionID: "overview",
                title: "Duplicate",
                initialWidgetType: .stat
            )
        }

        // Valid atomic section creation succeeds and selects new widget.
        let (sec1ID, sec1WidgetID) = try session.createSectionWithInitialWidget(
            sectionID: "checkout-metrics",
            title: "Checkout Metrics",
            initialWidgetType: .stat
        )
        #expect(session.draft.sections.count == 2)
        #expect(session.selection == .widget(sec1WidgetID))

        // Rename & reorder section.
        try session.renameSectionValidated(id: sec1ID, title: "Payments", sectionID: "payments")
        #expect(session.section(id: sec1ID)?.title == "Payments")
        #expect(session.section(id: sec1ID)?.sectionID == "payments")

        try session.moveSectionAtomically(sectionID: sec1ID, onto: .sectionReorder(sectionInsertionIndex: 0))
        #expect(session.draft.sections[0].id == sec1ID)

        // Delete selected section -> selection predictably moves to surviving section's widget.
        try session.removeSectionWithSelectionFallback(sectionID: sec1ID)
        #expect(session.draft.sections.count == 1)
        #expect(session.selection == .widget(onlyWidgetID))
    }

    @Test("Deleting a widget redistributes freed columns left-else-right and selects nearest sibling")
    func widgetDeletionRedistributionAndSelectionFallback() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "delete-flow", title: "Delete Flow")
        let w0 = session.draft.sections[0].rows[0].widgets[0].id
        try session.select(.widget(w0))
        let w1 = try session.tapAddPaletteWidget(.note)
        let w2 = try session.tapAddPaletteWidget(.note)
        // Spans: [12] -> [9, 3] -> [6, 3, 3]
        #expect(session.draft.sections[0].rows[0].widgets.map(\.span) == [6, 3, 3])

        // Delete middle widget w1 -> freed 3 goes to immediate left survivor w0 (6 + 3 = 9), selects w0.
        try session.select(.widget(w1))
        try session.removeWidgetWithRedistribution(id: w1)
        #expect(session.draft.sections[0].rows[0].widgets.map(\.span) == [9, 3])
        #expect(session.selection == .widget(w0))

        // Delete leftmost widget w0 -> freed 9 goes to immediate right survivor w2 (3 + 9 = 12), selects w2.
        try session.removeWidgetWithRedistribution(id: w0)
        #expect(session.draft.sections[0].rows[0].widgets.map(\.span) == [12])
        #expect(session.selection == .widget(w2))
    }

    @Test("Untouched rows preserve omitted spans; same-row reorder preserves omitted spans")
    func omittedSpansPreservedOnUntouchedAndReorderedRows() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        let deepDive = session.draft.sections[1]
        let row0 = deepDive.rows[0]
        let untouchedRow = deepDive.rows[1]
        #expect(row0.widgets.allSatisfy { $0.span == nil })
        #expect(untouchedRow.widgets.allSatisfy { $0.span == nil })

        // Same-row reorder preserves omitted spans verbatim.
        try session.moveWidgetAtomically(
            id: row0.widgets[0].id,
            onto: .inRowWidgetSlot(sectionID: deepDive.id, rowID: row0.id, insertionIndex: 3)
        )
        let reorderedRow = try #require(session.row(id: row0.id))
        #expect(reorderedRow.widgets.allSatisfy { $0.span == nil })
        #expect(session.row(id: untouchedRow.id)?.widgets.allSatisfy { $0.span == nil } == true)
    }
}
