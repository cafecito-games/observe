// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

@MainActor
private final class RecordingEditHaptics: DashboardEditHapticFeedback {
    var prepareCount = 0
    var columnCrossedCount = 0

    func prepareDividerDrag() {
        prepareCount += 1
    }

    func emitColumnCrossed() {
        columnCrossedCount += 1
    }
}

@Suite("Dashboard Canvas Divider Preview, Haptics, Accessibility, Keyboard & RTL")
@MainActor
struct DashboardCanvasAccessibilityTests {
    @Test("Divider drag previews without dirtying, emits at most 1 haptic per crossed column, and commits once")
    func dividerDragPreviewHapticsAndSingleCommit() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let haptics = RecordingEditHaptics()
        let controller = DashboardCanvasEditController(session: session, haptics: haptics)

        // Deep-dive row 0 starts with 3 widgets having omitted spans -> effective [4, 4, 4].
        let row = session.draft.sections[1].rows[0]
        let untouchedRow = session.draft.sections[1].rows[1]
        #expect(row.widgets.allSatisfy { $0.span == nil })

        let started = controller.beginDividerResize(
            rowID: row.id,
            dividerIndex: 0,
            leftWidgetID: row.widgets[0].id,
            rightWidgetID: row.widgets[1].id
        )
        #expect(started)
        #expect(haptics.prepareCount == 1)

        // Multiple intra-column pointer updates produce zero haptics and zero dirty state.
        _ = controller.updateDividerResize(translationX: 10, columnWidth: 80, columnSpacing: 12)
        _ = controller.updateDividerResize(translationX: 30, columnWidth: 80, columnSpacing: 12)
        #expect(haptics.columnCrossedCount == 0)
        #expect(!session.isDirty)
        #expect(controller.displayWidths(forRowID: row.id) == [4, 4, 4])

        // Cross +1 column -> 1 haptic, preview shows [5, 3, 4], session still clean & omitted!
        _ = controller.updateDividerResize(translationX: 95, columnWidth: 80, columnSpacing: 12)
        _ = controller.updateDividerResize(translationX: 105, columnWidth: 80, columnSpacing: 12)
        #expect(haptics.columnCrossedCount == 1)
        #expect(controller.displayWidths(forRowID: row.id) == [5, 3, 4])
        #expect(!session.isDirty)
        #expect(session.row(id: row.id)?.widgets.allSatisfy { $0.span == nil } == true)

        // Drag far past clamp limit (+3 max since right widget is 4 -> min 1): clamped delta 3.
        _ = controller.updateDividerResize(proposedDelta: 3)
        _ = controller.updateDividerResize(proposedDelta: 5)
        _ = controller.updateDividerResize(proposedDelta: 9)
        #expect(haptics.columnCrossedCount == 2)
        #expect(controller.displayWidths(forRowID: row.id) == [7, 1, 4])

