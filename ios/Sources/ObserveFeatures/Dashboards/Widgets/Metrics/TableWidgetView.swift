// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for sortable multi-column `table` dashboard widgets with
/// optional cell sparklines, `colour_by` severity tints, pinned compact row labels, and drill-down.
@MainActor
public struct TableWidgetView: View {
    public let title: String
    public let widget: DashboardWidget
    public let document: DashboardDocument
    public let widgetPlan: DashboardWidgetPlan?
    public let data: DashboardWidgetData?
    public let resolvedWindow: DashboardAbsoluteWindow?
    public let isCompactWidth: Bool
    public let externalSortOverride: TableSortState?
    public let onSortOverrideChange: (@MainActor (TableSortState?) -> Void)?
    public let onOpenMetricScope: (@MainActor (MetricScope) -> Void)?

    @State private var localSortOverride: TableSortState?

    public init(
        title: String,
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan?,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow?,
        isCompactWidth: Bool,
        externalSortOverride: TableSortState? = nil,
        onSortOverrideChange: (@MainActor (TableSortState?) -> Void)? = nil,
        onOpenMetricScope: (@MainActor (MetricScope) -> Void)? = nil
    ) {
        self.title = title
        self.widget = widget
        self.document = document
        self.widgetPlan = widgetPlan
        self.data = data
        self.resolvedWindow = resolvedWindow
        self.isCompactWidth = isCompactWidth
        self.externalSortOverride = externalSortOverride
        self.onSortOverrideChange = onSortOverrideChange
        self.onOpenMetricScope = onOpenMetricScope
    }

    private var effectiveSortOverride: TableSortState? {
        onSortOverrideChange != nil ? externalSortOverride : localSortOverride
    }

    private func applySortOverride(_ nextSort: TableSortState) {
        if let onSortOverrideChange {
            onSortOverrideChange(nextSort)
        } else {
            localSortOverride = nextSort
        }
    }

