// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Renders one interactive row inside ``DashboardAlertListWidgetView`` in either regular or
/// compact narrow-tile presentation while preserving byte-identical accessibility labels.
@MainActor
internal struct DashboardAlertListRowView: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    #if os(macOS)
        @State private var isHovered = false
    #endif

    let row: DashboardAlertListRow
    let effectiveTimeRange: TimeRange
    let presentationMode: DashboardPresentationMode
    let layoutMode: DashboardAlertListLayoutMode
    let onSelectRule: (String) -> Void

    var body: some View {
        Button {
            onSelectRule(row.id)
        } label: {
            rowBody
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(row.accessibilityLabel)
        .accessibilityHint("Opens alert detail for \(effectiveTimeRange.shortLabel)")
    }

    @ViewBuilder
    private var rowBody: some View {
        switch layoutMode {
        case .regular:
            regularAlertRowBody
        case .compact:
            compactAlertRowBody
        }
    }

    private var regularAlertRowBody: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            severityBar

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    Text(row.ruleID)
                        .font(presentationMode == .glance ? ObserveTypography.statValue : ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                        .truncationMode(.middle)

                    Spacer(minLength: ObserveSpacing.xs)

                    statusPill
                }

                regularMetadataLine

                if let rawMessage = row.rawMessage {
                    messageText(rawMessage)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            Image(systemName: "chevron.right")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)
                .padding(.top, ObserveSpacing.xs)
                .accessibilityHidden(true)
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.sm)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(baseBorderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .contentShape(Rectangle())
    }

    private var compactAlertRowBody: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            severityBar

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                HStack(alignment: .top, spacing: ObserveSpacing.xs) {
                    Text(row.ruleID)
                        .font(presentationMode == .glance ? ObserveTypography.statValue : ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(2)
                        .truncationMode(.middle)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)

                    Spacer(minLength: ObserveSpacing.xs)

                    compactStatusBadge
                }

                compactMetadataLine

                if let groupKey = row.groupKey {
                    Text(groupKey)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }

                if let rawMessage = row.rawMessage {
                    messageText(rawMessage)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.sm)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(compactBorderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .contentShape(Rectangle())
        .modifier(CompactRowHoverModifier(reduceMotion: reduceMotion, isHovered: hoverBinding))
    }

    private var baseBorderColor: Color {
        row.status == .firing ? row.observeSeverity.borderColor : ObserveColors.borderSubtle
    }

    private var compactBorderColor: Color {
        #if os(macOS)
            return isHovered ? ObserveColors.borderStrong : baseBorderColor
        #else
            return baseBorderColor
        #endif
    }

    private var hoverBinding: Binding<Bool> {
        #if os(macOS)
            $isHovered
        #else
            .constant(false)
        #endif
    }
}

extension DashboardAlertListRowView {
    private var severityBar: some View {
        RoundedRectangle(cornerRadius: 2, style: .continuous)
            .fill(row.observeSeverity.color)
            .frame(width: 3)
            .padding(.vertical, 2)
            .accessibilityHidden(true)
    }

    private var statusPill: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: row.statusIconName)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(row.observeSeverity.color)
                .accessibilityHidden(true)

            Text(row.statusBadgeLabel)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(row.observeSeverity.color)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.xs + ObserveSpacing.xxs)
        .padding(.vertical, 2)
        .background(row.observeSeverity.surfaceColor)
        .overlay(
            Capsule()
                .stroke(row.observeSeverity.borderColor, lineWidth: 1)
        )
        .clipShape(Capsule())
    }

    private var compactStatusBadge: some View {
        ZStack {
            Circle()
                .fill(row.observeSeverity.surfaceColor)
                .overlay(
                    Circle()
                        .strokeBorder(row.observeSeverity.borderColor, lineWidth: 1)
                )

            Image(systemName: row.statusIconName)
                .font(.system(size: 10, weight: .semibold))
                .foregroundStyle(row.observeSeverity.color)
        }
        .frame(width: 18, height: 18)
        .help(row.statusTooltipLabel)
        .accessibilityHidden(true)
    }

    private var regularMetadataLine: some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(row.severityLabel)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(row.observeSeverity.color)
                .fixedSize()
                .layoutPriority(1)

            Text("·")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)

            Text(row.durationLabel)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textSecondary)

            if let formattedLastValue = row.formattedLastValue {
                Text("·")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)

                Text(formattedLastValue)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
            }

            if let groupKey = row.groupKey {
                Text("·")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)

                Text(groupKey)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
        }
        .lineLimit(1)
    }

    private var compactMetadataLine: some View {
        ViewThatFits(in: .horizontal) {
            if let formattedLastValue = row.formattedLastValue {
                compactMetadataCandidate(
                    durationLabel: row.durationLabel,
                    formattedLastValue: formattedLastValue
                )
            }

            compactMetadataCandidate(
                durationLabel: row.durationLabel,
                formattedLastValue: nil
            )

            compactMetadataCandidate(
                durationLabel: nil,
                formattedLastValue: nil
            )
        }
    }

    private func compactMetadataCandidate(
        durationLabel: String?,
        formattedLastValue: String?
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(row.severityLabel)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(row.observeSeverity.color)
                .fixedSize()

            if let durationLabel {
                compactMetadataSeparator

                Text(durationLabel)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize()
            }

            if let formattedLastValue {
                compactMetadataSeparator

                Text(formattedLastValue)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize()
            }
        }
        .lineLimit(1)
        .fixedSize(horizontal: true, vertical: true)
    }

    private var compactMetadataSeparator: some View {
        Text("·")
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textTertiary)
            .fixedSize()
            .accessibilityHidden(true)
    }

    private func messageText(_ rawMessage: String) -> some View {
        Text(rawMessage)
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textSecondary)
            .lineLimit(2)
            .multilineTextAlignment(.leading)
            .fixedSize(horizontal: false, vertical: true)
    }
}

private struct CompactRowHoverModifier: ViewModifier {
    let reduceMotion: Bool
    @Binding var isHovered: Bool

    func body(content: Content) -> some View {
        #if os(macOS)
            content
                .onHover { hovered in
                    isHovered = hovered
                }
                .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: isHovered)
        #else
            content
        #endif
    }
}
