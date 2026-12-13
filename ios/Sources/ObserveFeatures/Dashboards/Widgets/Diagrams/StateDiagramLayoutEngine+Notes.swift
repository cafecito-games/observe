// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension StateDiagramLayoutEngine {
    private struct AttachedNotePlacementContext {
        let note: DashboardMermaidStateNote
        let index: Int
        let targetFrame: CGRect
        let anchorBounds: CGRect
    }

    internal static func placeNotes(
        model: DashboardMermaidStateModel,
        index: HierarchyIndex,
        states: [StateNodeLayout],
        transitions: [StateTransitionLayout]
    ) -> [StateNoteLayout] {
        guard !model.notes.isEmpty else {
            return []
        }

        let stateFramesByID = Dictionary(uniqueKeysWithValues: states.map { ($0.id, $0.frame) })
        var occupiedRects = buildInitialNoteObstacles(states: states, transitions: transitions)
        var placedNotes: [StateNoteLayout] = []
        var floatingEntries: [(index: Int, note: DashboardMermaidStateNote)] = []

        for (noteIndex, note) in model.notes.enumerated() {
            guard !note.floating, let targetFrame = stateFramesByID[note.target] else {
                floatingEntries.append((noteIndex, note))
                continue
            }
            let anchorBounds = enclosingAnchorBounds(
                for: note.target,
                targetFrame: targetFrame,
                index: index,
                stateFramesByID: stateFramesByID
            )
            let attached = placeAttachedNote(
                AttachedNotePlacementContext(
                    note: note,
                    index: noteIndex,
                    targetFrame: targetFrame,
                    anchorBounds: anchorBounds
                ),
                occupiedRects: &occupiedRects
            )
            placedNotes.append(attached)
        }

        placedNotes.append(contentsOf: placeFloatingNotes(floatingEntries, occupiedRects: occupiedRects))
        return placedNotes
    }

    private static func enclosingAnchorBounds(
        for targetID: String,
        targetFrame: CGRect,
        index: HierarchyIndex,
        stateFramesByID: [String: CGRect]
    ) -> CGRect {
        var bounds = targetFrame
        for ancestorID in index.ancestorStateIDs(of: targetID) {
            if let ancestorFrame = stateFramesByID[ancestorID] {
                bounds = bounds.union(ancestorFrame)
            }
        }
        return bounds
    }

    private static func buildInitialNoteObstacles(
        states: [StateNodeLayout],
        transitions: [StateTransitionLayout]
    ) -> [CGRect] {
        var occupiedRects = states.map { $0.frame.insetBy(dx: -8, dy: -8) }
        for transition in transitions {
            occupiedRects.append(
                estimatedTransitionLabelRect(
                    center: transition.labelCenter,
                    labelText: transition.labelText
                ).insetBy(dx: -6, dy: -6)
            )
        }
        return occupiedRects
    }

    private static func placeAttachedNote(
        _ context: AttachedNotePlacementContext,
        occupiedRects: inout [CGRect]
    ) -> StateNoteLayout {
        let size = measureNoteSize(text: context.note.text)
        let isLeft = context.note.side.lowercased() == "left"
        let placedFrame = findCollisionFreeAttachedNoteFrame(
            size: size,
            targetFrame: context.targetFrame,
            anchorBounds: context.anchorBounds,
            isLeft: isLeft,
            occupiedRects: occupiedRects
        )
        occupiedRects.append(placedFrame.insetBy(dx: -8, dy: -8))

        let connectorStart = CGPoint(
            x: isLeft ? placedFrame.maxX : placedFrame.minX,
            y: placedFrame.midY
        )
        let connectorEnd = CGPoint(
            x: isLeft ? context.targetFrame.minX : context.targetFrame.maxX,
            y: min(max(placedFrame.midY, context.targetFrame.minY + 10), context.targetFrame.maxY - 10)
        )
        return StateNoteLayout(
            id: "note-\(context.index)-\(context.note.target)",
            target: context.note.target,
            side: context.note.side,
            text: context.note.text,
            floating: false,
            frame: placedFrame,
            connectorStart: connectorStart,
            connectorEnd: connectorEnd
        )
    }

    private static func placeFloatingNotes(
        _ entries: [(index: Int, note: DashboardMermaidStateNote)],
        occupiedRects: [CGRect]
    ) -> [StateNoteLayout] {
        guard !entries.isEmpty else { return [] }
        let contentBounds =
            occupiedRects.reduce(into: CGRect?.none) { partial, rect in
                partial = partial?.union(rect) ?? rect
            } ?? CGRect(x: 0, y: 0, width: 200, height: 120)

        let laneX = contentBounds.maxX + noteGap
        var cursorY = contentBounds.minY
        var result: [StateNoteLayout] = []
        for entry in entries {
            let size = measureNoteSize(text: entry.note.text)
            let frame = CGRect(x: laneX, y: cursorY, width: size.width, height: size.height)
            result.append(
                StateNoteLayout(
                    id: "note-\(entry.index)-\(entry.note.target)",
                    target: entry.note.target,
                    side: entry.note.side,
                    text: entry.note.text,
                    floating: true,
                    frame: frame,
                    connectorStart: nil,
                    connectorEnd: nil
                )
            )
            cursorY += size.height + 16
        }
        return result
    }

    private static func findCollisionFreeAttachedNoteFrame(
        size: CGSize,
        targetFrame: CGRect,
        anchorBounds: CGRect,
        isLeft: Bool,
        occupiedRects: [CGRect]
    ) -> CGRect {
        let baseX = isLeft ? anchorBounds.minX - noteGap - size.width : anchorBounds.maxX + noteGap
        let baseY = targetFrame.midY - size.height / 2

        let outwardDirection: CGFloat = isLeft ? -1 : 1
        for horizontalRing in 0..<12 {
            let candidateX = baseX + outwardDirection * CGFloat(horizontalRing) * (size.width + 20)
            let verticalOffsets: [CGFloat] = [0, 36, -36, 72, -72, 108, -108]
            for deltaY in verticalOffsets {
                let candidate = CGRect(x: candidateX, y: baseY + deltaY, width: size.width, height: size.height)
                if !occupiedRects.contains(where: { $0.intersects(candidate) }) {
                    return candidate
                }
            }
        }
        return CGRect(x: baseX, y: baseY, width: size.width, height: size.height)
    }

    private static func measureNoteSize(text: String) -> CGSize {
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        let longest = lines.map(\.count).max() ?? text.count
        let width = min(noteMaxWidth, max(noteMinWidth, CGFloat(longest) * 7.2 + 24))
        let maxCharsPerLine = max(14, Int((width - 20) / 7.0))
        var totalRows = 0
        for line in lines {
            totalRows += max(1, Int(ceil(Double(max(1, line.count)) / Double(maxCharsPerLine))))
        }
        let height = max(36, CGFloat(totalRows) * 15 + 18)
        return CGSize(width: width, height: height)
    }
}
