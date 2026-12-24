// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Horizontal discrete state-timeline chart rendering proportional state intervals across a shared time axis,
/// with distinct non-color tone cues, hatched unknown-code styling, recessed dashed missing-data gaps,
/// interactive interval selection readout, compact/regular adaptation, and VoiceOver + Audio Graphs support.
@MainActor
public struct ObserveStateTimelineChart: View {
    public let model: ObserveStateTimelineModel
    public let isCompact: Bool
    public let accessibilityTitle: String
    public let timeZone: TimeZone
    public let locale: Locale

    @State private var selectedInterval: ObserveStateTimelineInterval?

    public init(
        model: ObserveStateTimelineModel,
        isCompact: Bool = false,
        accessibilityTitle: String = "State timeline",
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.model = model
        self.isCompact = isCompact
        self.accessibilityTitle = accessibilityTitle
        self.timeZone = timeZone
        self.locale = locale
    }

    public func accessibilityModel(
        timeZone: TimeZone? = nil,
        locale: Locale? = nil
    ) -> ObserveStateTimelineAccessibilityModel {
        ObserveStateTimelineAccessibilityModel(
            title: accessibilityTitle,
            timeline: model,
            timeZone: timeZone ?? self.timeZone,
            locale: locale ?? self.locale
        )
    }

    public func makeAccessibilityDescriptor(
        timeZone: TimeZone? = nil,
        locale: Locale? = nil
    ) -> AXChartDescriptor {
        accessibilityModel(timeZone: timeZone, locale: locale).makeChartDescriptor()
    }

    private var labelColumnWidth: CGFloat {
        isCompact ? 76 : 96
    }

    private var trackHeight: CGFloat {
        if isCompact {
            return model.rows.count > 4 ? 14 : 18
        }
        return model.rows.count > 12 ? 16 : 24
    }

