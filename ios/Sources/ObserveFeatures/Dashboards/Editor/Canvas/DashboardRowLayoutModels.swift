// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Describes whether a row's declared spans resolve cleanly to a 12-column integer composition
/// safe for interactive geometry editing.
public enum DashboardRowGeometryHealth: Sendable, Hashable {
    /// Row resolves cleanly to 12 integer columns where every widget has width `1...12`.
    case valid(effectiveWidths: [Int])
    /// Row cannot be interpreted safely as a 12-column composition (for example, underfilled
    /// explicit legacy spans, overflow, or invalid span values). Geometry editing is disabled.
    case invalid(reason: String)

    public var isValid: Bool {
        if case .valid = self {
            return true
        }
        return false
    }

    public var effectiveWidths: [Int]? {
        if case .valid(let widths) = self {
            return widths
        }
        return nil
    }

    public var invalidReason: String? {
        if case .invalid(let reason) = self {
            return reason
        }
        return nil
    }
}

/// Pure result of a divider resize transfer between two adjacent widgets.
public struct DashboardDividerTransferResult: Sendable, Hashable {
    public let widths: [Int]
    public let appliedDelta: Int
    public let leftWidth: Int
    public let rightWidth: Int

    public var didChange: Bool {
        appliedDelta != 0
    }

    public init(widths: [Int], appliedDelta: Int, leftWidth: Int, rightWidth: Int) {
        self.widths = widths
        self.appliedDelta = appliedDelta
        self.leftWidth = leftWidth
        self.rightWidth = rightWidth
    }
}

/// Pure result of allocating columns for a widget inserted into an existing row.
public struct DashboardRowInsertionAllocation: Sendable, Hashable {
    public let widths: [Int]
    public let allocatedWidth: Int
    public let insertionIndex: Int

    public init(widths: [Int], allocatedWidth: Int, insertionIndex: Int) {
        self.widths = widths
        self.allocatedWidth = allocatedWidth
        self.insertionIndex = insertionIndex
    }
}

/// Pure result of removing a widget from a row and redistributing its freed columns.
public enum DashboardRowRemovalAllocation: Sendable, Hashable {
    /// The removed widget was the only widget in the row; callers must remove the empty row.
    case rowBecomesEmpty
    /// Remaining widgets in the row after transferring freed columns to the immediate survivor.
    case redistributed(widths: [Int], recipientIndex: Int?)
}

/// Pure result of a cross-row move computing destination insertion and source redistribution
/// atomically before any document mutation.
public struct DashboardCrossRowMoveAllocation: Sendable, Hashable {
    public let source: DashboardRowRemovalAllocation
    public let destination: DashboardRowInsertionAllocation

    public init(
        source: DashboardRowRemovalAllocation,
        destination: DashboardRowInsertionAllocation
    ) {
        self.source = source
        self.destination = destination
    }
}

/// Pure fail-closed errors returned by ``DashboardRowLayoutEngine``.
public enum DashboardRowLayoutError: Error, Sendable, Hashable, LocalizedError {
    case invalidRowComposition(reason: String)
    case invalidDividerIndex(dividerIndex: Int, widgetCount: Int)
    case invalidInsertionIndex(insertionIndex: Int, widgetCount: Int)
    case invalidRemovalIndex(removalIndex: Int, widgetCount: Int)
    case immutableDividerNeighbor(widgetIndex: Int)
    case noDonorCapacity(requiredColumns: Int, availableColumns: Int)

    public var errorDescription: String? {
        switch self {
        case .invalidRowComposition(let reason):
            return "Row does not resolve safely to 12 columns: \(reason)"
        case .invalidDividerIndex(let dividerIndex, let widgetCount):
            return "Divider index \(dividerIndex) is out of range for a row with \(widgetCount) widgets."
        case .invalidInsertionIndex(let insertionIndex, let widgetCount):
            return "Insertion index \(insertionIndex) is out of range for a row with \(widgetCount) widgets."
        case .invalidRemovalIndex(let removalIndex, let widgetCount):
            return "Removal index \(removalIndex) is out of range for a row with \(widgetCount) widgets."
        case .immutableDividerNeighbor(let widgetIndex):
            return "Widget at index \(widgetIndex) is unsupported and cannot be resized."
        case .noDonorCapacity(let requiredColumns, let availableColumns):
            return
                "Row has \(availableColumns) available donor columns and cannot allocate \(requiredColumns)."
        }
    }
}
