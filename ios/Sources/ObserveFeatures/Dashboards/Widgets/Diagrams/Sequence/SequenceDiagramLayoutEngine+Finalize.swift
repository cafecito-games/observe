// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension SequenceLayoutBuilder {
    internal struct VerticalAssembly {
        let lifelines: [SequenceLifelineSegment]
        let boxes: [SequenceBoxFrame]
        let canvasBottomY: CGFloat
    }

    mutating func prescanLifecycleRows() {
        var flatMessages: [DashboardMermaidSequenceMessage] = []
        collectMessages(model.statements, into: &flatMessages)

        for participant in model.participants where participant.created {
            let matchIndex =
                flatMessages.firstIndex { $0.to == participant.id }
                ?? flatMessages.firstIndex { $0.from == participant.id }
            if let matchIndex {
                creatingRowByParticipant[participant.id] = matchIndex
                participantByCreatingRow[matchIndex] = participant.id
                if let slotIndex = slotIndexByID[participant.id] {
                    slots[slotIndex].isCreatedInline = true
                }
            }
        }

        for participant in model.participants where participant.destroyed {
            if let lastIndex = flatMessages.lastIndex(where: {
                $0.to == participant.id || $0.from == participant.id
            }) {
                destroyingRowByParticipant[participant.id] = lastIndex
            }
        }
    }

    private func collectMessages(
        _ statements: [DashboardMermaidSequenceStatement],
        into output: inout [DashboardMermaidSequenceMessage]
    ) {
        for statement in statements {
            switch statement {
            case .message(let message):
                output.append(message)
            case .fragment(let fragment):
                for section in fragment.sections {
                    collectMessages(section.statements, into: &output)
                }
            case .rect(let rect):
                collectMessages(rect.statements, into: &output)
            case .note, .activation, .autonumber:
                break
            }
        }
    }

    mutating func initializeVerticalBaseline() {
        let hasTitle = !model.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        var currentY = metrics.outerMargin
        if hasTitle {
            currentY += metrics.titleHeight + metrics.titleBottomGap
        }
        if !model.boxes.isEmpty {
            currentY += metrics.boxHeaderHeight
        }
        topHeaderY = currentY

        for index in slots.indices where !slots[index].isCreatedInline {
            let headerRect = CGRect(
                x: slots[index].centerX - slots[index].width / 2,
                y: topHeaderY,
                width: slots[index].width,
                height: metrics.headerHeight
            )
            slots[index].headerFrame = headerRect
            slots[index].badgeAnchor = CGPoint(x: slots[index].centerX, y: headerRect.maxY + 14)
        }

        cursorY = topHeaderY + metrics.headerHeight + metrics.headerBadgeReservation + 14
    }

    mutating func finalizeLifecyclesAndActivations() -> CGFloat {
        let bodyBottomY = max(cursorY + 14, topHeaderY + metrics.headerHeight + 72)

        for participant in model.participants {
            if let openEntries = activationStacks[participant.id], !openEntries.isEmpty {
                for entry in openEntries {
                    emitActivationBar(
                        participantID: participant.id,
                        depth: entry.depth,
                        startY: entry.startY,
                        endY: bodyBottomY
                    )
                }
                activationStacks[participant.id] = []
            }
        }

        for index in slots.indices {
            let participant = slots[index].participant
            if participant.destroyed {
                let rowY = destroyingRowByParticipant[participant.id].flatMap { messageYByRow[$0] }
                let destroyY = rowY.map { min(bodyBottomY, $0 + 20) } ?? (bodyBottomY - 8)
                slots[index].destroyMarkerCenter = CGPoint(x: slots[index].centerX, y: destroyY)
                slots[index].footerFrame = nil
            } else {
                slots[index].footerFrame = CGRect(
                    x: slots[index].centerX - slots[index].width / 2,
                    y: bodyBottomY + 12,
                    width: slots[index].width,
                    height: metrics.footerHeight
                )
            }
        }
        return bodyBottomY
    }

    func buildLifelinesAndBoxes(bodyBottomY: CGFloat) -> VerticalAssembly {
        var lifelines: [SequenceLifelineSegment] = []
        lifelines.reserveCapacity(slots.count)
        var maxBottomY = bodyBottomY + 12

        for slot in slots {
            let startY = slot.headerFrame.maxY
            let endY: CGFloat
            if let destroyCenter = slot.destroyMarkerCenter {
                endY = destroyCenter.y
                maxBottomY = max(maxBottomY, destroyCenter.y + 18)
            } else if let footer = slot.footerFrame {
                endY = footer.minY
                maxBottomY = max(maxBottomY, footer.maxY)
            } else {
                endY = bodyBottomY
                maxBottomY = max(maxBottomY, bodyBottomY)
            }
            lifelines.append(
                SequenceLifelineSegment(
                    participantID: slot.participant.id,
                    x: slot.centerX,
                    startY: startY,
                    endY: max(startY, endY)
                )
            )
        }

        let boxes = buildBoxFrames(maxBottomY: &maxBottomY)
        return VerticalAssembly(lifelines: lifelines, boxes: boxes, canvasBottomY: maxBottomY)
    }

    private func buildBoxFrames(maxBottomY: inout CGFloat) -> [SequenceBoxFrame] {
        var boxFrames: [SequenceBoxFrame] = []
        let boxTopY = topHeaderY - metrics.boxHeaderHeight
        let boxBottomY = maxBottomY + metrics.boxPaddingBottom
        for (boxIndex, box) in model.boxes.enumerated() {
            let memberSlots = box.participantIDs.compactMap { id -> ParticipantSlot? in
                slotIndexByID[id].map { slots[$0] }
            }
            guard !memberSlots.isEmpty else { continue }
            let minX = (memberSlots.map { $0.centerX - $0.width / 2 }.min() ?? 0) - metrics.boxPaddingX
            let maxX = (memberSlots.map { $0.centerX + $0.width / 2 }.max() ?? 0) + metrics.boxPaddingX
            let frame = CGRect(
                x: minX,
                y: boxTopY,
                width: max(40, maxX - minX),
                height: max(40, boxBottomY - boxTopY)
            )
            let labelFrame = CGRect(
                x: frame.minX + 8,
                y: frame.minY + 3,
                width: max(20, frame.width - 16),
                height: metrics.boxHeaderHeight - 4
            )
            boxFrames.append(
                SequenceBoxFrame(
                    id: "box-\(boxIndex)",
                    label: box.label,
                    color: box.color,
                    participantIDs: box.participantIDs,
                    frame: frame,
                    labelFrame: labelFrame
                )
            )
        }
        if !boxFrames.isEmpty {
            maxBottomY = max(maxBottomY, boxBottomY)
        }
        return boxFrames
    }

    func normalizeAndAssemble(verticalResult: VerticalAssembly) -> SequenceDiagramLayout {
        let bounds = computeOverallHorizontalBounds(boxes: verticalResult.boxes)
        let shiftX: CGFloat = bounds.isEmpty ? 0 : max(0, metrics.outerMargin - bounds.minX)
        let canvasWidth = max(240, (bounds.isEmpty ? 200 : bounds.maxX + shiftX) + metrics.outerMargin)
        let canvasHeight = max(140, verticalResult.canvasBottomY + metrics.outerMargin)
        let shiftedParticipants = slots.map { makeParticipantColumn($0, dx: shiftX) }
        let shiftedMessages = messages.map { shift($0, dx: shiftX) }
        let trimmedTitle = model.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let titleText: String? = trimmedTitle.isEmpty ? nil : trimmedTitle
        let titleFrame: CGRect? =
            titleText != nil
            ? CGRect(
                x: metrics.outerMargin,
                y: metrics.outerMargin,
                width: max(80, canvasWidth - metrics.outerMargin * 2),
                height: metrics.titleHeight
            )
            : nil

        return SequenceDiagramLayout(
            canvasSize: CGSize(width: canvasWidth, height: canvasHeight),
            title: titleText,
            titleFrame: titleFrame,
            boxes: verticalResult.boxes.map { shift($0, dx: shiftX) },
            participants: shiftedParticipants,
            lifelines: shiftLifelines(verticalResult.lifelines, dx: shiftX),
            activations: shiftActivations(dx: shiftX),
            rects: shiftRects(dx: shiftX),
            fragments: fragments.map { shift($0, dx: shiftX) },
            messages: shiftedMessages,
            notes: shiftNotes(dx: shiftX),
            hitTargets: buildHitTargets(participants: shiftedParticipants, messages: shiftedMessages),
            accTitle: model.accTitle,
            accDescr: model.accDescr
        )
    }

    private func shiftLifelines(_ lifelines: [SequenceLifelineSegment], dx: CGFloat) -> [SequenceLifelineSegment] {
        lifelines.map {
            SequenceLifelineSegment(participantID: $0.participantID, x: $0.x + dx, startY: $0.startY, endY: $0.endY)
        }
    }

    private func shiftActivations(dx: CGFloat) -> [SequenceActivationBar] {
        activations.map {
            SequenceActivationBar(
                id: $0.id,
                participantID: $0.participantID,
                nestingDepth: $0.nestingDepth,
                frame: $0.frame.offsetBy(dx: dx, dy: 0)
            )
        }
    }

    private func shiftRects(dx: CGFloat) -> [SequenceRectFrame] {
        rects.map {
            SequenceRectFrame(
                id: $0.id,
                color: $0.color,
                nestingDepth: $0.nestingDepth,
                frame: $0.frame.offsetBy(dx: dx, dy: 0)
            )
        }
    }

    private func shiftNotes(dx: CGFloat) -> [SequenceNoteFrame] {
        notes.map {
            SequenceNoteFrame(
                id: $0.id,
                placement: $0.placement,
                participantIDs: $0.participantIDs,
                text: $0.text,
                frame: $0.frame.offsetBy(dx: dx, dy: 0)
            )
        }
    }

    private func computeOverallHorizontalBounds(boxes: [SequenceBoxFrame]) -> ExtentSpan {
        var bounds = ExtentSpan.empty
        for slot in slots {
            bounds.include(slot.headerFrame)
            if let footer = slot.footerFrame { bounds.include(footer) }
        }
        for box in boxes { bounds.include(box.frame) }
        for rect in rects { bounds.include(rect.frame) }
        for fragment in fragments { bounds.include(fragment.frame) }
        for note in notes { bounds.include(note.frame) }
        for message in messages {
            bounds.include(minX: min(message.fromX, message.toX), maxX: max(message.fromX, message.toX))
            bounds.include(message.labelFrame)
            bounds.include(message.hitFrame)
            if let loopRect = message.selfLoopRect { bounds.include(loopRect) }
        }
        return bounds
    }

    private func buildHitTargets(
        participants: [SequenceParticipantColumn],
        messages: [SequenceMessageRow]
    ) -> [SequenceHitTarget] {
        var targets: [SequenceHitTarget] = []
        for participant in participants {
            let badgeBand = CGRect(
                x: participant.headerFrame.minX,
                y: participant.headerFrame.minY,
                width: participant.headerFrame.width,
                height: participant.headerFrame.height + metrics.headerBadgeReservation
            )
            let label =
                participant.label != participant.id && !participant.label.isEmpty
                ? "\(participant.label) (\(participant.id))"
                : participant.id
            targets.append(
                SequenceHitTarget(
                    targetID: participant.id,
                    targetKind: .participant,
                    frame: badgeBand,
                    accessibleLabel: label
                )
            )
        }
        for message in messages {
            guard let observeID = message.observeID, !observeID.isEmpty else { continue }
            let label =
                message.displayText.isEmpty
                ? "\(message.fromID) → \(message.toID)"
                : "\(message.fromID) → \(message.toID): \(message.displayText)"
            targets.append(
                SequenceHitTarget(
                    targetID: observeID,
                    targetKind: .message,
                    frame: message.hitFrame,
                    accessibleLabel: label
                )
            )
        }
        return targets
    }

    private func makeParticipantColumn(_ slot: ParticipantSlot, dx: CGFloat) -> SequenceParticipantColumn {
        SequenceParticipantColumn(
            id: slot.participant.id,
            label: slot.participant.label,
            kind: slot.participant.kind,
            centerX: slot.centerX + dx,
            headerFrame: slot.headerFrame.offsetBy(dx: dx, dy: 0),
            footerFrame: slot.footerFrame?.offsetBy(dx: dx, dy: 0),
            badgeAnchor: CGPoint(x: slot.badgeAnchor.x + dx, y: slot.badgeAnchor.y),
            isCreatedInline: slot.isCreatedInline,
            destroyMarkerCenter: slot.destroyMarkerCenter.map { CGPoint(x: $0.x + dx, y: $0.y) }
        )
    }

    private func shift(_ box: SequenceBoxFrame, dx: CGFloat) -> SequenceBoxFrame {
        SequenceBoxFrame(
            id: box.id,
            label: box.label,
            color: box.color,
            participantIDs: box.participantIDs,
            frame: box.frame.offsetBy(dx: dx, dy: 0),
            labelFrame: box.labelFrame.offsetBy(dx: dx, dy: 0)
        )
    }

    private func shift(_ fragment: SequenceFragmentFrame, dx: CGFloat) -> SequenceFragmentFrame {
        SequenceFragmentFrame(
            id: fragment.id,
            kind: fragment.kind,
            label: fragment.label,
            nestingDepth: fragment.nestingDepth,
            frame: fragment.frame.offsetBy(dx: dx, dy: 0),
            operatorBadgeFrame: fragment.operatorBadgeFrame.offsetBy(dx: dx, dy: 0),
            headerLabelFrame: fragment.headerLabelFrame.offsetBy(dx: dx, dy: 0),
            dividers: fragment.dividers.map {
                SequenceFragmentDivider(
                    id: $0.id,
                    label: $0.label,
                    y: $0.y,
                    startX: $0.startX + dx,
                    endX: $0.endX + dx,
                    labelFrame: $0.labelFrame.offsetBy(dx: dx, dy: 0)
                )
            }
        )
    }

    private func shift(_ message: SequenceMessageRow, dx: CGFloat) -> SequenceMessageRow {
        SequenceMessageRow(
            rowIndex: message.rowIndex,
            observeID: message.observeID,
            fromID: message.fromID,
            toID: message.toID,
            fromX: message.fromX + dx,
            toX: message.toX + dx,
            y: message.y,
            isSelfMessage: message.isSelfMessage,
            selfLoopRect: message.selfLoopRect?.offsetBy(dx: dx, dy: 0),
            arrowStyle: message.arrowStyle,
            autonumberPrefix: message.autonumberPrefix,
            displayText: message.displayText,
            labelFrame: message.labelFrame.offsetBy(dx: dx, dy: 0),
            badgeAnchor: CGPoint(x: message.badgeAnchor.x + dx, y: message.badgeAnchor.y),
            hitFrame: message.hitFrame.offsetBy(dx: dx, dy: 0)
        )
    }
}