    public var body: some View {
        let accessibleModel = accessibilityModel()

        VStack(alignment: .leading, spacing: isCompact ? ObserveSpacing.xs : ObserveSpacing.sm) {
            if model.wasTruncated, let notice = model.truncationNotice {
                truncationBanner(notice)
            }

            if let selected = activeSelectedInterval {
                selectionReadoutView(
                    ObserveStateTimelineSelectionReadout.make(
                        for: selected,
                        in: model.timeDomain,
                        timeZone: timeZone,
                        locale: locale
                    )
                )
            }

            rowsContent

            timeAxisRow

            legendView
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(accessibleModel.makeSummary())
        .accessibilityChartDescriptor(ObserveStateTimelineAXBridge(model: accessibleModel))
    }

    private var activeSelectedInterval: ObserveStateTimelineInterval? {
        guard let selected = selectedInterval else {
            return nil
        }
        for row in model.rows where row.rowIndex == selected.rowIndex {
            if let match = row.intervals.first(where: { $0.id == selected.id }) {
                return match
            }
        }
        return nil
    }
}

extension ObserveStateTimelineChart {
    private func truncationBanner(_ notice: String) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "info.circle.fill")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(notice)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private func selectionReadoutView(_ readout: ObserveStateTimelineSelectionReadout) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            stateSwatch(for: readout.stateKind, size: 16)
                .padding(.top, 2)

            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: ObserveSpacing.xs) {
                    Text(readout.rowLabel)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                    Text("·")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textMuted)
                    Text(readout.stateLabel)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                }

                HStack(spacing: ObserveSpacing.sm) {
                    Text("\(readout.startText) – \(readout.endText)")
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                    Text(readout.durationText)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textPrimary)
                    if let observed = readout.observedValueText {
                        Text("(\(observed))")
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                    }
                }
            }

            Spacer(minLength: 0)

            Button {
                selectedInterval = nil
            } label: {
                Image(systemName: "xmark.circle.fill")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss interval details")
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private var rowsContent: some View {
        let totalDuration = max(
            ObserveStateTimelineGeometry.mergeEpsilon,
            model.timeDomain.upperBound.timeIntervalSince(model.timeDomain.lowerBound)
        )
        return VStack(alignment: .leading, spacing: isCompact ? 4 : 6) {
            ForEach(model.rows) { row in
                HStack(spacing: ObserveSpacing.xs) {
                    Text(row.label)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .frame(width: labelColumnWidth, alignment: .leading)
                        .accessibilityHidden(true)

                    GeometryReader { geometry in
                        let trackWidth = max(1, geometry.size.width)
                        ZStack(alignment: .leading) {
                            ForEach(row.intervals) { interval in
                                let offsetRatio =
                                    interval.start.timeIntervalSince(model.timeDomain.lowerBound) / totalDuration
                                let widthRatio = interval.duration / totalDuration
                                let xOffset = CGFloat(max(0, offsetRatio)) * trackWidth
                                let segmentWidth = max(1.5, CGFloat(widthRatio) * trackWidth)
                                let isSelected = activeSelectedInterval?.id == interval.id

                                intervalSegmentView(
                                    interval: interval,
                                    width: segmentWidth,
                                    isSelected: isSelected
                                )
                                .offset(x: xOffset)
                            }
                        }
                    }
                    .frame(height: trackHeight)
                    .clipShape(RoundedRectangle(cornerRadius: 4, style: .continuous))
                }
            }
        }
    }

    private func intervalSegmentView(
        interval: ObserveStateTimelineInterval,
        width: CGFloat,
        isSelected: Bool
    ) -> some View {
        Button {
            selectedInterval = (selectedInterval?.id == interval.id) ? nil : interval
        } label: {
            ZStack {
                intervalBackground(for: interval.stateKind)

                if width >= 18 {
                    Text(interval.stateKind.indicatorGlyph)
                        .font(.system(size: isCompact ? 8 : 9, weight: .bold))
                        .foregroundStyle(glyphForeground(for: interval.stateKind))
                        .accessibilityHidden(true)
                }
            }
            .frame(width: width, height: trackHeight)
            .overlay(
                Rectangle()
                    .stroke(
                        isSelected ? ObserveColors.textPrimary : ObserveColors.backgroundPrimary.opacity(0.65),
                        lineWidth: isSelected ? 2 : 0.75
                    )
            )
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(
            interval.accessibilityLabel(in: model.timeDomain, timeZone: timeZone, locale: locale)
        )
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : [.isButton])
    }

    @ViewBuilder
    private func intervalBackground(for stateKind: ObserveStateTimelineStateKind) -> some View {
        switch stateKind {
        case .mapped(_, _, let tone):
            Rectangle()
                .fill(tone.fillColor)
        case .unknown:
            ZStack {
                Rectangle()
                    .fill(ObserveColors.surfaceControl)
                ObserveDiagonalHatchPattern()
                    .stroke(ObserveColors.textTertiary.opacity(0.55), lineWidth: 1)
                Rectangle()
                    .stroke(ObserveColors.borderStrong, lineWidth: 1)
            }
        case .gap:
            Rectangle()
                .fill(ObserveColors.surfaceRecessed)
                .overlay(
                    Rectangle()
                        .stroke(
                            ObserveColors.borderDefault,
                            style: StrokeStyle(lineWidth: 1, dash: [3, 2])
                        )
                )
        }
    }

    private func glyphForeground(for stateKind: ObserveStateTimelineStateKind) -> Color {
        switch stateKind {
        case .mapped(_, _, let tone):
            return tone.indicatorColor
        case .unknown:
            return ObserveColors.textPrimary
        case .gap:
            return ObserveColors.textMuted
        }
    }

    private var timeAxisRow: some View {
        let duration = model.timeDomain.upperBound.timeIntervalSince(model.timeDomain.lowerBound)
        let ticks = ObserveChartTimeAxis.tickDates(
            in: model.timeDomain,
            maxTicks: ObserveChartTimeAxis.recommendedTickCount(for: duration, compact: isCompact)
        )
        return HStack(spacing: ObserveSpacing.xs) {
            Spacer()
                .frame(width: labelColumnWidth)
            HStack {
                ForEach(Array(ticks.enumerated()), id: \.offset) { index, tick in
                    if index > 0 {
                        Spacer(minLength: 0)
                    }
                    Text(
                        ObserveChartTimeAxis.formatTick(
                            tick,
                            in: model.timeDomain,
                            timeZone: timeZone,
                            locale: locale
                        )
                    )
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textMuted)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private var legendView: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.sm) {
                ForEach(model.legendItems) { item in
                    HStack(spacing: 4) {
                        stateSwatch(for: item.stateKind, size: 12)
                        Text(item.label)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .lineLimit(1)
                    }
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(legendAccessibilityLabel)
    }

    private func stateSwatch(for stateKind: ObserveStateTimelineStateKind, size: CGFloat) -> some View {
        ZStack {
            intervalBackground(for: stateKind)
            Text(stateKind.indicatorGlyph)
                .font(.system(size: max(7, size * 0.62), weight: .bold))
                .foregroundStyle(glyphForeground(for: stateKind))
        }
        .frame(width: size, height: size)
        .clipShape(RoundedRectangle(cornerRadius: 2.5, style: .continuous))
        .accessibilityHidden(true)
    }

    private var legendAccessibilityLabel: String {
        let names = model.legendItems.map(\.label).joined(separator: ", ")
        return "State legend: \(names)"
    }
}

private struct ObserveDiagonalHatchPattern: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        let spacing: CGFloat = 5
        var startX = -rect.height
        while startX < rect.width + rect.height {
            path.move(to: CGPoint(x: startX, y: rect.height))
            path.addLine(to: CGPoint(x: startX + rect.height, y: 0))
            startX += spacing
        }
        return path
    }
}
