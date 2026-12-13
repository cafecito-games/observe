// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

/// Internal dimension constants tuned per `DashboardLayoutWidthMode`.
internal struct SequenceLayoutMetrics: Sendable {
    let outerMargin: CGFloat
    let participantMinWidth: CGFloat
    let participantMaxWidth: CGFloat
    let headerHeight: CGFloat
    let footerHeight: CGFloat
    let headerBadgeReservation: CGFloat
    let columnSpacing: CGFloat
    let boxHeaderHeight: CGFloat
    let boxPaddingX: CGFloat
    let boxPaddingBottom: CGFloat
    let boxGapX: CGFloat
    let messageTopClearance: CGFloat
    let messageBottomClearance: CGFloat
    let selfLoopWidth: CGFloat
    let selfLoopHeight: CGFloat
    let activationWidth: CGFloat
    let activationNestOffset: CGFloat
    let fragmentHeaderHeight: CGFloat
    let fragmentDividerHeight: CGFloat
    let fragmentBottomPadding: CGFloat
    let fragmentPaddingX: CGFloat
    let rectPaddingX: CGFloat
    let rectPaddingY: CGFloat
    let noteWidth: CGFloat
    let noteMinHeight: CGFloat
    let noteMarginFromLifeline: CGFloat
    let noteVerticalGap: CGFloat
    let titleHeight: CGFloat
    let titleBottomGap: CGFloat
    let characterWidth: CGFloat
    let lineHeight: CGFloat
    let maxAdjacentMessageSpan: CGFloat

    static let compact = SequenceLayoutMetrics(
        outerMargin: 20, participantMinWidth: 92, participantMaxWidth: 144,
        headerHeight: 54, footerHeight: 42, headerBadgeReservation: 28,
        columnSpacing: 40, boxHeaderHeight: 24, boxPaddingX: 10, boxPaddingBottom: 10, boxGapX: 14,
        messageTopClearance: 26, messageBottomClearance: 34, selfLoopWidth: 44, selfLoopHeight: 26,
        activationWidth: 10, activationNestOffset: 6,
        fragmentHeaderHeight: 30, fragmentDividerHeight: 28, fragmentBottomPadding: 14, fragmentPaddingX: 14,
        rectPaddingX: 10, rectPaddingY: 10,
        noteWidth: 128, noteMinHeight: 38, noteMarginFromLifeline: 12, noteVerticalGap: 14,
        titleHeight: 26, titleBottomGap: 10, characterWidth: 6.8, lineHeight: 15, maxAdjacentMessageSpan: 200
    )

    static let regular = SequenceLayoutMetrics(
        outerMargin: 28, participantMinWidth: 112, participantMaxWidth: 176,
        headerHeight: 60, footerHeight: 46, headerBadgeReservation: 30,
        columnSpacing: 64, boxHeaderHeight: 26, boxPaddingX: 14, boxPaddingBottom: 12, boxGapX: 18,
        messageTopClearance: 28, messageBottomClearance: 36, selfLoopWidth: 56, selfLoopHeight: 28,
        activationWidth: 10, activationNestOffset: 6,
        fragmentHeaderHeight: 32, fragmentDividerHeight: 30, fragmentBottomPadding: 16, fragmentPaddingX: 18,
        rectPaddingX: 12, rectPaddingY: 12,
        noteWidth: 164, noteMinHeight: 40, noteMarginFromLifeline: 14, noteVerticalGap: 16,
        titleHeight: 28, titleBottomGap: 12, characterWidth: 7.4, lineHeight: 16, maxAdjacentMessageSpan: 248
    )

    static func forWidthMode(_ widthMode: DashboardLayoutWidthMode) -> SequenceLayoutMetrics {
        widthMode == .compact ? .compact : .regular
    }

    func estimatedTextWidth(_ text: String) -> CGFloat {
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        let longest = lines.map(\.count).max() ?? 0
        return CGFloat(longest) * characterWidth
    }

    func estimatedWrappedHeight(_ text: String, maxWidth: CGFloat) -> CGFloat {
        let usableWidth = max(40, maxWidth)
        let charsPerLine = max(8, Int(floor(usableWidth / characterWidth)))
        let rawLines = text.split(separator: "\n", omittingEmptySubsequences: false)
        var totalLines = 0
        for rawLine in rawLines {
            let count = max(1, rawLine.count)
            totalLines += Int(ceil(Double(count) / Double(charsPerLine)))
        }
        return CGFloat(max(1, totalLines)) * lineHeight
    }
}

