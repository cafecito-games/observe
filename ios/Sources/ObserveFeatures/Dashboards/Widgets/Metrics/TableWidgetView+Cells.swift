// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension TableWidgetView {
    internal func sortChevron(direction: DashboardTableSortDirection) -> some View {
        Image(systemName: direction == .asc ? "chevron.up" : "chevron.down")
            .font(.system(size: 9, weight: .semibold))
            .foregroundStyle(ObserveColors.accent)
            .accessibilityHidden(true)
    }

    internal func sortAccessibilityState(
        isActive: Bool,
        direction: DashboardTableSortDirection
    ) -> String {
        guard isActive else { return "not sorted" }
        return direction == .asc ? "sorted ascending" : "sorted descending"
    }

    @ViewBuilder
    internal func rowLabelCell(
        _ row: TableRowPresentation,
        groupDimensions: [String]
    ) -> some View {
        let content = VStack(alignment: .leading, spacing: 2) {
            Text(row.primaryLabel)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .truncationMode(.tail)

            if !row.secondaryLabels.isEmpty {
                Text(row.secondaryLabels.map { "\($0.dimension)=\($0.value)" }.joined(separator: " · "))
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
        }
        .padding(.horizontal, ObserveSpacing.xs)

        let dimensionSummary = groupDimensions.compactMap { dim in
            row.dimensions[dim].map { "\(dim) \($0)" }
        }.joined(separator: ", ")

        if let scope = row.rowDrillDownScope, let onOpenMetricScope {
            Button {
                onOpenMetricScope(scope)
            } label: {
                content
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(dimensionSummary)
            .accessibilityHint("Double-tap to inspect in Metrics")
        } else {
            content
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(dimensionSummary)
        }
    }

    @ViewBuilder
    internal func metricCellView(
        cell: TableCellPresentation,
        column: TableColumnPresentation,
        row: TableRowPresentation
    ) -> some View {
        let cellContent = metricCellBody(cell: cell, column: column)
            .padding(.horizontal, ObserveSpacing.xs)
        let accessibilityLabel = "\(row.displayLabel), \(cell.columnLabel): \(cell.value.accessibilityText)"

        if let scope = cell.drillDownScope, let onOpenMetricScope {
            Button {
                onOpenMetricScope(scope)
            } label: {
                cellContent
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(accessibilityLabel)
            .accessibilityHint("Double-tap to inspect in Metrics")
        } else {
            cellContent
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(accessibilityLabel)
        }
    }

    @ViewBuilder
    private func metricCellBody(
        cell: TableCellPresentation,
        column: TableColumnPresentation
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            switch cell.value {
            case .numeric(_, let formattedText, let severity, let segments):
                if column.showsSparkline && !segments.isEmpty {
                    TableCellSparklineView(
                        segments: segments,
                        timeDomain: column.timeDomain,
                        color: sparklineColor(for: severity)
                    )
                    .frame(width: 40, height: 16)
                    .accessibilityHidden(true)
                }
                Text(formattedText)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(valueColor(for: severity))
                    .lineLimit(1)
                    .monospacedDigit()

            case .missing:
                Text("—")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)

            case .loading:
                Text("…")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)

            case .columnError:
                tableCellBadge(systemImage: "exclamationmark.triangle.fill", text: "Error")

            case .serverSupportRequired:
                tableCellBadge(systemImage: "exclamationmark.circle.fill", text: "N/A")
            }
        }
    }

    private func tableCellBadge(systemImage: String, text: String) -> some View {
        HStack(spacing: 3) {
            Image(systemName: systemImage)
                .font(ObserveTypography.microLabel)
                .accessibilityHidden(true)
            Text(text)
                .font(ObserveTypography.caption)
                .lineLimit(1)
        }
        .foregroundStyle(ObserveColors.severityWarning)
    }

    private func valueColor(for severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy, .neutral:
            return ObserveColors.textPrimary
        }
    }

    private func sparklineColor(for severity: ObserveSeverity) -> Color {
        severity == .neutral ? ObserveColors.accent : severity.color
    }
}

/// Compact gap-preserving sparkline drawn inside a table cell.
internal struct TableCellSparklineView: View {
    let segments: [ObserveChartLineSegment]
    let timeDomain: ClosedRange<Date>?
    let color: Color

    var body: some View {
        Canvas { context, size in
            let allPoints = segments.flatMap(\.points)
            guard !allPoints.isEmpty, size.width > 1, size.height > 1 else { return }

            let bounds = computeBounds(points: allPoints)
            let insetY: CGFloat = 1.5
            let usableHeight = max(size.height - (insetY * 2), 1)

            func pointPosition(_ point: ObserveChartPoint) -> CGPoint {
                let normalizedX =
                    (point.timestamp.timeIntervalSinceReferenceDate - bounds.minTime) / bounds.timeSpan
                let clampedX = min(max(normalizedX, 0), 1)
                let normalizedY =
                    bounds.valueSpan > 1e-9 ? (point.value - bounds.minValue) / bounds.valueSpan : 0.5
                let clampedY = min(max(normalizedY, 0), 1)
                return CGPoint(
                    x: CGFloat(clampedX) * size.width,
                    y: size.height - insetY - (CGFloat(clampedY) * usableHeight)
                )
            }

            for segment in segments where !segment.points.isEmpty {
                if segment.points.count == 1, let only = segment.points.first {
                    let center = pointPosition(only)
                    let dotRect = CGRect(x: center.x - 1.25, y: center.y - 1.25, width: 2.5, height: 2.5)
                    context.fill(Path(ellipseIn: dotRect), with: .color(color))
                    continue
                }
                var path = Path()
                for (index, point) in segment.points.enumerated() {
                    let position = pointPosition(point)
                    if index == 0 {
                        path.move(to: position)
                    } else {
                        path.addLine(to: position)
                    }
                }
                context.stroke(
                    path,
                    with: .color(color),
                    style: StrokeStyle(lineWidth: 1.4, lineCap: .round, lineJoin: .round)
                )
            }
        }
    }

    private struct SparklineBounds {
        let minTime: TimeInterval
        let timeSpan: TimeInterval
        let minValue: Double
        let valueSpan: Double
    }

    private func computeBounds(points: [ObserveChartPoint]) -> SparklineBounds {
        let minTime: TimeInterval
        let maxTime: TimeInterval
        if let timeDomain {
            minTime = timeDomain.lowerBound.timeIntervalSinceReferenceDate
            maxTime = timeDomain.upperBound.timeIntervalSinceReferenceDate
        } else {
            let times = points.map(\.timestamp.timeIntervalSinceReferenceDate)
            minTime = times.min() ?? 0
            maxTime = times.max() ?? minTime + 1
        }
        let values = points.map(\.value)
        let minValue = values.min() ?? 0
        let maxValue = values.max() ?? minValue
        return SparklineBounds(
            minTime: minTime,
            timeSpan: max(maxTime - minTime, 1e-6),
            minValue: minValue,
            valueSpan: maxValue - minValue
        )
    }
}
