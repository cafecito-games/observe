// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI

/// Pure integer 12-column row layout engine independent of SwiftUI geometry.
///
/// Owns all column arithmetic for divider resizing, palette/move/duplicate insertion allocation,
/// removal redistribution, cross-row moves, and pointer-to-column snapping.
public enum DashboardRowLayoutEngine: Sendable {
    /// Fixed number of columns in every dashboard row (`12`).
    public static let totalColumns: Int = DashboardDocument.rowColumns
    /// Minimum column width for any widget (`1`).
    public static let minimumWidgetSpan: Int = 1
    /// Default column width requested when inserting a new widget from the palette (`3`).
    public static let defaultPaletteInsertWidth: Int = 3
    /// Default height for newly created rows (`.medium`).
    public static let defaultNewRowHeight: DashboardRowHeight = .medium

    // MARK: - Effective Width Resolution & Health

    /// Resolves effective starting widths from optional declared wire spans using Go's
    /// `ResolveRowSpans` semantics, failing closed if the result does not sum to exactly 12.
    public static func evaluateHealth(declaredSpans: [Int?]) -> DashboardRowGeometryHealth {
        guard !declaredSpans.isEmpty else {
            return .invalid(reason: "Row contains no widgets.")
        }
        switch tallyDeclaredSpans(declaredSpans) {
        case .failure(let reason):
            return .invalid(reason: reason)
        case .success(let tally):
            let resolved = distributeUndeclaredSpans(
                declaredSpans,
                declaredSum: tally.declaredSum,
                undeclaredCount: tally.undeclaredCount
            )
            let total = resolved.reduce(0, +)
            guard total == totalColumns else {
                return .invalid(reason: "Row resolves to \(total) columns instead of \(totalColumns).")
            }
            guard resolved.allSatisfy({ (minimumWidgetSpan...totalColumns).contains($0) }) else {
                return .invalid(reason: "Every widget width must be between 1 and \(totalColumns).")
            }
            return .valid(effectiveWidths: resolved)
        }
    }

    /// Evaluates whether a mutable ``DashboardRowDraft`` resolves safely to 12 integer columns.
    public static func evaluateHealth(for row: DashboardRowDraft) -> DashboardRowGeometryHealth {
        evaluateHealth(declaredSpans: row.widgets.map(\.span))
    }

    /// Validates that `widths` is a valid integer composition of 12 with every element in `1...12`.
    public static func validateComposition(_ widths: [Int]) throws {
        guard !widths.isEmpty else {
            throw DashboardRowLayoutError.invalidRowComposition(reason: "Row contains no widgets.")
        }
        for (index, width) in widths.enumerated()
        where !(minimumWidgetSpan...totalColumns).contains(width) {
            throw DashboardRowLayoutError.invalidRowComposition(
                reason: "Widget \(index) width \(width) must be between 1 and \(totalColumns)."
            )
        }
        let sum = widths.reduce(0, +)
        guard sum == totalColumns else {
            throw DashboardRowLayoutError.invalidRowComposition(
                reason: "Row widths sum to \(sum), expected \(totalColumns)."
            )
        }
    }

    /// Computes total available donor columns across all mutable widgets while keeping every
    /// existing widget at width `>= 1`.
    public static func donorCapacity(
        for widths: [Int],
        immutableIndices: Set<Int> = []
    ) -> Int {
        var total = 0
        for (index, width) in widths.enumerated() where !immutableIndices.contains(index) {
            total += max(0, width - minimumWidgetSpan)
        }
        return total
    }

    // MARK: - Divider Transfer & Point Snapping

    /// Converts a horizontal drag translation in points into a proposed whole-column delta,
    /// flipping sign in right-to-left layouts so dragging toward the trailing side widens the
    /// leading widget.
    public static func proposedColumnDelta(
        translationX: CGFloat,
        columnWidth: CGFloat,
        columnSpacing: CGFloat,
        layoutDirection: LayoutDirection = .leftToRight
    ) -> Int {
        guard translationX.isFinite, columnWidth.isFinite, columnSpacing.isFinite else {
            return 0
        }
        let columnPitch = columnWidth + max(0, columnSpacing)
        guard columnPitch > 0 else { return 0 }
        let signedTranslation = layoutDirection == .rightToLeft ? -translationX : translationX
        return Int((signedTranslation / columnPitch).rounded())
    }

    /// Computes the valid closed range of whole-column deltas for `dividerIndex`.
    public static func dividerDeltaBounds(
        for widths: [Int],
        dividerIndex: Int
    ) throws -> ClosedRange<Int> {
        try validateComposition(widths)
        guard dividerIndex >= 0, dividerIndex + 1 < widths.count else {
            throw DashboardRowLayoutError.invalidDividerIndex(
                dividerIndex: dividerIndex,
                widgetCount: widths.count
            )
        }
        let minDelta = -(widths[dividerIndex] - minimumWidgetSpan)
        let maxDelta = widths[dividerIndex + 1] - minimumWidgetSpan
        return minDelta...maxDelta
    }

