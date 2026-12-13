// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI
import Testing
import UIKit

@testable import ObserveUI

@Suite("ObserveStatusGrid Primitive & Accessibility")
struct ObserveStatusGridTests {
    private struct HostingVariant {
        let sizeClass: UserInterfaceSizeClass
        let mode: DashboardPresentationMode
        let frameSize: CGSize
    }

    @Test("All four status states expose distinct non-color icons, text labels, severities, and sort ranks")
    func statusStatesHaveDistinctIconsLabelsAndOrder() {
        let states = ObserveStatusGridState.allCases
        #expect(states.count == 4)
        #expect(Set(states.map(\.label)).count == 4)
        #expect(Set(states.map(\.systemImage)).count == 4)
        #expect(Set(states.map(\.severitySortRank)).count == 4)

        #expect(ObserveStatusGridState.healthy.label == "Healthy")
        #expect(ObserveStatusGridState.healthy.systemImage == "checkmark.circle.fill")
        #expect(ObserveStatusGridState.healthy.severity == .healthy)

        #expect(ObserveStatusGridState.degraded.label == "Degraded")
        #expect(ObserveStatusGridState.degraded.systemImage == "exclamationmark.triangle.fill")
        #expect(ObserveStatusGridState.degraded.severity == .warning)

        #expect(ObserveStatusGridState.failed.label == "Failed")
        #expect(ObserveStatusGridState.failed.systemImage == "xmark.octagon.fill")
        #expect(ObserveStatusGridState.failed.severity == .critical)

        #expect(ObserveStatusGridState.unknown.label == "Unknown")
        #expect(ObserveStatusGridState.unknown.systemImage == "questionmark.circle.fill")
        #expect(ObserveStatusGridState.unknown.severity == .neutral)

        let sortedByUrgency = states.sorted { $0.severitySortRank < $1.severitySortRank }
        #expect(sortedByUrgency == [.failed, .degraded, .unknown, .healthy])
    }

    @Test("Responsive layout computes 2 columns in compact, 3-6 in regular viewer, and 3-4 in Glance")
    func layoutColumnCalculationAdaptsToSizeClassAndMode() {
        #expect(ObserveStatusGridLayout.columnCount(isCompact: true, isGlance: false, availableWidth: 340) == 2)
        #expect(ObserveStatusGridLayout.columnCount(isCompact: true, isGlance: false, availableWidth: 1000) == 2)

        #expect(ObserveStatusGridLayout.columnCount(isCompact: false, isGlance: false, availableWidth: 420) == 3)
        #expect(ObserveStatusGridLayout.columnCount(isCompact: false, isGlance: false, availableWidth: 660) == 4)
        #expect(ObserveStatusGridLayout.columnCount(isCompact: false, isGlance: false, availableWidth: 1200) == 6)

        #expect(ObserveStatusGridLayout.columnCount(isCompact: false, isGlance: true, availableWidth: 600) == 3)
        #expect(ObserveStatusGridLayout.columnCount(isCompact: false, isGlance: true, availableWidth: 1100) == 4)
    }

    @Test("Summary headlines, partial-coverage disclosure, and card severity escalation are exact")
    func summaryAndSeverityEscalation() {
        let cappedSummary = ObserveStatusGridSummary(
            healthyCount: 1, degradedCount: 0, failedCount: 1, unknownCount: 1,
            displayedCount: 3, discoveredCount: 5, isPartialCoverage: true, hasHiddenUnhealthy: true
        )
        #expect(cappedSummary.headlineText == "1 of 3 shown healthy")
        #expect(cappedSummary.omittedCount == 2)
        #expect(cappedSummary.partialCoverageText == "Partial coverage · showing 3 of 5")
        #expect(cappedSummary.cardSeverity == .critical)

        let hiddenUnhealthyOnly = ObserveStatusGridSummary(
            healthyCount: 2, degradedCount: 0, failedCount: 0, unknownCount: 0,
            displayedCount: 2, discoveredCount: 4, isPartialCoverage: true, hasHiddenUnhealthy: true
        )
        #expect(hiddenUnhealthyOnly.cardSeverity == .warning)

        let allHealthyPartial = ObserveStatusGridSummary(
            healthyCount: 2, degradedCount: 0, failedCount: 0, unknownCount: 0,
            displayedCount: 2, discoveredCount: 4, isPartialCoverage: true, hasHiddenUnhealthy: false
        )
        #expect(allHealthyPartial.cardSeverity == .neutral)
    }