/// Pure, deterministic layout engine for Mermaid `sequenceDiagram` models.
///
/// Consumes strictly `(model, widthMode)` and never live telemetry readings so layout coordinates,
/// participant columns, activation offsets, and call/return ordering remain byte-for-byte invariant
/// across metric refreshes and non-fresh states.
public enum SequenceDiagramLayoutEngine: Sendable {
    public static func layout(
        model: DashboardMermaidSequenceModel,
        widthMode: DashboardLayoutWidthMode
    ) -> SequenceDiagramLayout {
        let metrics = SequenceLayoutMetrics.forWidthMode(widthMode)
        guard !model.participants.isEmpty else {
            return emptyLayout(model: model, metrics: metrics)
        }
        var builder = SequenceLayoutBuilder(model: model, metrics: metrics)
        return builder.build()
    }

    private static func emptyLayout(
        model: DashboardMermaidSequenceModel,
        metrics: SequenceLayoutMetrics
    ) -> SequenceDiagramLayout {
        let trimmedTitle = model.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasTitle = !trimmedTitle.isEmpty
        let titleFrame: CGRect? =
            hasTitle
            ? CGRect(
                x: metrics.outerMargin,
                y: metrics.outerMargin,
                width: 240 - metrics.outerMargin * 2,
                height: metrics.titleHeight
            )
            : nil
        return SequenceDiagramLayout(
            canvasSize: CGSize(width: 240, height: hasTitle ? 120 : 96),
            title: hasTitle ? trimmedTitle : nil,
            titleFrame: titleFrame,
            boxes: [],
            participants: [],
            lifelines: [],
            activations: [],
            rects: [],
            fragments: [],
            messages: [],
            notes: [],
            hitTargets: [],
            accTitle: model.accTitle,
            accDescr: model.accDescr
        )
    }
}

/// Mutable state container used strictly inside a single `SequenceDiagramLayoutEngine.layout` pass.
internal struct SequenceLayoutBuilder {
    struct ParticipantSlot {
        let participant: DashboardMermaidSequenceParticipant
        let index: Int
        let width: CGFloat
        var centerX: CGFloat
        var headerFrame: CGRect
        var footerFrame: CGRect?
        var badgeAnchor: CGPoint
        var isCreatedInline: Bool
        var destroyMarkerCenter: CGPoint?
    }

    struct ActiveBarEntry {
        let depth: Int
        let startY: CGFloat
    }

    struct ExtentSpan {
        var minX: CGFloat
        var maxX: CGFloat
        var participantIndices: Set<Int>

        static let empty = ExtentSpan(
            minX: .greatestFiniteMagnitude,
            maxX: -.greatestFiniteMagnitude,
            participantIndices: []
        )

        var isEmpty: Bool { minX > maxX }

        mutating func include(minX: CGFloat, maxX: CGFloat) {
            self.minX = min(self.minX, minX)
            self.maxX = max(self.maxX, maxX)
        }

        mutating func include(_ rect: CGRect) {
            include(minX: rect.minX, maxX: rect.maxX)
        }

        mutating func merge(_ other: ExtentSpan) {
            guard !other.isEmpty else { return }
            include(minX: other.minX, maxX: other.maxX)
            participantIndices.formUnion(other.participantIndices)
        }
    }

    let model: DashboardMermaidSequenceModel
    let metrics: SequenceLayoutMetrics

    var slots: [ParticipantSlot] = []
    var slotIndexByID: [String: Int] = [:]
    var creatingRowByParticipant: [String: Int] = [:]
    var destroyingRowByParticipant: [String: Int] = [:]
    var participantByCreatingRow: [Int: String] = [:]
    var messageYByRow: [Int: CGFloat] = [:]

    var topHeaderY: CGFloat = 0
    var cursorY: CGFloat = 0
    var nextMessageRowIndex = 0
    var autonumberEnabled = false
    var autonumberCurrent = 1
    var autonumberStep = 1
    var autonumberInitialized = false

    var activationStacks: [String: [ActiveBarEntry]] = [:]
    var activations: [SequenceActivationBar] = []
    var rects: [SequenceRectFrame] = []
    var fragments: [SequenceFragmentFrame] = []
    var messages: [SequenceMessageRow] = []
    var notes: [SequenceNoteFrame] = []

    var nextActivationCounter = 0
    var nextRectCounter = 0
    var nextFragmentCounter = 0
    var nextNoteCounter = 0

    init(model: DashboardMermaidSequenceModel, metrics: SequenceLayoutMetrics) {
        self.model = model
        self.metrics = metrics
    }

