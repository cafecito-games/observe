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

    @Test("Opaque unsupported widgets preserve exact raw fields through move, duplicate, and delete")
    func opaqueUnsupportedWidgetStructuralOperations() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        let session = try DashboardEditSession(publishedRecord: record)

        let foundUnsupported = session.draft.sections
            .flatMap(\.rows)
            .flatMap(\.widgets)
            .first(where: \.isUnsupported)
        let unsupported = try #require(foundUnsupported)
        let originalRaw = unsupported.rawObject
        let originalLoc = try #require(session.location(forWidgetID: unsupported.id))

        // Duplicate unsupported widget -> fresh ephemeral ID, exact raw-field copy.
        let copyID = try session.duplicateWidgetWithAllocation(id: unsupported.id)
        #expect(copyID != unsupported.id)
        #expect(session.selection == .widget(copyID))
        let copy = try #require(session.widget(id: copyID))
        #expect(copy.isUnsupported)
        #expect(copy.rawObject == originalRaw)

        // Move copy into a new row -> exact raw-field copy preserved.
        try session.moveWidgetAtomically(
            id: copyID,
            onto: .newRow(sectionID: originalLoc.sectionID, rowInsertionIndex: 0)
        )
        let movedCopy = try #require(session.widget(id: copyID))
        #expect(movedCopy.rawObject == originalRaw)
        #expect(session.selection == .widget(copyID))

        // Attempting to resize a divider touching an unsupported widget fails closed.
        let rowWithUnsupported = session.draft.sections[originalLoc.sectionIndex].rows
            .first { $0.widgets.contains { $0.id == unsupported.id } }
        if let row = rowWithUnsupported, row.widgets.count > 1 {
            if let idx = row.widgets.firstIndex(where: { $0.id == unsupported.id }) {
                let leftIdx = idx > 0 ? idx - 1 : 0
                #expect(throws: DashboardEditError.self) {
                    try session.commitDividerResize(
                        rowID: row.id,
                        leftWidgetID: row.widgets[leftIdx].id,
                        rightWidgetID: row.widgets[leftIdx + 1].id,
                        proposedDelta: 1
                    )
                }
            }
        }

        // Delete duplicated unsupported widget succeeds while original remains intact.
        try session.removeWidgetWithRedistribution(id: copyID)
        #expect(session.widget(id: copyID) == nil)
        #expect(session.widget(id: unsupported.id)?.rawObject == originalRaw)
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
