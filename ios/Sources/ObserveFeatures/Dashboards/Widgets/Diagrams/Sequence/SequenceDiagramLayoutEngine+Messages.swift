// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension SequenceLayoutBuilder {
    private struct MessageRowSpec {
        let rowIndex: Int
        let message: DashboardMermaidSequenceMessage
        let fromX: CGFloat
        let toX: CGFloat
        let arrowY: CGFloat
        let isSelfMessage: Bool
        let autonumberPrefix: String?
        let fullLabel: String
        let horizontalSpan: CGFloat
        let labelHeight: CGFloat
    }

    mutating func layoutMessage(_ message: DashboardMermaidSequenceMessage) -> ExtentSpan {
        guard let fromIndex = slotIndexByID[message.from], let toIndex = slotIndexByID[message.to] else {
            return .empty
        }
        let rowIndex = nextMessageRowIndex
        nextMessageRowIndex += 1
        let autonumberPrefix = nextAutonumberPrefix()
        let fullLabel = autonumberPrefix.map { "\($0). \(message.text)" } ?? message.text
        let isSelfMessage = fromIndex == toIndex
        let isCreatingTarget = participantByCreatingRow[rowIndex] == message.to && !isSelfMessage

        let horizontalSpan = computeMessageLabelSpan(
            fromIndex: fromIndex,
            toIndex: toIndex,
            isSelfMessage: isSelfMessage,
            isCreatingTarget: isCreatingTarget
        )
        let labelHeight = fullLabel.isEmpty ? 0 : metrics.estimatedWrappedHeight(fullLabel, maxWidth: horizontalSpan)
        let arrowY = placeArrowYAndInlineHeader(
            toIndex: toIndex,
            isCreatingTarget: isCreatingTarget,
            labelHeight: labelHeight
        )
        messageYByRow[rowIndex] = arrowY

        let (fromX, toX) = resolveMessageEndpoints(
            fromIndex: fromIndex,
            toIndex: toIndex,
            isSelfMessage: isSelfMessage,
            isCreatingTarget: isCreatingTarget
        )
        let actualSpan =
            isCreatingTarget
            ? max(40, abs(toX - fromX) - 12)
            : horizontalSpan
        let row = buildMessageRow(
            MessageRowSpec(
                rowIndex: rowIndex,
                message: message,
                fromX: fromX,
                toX: toX,
                arrowY: arrowY,
                isSelfMessage: isSelfMessage,
                autonumberPrefix: autonumberPrefix,
                fullLabel: fullLabel,
                horizontalSpan: actualSpan,
                labelHeight: labelHeight
            )
        )
        messages.append(row)
        applyInlineActivations(message: message, arrowY: arrowY, isSelfMessage: isSelfMessage)
        advanceCursorAfterMessage(arrowY: arrowY, isSelfMessage: isSelfMessage, isCreatingTarget: isCreatingTarget)
        return messageExtentSpan(row: row, fromIndex: fromIndex, toIndex: toIndex, isCreatingTarget: isCreatingTarget)
    }

    private func computeMessageLabelSpan(
        fromIndex: Int,
        toIndex: Int,
        isSelfMessage: Bool,
        isCreatingTarget: Bool
    ) -> CGFloat {
        if isSelfMessage {
            return metrics.maxAdjacentMessageSpan
        }
        let centerDistance = abs(slots[toIndex].centerX - slots[fromIndex].centerX)
        if isCreatingTarget {
            let shortenedDistance = centerDistance - slots[toIndex].width / 2
            return max(40, shortenedDistance - 16)
        }
        return max(110, centerDistance - 18)
    }

    private mutating func nextAutonumberPrefix() -> String? {
        guard autonumberEnabled else { return nil }
        let prefix = "\(autonumberCurrent)"
        let (nextValue, didOverflow) = autonumberCurrent.addingReportingOverflow(autonumberStep)
        if didOverflow {
            autonumberEnabled = false
        } else {
            autonumberCurrent = nextValue
        }
        return prefix
    }

    private mutating func placeArrowYAndInlineHeader(
        toIndex: Int,
        isCreatingTarget: Bool,
        labelHeight: CGFloat
    ) -> CGFloat {
        var topOffset = max(metrics.messageTopClearance, labelHeight + 10)
        if isCreatingTarget {
            topOffset = max(topOffset, metrics.headerHeight / 2 + 8)
        }
        let arrowY = cursorY + topOffset
        if isCreatingTarget {
            let headerRect = CGRect(
                x: slots[toIndex].centerX - slots[toIndex].width / 2,
                y: arrowY - metrics.headerHeight / 2,
                width: slots[toIndex].width,
                height: metrics.headerHeight
            )
            slots[toIndex].headerFrame = headerRect
            slots[toIndex].badgeAnchor = CGPoint(x: slots[toIndex].centerX, y: headerRect.maxY + 14)
        }
        return arrowY
    }

    private mutating func applyInlineActivations(
        message: DashboardMermaidSequenceMessage,
        arrowY: CGFloat,
        isSelfMessage: Bool
    ) {
        let edgeY = isSelfMessage ? arrowY + metrics.selfLoopHeight : arrowY
        if message.activateTarget {
            pushActivation(participantID: message.to, startY: edgeY)
        }
        if message.deactivateSource {
            popActivation(participantID: message.from, endY: edgeY)
        }
    }

    private mutating func advanceCursorAfterMessage(
        arrowY: CGFloat,
        isSelfMessage: Bool,
        isCreatingTarget: Bool
    ) {
        var bottomClearance = metrics.messageBottomClearance
        if isSelfMessage { bottomClearance += metrics.selfLoopHeight }
        if isCreatingTarget {
            bottomClearance = max(bottomClearance, metrics.headerHeight / 2 + metrics.headerBadgeReservation + 12)
        }
        cursorY = arrowY + bottomClearance
    }

    private func messageExtentSpan(
        row: SequenceMessageRow,
        fromIndex: Int,
        toIndex: Int,
        isCreatingTarget: Bool
    ) -> ExtentSpan {
        var span = ExtentSpan.empty
        span.participantIndices.insert(fromIndex)
        span.participantIndices.insert(toIndex)
        span.include(minX: min(row.fromX, row.toX), maxX: max(row.fromX, row.toX))
        span.include(row.labelFrame)
        if let loopRect = row.selfLoopRect { span.include(loopRect) }
        if isCreatingTarget { span.include(slots[toIndex].headerFrame) }
        return span
    }

    private func resolveMessageEndpoints(
        fromIndex: Int,
        toIndex: Int,
        isSelfMessage: Bool,
        isCreatingTarget: Bool
    ) -> (CGFloat, CGFloat) {
        let fromCenterX = slots[fromIndex].centerX
        let toCenterX = slots[toIndex].centerX
        let fromActiveDepth = activationStacks[slots[fromIndex].participant.id]?.count ?? 0
        let toActiveDepth = activationStacks[slots[toIndex].participant.id]?.count ?? 0

        if isSelfMessage {
            let rightEdgeOffset: CGFloat =
                fromActiveDepth > 0
                ? CGFloat(min(fromActiveDepth - 1, 4)) * metrics.activationNestOffset + metrics.activationWidth / 2
                : 0
            let anchorX = fromCenterX + rightEdgeOffset
            return (anchorX, anchorX)
        }

        let movingRight = toCenterX > fromCenterX
        let fromOffset: CGFloat =
            fromActiveDepth > 0
            ? (movingRight ? metrics.activationWidth / 2 : -metrics.activationWidth / 2)
            : 0
        let fromX = fromCenterX + fromOffset

        let toX: CGFloat
        if isCreatingTarget {
            let targetHeader = slots[toIndex].headerFrame
            toX = movingRight ? targetHeader.minX : targetHeader.maxX
        } else if toActiveDepth > 0 {
            toX = toCenterX + (movingRight ? -metrics.activationWidth / 2 : metrics.activationWidth / 2)
        } else {
            toX = toCenterX
        }
        return (fromX, toX)
    }

    private func buildMessageRow(_ spec: MessageRowSpec) -> SequenceMessageRow {
        let arrowStyle = SequenceArrowStyle.from(
            arrowKind: spec.message.arrow,
            centralConnection: spec.message.centralConnection
        )
        let observeID: String? = spec.message.observeID.isEmpty ? nil : spec.message.observeID

        if spec.isSelfMessage {
            return buildSelfMessageRow(spec, arrowStyle: arrowStyle, observeID: observeID)
        }
        let midX = (spec.fromX + spec.toX) / 2
        let desiredWidth = metrics.estimatedTextWidth(spec.fullLabel) + 16
        let labelWidth = min(spec.horizontalSpan, max(min(64, spec.horizontalSpan), desiredWidth))
        let labelFrame = CGRect(
            x: midX - labelWidth / 2,
            y: spec.arrowY - max(16, spec.labelHeight) - 5,
            width: labelWidth,
            height: max(16, spec.labelHeight)
        )
        let badgeAnchor = CGPoint(x: midX, y: spec.arrowY + 15)
        let minX = min(min(spec.fromX, spec.toX), labelFrame.minX)
        let maxX = max(max(spec.fromX, spec.toX), labelFrame.maxX)
        let minY = min(labelFrame.minY, spec.arrowY - 12)
        let maxY = max(spec.arrowY + 28, badgeAnchor.y + 14)
        let hitFrame = CGRect(x: minX, y: minY, width: max(44, maxX - minX), height: max(36, maxY - minY))
        return SequenceMessageRow(
            rowIndex: spec.rowIndex,
            observeID: observeID,
            fromID: spec.message.from,
            toID: spec.message.to,
            fromX: spec.fromX,
            toX: spec.toX,
            y: spec.arrowY,
            isSelfMessage: false,
            selfLoopRect: nil,
            arrowStyle: arrowStyle,
            autonumberPrefix: spec.autonumberPrefix,
            displayText: spec.message.text,
            labelFrame: labelFrame,
            badgeAnchor: badgeAnchor,
            hitFrame: hitFrame
        )
    }

    private func buildSelfMessageRow(
        _ spec: MessageRowSpec,
        arrowStyle: SequenceArrowStyle,
        observeID: String?
    ) -> SequenceMessageRow {
        let loop = CGRect(
            x: spec.fromX,
            y: spec.arrowY,
            width: metrics.selfLoopWidth,
            height: metrics.selfLoopHeight
        )
        let labelWidth = max(72, min(spec.horizontalSpan, metrics.estimatedTextWidth(spec.fullLabel) + 14))
        let labelFrame = CGRect(
            x: spec.fromX + 6,
            y: spec.arrowY - max(16, spec.labelHeight) - 4,
            width: labelWidth,
            height: max(16, spec.labelHeight)
        )
        let badgeAnchor = CGPoint(x: loop.minX + max(loop.width / 2, 42), y: loop.maxY + 14)
        let minX = min(loop.minX, labelFrame.minX) - 4
        let maxX = max(loop.maxX, labelFrame.maxX) + 4
        let hitFrame = CGRect(
            x: minX,
            y: labelFrame.minY - 2,
            width: maxX - minX,
            height: (badgeAnchor.y + 14) - (labelFrame.minY - 2)
        )
        return SequenceMessageRow(
            rowIndex: spec.rowIndex,
            observeID: observeID,
            fromID: spec.message.from,
            toID: spec.message.to,
            fromX: spec.fromX,
            toX: spec.toX,
            y: spec.arrowY,
            isSelfMessage: true,
            selfLoopRect: loop,
            arrowStyle: arrowStyle,
            autonumberPrefix: spec.autonumberPrefix,
            displayText: spec.message.text,
            labelFrame: labelFrame,
            badgeAnchor: badgeAnchor,
            hitFrame: hitFrame
        )
    }
}