    @Test("Accessibility model builds summary announcements, tile labels, and interactive hints")
    func accessibilityModelLabelsAndHints() {
        let tiles = [
            ObserveStatusGridTile(
                id: "host-a", label: "web-01", status: .healthy, formattedValue: "42%",
                ageText: "20s ago", drilldownLabels: ["server_id": "web-01"]
            ),
            ObserveStatusGridTile(
                id: "host-c", label: "web-03", status: .unknown, formattedValue: "35%",
                ageText: "Stale · 12m ago", isStale: true, drilldownLabels: ["server_id": "web-03"]
            ),
        ]
        let summary = ObserveStatusGridSummary(
            healthyCount: 1, degradedCount: 0, failedCount: 1, unknownCount: 1,
            displayedCount: 3, discoveredCount: 5, isPartialCoverage: true, hasHiddenUnhealthy: true
        )
        let model = ObserveStatusGridModel(title: "Fleet CPU", summary: summary, tiles: tiles, showsTileValues: true)

        let interactiveAX = ObserveStatusGridAccessibilityModel(model: model, isInteractive: true)
        #expect(interactiveAX.summaryLabel.contains("1 of 3 shown healthy"))
        #expect(interactiveAX.summaryLabel.contains("1 failed"))
        #expect(interactiveAX.summaryLabel.contains("1 unknown"))
        #expect(interactiveAX.summaryLabel.contains("Partial coverage · showing 3 of 5"))
        #expect(interactiveAX.summaryLabel.contains("omitted unhealthy"))
        #expect(interactiveAX.tileHint(for: tiles[0]) == "Opens metric explorer for web-01.")
        #expect(tiles[0].accessibilityLabel == "web-01, Healthy, 42%, 20s ago")
        #expect(tiles[1].accessibilityLabel == "web-03, Unknown, 35%, Stale · 12m ago")

        let glanceAX = ObserveStatusGridAccessibilityModel(model: model, isInteractive: false)
        #expect(glanceAX.tileHint(for: tiles[0]) == nil)
    }

    @Test("ObserveStatusGridView hosts cleanly in compact, regular viewer, and Glance modes")
    @MainActor
    func statusGridViewHostsAcrossModesAndSizeClasses() {
        let summary = ObserveStatusGridSummary(
            healthyCount: 2, degradedCount: 0, failedCount: 1, unknownCount: 1,
            displayedCount: 4, discoveredCount: 6, isPartialCoverage: true, hasHiddenUnhealthy: true
        )
        let tiles = [
            ObserveStatusGridTile(
                id: "1", label: "api-01", status: .healthy, formattedValue: "40%", ageText: "10s ago"),
            ObserveStatusGridTile(
                id: "2", label: "api-02", status: .healthy, formattedValue: "52%", ageText: "10s ago"),
            ObserveStatusGridTile(id: "3", label: "api-03", status: .failed, formattedValue: "98%", ageText: "10s ago"),
            ObserveStatusGridTile(
                id: "4", label: "api-04", status: .unknown, ageText: "Stale · 8m ago", isStale: true
            ),
        ]
        let model = ObserveStatusGridModel(title: "Fleet CPU", summary: summary, tiles: tiles, showsTileValues: true)

        let variants: [HostingVariant] = [
            HostingVariant(sizeClass: .compact, mode: .viewer, frameSize: CGSize(width: 360, height: 420)),
            HostingVariant(sizeClass: .regular, mode: .viewer, frameSize: CGSize(width: 900, height: 420)),
            HostingVariant(sizeClass: .regular, mode: .glance, frameSize: CGSize(width: 1100, height: 500)),
        ]

        for variant in variants {
            let controller = UIHostingController(
                rootView: ObserveStatusGridView(
                    model: model,
                    onSelectTile: variant.mode == .viewer ? { _ in } : nil
                )
                .environment(\.horizontalSizeClass, variant.sizeClass)
                .environment(\.dashboardPresentationMode, variant.mode)
            )
            controller.view.frame = CGRect(origin: .zero, size: variant.frameSize)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            #expect(controller.view.bounds.size == variant.frameSize)
        }
    }
}
