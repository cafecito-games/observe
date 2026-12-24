// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("ObserveUI Dashboard Shell Primitives")
struct DashboardShellUITests {
    @Test("Centralized named row height tokens are strictly ordered and meet HIG touch target minimum")
    func rowHeightTokensAndTouchTargets() {
        #expect(DashboardLayoutTokens.columnCount == 12)
        #expect(DashboardLayoutTokens.minimumTouchTarget >= 44)

        let viewerCompact = DashboardLayoutTokens.minimumHeight(for: .compact, mode: .viewer)
        let viewerMedium = DashboardLayoutTokens.minimumHeight(for: .medium, mode: .viewer)
        let viewerTall = DashboardLayoutTokens.minimumHeight(for: .tall, mode: .viewer)
        #expect(viewerCompact > 0 && viewerCompact < viewerMedium && viewerMedium < viewerTall)

        let glanceCompact = DashboardLayoutTokens.minimumHeight(for: .compact, mode: .glance)
        let glanceMedium = DashboardLayoutTokens.minimumHeight(for: .medium, mode: .glance)
        let glanceTall = DashboardLayoutTokens.minimumHeight(for: .tall, mode: .glance)
        #expect(glanceCompact > viewerCompact && glanceMedium > viewerMedium && glanceTall > viewerTall)
        #expect(glanceCompact < glanceMedium && glanceMedium < glanceTall)
    }

    @Test("DashboardSourceBadge exposes exact visible tags and spoken accessibility labels")
    @MainActor
    func sourceBadgeTextAndAccessibility() {
        let builtIn = DashboardSourceBadge(source: .builtIn)
        let local = DashboardSourceBadge(source: .local)
        let published = DashboardSourceBadge(source: .published)

        #expect(builtIn.badgeText == "BUILT-IN" && builtIn.spokenLabel == "Built-in dashboard")
        #expect(local.badgeText == "LOCAL" && local.spokenLabel == "Local dashboard")
        #expect(published.badgeText == "PUB" && published.spokenLabel == "Published dashboard")
    }

    @Test("DashboardWidgetLoadingView announces loading without stale values")
    @MainActor
    func loadingViewAccessibilityDoesNotLeakValues() {
        let loading = DashboardWidgetLoadingView(widgetTitle: "p99 checkout")
        #expect(loading.accessibilitySummary == "p99 checkout, loading")
        #expect(!loading.accessibilitySummary.contains("ms"))
    }

    @Test("DashboardWidgetFailureView classifies retryable, re-enrolment, and validation errors")
    @MainActor
    func failureViewErrorClassification() {
        let serverURL = URL(string: "https://observe.internal:8081")!

        let retryable = DashboardWidgetFailureView(
            error: .serverError(statusCode: 503, message: "Service unavailable"),
            serverURL: serverURL,
            onRetry: {},
            onReenroll: {}
        )
        #expect(retryable.severity == .warning && retryable.actionTitle == "Try again")

        let revoked = DashboardWidgetFailureView(
            error: .unauthorized(statusCode: 401, message: "Token revoked"),
            serverURL: serverURL,
            onRetry: {},
            onReenroll: {}
        )
        #expect(revoked.severity == .critical && revoked.actionTitle == "Re-enrol server")

        let badRequest = DashboardWidgetFailureView(
            error: .badRequest(statusCode: 400, message: "Invalid metric filter"),
            serverURL: serverURL,
            onRetry: {},
            onReenroll: {}
        )
        #expect(badRequest.severity == .warning && badRequest.actionTitle == nil)
    }

    @Test("DashboardWidgetCardShell and state views host cleanly at large Dynamic Type")
    @MainActor
    func hostsCardShellAndStateViewsAtLargeDynamicType() {
        let serverURL = URL(string: "https://observe.internal:8081")!
        let sampleView = VStack(spacing: ObserveSpacing.md) {
            DashboardWidgetCardShell(
                title: "p99 checkout",
                subtitle: "api.latency · p99",
                severity: .warning,
                headerStatus: DashboardWidgetHeaderStatus(
                    label: "Stale",
                    systemImage: "exclamationmark.triangle.fill",
                    severity: .warning,
                    showsSpinner: true
                ),
                staleRefreshError: .unreachable(message: "Timed out"),
                serverURL: serverURL,
                onRetryRefresh: {},
                onReenroll: { _ in },
                content: {
                    DashboardWidgetEmptyView(
                        title: "No samples",
                        subtitle: "No latency points recorded in the last hour."
                    )
                }
            )

            DashboardWidgetCardShell(title: "Latency distribution") {
                DashboardWidgetPlaceholderView(
                    systemImage: "chart.bar.xaxis",
                    badgeText: "SERVER SUPPORT",
                    title: "Needs server support",
                    message: "Distribution histograms require server bucket distribution support."
                )
            }

            DashboardWidgetCardShell(title: "Requests") {
                DashboardWidgetLoadingView(widgetTitle: "Requests")
            }
        }
        .environment(\.dynamicTypeSize, .accessibility5)

        let controller = UIHostingController(rootView: sampleView)
        controller.view.frame = CGRect(x: 0, y: 0, width: 390, height: 900)
        controller.view.layoutIfNeeded()
        let fittedSize = controller.sizeThatFits(in: CGSize(width: 390, height: CGFloat.greatestFiniteMagnitude))
        #expect(fittedSize.width > 0 && fittedSize.height > 0)
    }

