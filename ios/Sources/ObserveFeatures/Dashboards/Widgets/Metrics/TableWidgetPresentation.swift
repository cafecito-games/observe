// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Active sort target for a `table` widget (either the row-label tuple or a metric/formula column).
public enum TableSortKey: Sendable, Hashable {
    case groupLabel
    case column(String)
}

/// Active sort key and direction for a `table` widget.
public struct TableSortState: Sendable, Hashable {
    public let key: TableSortKey
    public let direction: DashboardTableSortDirection

    public init(key: TableSortKey, direction: DashboardTableSortDirection) {
        self.key = key
        self.direction = direction
    }

    /// Returns the next sort state when tapping a header for `targetKey`.
    public func toggling(key targetKey: TableSortKey) -> TableSortState {
        if key == targetKey {
            return TableSortState(key: targetKey, direction: direction == .desc ? .asc : .desc)
        }
        let defaultDirection: DashboardTableSortDirection = targetKey == .groupLabel ? .asc : .desc
        return TableSortState(key: targetKey, direction: defaultDirection)
    }
}

/// Runtime health status for a single column inside a rendered `table` widget.
public enum TableColumnStatus: Sendable, Equatable {
    case loaded
    case loading
    case failed(message: String)
    case dataError(message: String)
    case serverSupportRequired(DashboardServerSupportFeature)

    public var isError: Bool {
        switch self {
        case .failed, .dataError, .serverSupportRequired:
            return true
        case .loaded, .loading:
            return false
        }
    }

    public var badgeText: String? {
        switch self {
        case .failed:
            return "Error"
        case .dataError:
            return "Data error"
        case .serverSupportRequired:
            return "Needs server"
        case .loaded, .loading:
            return nil
        }
    }

    public var errorMessage: String? {
        switch self {
        case .failed(let message), .dataError(let message):
            return message
        case .serverSupportRequired:
            return "Requires server formula support."
        case .loaded, .loading:
            return nil
        }
    }
}

/// Resolved header and drill-down metadata for one column in a `table` widget.
public struct TableColumnPresentation: Sendable, Equatable, Identifiable {
    public let id: String
    public let label: String
    public let unit: String?
    public let showsSparkline: Bool
    public let status: TableColumnStatus
    public let drillDownRequest: CanonicalMetricRequest?
    public let explicitStep: TimeInterval?
    public let timeDomain: ClosedRange<Date>?

    public init(
        id: String,
        label: String,
        unit: String? = nil,
        showsSparkline: Bool = false,
        status: TableColumnStatus,
        drillDownRequest: CanonicalMetricRequest? = nil,
        explicitStep: TimeInterval? = nil,
        timeDomain: ClosedRange<Date>? = nil
    ) {
        self.id = id
        self.label = label
        self.unit = unit
        self.showsSparkline = showsSparkline
        self.status = status
        self.drillDownRequest = drillDownRequest
        self.explicitStep = explicitStep
        self.timeDomain = timeDomain
    }
}

/// One dimension name/value pair rendered in a table row's pinned label column.
public struct TableDimensionLabel: Sendable, Equatable, Identifiable {
    public var id: String {
        dimension
    }

    public let dimension: String
    public let value: String

    public init(dimension: String, value: String) {
        self.dimension = dimension
        self.value = value
    }
}

/// Typed display state for a single cell in a `table` widget, distinguishing finite values (including `0`)
/// from missing data (`—`), loading, and column errors (`Error`).
public enum TableCellValue: Sendable, Equatable {
    case numeric(
        value: Double,
        formattedText: String,
        severity: ObserveSeverity,
        sparklineSegments: [ObserveChartLineSegment]
    )
    case missing
    case loading
    case columnError(message: String)
    case serverSupportRequired(DashboardServerSupportFeature)

    /// Finite numeric value used for sorting, or `nil` so non-numeric cells always sort below numbers.
    public var numericSortValue: Double? {
        if case .numeric(let value, _, _, _) = self, value.isFinite {
            return value
        }
        return nil
    }