    private var outcome: MetricWidgetOutcome<TableWidgetPresentation> {
        TableWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            data: data,
            resolvedWindow: resolvedWindow,
            sortOverride: effectiveSortOverride
        )
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "tablecells") { model in
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                if let failureSummary = model.partialFailureSummary {
                    partialFailureBanner(failureSummary)
                }

                if isCompactWidth {
                    compactTableLayout(model)
                } else {
                    regularTableLayout(model)
                }

                if let truncationSummary = model.truncationSummary {
                    Text(truncationSummary)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .accessibilityLabel(truncationSummary)
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
    }

    private func partialFailureBanner(_ summary: String) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)
            Text(summary)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(2)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.severityWarning.opacity(0.12), in: RoundedRectangle(cornerRadius: 6))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Partial column failure. \(summary)")
    }

    private func compactTableLayout(_ model: TableWidgetPresentation) -> some View {
        let leadingWidth: CGFloat = 132
        let rowHeight: CGFloat = model.groupDimensions.count > 1 ? 48 : 40
        let headerHeight: CGFloat = 34

        return HStack(alignment: .top, spacing: 0) {
            VStack(alignment: .leading, spacing: 0) {
                groupHeaderButton(model)
                    .frame(width: leadingWidth, height: headerHeight, alignment: .leading)
                Divider()
                ForEach(model.rows) { row in
                    rowLabelCell(row, groupDimensions: model.groupDimensions)
                        .frame(width: leadingWidth, height: rowHeight, alignment: .leading)
                    Divider()
                }
            }
            .background(ObserveColors.surfaceCard)

            Divider()

            ScrollView(.horizontal, showsIndicators: true) {
                VStack(alignment: .leading, spacing: 0) {
                    HStack(spacing: 0) {
                        ForEach(model.columns) { column in
                            columnHeaderButton(column, activeSort: model.activeSort)
                                .frame(
                                    width: compactColumnWidth(for: column),
                                    height: headerHeight,
                                    alignment: .trailing
                                )
                        }
                    }
                    Divider()
                    ForEach(model.rows) { row in
                        HStack(spacing: 0) {
                            ForEach(Array(zip(model.columns, row.cells)), id: \.0.id) { column, cell in
                                metricCellView(cell: cell, column: column, row: row)
                                    .frame(
                                        width: compactColumnWidth(for: column),
                                        height: rowHeight,
                                        alignment: .trailing
                                    )
                            }
                        }
                        Divider()
                    }
                }
            }
        }
    }

    private func regularTableLayout(_ model: TableWidgetPresentation) -> some View {
        let rowHeight: CGFloat = model.groupDimensions.count > 1 ? 46 : 38
        let headerHeight: CGFloat = 34

        return ScrollView(.horizontal, showsIndicators: false) {
            VStack(alignment: .leading, spacing: 0) {
                HStack(spacing: ObserveSpacing.sm) {
                    groupHeaderButton(model)
                        .frame(minWidth: 150, maxWidth: .infinity, minHeight: headerHeight, alignment: .leading)

                    ForEach(model.columns) { column in
                        columnHeaderButton(column, activeSort: model.activeSort)
                            .frame(
                                minWidth: regularColumnMinWidth(for: column),
                                maxWidth: .infinity,
                                minHeight: headerHeight,
                                alignment: .trailing
                            )
                    }
                }
                Divider()

                ForEach(model.rows) { row in
                    HStack(spacing: ObserveSpacing.sm) {
                        rowLabelCell(row, groupDimensions: model.groupDimensions)
                            .frame(minWidth: 150, maxWidth: .infinity, minHeight: rowHeight, alignment: .leading)

                        ForEach(Array(zip(model.columns, row.cells)), id: \.0.id) { column, cell in
                            metricCellView(cell: cell, column: column, row: row)
                                .frame(
                                    minWidth: regularColumnMinWidth(for: column),
                                    maxWidth: .infinity,
                                    minHeight: rowHeight,
                                    alignment: .trailing
                                )
                        }
                    }
                    Divider()
                }
            }
            .frame(minWidth: 420)
        }
    }

    private func compactColumnWidth(for column: TableColumnPresentation) -> CGFloat {
        column.showsSparkline ? 132 : 92
    }

    private func regularColumnMinWidth(for column: TableColumnPresentation) -> CGFloat {
        column.showsSparkline ? 136 : 96
    }

    private func groupHeaderButton(_ model: TableWidgetPresentation) -> some View {
        let isActive = model.activeSort.key == .groupLabel
        let directionText = sortAccessibilityState(isActive: isActive, direction: model.activeSort.direction)

        return Button {
            applySortOverride(model.activeSort.toggling(key: .groupLabel))
        } label: {
            HStack(spacing: 4) {
                Text(model.groupHeaderLabel)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(isActive ? ObserveColors.textPrimary : ObserveColors.textSecondary)
                    .lineLimit(1)
                if isActive {
                    sortChevron(direction: model.activeSort.direction)
                }
            }
            .padding(.horizontal, ObserveSpacing.xs)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(model.groupHeaderLabel), \(directionText)")
        .accessibilityHint("Double-tap to sort by \(model.groupHeaderLabel)")
    }

    private func columnHeaderButton(
        _ column: TableColumnPresentation,
        activeSort: TableSortState
    ) -> some View {
        let isActive = activeSort.key == .column(column.id)
        let directionText = sortAccessibilityState(isActive: isActive, direction: activeSort.direction)
        let errorSuffix = column.status.badgeText.map { ", \($0)" } ?? ""

        return Button {
            applySortOverride(activeSort.toggling(key: .column(column.id)))
        } label: {
            HStack(spacing: 4) {
                if column.status.isError {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.severityWarning)
                        .accessibilityHidden(true)
                }
                Text(column.label)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(isActive ? ObserveColors.textPrimary : ObserveColors.textSecondary)
                    .lineLimit(1)
                if isActive {
                    sortChevron(direction: activeSort.direction)
                }
            }
            .padding(.horizontal, ObserveSpacing.xs)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(column.label), \(directionText)\(errorSuffix)")
        .accessibilityHint("Double-tap to sort by \(column.label)")
    }
}
