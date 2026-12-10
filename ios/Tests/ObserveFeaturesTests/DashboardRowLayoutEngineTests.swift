// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("DashboardRowLayoutEngine — Exhaustive 12-Column Arithmetic")
struct DashboardRowLayoutEngineTests {
    /// Generates all 2,048 integer compositions of 12 (`2^11`).
    private static func allCompositionsOf12() -> [[Int]] {
        var result: [[Int]] = []
        result.reserveCapacity(2048)
        for mask in 0..<(1 << 11) {
            var parts: [Int] = []
            var current = 1
            for bit in 0..<11 {
                if (mask & (1 << bit)) != 0 {
                    parts.append(current)
                    current = 1
                } else {
                    current += 1
                }
            }
            parts.append(current)
            result.append(parts)
        }
        return result
    }

    @Test("Exhaustively verifies divider transfer across all 2,048 compositions of 12")
    func exhaustiveDividerTransferAcrossAllCompositions() throws {
        let compositions = Self.allCompositionsOf12()
        #expect(compositions.count == 2048)

        for widths in compositions {
            #expect(
                DashboardRowLayoutEngine.evaluateHealth(declaredSpans: widths.map { Optional($0) })
                    == .valid(effectiveWidths: widths))
            guard widths.count >= 2 else { continue }

            for dividerIndex in 0..<(widths.count - 1) {
                let bounds = try DashboardRowLayoutEngine.dividerDeltaBounds(
                    for: widths,
                    dividerIndex: dividerIndex
                )
                for proposed in -12...12 {
                    let transfer = try DashboardRowLayoutEngine.transferDivider(
                        widths: widths,
                        dividerIndex: dividerIndex,
                        proposedDelta: proposed
                    )
                    #expect(transfer.widths.reduce(0, +) == 12)
                    #expect(transfer.widths.count == widths.count)
                    #expect(transfer.widths.allSatisfy { (1...12).contains($0) })
                    #expect(bounds.contains(transfer.appliedDelta))
                    #expect(transfer.leftWidth == widths[dividerIndex] + transfer.appliedDelta)
                    #expect(transfer.rightWidth == widths[dividerIndex + 1] - transfer.appliedDelta)
                    for idx in widths.indices where idx != dividerIndex && idx != dividerIndex + 1 {
                        #expect(transfer.widths[idx] == widths[idx])
                    }
                    if proposed == 0 {
                        #expect(!transfer.didChange)
                        #expect(transfer.widths == widths)
                    }
                }
            }
        }
    }

    @Test("Exhaustively verifies insertion allocation across all 2,048 compositions of 12")
    func exhaustiveInsertionAllocationAcrossAllCompositions() throws {
        let compositions = Self.allCompositionsOf12()
        let requests = [1, 3, 6, 12]

        for widths in compositions {
            let capacity = DashboardRowLayoutEngine.donorCapacity(for: widths)
            #expect(capacity == 12 - widths.count)

            for insertionIndex in 0...widths.count {
                if capacity == 0 {
                    #expect(widths.count == 12)
                    #expect(throws: DashboardRowLayoutError.self) {
                        _ = try DashboardRowLayoutEngine.allocateInsertion(
                            into: widths,
                            at: insertionIndex,
                            requestedColumns: 3
                        )
                    }
                    continue
                }

                for requested in requests {
                    let result = try DashboardRowLayoutEngine.allocateInsertion(
                        into: widths,
                        at: insertionIndex,
                        requestedColumns: requested
                    )
                    #expect(result.widths.count == widths.count + 1)
                    #expect(result.widths.reduce(0, +) == 12)
                    #expect(result.widths.allSatisfy { (1...12).contains($0) })
                    #expect(result.allocatedWidth == min(requested, capacity))
                    #expect(result.widths[insertionIndex] == result.allocatedWidth)

                    var existingAfter = result.widths
                    existingAfter.remove(at: insertionIndex)
                    for (before, after) in zip(widths, existingAfter) {
                        #expect(after <= before)
                        #expect(after >= 1)
                    }
                }
            }
        }
    }

    @Test("Exhaustively verifies removal redistribution across all 2,048 compositions of 12")
    func exhaustiveRemovalAllocationAcrossAllCompositions() throws {
        let compositions = Self.allCompositionsOf12()

        for widths in compositions {
            for removalIndex in widths.indices {
                let result = try DashboardRowLayoutEngine.allocateRemoval(
                    from: widths,
                    at: removalIndex
                )
                if widths.count == 1 {
                    #expect(result == .rowBecomesEmpty)
                    continue
                }
                guard case .redistributed(let updated, let recipient) = result else {
                    Issue.record("Expected redistributed result for multi-widget row \(widths)")
                    continue
                }
                #expect(updated.count == widths.count - 1)
                #expect(updated.reduce(0, +) == 12)
                #expect(updated.allSatisfy { (1...12).contains($0) })
                let expectedRecipient = removalIndex > 0 ? removalIndex - 1 : 0
                #expect(recipient == expectedRecipient)
                let originalRecipientIndex = removalIndex > 0 ? removalIndex - 1 : 1
                #expect(updated[expectedRecipient] == widths[originalRecipientIndex] + widths[removalIndex])
            }
        }
    }

    @Test("Insertion tie-breaking takes columns widest-first, outward from insertion point, left-to-right")
    func insertionAllocationDeterministicTieBreaking() throws {
        // [6, 6], insert palette (3) at k=1 -> equal distance 0, left-to-right: 0, 1, 0 -> [4, 3, 5]
        let splitEqual = try DashboardRowLayoutEngine.allocateInsertion(
            into: [6, 6],
            at: 1,
            requestedColumns: 3
        )
        #expect(splitEqual.widths == [4, 3, 5])

        // [4, 4, 4], insert at k=2 req 2 -> dist(1)=0, dist(2)=0, dist(0)=1 -> takes from 1 then 2
        let outwardMiddle = try DashboardRowLayoutEngine.allocateInsertion(
            into: [4, 4, 4],
            at: 2,
            requestedColumns: 2
        )
        #expect(outwardMiddle.widths == [4, 3, 2, 3])

        // [4, 4, 4], insert at k=0 req 2 -> dist 0, 1, 2 -> takes from 0 then 1
        let outwardLeading = try DashboardRowLayoutEngine.allocateInsertion(
            into: [4, 4, 4],
            at: 0,
            requestedColumns: 2
        )
        #expect(outwardLeading.widths == [2, 3, 3, 4])

        // [4, 4, 4], insert at k=3 req 2 -> dist(2)=0, dist(1)=1, dist(0)=2 -> takes from 2 then 1
        let outwardTrailing = try DashboardRowLayoutEngine.allocateInsertion(
            into: [4, 4, 4],
            at: 3,
            requestedColumns: 2
        )
        #expect(outwardTrailing.widths == [4, 3, 3, 2])
    }

    @Test("Cross-row move computes destination insertion and source redistribution atomically")
    func crossRowMoveAllocationAndFullDestinationRejection() throws {
        let moved = try DashboardRowLayoutEngine.allocateCrossRowMove(
            sourceWidths: [4, 4, 4],
            sourceIndex: 1,
            destinationWidths: [6, 6],
            destinationIndex: 1
        )
        #expect(moved.destination.widths == [4, 4, 4])
        #expect(moved.source == .redistributed(widths: [8, 4], recipientIndex: 0))

        let singleSource = try DashboardRowLayoutEngine.allocateCrossRowMove(
            sourceWidths: [12],
            sourceIndex: 0,
            destinationWidths: [6, 6],
            destinationIndex: 2
        )
        #expect(singleSource.source == .rowBecomesEmpty)
        #expect(singleSource.destination.allocatedWidth == 10)
        #expect(singleSource.destination.widths == [1, 1, 10])

        let fullRow = Array(repeating: 1, count: 12)
        #expect(throws: DashboardRowLayoutError.self) {
            _ = try DashboardRowLayoutEngine.allocateCrossRowMove(
                sourceWidths: [6, 6],
                sourceIndex: 0,
                destinationWidths: fullRow,
                destinationIndex: 0
            )
        }
    }

    @Test("Unsafe and legacy underfilled/overfilled rows fail closed")
    func invalidAndLegacyRowsFailClosed() {
        #expect(!DashboardRowLayoutEngine.evaluateHealth(declaredSpans: []).isValid)
        #expect(!DashboardRowLayoutEngine.evaluateHealth(declaredSpans: [4, 4]).isValid)
        #expect(!DashboardRowLayoutEngine.evaluateHealth(declaredSpans: [8, 6]).isValid)
        #expect(!DashboardRowLayoutEngine.evaluateHealth(declaredSpans: [0, 12]).isValid)
        #expect(!DashboardRowLayoutEngine.evaluateHealth(declaredSpans: [13]).isValid)
        #expect(!DashboardRowLayoutEngine.evaluateHealth(declaredSpans: [10, nil, nil, nil]).isValid)

        // Omitted spans matching Go ResolveRowSpans remain valid.
        #expect(
            DashboardRowLayoutEngine.evaluateHealth(declaredSpans: [nil, nil, nil])
                == .valid(effectiveWidths: [4, 4, 4])
        )
        #expect(
            DashboardRowLayoutEngine.evaluateHealth(declaredSpans: [nil, nil, nil, nil, nil])
                == .valid(effectiveWidths: [3, 3, 2, 2, 2])
        )
    }

    @Test("Pointer-to-column snapping respects LTR/RTL direction and VoiceOver announcements")
    func pointerSnappingAndAnnouncements() {
        // Column pitch = 80 + 12 = 92
        #expect(
            DashboardRowLayoutEngine.proposedColumnDelta(
                translationX: 95,
                columnWidth: 80,
                columnSpacing: 12,
                layoutDirection: .leftToRight
            ) == 1
        )
        #expect(
            DashboardRowLayoutEngine.proposedColumnDelta(
                translationX: -95,
                columnWidth: 80,
                columnSpacing: 12,
                layoutDirection: .rightToLeft
            ) == 1
        )
        #expect(
            DashboardRowLayoutEngine.proposedColumnDelta(
                translationX: .nan,
                columnWidth: 80,
                columnSpacing: 12
            ) == 0
        )

        #expect(
            DashboardRowLayoutEngine.dividerAnnouncement(
                leftTitle: "Errors",
                leftColumns: 7,
                rightTitle: "Requests",
                rightColumns: 5
            ) == "Errors 7 columns, Requests 5 columns"
        )
        #expect(
            DashboardRowLayoutEngine.dividerAnnouncement(
                leftTitle: "Errors",
                leftColumns: 1,
                rightTitle: "Requests",
                rightColumns: 11
            ) == "Errors 1 column, Requests 11 columns"
        )
    }
}