        // Release commits once, materializes explicit spans on touched row, leaves untouched row omitted.
        let committed = controller.endDividerResize()
        #expect(committed)
        #expect(session.isDirty)
        #expect(session.row(id: row.id)?.widgets.map(\.span) == [7, 1, 4])
        #expect(session.row(id: untouchedRow.id)?.widgets.allSatisfy { $0.span == nil } == true)
        #expect(controller.lastAccessibilityAnnouncement?.contains("7 columns") == true)
        #expect(controller.lastAccessibilityAnnouncement?.contains("1 column") == true)
    }

    @Test("Zero-delta drag, cancellation, backgrounding, and stale IDs restore exact pre-drag state")
    func dividerZeroDeltaCancellationBackgroundAndStaleSafety() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let controller = DashboardCanvasEditController(session: session, haptics: NoOpDashboardEditHaptics())
        let row = session.draft.sections[1].rows[0]

        // 1. Zero-delta drag release is a pure no-op (omitted spans stay omitted).
        #expect(
            controller.beginDividerResize(
                rowID: row.id,
                dividerIndex: 0,
                leftWidgetID: row.widgets[0].id,
                rightWidgetID: row.widgets[1].id
            )
        )
        _ = controller.updateDividerResize(proposedDelta: 2)
        _ = controller.updateDividerResize(proposedDelta: 0)
        #expect(!controller.endDividerResize())
        #expect(!session.isDirty)
        #expect(session.row(id: row.id)?.widgets.allSatisfy { $0.span == nil } == true)

        // 2. App backgrounding mid-drag cancels both divider preview and active drag without mutation.
        #expect(
            controller.beginDividerResize(
                rowID: row.id,
                dividerIndex: 0,
                leftWidgetID: row.widgets[0].id,
                rightWidgetID: row.widgets[1].id
            )
        )
        _ = controller.updateDividerResize(proposedDelta: 2)
        controller.handleScenePhaseChange(.background)
        #expect(controller.activeDividerResize == nil)
        #expect(!session.isDirty)
        #expect(session.row(id: row.id)?.widgets.allSatisfy { $0.span == nil } == true)

        #expect(controller.beginDrag(.widget(row.widgets[0].id)))
        controller.handleScenePhaseChange(.inactive)
        #expect(controller.activeDragPayload == nil)
        #expect(!session.isDirty)

        // 3. Stale widget ID fails closed.
        #expect(
            !controller.beginDividerResize(
                rowID: row.id,
                dividerIndex: 0,
                leftWidgetID: UUID(),
                rightWidgetID: row.widgets[1].id
            )
        )
        #expect(
            !controller.performDrop(
                payload: .widget(UUID()), onto: .newRow(sectionID: session.draft.sections[0].id, rowInsertionIndex: 0)))
        #expect(!session.isDirty)
    }

    @Test("Unsafe legacy underfilled row disables geometry edits while remaining identifiable")
    func unsafeLegacyRowDisablesGeometryEdits() throws {
        let legacyJSON = Data(
            """
            {
              "version": 1,
              "dashboard": "legacy-underfilled",
              "title": "Legacy Board",
              "sections": [
                {
                  "id": "main",
                  "title": "Main",
                  "rows": [
                    {
                      "height": "medium",
                      "widgets": [
                        {"type": "note", "title": "Left", "span": 4, "markdown": "A"},
                        {"type": "note", "title": "Right", "span": 4, "markdown": "B"}
                      ]
                    }
                  ]
                }
              ]
            }
            """.utf8
        )
        let session = try DashboardEditSession(rawJSON: legacyJSON, origin: .newBoard)
        let controller = DashboardCanvasEditController(session: session, haptics: NoOpDashboardEditHaptics())
        let row = session.draft.sections[0].rows[0]

        let health = session.rowGeometryHealth(forRowID: row.id)
        #expect(!health.isValid)
        #expect(health.invalidReason?.contains("8") == true)

        // Divider drag and in-row palette drop are disabled on this row.
        #expect(
            !controller.beginDividerResize(
                rowID: row.id,
                dividerIndex: 0,
                leftWidgetID: row.widgets[0].id,
                rightWidgetID: row.widgets[1].id
            )
        )
        #expect(!DashboardDropTargetEvaluator.rowCanAcceptInsertion(row))
        #expect(!session.isDirty)
    }

    @Test("Row height controls, VoiceOver divider steps, and hardware keyboard commands work without drag")
    func rowHeightVoiceOverAndKeyboardParity() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "keyboard", title: "Keyboard")
        let haptics = RecordingEditHaptics()
        let controller = DashboardCanvasEditController(session: session, haptics: haptics)

        let row0ID = session.draft.sections[0].rows[0].id
        let firstID = session.draft.sections[0].rows[0].widgets[0].id
        try session.select(.widget(firstID))

        // Setting current row height (.medium) is a pure no-op.
        controller.setRowHeight(rowID: row0ID, height: .medium)
        #expect(!session.isDirty)

        // Keyboard height shortcuts switch compact / medium / tall.
        #expect(controller.handleKeyboardCommand(.setSelectedRowHeight(.compact)))
        #expect(session.row(id: row0ID)?.height == .compact)
        #expect(controller.handleKeyboardCommand(.setSelectedRowHeight(.tall)))
        #expect(session.row(id: row0ID)?.height == .tall)

        // Add sibling widget so row0 has [9, 3], then test keyboard widen/shrink, reorder, duplicate, new-row, delete.
        let secondID = try #require(controller.tapAddPaletteWidget(.note))
        #expect(session.selection == .widget(secondID))
        #expect(session.row(id: row0ID)?.widgets.map(\.span) == [9, 3])

        // Widen trailing selected widget -> adjusts leading divider (-1) -> [8, 4].
        #expect(controller.handleKeyboardCommand(.widenLeadingOrSelectedWidget))
        #expect(session.row(id: row0ID)?.widgets.map(\.span) == [8, 4])
        #expect(haptics.columnCrossedCount == 1)

        // VoiceOver stepDivider increments left widget by +1 -> [9, 3] with announcement.
        let announcement = controller.stepDivider(rowID: row0ID, dividerIndex: 0, deltaColumns: 1)
        #expect(announcement == "Note 9 columns, Note 3 columns")
        #expect(controller.lastAccessibilityAnnouncement == announcement)

        // Keyboard move before swaps secondID ahead of firstID preserving spans [3, 9].
        #expect(controller.handleKeyboardCommand(.moveSelectedWidgetBefore))
        #expect(session.row(id: row0ID)?.widgets.map(\.id) == [secondID, firstID])
        #expect(session.row(id: row0ID)?.widgets.map(\.span) == [3, 9])

        // Keyboard duplicate & move to new row & delete.
        #expect(controller.handleKeyboardCommand(.duplicateSelectedWidget))
        #expect(session.row(id: row0ID)?.widgets.count == 3)
        #expect(controller.handleKeyboardCommand(.moveSelectedWidgetToNewRow))
        #expect(session.draft.sections[0].rows.count == 2)
        #expect(controller.handleKeyboardCommand(.deleteSelectedEntity))
        #expect(session.draft.sections[0].rows.count == 1)
    }
}

