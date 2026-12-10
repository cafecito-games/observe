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
        #expect(viewerCompact > 0)
        #expect(viewerCompact < viewerMedium)
        #expect(viewerMedium < viewerTall)

        let glanceCompact = DashboardLayoutTokens.minimumHeight(for: .compact, mode: .glance)
        let glanceMedium = DashboardLayoutTokens.minimumHeight(for: .medium, mode: .glance)
        let glanceTall = DashboardLayoutTokens.minimumHeight(for: .tall, mode: .glance)
        #expect(glanceCompact > viewerCompact)
        #expect(glanceMedium > viewerMedium)
        #expect(glanceTall > viewerTall)
        #expect(glanceCompact < glanceMedium)
        #expect(glanceMedium < glanceTall)
    }

    @Test("DashboardSourceBadge exposes exact visible tags and spoken accessibility labels")
    @MainActor
    func sourceBadgeTextAndAccessibility() {
        let builtIn = DashboardSourceBadge(source: .builtIn)
        let local = DashboardSourceBadge(source: .local)
        let published = DashboardSourceBadge(source: .published)

        #expect(builtIn.badgeText == "BUILT-IN")
        #expect(builtIn.spokenLabel == "Built-in dashboard")

        #expect(local.badgeText == "LOCAL")
        #expect(local.spokenLabel == "Local dashboard")

        #expect(published.badgeText == "PUB")
        #expect(published.spokenLabel == "Published dashboard")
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
        #expect(retryable.severity == .warning)
        #expect(retryable.actionTitle == "Try again")

        let revoked = DashboardWidgetFailureView(
            error: .unauthorized(statusCode: 401, message: "Token revoked"),
            serverURL: serverURL,
            onRetry: {},
            onReenroll: {}
        )
        #expect(revoked.severity == .critical)
        #expect(revoked.actionTitle == "Re-enrol server")

        let badRequest = DashboardWidgetFailureView(
            error: .badRequest(statusCode: 400, message: "Invalid metric filter"),
            serverURL: serverURL,
            onRetry: {},
            onReenroll: {}
        )
        #expect(badRequest.severity == .warning)
        #expect(badRequest.actionTitle == nil)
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
                headerStatus: DashboardWidgetHeaderStatus(label: "Refreshing", showsSpinner: true),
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
        #expect(fittedSize.width > 0)
        #expect(fittedSize.height > 0)
    }
}
