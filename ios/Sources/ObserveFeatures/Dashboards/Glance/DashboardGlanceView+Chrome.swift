// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardGlanceView {
    internal func glanceMinimalStatusStrip(document: DashboardDocument) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            Text(document.title)
                .font(DashboardGlanceTokens.cardTitle)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)
                .accessibilityAddTraits(.isHeader)

            if let unavailable = controller.alertEvidenceStatus.unavailableReason {
                alertUnavailablePill(reason: unavailable)
            }

            if controller.isDimmed {
                dimmedStatusPill
            }

            Spacer(minLength: 96)
        }
    }

    internal func alertUnavailablePill(reason: DashboardGlanceAlertUnavailableReason) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(reason.bannerTitle)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.severityWarning)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            Capsule()
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(Capsule())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(reason.accessibilityDescription)
    }

    internal var dimmedStatusPill: some View {
        let label = controller.isBrightnessDimmed ? "Dimmed" : "Low-rate refresh"
        return HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: controller.isBrightnessDimmed ? "moon.fill" : "clock.arrow.circlepath")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)
                .accessibilityHidden(true)

            Text(label)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceControl)
        .overlay(
            Capsule()
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(Capsule())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(
            controller.isBrightnessDimmed
                ? "Glance dimmed mode active with reduced brightness and refresh cadence"
                : "Glance reduced refresh cadence active; screen brightness was not lowered"
        )
    }

    internal var closeControl: some View {
        Button {
            controller.exit(reason: .userClose)
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "xmark")
                    .font(ObserveTypography.captionSemibold)
                    .accessibilityHidden(true)

                Text("Close")
                    .font(ObserveTypography.captionSemibold)
            }
            .foregroundStyle(ObserveColors.textSecondary)
            .padding(.horizontal, ObserveSpacing.md)
            .frame(
                minWidth: DashboardLayoutTokens.minimumTouchTarget,
                minHeight: DashboardLayoutTokens.minimumTouchTarget
            )
            .background(ObserveColors.surfaceControl.opacity(0.9))
            .overlay(
                Capsule()
                    .stroke(ObserveColors.borderStrong, lineWidth: 1)
            )
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .keyboardShortcut(.cancelAction)
        .accessibilityLabel("Exit Glance mode")
        .accessibilityHint("Returns to the dashboard viewer and restores screen brightness")
    }

    internal func makeGlanceNavigation() -> DashboardNavigationActions {
        DashboardNavigationActions(
            openAlertDetail: wrapAlertNavigation(navigation.openAlertDetail),
            openIssueDetail: wrapPairNavigation(navigation.openIssueDetail),
            openScopedLogs: wrapSingleNavigation(navigation.openScopedLogs),
            openMetricsQuery: wrapSingleNavigation(navigation.openMetricsQuery),
            openTrace: wrapPairNavigation(navigation.openTrace),
            openScopedTrace: wrapSingleNavigation(navigation.openScopedTrace),
            openExternalURL: navigation.openExternalURL
        )
    }

    internal func effectiveTimeRange(
        for store: DashboardStore,
        document: DashboardDocument
    ) -> TimeRange {
        store.viewerState.rangeOverride
            ?? store.plan?.resolvedRange
            ?? DashboardDurationParser.parsePositiveDuration(document.range).map { TimeRange.relative($0) }
            ?? .last1Hour
    }

    private func wrapAlertNavigation(
        _ route: (@MainActor (String, TimeRange) -> Void)?
    ) -> (@MainActor (String, TimeRange) -> Void)? {
        guard let route else {
            return nil
        }
        let activeController = controller
        return { ruleID, timeRange in
            activeController.openAlertDetail(ruleID: ruleID, timeRange: timeRange, route: route)
        }
    }

    private func wrapSingleNavigation<Value>(
        _ route: (@MainActor (Value) -> Void)?
    ) -> (@MainActor (Value) -> Void)? {
        guard let route else {
            return nil
        }
        let activeController = controller
        return { value in
            activeController.performWidgetNavigation {
                route(value)
            }
        }
    }

    private func wrapPairNavigation<First, Second>(
        _ route: (@MainActor (First, Second) -> Void)?
    ) -> (@MainActor (First, Second) -> Void)? {
        guard let route else {
            return nil
        }
        let activeController = controller
        return { first, second in
            activeController.performWidgetNavigation {
                route(first, second)
            }
        }
    }
}