@Suite("Dashboard Canvas Auto-Scroll, RTL & Dynamic Type")
@MainActor
struct DashboardCanvasAutoScrollRTLTests {
    @Test("Auto-scroll edge calculator, RTL mirroring, and 44pt Dynamic Type divider hit targets")
    func autoScrollRTLAndDynamicTypeGeometry() throws {
        // Auto-scroll edges
        if case .up(let intensity) = DashboardDragAutoScrollCalculator.evaluate(pointerY: 16, viewportHeight: 600) {
            #expect(intensity > 0.5 && intensity <= 1.0)
        } else {
            Issue.record("Expected upward auto-scroll near top edge")
        }
        if case .down(let intensity) = DashboardDragAutoScrollCalculator.evaluate(pointerY: 590, viewportHeight: 600) {
            #expect(intensity > 0.5 && intensity <= 1.0)
        } else {
            Issue.record("Expected downward auto-scroll near bottom edge")
        }
        #expect(DashboardDragAutoScrollCalculator.evaluate(pointerY: 300, viewportHeight: 600) == .none)

        // LTR vs RTL row frame mirroring and >= 44pt divider hit target even at narrow width
        let ltr = DashboardEditRowFrameGeometry(containerWidth: 360, layoutDirection: .leftToRight)
        let rtl = DashboardEditRowFrameGeometry(containerWidth: 360, layoutDirection: .rightToLeft)
        let ltrFirst = ltr.widgetFrame(columnStart: 0, columnSpan: 4, height: 180)
        let rtlFirst = rtl.widgetFrame(columnStart: 0, columnSpan: 4, height: 180)
        #expect(abs(ltrFirst.minX - 0) < 0.01)
        #expect(abs(rtlFirst.maxX - 360) < 0.01)
        #expect(abs(ltrFirst.width - rtlFirst.width) < 0.01)

        let dividerFrame = ltr.dividerFrame(afterColumn: 4, height: 180)
        #expect(dividerFrame.width >= DashboardLayoutTokens.minimumTouchTarget)
        #expect(dividerFrame.height >= DashboardLayoutTokens.minimumTouchTarget)

        // Instantiate SwiftUI palette and canvas views cleanly for LTR, RTL, and AX3 Dynamic Type.
        let session = try DashboardEditSession.makeNewBoard(name: "views", title: "Views")
        let controller = DashboardCanvasEditController(session: session, haptics: NoOpDashboardEditHaptics())
        let paletteView = DashboardWidgetPaletteView(controller: controller)
            .environment(\.layoutDirection, .rightToLeft)
            .environment(\.dynamicTypeSize, .accessibility3)
        let canvasView = DashboardEditCanvasView(controller: controller)
            .environment(\.layoutDirection, .rightToLeft)
            .environment(\.dynamicTypeSize, .accessibility3)
        _ = paletteView
        _ = canvasView

        // Verify drag lifecycle drives edge auto-scroll and background drop cancels cleanly.
        #expect(controller.beginDrag(.paletteWidget(.stat)))
        #expect(!controller.validDropTargets.isEmpty)
        let scrollDir = controller.updateDragAutoScroll(pointerY: 590, viewportHeight: 600)
        if case .down = scrollDir {
            #expect(controller.activeAutoScroll == scrollDir)
        } else {
            Issue.record("Expected downward auto-scroll during active drag near bottom edge")
        }
        controller.stopAutoScroll()
        #expect(controller.activeAutoScroll == .none)
        #expect(controller.activeDragPayload == .paletteWidget(.stat))

        controller.handleBackgroundDropCancellation()
        #expect(controller.activeDragPayload == nil)
        #expect(controller.hoveredDropTarget == nil)
        #expect(controller.activeAutoScroll == .none)
        #expect(controller.validDropTargets.isEmpty)
        #expect(!session.isDirty)
    }