    mutating func build() -> SequenceDiagramLayout {
        computeParticipantColumns()
        prescanLifecycleRows()
        initializeVerticalBaseline()
        _ = layoutStatements(model.statements, nestingDepth: 0)
        let bodyBottomY = finalizeLifecyclesAndActivations()
        let verticalResult = buildLifelinesAndBoxes(bodyBottomY: bodyBottomY)
        return normalizeAndAssemble(verticalResult: verticalResult)
    }

    private mutating func computeParticipantColumns() {
        let count = model.participants.count
        var widths: [CGFloat] = []
        widths.reserveCapacity(count)
        for (index, participant) in model.participants.enumerated() {
            slotIndexByID[participant.id] = index
            let textWidth = metrics.estimatedTextWidth(participant.label) + 28
            let clamped = min(metrics.participantMaxWidth, max(metrics.participantMinWidth, textWidth))
            widths.append(clamped)
        }

        var requiredGaps = Array(repeating: CGFloat(0), count: max(0, count - 1))
        for index in 0..<requiredGaps.count {
            var gap = (widths[index] + widths[index + 1]) / 2 + metrics.columnSpacing
            if model.participants[index].boxIndex != model.participants[index + 1].boxIndex {
                gap += metrics.boxPaddingX * 2 + metrics.boxGapX
            }
            requiredGaps[index] = gap
        }
        expandGapsForStatements(model.statements, widths: widths, requiredGaps: &requiredGaps)

        var currentX = metrics.outerMargin + widths[0] / 2
        slots = model.participants.enumerated().map { index, participant in
            if index > 0 {
                currentX += requiredGaps[index - 1]
            }
            return ParticipantSlot(
                participant: participant,
                index: index,
                width: widths[index],
                centerX: currentX,
                headerFrame: .zero,
                footerFrame: nil,
                badgeAnchor: .zero,
                isCreatedInline: false,
                destroyMarkerCenter: nil
            )
        }
    }

    private func expandGapsForStatements(
        _ statements: [DashboardMermaidSequenceStatement],
        widths: [CGFloat],
        requiredGaps: inout [CGFloat]
    ) {
        for statement in statements {
            switch statement {
            case .message(let message):
                expandGapsForMessage(message, widths: widths, requiredGaps: &requiredGaps)
            case .note(let note):
                expandGapsForNote(note, requiredGaps: &requiredGaps)
            case .fragment(let fragment):
                for section in fragment.sections {
                    expandGapsForStatements(section.statements, widths: widths, requiredGaps: &requiredGaps)
                }
            case .rect(let rect):
                expandGapsForStatements(rect.statements, widths: widths, requiredGaps: &requiredGaps)
            case .activation, .autonumber:
                break
            }
        }
    }

    private func expandGapsForMessage(
        _ message: DashboardMermaidSequenceMessage,
        widths: [CGFloat],
        requiredGaps: inout [CGFloat]
    ) {
        guard let fromIndex = slotIndexByID[message.from],
            let toIndex = slotIndexByID[message.to]
        else {
            return
        }
        let labelWidth = min(metrics.maxAdjacentMessageSpan, metrics.estimatedTextWidth(message.text) + 32)
        if fromIndex == toIndex {
            if fromIndex < requiredGaps.count {
                let needed = max(metrics.selfLoopWidth + 24, labelWidth + 18) + widths[fromIndex + 1] / 2
                requiredGaps[fromIndex] = max(requiredGaps[fromIndex], needed)
            }
            return
        }
        if abs(fromIndex - toIndex) == 1 {
            let gapIndex = min(fromIndex, toIndex)
            let createdTargetHalfWidth: CGFloat = model.participants[toIndex].created ? widths[toIndex] / 2 + 8 : 0
            requiredGaps[gapIndex] = max(requiredGaps[gapIndex], labelWidth + 20 + createdTargetHalfWidth)
        }
    }

    private func expandGapsForNote(
        _ note: DashboardMermaidSequenceNote,
        requiredGaps: inout [CGFloat]
    ) {
        guard let firstID = note.participants.first, let index = slotIndexByID[firstID] else { return }
        let noteSpan = metrics.noteWidth + metrics.noteMarginFromLifeline * 2
        if note.placement == "right" && index < requiredGaps.count {
            requiredGaps[index] = max(requiredGaps[index], noteSpan)
        } else if note.placement == "left" && index > 0 {
            requiredGaps[index - 1] = max(requiredGaps[index - 1], noteSpan)
        }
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
}
