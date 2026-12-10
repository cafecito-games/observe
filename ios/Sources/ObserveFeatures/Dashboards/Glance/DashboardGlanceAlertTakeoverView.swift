// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Full-screen wall-readable alert takeover overlay rendered inside Glance mode whenever
/// one or more firing alerts meet or exceed `glance.alert_takeover`.
@MainActor
public struct DashboardGlanceAlertTakeoverView: View {
    public let snapshot: DashboardGlanceTakeoverSnapshot
    public let effectiveTimeRange: TimeRange
    public let clock: DashboardGlanceClock
    private let onOpenAlertDetail: @MainActor (String, TimeRange) -> Void
    private let onExitGlance: @MainActor (DashboardGlanceExitReason) -> Void

    public init(
        snapshot: DashboardGlanceTakeoverSnapshot,
        effectiveTimeRange: TimeRange,
        clock: @escaping DashboardGlanceClock = { Date() },
        onOpenAlertDetail: @escaping @MainActor (String, TimeRange) -> Void,
        onExitGlance: @escaping @MainActor (DashboardGlanceExitReason) -> Void
    ) {
        self.snapshot = snapshot
        self.effectiveTimeRange = effectiveTimeRange
        self.clock = clock
        self.onOpenAlertDetail = onOpenAlertDetail
        self.onExitGlance = onExitGlance
    }

    public var body: some View {
        TimelineView(.periodic(from: .now, by: 15)) { _ in
            let presentation = DashboardGlanceTakeoverPresentation.make(
                from: snapshot,
                now: clock()
            )
            takeoverContent(presentation: presentation)
        }
    }

    private func takeoverContent(presentation: DashboardGlanceTakeoverPresentation) -> some View {
        let severityColor = presentation.observeSeverity.color
        let borderColor = presentation.observeSeverity.borderColor
        let surfaceColor = presentation.observeSeverity.surfaceColor

        return ZStack {
            ObserveColors.backgroundPrimary
                .ignoresSafeArea()

            surfaceColor
                .ignoresSafeArea()

            VStack(alignment: .leading, spacing: ObserveSpacing.xxl) {
                topBar(presentation: presentation, severityColor: severityColor, borderColor: borderColor)

                Spacer(minLength: ObserveSpacing.lg)

                alertDetailsBlock(presentation: presentation, severityColor: severityColor)

                Spacer(minLength: ObserveSpacing.lg)

                actionRow(presentation: presentation, severityColor: severityColor)
            }
            .padding(.horizontal, DashboardGlanceTokens.screenHorizontalPadding)
            .padding(.vertical, DashboardGlanceTokens.screenVerticalPadding)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous)
                    .stroke(borderColor, lineWidth: 3)
                    .padding(ObserveSpacing.md)
                    .allowsHitTesting(false)
            )
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(presentation.accessibilitySummary)
    }

    private func topBar(
        presentation: DashboardGlanceTakeoverPresentation,
        severityColor: Color,
        borderColor: Color
    ) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            HStack(spacing: ObserveSpacing.sm) {
                Image(systemName: presentation.severityIconName)
                    .font(DashboardGlanceTokens.takeoverBadge)
                    .foregroundStyle(severityColor)
                    .accessibilityHidden(true)

                Text(presentation.severityBadgeText)
                    .font(DashboardGlanceTokens.takeoverBadge)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(severityColor)
            }
            .padding(.horizontal, ObserveSpacing.lg)
            .padding(.vertical, ObserveSpacing.sm)
            .background(ObserveColors.surfaceCard)
            .overlay(
                Capsule()
                    .stroke(borderColor, lineWidth: 1.5)
            )
            .clipShape(Capsule())
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)

            Spacer(minLength: ObserveSpacing.md)

            Button {
                onExitGlance(.userClose)
            } label: {
                Label("Close", systemImage: "xmark")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .padding(.horizontal, ObserveSpacing.lg)
                    .frame(
                        minWidth: DashboardLayoutTokens.minimumTouchTarget,
                        minHeight: DashboardLayoutTokens.minimumTouchTarget
                    )
                    .background(ObserveColors.surfaceControl)
                    .overlay(Capsule().stroke(ObserveColors.borderStrong, lineWidth: 1))
                    .clipShape(Capsule())
            }
            .buttonStyle(.plain)
            .keyboardShortcut(.cancelAction)
            .accessibilityLabel("Exit Glance mode")
            .accessibilityHint("Dismisses Glance mode and restores screen brightness")
        }
    }

    private func alertDetailsBlock(
        presentation: DashboardGlanceTakeoverPresentation,
        severityColor: Color
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
            Text(presentation.ruleID)
                .font(DashboardGlanceTokens.takeoverRuleTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityAddTraits(.isHeader)

            if let groupKey = presentation.groupKey, !groupKey.isEmpty {
                Text(groupKey)
                    .font(DashboardGlanceTokens.takeoverMetadata.monospaced())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let valueText = presentation.valueText {
                Text(valueText)
                    .font(DashboardGlanceTokens.takeoverValue)
                    .foregroundStyle(severityColor)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let messageText = presentation.messageText {
                Text(messageText)
                    .font(DashboardGlanceTokens.takeoverMessage)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HStack(spacing: ObserveSpacing.lg) {
                Label(presentation.firingDurationText, systemImage: "clock.badge.exclamationmark")
                    .font(DashboardGlanceTokens.takeoverMetadata)
                    .foregroundStyle(ObserveColors.textSecondary)

                if let additionalAlertsText = presentation.additionalAlertsText {
                    Text(additionalAlertsText)
                        .font(DashboardGlanceTokens.takeoverMetadata)
                        .foregroundStyle(severityColor)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func actionRow(
        presentation: DashboardGlanceTakeoverPresentation,
        severityColor: Color
    ) -> some View {
        HStack(spacing: ObserveSpacing.md) {
            Button {
                onOpenAlertDetail(presentation.alertInstanceID, effectiveTimeRange)
            } label: {
                HStack(spacing: ObserveSpacing.sm) {
                    Image(systemName: "bell.and.waves.left.and.right.fill")
                        .accessibilityHidden(true)
                    Text("Open Alert Detail")
                }
                .font(DashboardGlanceTokens.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.horizontal, ObserveSpacing.xl)
                .frame(minHeight: 54)
                .background(severityColor.opacity(0.25))
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous)
                        .stroke(severityColor, lineWidth: 1.5)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xl, style: .continuous))
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Open Alert Detail for \(presentation.ruleID)")
            .accessibilityHint("Exits Glance mode, restores brightness, and opens alert detail")

            Spacer(minLength: 0)
        }
    }
}