    @Test("Live-offset auto-scroll steps strictly in the requested direction from any scrolled position")
    func autoScrollNextOffsetRespectsLivePositionAndBounds() {
        let downFromMid = DashboardDragAutoScrollCalculator.nextScrollOffset(
            currentOffsetY: 900,
            contentHeight: 2000,
            visibleHeight: 600,
            direction: .down(intensity: 0.5)
        )
        #expect((downFromMid ?? 0) > 900 && (downFromMid ?? 0) <= 1400)

        let upFromMid = DashboardDragAutoScrollCalculator.nextScrollOffset(
            currentOffsetY: 900,
            contentHeight: 2000,
            visibleHeight: 600,
            direction: .up(intensity: 0.5)
        )
        #expect((upFromMid ?? 900) < 900 && (upFromMid ?? -1) >= 0)

        #expect(
            DashboardDragAutoScrollCalculator.nextScrollOffset(
                currentOffsetY: 1400,
                contentHeight: 2000,
                visibleHeight: 600,
                direction: .down(intensity: 1.0)
            ) == nil
        )
        #expect(
            DashboardDragAutoScrollCalculator.nextScrollOffset(
                currentOffsetY: 0,
                contentHeight: 2000,
                visibleHeight: 600,
                direction: .up(intensity: 1.0)
            ) == nil
        )
        #expect(
            DashboardDragAutoScrollCalculator.nextScrollOffset(
                currentOffsetY: 0,
                contentHeight: 500,
                visibleHeight: 600,
                direction: .down(intensity: 1.0)
            ) == nil
        )
    }
}
