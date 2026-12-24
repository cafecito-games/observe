// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension SequenceLayoutBuilder {
    private struct DividerDraft {
        let id: String
        let label: String
        let y: CGFloat
    }

    mutating func layoutStatements(
        _ statements: [DashboardMermaidSequenceStatement],
        nestingDepth: Int
    ) -> ExtentSpan {
        var span = ExtentSpan.empty
        for statement in statements {
            span.merge(layoutStatement(statement, nestingDepth: nestingDepth))
        }
        return span
    }

    private mutating func layoutStatement(
        _ statement: DashboardMermaidSequenceStatement,
        nestingDepth: Int
    ) -> ExtentSpan {
        switch statement {
        case .autonumber(let autonumber):
            applyAutonumber(autonumber)
            return .empty
        case .activation(let activation):
            return applyActivation(activation)
        case .message(let message):
            return layoutMessage(message)
        case .note(let note):
            return layoutNote(note)
        case .fragment(let fragment):
            return layoutFragment(fragment, nestingDepth: nestingDepth)
        case .rect(let rect):
            return layoutRect(rect, nestingDepth: nestingDepth)
        }
    }

    private mutating func applyAutonumber(_ autonumber: DashboardMermaidSequenceAutonumber) {
        guard autonumber.visible else {
            autonumberEnabled = false
            return
        }
        autonumberEnabled = true
        if let start = autonumber.start {
            autonumberCurrent = start
            autonumberInitialized = true
        } else if !autonumberInitialized {
            autonumberCurrent = 1
            autonumberInitialized = true
        }
        if let step = autonumber.step {
            autonumberStep = step
        }
    }

    private mutating func applyActivation(_ activation: DashboardMermaidSequenceActivation) -> ExtentSpan {
        guard let slotIndex = slotIndexByID[activation.participant] else { return .empty }
        if activation.active {
            pushActivation(participantID: activation.participant, startY: cursorY)
        } else {
            popActivation(participantID: activation.participant, endY: cursorY)
        }
        var span = ExtentSpan.empty
        span.participantIndices.insert(slotIndex)
        let centerX = slots[slotIndex].centerX
        span.include(minX: centerX - metrics.activationWidth, maxX: centerX + metrics.activationWidth)
        return span
    }

    mutating func pushActivation(participantID: String, startY: CGFloat) {
        var stack = activationStacks[participantID] ?? []
        stack.append(ActiveBarEntry(depth: stack.count, startY: startY))
        activationStacks[participantID] = stack
    }

    mutating func popActivation(participantID: String, endY: CGFloat) {
        guard var stack = activationStacks[participantID], let popped = stack.popLast() else {
            return
        }
        activationStacks[participantID] = stack
        emitActivationBar(
            participantID: participantID,
            depth: popped.depth,
            startY: popped.startY,
            endY: max(endY, popped.startY + 14)
        )
    }

    mutating func emitActivationBar(
        participantID: String,
        depth: Int,
        startY: CGFloat,
        endY: CGFloat,
        clampedMaxY: CGFloat? = nil
    ) {
        guard let slotIndex = slotIndexByID[participantID] else { return }
        let slot = slots[slotIndex]
        let clampedDepth = min(depth, 4)
        let offsetX = CGFloat(clampedDepth) * metrics.activationNestOffset
        let barX = min(
            slot.centerX + slot.width / 2 - metrics.activationWidth,
            slot.centerX - metrics.activationWidth / 2 + offsetX
        )
        let rawEndY = max(startY + 12, endY)
        let finalEndY = clampedMaxY.map { min($0, rawEndY) } ?? rawEndY
        let finalStartY = min(startY, finalEndY)
        let barRect = CGRect(
            x: barX,
            y: finalStartY,
            width: metrics.activationWidth,
            height: max(0, finalEndY - finalStartY)
        )
        let barID = "activation-\(nextActivationCounter)"
        nextActivationCounter += 1
        activations.append(
            SequenceActivationBar(id: barID, participantID: participantID, nestingDepth: depth, frame: barRect)
        )
    }

    private mutating func layoutNote(_ note: DashboardMermaidSequenceNote) -> ExtentSpan {
        let indices = note.participants.compactMap { slotIndexByID[$0] }
        guard let firstIndex = indices.first else { return .empty }

        let (noteFrameX, noteWidth) = resolveNoteHorizontalSpan(placement: note.placement, indices: indices)
        let textHeight = metrics.estimatedWrappedHeight(note.text, maxWidth: noteWidth - 18)
        let noteHeight = max(metrics.noteMinHeight, textHeight + 16)
        let frame = CGRect(x: noteFrameX, y: cursorY, width: noteWidth, height: noteHeight)

        let noteID = "note-\(nextNoteCounter)"
        nextNoteCounter += 1
        notes.append(
            SequenceNoteFrame(
                id: noteID,
                placement: note.placement,
                participantIDs: note.participants,
                text: note.text,
                frame: frame
            )
        )
        cursorY = frame.maxY + metrics.noteVerticalGap

        var span = ExtentSpan.empty
        for index in indices { span.participantIndices.insert(index) }
        span.include(frame)
        return span
    }

    private func resolveNoteHorizontalSpan(placement: String, indices: [Int]) -> (CGFloat, CGFloat) {
        let firstIndex = indices[0]
        switch placement {
        case "left":
            let width = metrics.noteWidth
            return (slots[firstIndex].centerX - metrics.noteMarginFromLifeline - width, width)
        case "right":
            return (slots[firstIndex].centerX + metrics.noteMarginFromLifeline, metrics.noteWidth)
        default:
            if indices.count >= 2 {
                let lowIndex = min(indices[0], indices[1])
                let highIndex = max(indices[0], indices[1])
                let leftEdge = slots[lowIndex].centerX - slots[lowIndex].width / 2
                let rightEdge = slots[highIndex].centerX + slots[highIndex].width / 2
                return (leftEdge, max(metrics.noteWidth, rightEdge - leftEdge))
            }
            let width = max(metrics.noteWidth, slots[firstIndex].width)
            return (slots[firstIndex].centerX - width / 2, width)
        }
    }

    private mutating func layoutFragment(
        _ fragment: DashboardMermaidSequenceFragment,
        nestingDepth: Int
    ) -> ExtentSpan {
        let fragmentID = "fragment-\(nextFragmentCounter)"
        nextFragmentCounter += 1
        let topY = cursorY
        cursorY += metrics.fragmentHeaderHeight + 6

        var enclosedSpan = ExtentSpan.empty
        var dividerDrafts: [DividerDraft] = []
        for (sectionIndex, section) in fragment.sections.enumerated() {
            if sectionIndex > 0 {
                dividerDrafts.append(
                    DividerDraft(id: "\(fragmentID)-divider-\(sectionIndex)", label: section.label, y: cursorY)
                )
                cursorY += metrics.fragmentDividerHeight + 4
            }
            let sectionStartY = cursorY
            enclosedSpan.merge(layoutStatements(section.statements, nestingDepth: nestingDepth + 1))
            if cursorY == sectionStartY { cursorY += 22 }
        }

        let bottomY = cursorY + metrics.fragmentBottomPadding
        cursorY = bottomY + 12
        let frame = makeFragmentFrame(
            FragmentFrameInput(
                fragmentID: fragmentID,
                fragment: fragment,
                nestingDepth: nestingDepth,
                topY: topY,
                bottomY: bottomY,
                enclosedSpan: enclosedSpan,
                dividerDrafts: dividerDrafts
            )
        )
        fragments.append(frame)

        var resultSpan = enclosedSpan
        resultSpan.include(frame.frame)
        return resultSpan
    }

    private struct FragmentFrameInput {
        let fragmentID: String
        let fragment: DashboardMermaidSequenceFragment
        let nestingDepth: Int
        let topY: CGFloat
        let bottomY: CGFloat
        let enclosedSpan: ExtentSpan
        let dividerDrafts: [DividerDraft]
    }

    private func makeFragmentFrame(_ input: FragmentFrameInput) -> SequenceFragmentFrame {
        let (frameMinX, frameMaxX) = resolveContainerHorizontalBounds(
            enclosedSpan: input.enclosedSpan,
            paddingX: metrics.fragmentPaddingX
        )
        let rect = CGRect(
            x: frameMinX,
            y: input.topY,
            width: max(120, frameMaxX - frameMinX),
            height: max(metrics.fragmentHeaderHeight + 24, input.bottomY - input.topY)
        )
        let operatorWidth = max(46, metrics.estimatedTextWidth(input.fragment.kind) + 20)
        let operatorBadgeFrame = CGRect(
            x: rect.minX,
            y: rect.minY,
            width: min(operatorWidth, rect.width * 0.45),
            height: 22
        )
        let headerLabelFrame = CGRect(
            x: operatorBadgeFrame.maxX + 8,
            y: rect.minY + 3,
            width: max(24, rect.maxX - operatorBadgeFrame.maxX - 14),
            height: 18
        )
        let dividers = input.dividerDrafts.map { draft in
            SequenceFragmentDivider(
                id: draft.id,
                label: draft.label,
                y: draft.y,
                startX: rect.minX,
                endX: rect.maxX,
                labelFrame: CGRect(x: rect.minX + 10, y: draft.y + 4, width: max(24, rect.width - 20), height: 18)
            )
        }
        return SequenceFragmentFrame(
            id: input.fragmentID,
            kind: input.fragment.kind,
            label: input.fragment.label,
            nestingDepth: input.nestingDepth,
            frame: rect,
            operatorBadgeFrame: operatorBadgeFrame,
            headerLabelFrame: headerLabelFrame,
            dividers: dividers
        )
    }

    private mutating func layoutRect(
        _ rect: DashboardMermaidSequenceRect,
        nestingDepth: Int
    ) -> ExtentSpan {
        let rectID = "rect-\(nextRectCounter)"
        nextRectCounter += 1
        let topY = cursorY
        cursorY += metrics.rectPaddingY

        let startY = cursorY
        let enclosedSpan = layoutStatements(rect.statements, nestingDepth: nestingDepth + 1)
        if cursorY == startY { cursorY += 22 }

        let bottomY = cursorY + metrics.rectPaddingY
        cursorY = bottomY + 10

        let (frameMinX, frameMaxX) = resolveContainerHorizontalBounds(
            enclosedSpan: enclosedSpan,
            paddingX: metrics.rectPaddingX
        )
        let frame = CGRect(
            x: frameMinX,
            y: topY,
            width: max(100, frameMaxX - frameMinX),
            height: max(32, bottomY - topY)
        )
        rects.append(SequenceRectFrame(id: rectID, color: rect.color, nestingDepth: nestingDepth, frame: frame))

        var resultSpan = enclosedSpan
        resultSpan.include(frame)
        return resultSpan
    }

    private func resolveContainerHorizontalBounds(
        enclosedSpan: ExtentSpan,
        paddingX: CGFloat
    ) -> (CGFloat, CGFloat) {
        if !enclosedSpan.isEmpty {
            var minX = enclosedSpan.minX
            var maxX = enclosedSpan.maxX
            for index in enclosedSpan.participantIndices {
                minX = min(minX, slots[index].centerX - slots[index].width / 2)
                maxX = max(maxX, slots[index].centerX + slots[index].width / 2)
            }
            return (minX - paddingX, maxX + paddingX)
        }
        let minX = (slots.map { $0.centerX - $0.width / 2 }.min() ?? metrics.outerMargin) - paddingX
        let maxX = (slots.map { $0.centerX + $0.width / 2 }.max() ?? (metrics.outerMargin + 120)) + paddingX
        return (minX, maxX)
    }
}
