// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// 7-row weekday × N-week daily activity calendar heatmap with month headers, weekday axis,
/// selectable day inspection strip, legend, compact/regular layout adaptation, and VoiceOver support.
@MainActor
public struct ObserveCalendarHeatmapChart: View {
    public let model: ObserveCalendarHeatmapModel
    public let accessibilityTitle: String
    public let compactLayout: Bool

    @State private var selectedDayKey: CalendarDayKey?

    private let monthHeaderByWeek: [Int: ObserveCalendarHeatmapMonthHeader]
    private let cellByDayKey: [CalendarDayKey: ObserveCalendarHeatmapCell]

    public init(
        model: ObserveCalendarHeatmapModel,
        accessibilityTitle: String = "Calendar heatmap",
        compactLayout: Bool = false,
        initialSelectedDay: CalendarDayKey? = nil
    ) {
        self.model = model
        self.accessibilityTitle = accessibilityTitle
        self.compactLayout = compactLayout
        self._selectedDayKey = State(initialValue: initialSelectedDay)

        var headerMap: [Int: ObserveCalendarHeatmapMonthHeader] = [:]
        headerMap.reserveCapacity(model.monthHeaders.count)
        for header in model.monthHeaders {
            headerMap[header.weekIndex] = header
        }
        self.monthHeaderByWeek = headerMap

        var cellMap: [CalendarDayKey: ObserveCalendarHeatmapCell] = [:]
        for week in model.weeks {
            for cell in week.cells where cell.isSelectable {
                cellMap[cell.dayKey] = cell
            }
        }
        self.cellByDayKey = cellMap
    }

    public func accessibilityModel() -> ObserveCalendarHeatmapAccessibilityModel {
        ObserveCalendarHeatmapAccessibilityModel(title: accessibilityTitle, model: model)
    }

    public func makeAccessibilityDescriptor() -> AXChartDescriptor {
        accessibilityModel().makeChartDescriptor()
    }

    private var activeSelection: ObserveCalendarHeatmapCell? {
        if let selectedDayKey, let cell = cellByDayKey[selectedDayKey] {
            return cell
        }
        return nil
    }

    private var cellSize: CGFloat {
        if compactLayout {
            return 14
        }
        if model.weeks.count <= 14 {
            return 18
        }
        if model.weeks.count <= 26 {
            return 15
        }
        return 13
    }

    private var cellSpacing: CGFloat {
        compactLayout ? 2 : 3
    }

    private var showGlyphs: Bool {
        cellSize >= 14
    }

    public var body: some View {
        let accessibleModel = accessibilityModel()

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            calendarGridSection

            if let selected = activeSelection {
                selectionStrip(for: selected)
            }

            legendView
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(accessibleModel.makeSummary())
        .accessibilityChartDescriptor(ObserveCalendarHeatmapAXBridge(model: accessibleModel))
    }

    private var calendarGridSection: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            weekdayAxisColumn

            ScrollViewReader { proxy in
                ScrollView(.horizontal, showsIndicators: compactLayout || model.weeks.count > 20) {
                    VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                        monthHeaderRow
                        weekColumnsRow
                    }
                    .padding(.bottom, 2)
                    .padding(.trailing, 56)
                }
                .onAppear {
                    if let lastWeek = model.weeks.last {
                        proxy.scrollTo(lastWeek.id, anchor: .trailing)
                    }
                }
            }
        }
    }

    private var weekdayAxisColumn: some View {
        VStack(alignment: .trailing, spacing: cellSpacing) {
            Color.clear
                .frame(width: 28, height: 14)

            ForEach(Array(model.weekStart.weekdayShortLabels.enumerated()), id: \.offset) { index, label in
                Text(shouldShowWeekdayLabel(at: index) ? label : "")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textMuted)
                    .lineLimit(1)
                    .frame(width: 28, height: cellSize, alignment: .trailing)
            }
        }
        .accessibilityHidden(true)
    }

    private func shouldShowWeekdayLabel(at rowIndex: Int) -> Bool {
        if compactLayout {
            return rowIndex == 0 || rowIndex == 2 || rowIndex == 4 || rowIndex == 6
        }
        return true
    }

    private var monthHeaderRow: some View {
        HStack(alignment: .bottom, spacing: cellSpacing) {
            ForEach(model.weeks) { week in
                ZStack(alignment: .leading) {
                    Color.clear
                        .frame(width: cellSize, height: 14)

                    if let header = monthHeaderByWeek[week.weekIndex] {
                        Text(header.label)
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(ObserveColors.textTertiary)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                }
                .frame(width: cellSize, height: 14, alignment: .leading)
            }
        }
        .accessibilityHidden(true)
    }

    private var weekColumnsRow: some View {
        HStack(alignment: .top, spacing: cellSpacing) {
            ForEach(model.weeks) { week in
                VStack(spacing: cellSpacing) {
                    ForEach(week.cells) { cell in
                        dayCellView(cell)
                    }
                }
                .id(week.id)
            }
        }
    }

    @ViewBuilder
    private func dayCellView(_ cell: ObserveCalendarHeatmapCell) -> some View {
        switch cell.state {
        case .outOfRange:
            Color.clear
                .frame(width: cellSize, height: cellSize)
                .accessibilityHidden(true)
        case .missing, .zero, .value:
            let isSelected = selectedDayKey == cell.dayKey
            Button {
                selectedDayKey = isSelected ? nil : cell.dayKey
            } label: {
                dayCellShape(cell: cell, isSelected: isSelected)
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(
                cell.accessibilityLabel(
                    formattedZero: model.formattedZeroValue,
                    timeZoneIdentifier: model.timeZoneIdentifier
                )
            )
            .accessibilityHint(isSelected ? "Double tap to clear date detail" : "Double tap to inspect date")
            .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : [.isButton])
        }
    }

    @ViewBuilder
    private func dayCellShape(
        cell: ObserveCalendarHeatmapCell,
        isSelected: Bool
    ) -> some View {
        let cornerRadius: CGFloat = 3
        ZStack {
            switch cell.state {
            case .outOfRange:
                Color.clear
            case .missing:
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(ObserveColors.surfaceRecessed)
                    .overlay(
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .stroke(
                                ObserveColors.borderDefault,
                                style: StrokeStyle(lineWidth: 0.75, dash: [2, 1.5])
                            )
                    )
            case .zero:
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(ObserveColors.surfaceTrack)
                    .overlay(
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .stroke(ObserveColors.borderStrong, lineWidth: 0.75)
                    )
            case .value(_, _, _, let tier):
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(model.colourScale.color(for: tier))

                if showGlyphs {
                    Text(tier.indicatorGlyph)
                        .font(.system(size: 7, weight: .bold))
                        .foregroundStyle(model.colourScale.indicatorColor(for: tier))
                        .accessibilityHidden(true)
                }
            }

            if cell.isPartial {
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .strokeBorder(ObserveColors.severityWarning, lineWidth: 0.75)
            }

            if isSelected {
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .strokeBorder(ObserveColors.textPrimary, lineWidth: 1.5)
            }
        }
        .frame(width: cellSize, height: cellSize)
    }
}