    /// Transfers whole columns between adjacent widgets `dividerIndex` and `dividerIndex + 1`,
    /// clamping so both neighbors retain at least 1 column and all other widgets stay unchanged.
    public static func transferDivider(
        widths: [Int],
        dividerIndex: Int,
        proposedDelta: Int,
        immutableIndices: Set<Int> = []
    ) throws -> DashboardDividerTransferResult {
        let bounds = try dividerDeltaBounds(for: widths, dividerIndex: dividerIndex)
        let leftIndex = dividerIndex
        let rightIndex = dividerIndex + 1
        if immutableIndices.contains(leftIndex) {
            throw DashboardRowLayoutError.immutableDividerNeighbor(widgetIndex: leftIndex)
        }
        if immutableIndices.contains(rightIndex) {
            throw DashboardRowLayoutError.immutableDividerNeighbor(widgetIndex: rightIndex)
        }
        let clampedDelta = min(max(proposedDelta, bounds.lowerBound), bounds.upperBound)
        var updated = widths
        updated[leftIndex] += clampedDelta
        updated[rightIndex] -= clampedDelta
        return DashboardDividerTransferResult(
            widths: updated,
            appliedDelta: clampedDelta,
            leftWidth: updated[leftIndex],
            rightWidth: updated[rightIndex]
        )
    }

    /// Builds a concise VoiceOver column announcement, e.g. `"Errors 7 columns, Requests 5 columns"`.
    public static func dividerAnnouncement(
        leftTitle: String,
        leftColumns: Int,
        rightTitle: String,
        rightColumns: Int
    ) -> String {
        let leftUnit = leftColumns == 1 ? "column" : "columns"
        let rightUnit = rightColumns == 1 ? "column" : "columns"
        return "\(leftTitle) \(leftColumns) \(leftUnit), \(rightTitle) \(rightColumns) \(rightUnit)"
    }
}

extension DashboardRowLayoutEngine {
    // MARK: - Insertion, Removal & Cross-Row Allocation

    /// Allocates columns for a widget inserted at `insertionIndex` in a 12-column row.
    ///
    /// Caps `requestedColumns` to available donor capacity while keeping every existing widget at
    /// least 1 column wide. Takes columns widest-first, breaking ties outward from `insertionIndex`
    /// and then left-to-right.
    public static func allocateInsertion(
        into widths: [Int],
        at insertionIndex: Int,
        requestedColumns: Int,
        minimumRequiredColumns: Int = minimumWidgetSpan,
        immutableIndices: Set<Int> = []
    ) throws -> DashboardRowInsertionAllocation {
        try validateComposition(widths)
        guard (0...widths.count).contains(insertionIndex) else {
            throw DashboardRowLayoutError.invalidInsertionIndex(
                insertionIndex: insertionIndex,
                widgetCount: widths.count
            )
        }

        let available = donorCapacity(for: widths, immutableIndices: immutableIndices)
        let requiredFloor = max(minimumWidgetSpan, minimumRequiredColumns)
        guard available >= requiredFloor else {
            throw DashboardRowLayoutError.noDonorCapacity(
                requiredColumns: requiredFloor,
                availableColumns: available
            )
        }

        let clampedRequest = max(requiredFloor, min(requestedColumns, totalColumns))
        let allocated = min(clampedRequest, available)

        var updated = widths
        for _ in 0..<allocated {
            guard
                let donorIndex = selectNextDonorIndex(
                    in: updated,
                    insertionIndex: insertionIndex,
                    immutableIndices: immutableIndices
                )
            else {
                throw DashboardRowLayoutError.noDonorCapacity(
                    requiredColumns: allocated,
                    availableColumns: available
                )
            }
            updated[donorIndex] -= 1
        }

        updated.insert(allocated, at: insertionIndex)
        return DashboardRowInsertionAllocation(
            widths: updated,
            allocatedWidth: allocated,
            insertionIndex: insertionIndex
        )
    }

    /// Removes the widget at `removalIndex` and transfers its freed columns to the immediate left
    /// survivor, or otherwise the immediate right survivor.
    public static func allocateRemoval(
        from widths: [Int],
        at removalIndex: Int,
        immutableIndices: Set<Int> = []
    ) throws -> DashboardRowRemovalAllocation {
        try validateComposition(widths)
        guard (0..<widths.count).contains(removalIndex) else {
            throw DashboardRowLayoutError.invalidRemovalIndex(
                removalIndex: removalIndex,
                widgetCount: widths.count
            )
        }
        guard widths.count > 1 else {
            return .rowBecomesEmpty
        }

        let freedColumns = widths[removalIndex]
        var remaining = widths
        remaining.remove(at: removalIndex)

        var shiftedImmutable: Set<Int> = []
        for index in immutableIndices where index != removalIndex {
            shiftedImmutable.insert(index > removalIndex ? index - 1 : index)
        }

        guard
            let recipientIndex = selectRemovalRecipientIndex(
                removedIndex: removalIndex,
                remainingCount: remaining.count,
                immutableIndices: shiftedImmutable
            )
        else {
            return .redistributed(widths: remaining, recipientIndex: nil)
        }

        remaining[recipientIndex] += freedColumns
        return .redistributed(widths: remaining, recipientIndex: recipientIndex)
    }