    @Test("Loaded widget card header layout stays stable across refresh in viewer and Glance without Refreshing pill")
    @MainActor
    func loadedWidgetCardHeaderStaysStableAcrossRefreshInViewerAndGlance() {
        let configurations: [(mode: DashboardPresentationMode, width: CGFloat)] = [
            (.viewer, 280),
            (.viewer, 360),
            (.glance, 340),
        ]

        for entry in configurations {
            let before = DashboardShellTestHost.measureCard(
                CardShellProbe(mode: entry.mode, width: entry.width, valueText: "42 ms")
            )
            let during = DashboardShellTestHost.measureCard(
                CardShellProbe(mode: entry.mode, width: entry.width, valueText: "42 ms")
            )
            let after = DashboardShellTestHost.measureCard(
                CardShellProbe(mode: entry.mode, width: entry.width, valueText: "45 ms")
            )

            #expect(before.size == during.size && during.size == after.size)
            #expect(
                before.headerStatusLabel == nil && during.headerStatusLabel == nil && after.headerStatusLabel == nil)
        }

        // Control check: adding a transient Refreshing pill wraps the constrained header and increases card height.
        let baseline = DashboardShellTestHost.measureCard(
            CardShellProbe(mode: .viewer, width: 240, valueText: "42 ms")
        )
        let withTransientPill = DashboardShellTestHost.measureCard(
            CardShellProbe(
                mode: .viewer,
                width: 240,
                valueText: "42 ms",
                headerStatus: DashboardWidgetHeaderStatus(label: "Refreshing", severity: .neutral, showsSpinner: true)
            )
        )
        #expect(withTransientPill.size.height > baseline.size.height)
    }

    @Test("Durable header statuses render visibly in DashboardWidgetCardShell")
    @MainActor
    func durableHeaderStatusesRemainVisible() {
        let baseline = DashboardShellTestHost.measureCard(
            CardShellProbe(mode: .viewer, width: 240, valueText: "42 ms")
        )
        let statuses: [DashboardWidgetHeaderStatus] = [
            DashboardWidgetHeaderStatus(
                label: "Stale",
                systemImage: "exclamationmark.triangle.fill",
                severity: .warning,
                showsSpinner: true
            ),
            DashboardWidgetHeaderStatus(
                label: "Warning",
                systemImage: "exclamationmark.triangle.fill",
                severity: .warning
            ),
            DashboardWidgetHeaderStatus(
                label: "Critical",
                systemImage: "exclamationmark.octagon.fill",
                severity: .critical
            ),
            DashboardWidgetHeaderStatus(
                label: "Live",
                systemImage: "dot.radiowaves.left.and.right",
                severity: .healthy
            ),
        ]

        for status in statuses {
            let measured = DashboardShellTestHost.measureCard(
                CardShellProbe(mode: .viewer, width: 240, valueText: "42 ms", headerStatus: status)
            )
            #expect(measured.size.height > baseline.size.height)
            #expect(measured.headerStatusLabel == status.label)
        }
    }
}

private struct CardShellProbe {
    let title: String = "Checkout p99 API latency"
    let subtitle: String? = "api.latency · p99"
    let mode: DashboardPresentationMode
    let width: CGFloat
    let valueText: String
    var headerStatus: DashboardWidgetHeaderStatus?
}

@MainActor
private enum DashboardShellTestHost {
    struct MeasuredCard {
        let size: CGSize
        let headerStatusLabel: String?
    }

    static func measureCard(_ probe: CardShellProbe) -> MeasuredCard {
        let shell = DashboardWidgetCardShell(
            title: probe.title,
            subtitle: probe.subtitle,
            severity: probe.headerStatus?.severity ?? .neutral,
            headerStatus: probe.headerStatus,
            accessibilityValueText: probe.valueText,
            onTap: {},
            content: {
                Text(probe.valueText)
                    .font(ObserveTypography.metricHero)
                    .foregroundStyle(ObserveColors.textPrimary)
            }
        )
        let card = shell.environment(\.dashboardPresentationMode, probe.mode)

        let controller = UIHostingController(rootView: card)
        controller.view.frame = CGRect(x: 0, y: 0, width: probe.width, height: 220)
        controller.view.layoutIfNeeded()

        let size = controller.sizeThatFits(in: CGSize(width: probe.width, height: CGFloat.greatestFiniteMagnitude))
        return MeasuredCard(
            size: size,
            headerStatusLabel: shell.headerStatus?.label
        )
    }
}