    public var severity: ObserveSeverity {
        if case .numeric(_, _, let severity, _) = self {
            return severity
        }
        return .neutral
    }

    public var displayText: String {
        switch self {
        case .numeric(_, let formattedText, _, _):
            return formattedText
        case .missing:
            return "—"
        case .loading:
            return "…"
        case .columnError:
            return "Error"
        case .serverSupportRequired:
            return "N/A"
        }
    }

    public var accessibilityText: String {
        switch self {
        case .numeric(_, let formattedText, let severity, _):
            switch severity {
            case .warning:
                return "\(formattedText), warning"
            case .critical:
                return "\(formattedText), critical"
            case .healthy, .neutral:
                return formattedText
            }
        case .missing:
            return "No data"
        case .loading:
            return "Loading"
        case .columnError:
            return "Failed to load"
        case .serverSupportRequired:
            return "Needs server support"
        }
    }
}

/// Presentation model for one cell at `(row, column)`.
public struct TableCellPresentation: Sendable, Equatable, Identifiable {
    public let id: String
    public let columnID: String
    public let columnLabel: String
    public let value: TableCellValue
    public let drillDownScope: MetricScope?

    public init(
        id: String,
        columnID: String,
        columnLabel: String,
        value: TableCellValue,
        drillDownScope: MetricScope?
    ) {
        self.id = id
        self.columnID = columnID
        self.columnLabel = columnLabel
        self.value = value
        self.drillDownScope = drillDownScope
    }
}

/// Presentation model for one joined row in a `table` widget.
public struct TableRowPresentation: Sendable, Equatable, Identifiable {
    public var id: String {
        canonicalJoinKey
    }

    public let canonicalJoinKey: String
    public let primaryLabel: String
    public let secondaryLabels: [TableDimensionLabel]
    public let dimensions: [String: String]
    public let displayLabel: String
    public let cells: [TableCellPresentation]
    public let rowDrillDownScope: MetricScope?

    public init(
        canonicalJoinKey: String,
        primaryLabel: String,
        secondaryLabels: [TableDimensionLabel],
        dimensions: [String: String],
        displayLabel: String,
        cells: [TableCellPresentation],
        rowDrillDownScope: MetricScope?
    ) {
        self.canonicalJoinKey = canonicalJoinKey
        self.primaryLabel = primaryLabel
        self.secondaryLabels = secondaryLabels
        self.dimensions = dimensions
        self.displayLabel = displayLabel
        self.cells = cells
        self.rowDrillDownScope = rowDrillDownScope
    }
}

/// Complete pure presentation model for a rendered `table` widget.
public struct TableWidgetPresentation: Sendable, Equatable {
    public let groupDimensions: [String]
    public let groupHeaderLabel: String
    public let columns: [TableColumnPresentation]
    public let rows: [TableRowPresentation]
    public let totalRowCount: Int
    public let rowLimit: Int
    public let activeSort: TableSortState
    public let severity: ObserveSeverity
    public let subtitle: String
    public let truncationSummary: String?
    public let partialFailureSummary: String?
    public let accessibilitySummary: String

    public init(
        groupDimensions: [String],
        groupHeaderLabel: String,
        columns: [TableColumnPresentation],
        rows: [TableRowPresentation],
        totalRowCount: Int,
        rowLimit: Int,
        activeSort: TableSortState,
        severity: ObserveSeverity,
        subtitle: String,
        truncationSummary: String?,
        partialFailureSummary: String?,
        accessibilitySummary: String
    ) {
        self.groupDimensions = groupDimensions
        self.groupHeaderLabel = groupHeaderLabel
        self.columns = columns
        self.rows = rows
        self.totalRowCount = totalRowCount
        self.rowLimit = rowLimit
        self.activeSort = activeSort
        self.severity = severity
        self.subtitle = subtitle
        self.truncationSummary = truncationSummary
        self.partialFailureSummary = partialFailureSummary
        self.accessibilitySummary = accessibilitySummary
    }
}