    /// Atomically computes destination insertion allocation and source removal redistribution for
    /// a cross-row widget move before either row is mutated.
    public static func allocateCrossRowMove(
        sourceWidths: [Int],
        sourceIndex: Int,
        destinationWidths: [Int],
        destinationIndex: Int,
        sourceImmutableIndices: Set<Int> = [],
        destinationImmutableIndices: Set<Int> = [],
        movedWidgetFixedSpan: Int? = nil
    ) throws -> DashboardCrossRowMoveAllocation {
        try validateComposition(sourceWidths)
        guard (0..<sourceWidths.count).contains(sourceIndex) else {
            throw DashboardRowLayoutError.invalidRemovalIndex(
                removalIndex: sourceIndex,
                widgetCount: sourceWidths.count
            )
        }

        let requested = movedWidgetFixedSpan ?? sourceWidths[sourceIndex]
        let minimumRequired = movedWidgetFixedSpan ?? minimumWidgetSpan
        let destination = try allocateInsertion(
            into: destinationWidths,
            at: destinationIndex,
            requestedColumns: requested,
            minimumRequiredColumns: minimumRequired,
            immutableIndices: destinationImmutableIndices
        )
        let source = try allocateRemoval(
            from: sourceWidths,
            at: sourceIndex,
            immutableIndices: sourceImmutableIndices
        )
        return DashboardCrossRowMoveAllocation(source: source, destination: destination)
    }

    // MARK: - Private Span Resolution & Tie-Breaking Helpers

    private enum TallyResult {
        case success(declaredSum: Int, undeclaredCount: Int)
        case failure(String)
    }

    private static func tallyDeclaredSpans(_ declaredSpans: [Int?]) -> TallyResult {
        var declaredSum = 0
        var undeclaredCount = 0
        for (index, span) in declaredSpans.enumerated() {
            guard let span else {
                undeclaredCount += 1
                continue
            }
            guard (minimumWidgetSpan...totalColumns).contains(span) else {
                return .failure(
                    "Widget \(index) span \(span) must be between 1 and \(totalColumns)."
                )
            }
            declaredSum += span
        }
        guard declaredSum <= totalColumns else {
            return .failure(
                "Declared spans sum to \(declaredSum), exceeding \(totalColumns) columns."
            )
        }
        let remaining = totalColumns - declaredSum
        if undeclaredCount > 0, remaining < undeclaredCount {
            return .failure(
                "Remaining \(remaining) columns cannot give at least 1 column to each of "
                    + "\(undeclaredCount) widgets without a declared span."
            )
        }
        return .success(declaredSum: declaredSum, undeclaredCount: undeclaredCount)
    }

    private static func distributeUndeclaredSpans(
        _ declaredSpans: [Int?],
        declaredSum: Int,
        undeclaredCount: Int
    ) -> [Int] {
        let remaining = totalColumns - declaredSum
        let base = undeclaredCount > 0 ? remaining / undeclaredCount : 0
        var extra = undeclaredCount > 0 ? remaining % undeclaredCount : 0
        return declaredSpans.map { span in
            if let span { return span }
            let width = base + (extra > 0 ? 1 : 0)
            if extra > 0 { extra -= 1 }
            return width
        }
    }

    private static func selectNextDonorIndex(
        in widths: [Int],
        insertionIndex: Int,
        immutableIndices: Set<Int>
    ) -> Int? {
        var bestIndex: Int?
        var bestWidth = minimumWidgetSpan
        var bestDistance = Int.max
        for index in widths.indices where !immutableIndices.contains(index) {
            let width = widths[index]
            guard width > minimumWidgetSpan else { continue }
            let distance = index < insertionIndex ? (insertionIndex - 1 - index) : (index - insertionIndex)
            let isBetter =
                bestIndex == nil
                || width > bestWidth
                || (width == bestWidth && distance < bestDistance)
                || (width == bestWidth && distance == bestDistance && index < (bestIndex ?? Int.max))
            if isBetter {
                bestIndex = index
                bestWidth = width
                bestDistance = distance
            }
        }
        return bestIndex
    }

    private static func selectRemovalRecipientIndex(
        removedIndex: Int,
        remainingCount: Int,
        immutableIndices: Set<Int>
    ) -> Int? {
        let preferred = removedIndex > 0 ? removedIndex - 1 : 0
        if !immutableIndices.contains(preferred) { return preferred }
        for offset in 0..<remainingCount {
            let left = removedIndex - 1 - offset
            if left >= 0, !immutableIndices.contains(left) { return left }
            let right = removedIndex + offset
            if right < remainingCount, !immutableIndices.contains(right) { return right }
        }
        return nil
    }
}
