// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI
import Testing
import UIKit

@testable import ObserveUI

@Suite("ObserveUI Filter Sheet Row & Layout Hosting", .serialized)
@MainActor
struct ObserveFilterRowAndLayoutTests {
    private struct HostingConfiguration {
        let scheme: ColorScheme
        let contrast: ColorSchemeContrast
        let dynamicTypeSize: DynamicTypeSize
        let width: CGFloat
    }

    @Test("Filter rows synthesize VoiceOver metadata and support interactive and static modes")
    func filterRowInteractiveAndStaticAccessibility() {
        var toggleCount = 0
        let checkedRow = ObserveFilterRow(
            title: "Errors only",
            subtitle: "Any transaction or child span failed",
            countText: "3",
            accessory: .checkmark(isSelected: true),
            action: { toggleCount += 1 }
        )
        #expect(checkedRow.isRenderable)
        #expect(checkedRow.isInteractive)
        #expect(checkedRow.isSelectedForAccessibility)
        #expect(checkedRow.resolvedAccessibilityLabel == "Errors only")
        #expect(checkedRow.resolvedAccessibilityValue == "Any transaction or child span failed, 3")
        checkedRow.performAction()
        #expect(toggleCount == 1)

        let navigationLabelRow = ObserveFilterRow(
            title: "Service",
            value: "checkout-api",
            countText: "18",
            isValueMonospaced: true,
            accessory: .disclosure
        )
        #expect(navigationLabelRow.isRenderable)
        #expect(!navigationLabelRow.isInteractive)
        #expect(!navigationLabelRow.isSelectedForAccessibility)
        #expect(navigationLabelRow.resolvedAccessibilityValue == "checkout-api, 18")
    }

    @Test("Disabled, loading, and empty filter rows fail closed without firing actions")
    func filterRowFailClosedStates() {
        var capturedFailures: [String] = []
        ObserveFilterDiagnostics.onAssertionFailure = { message in
            capturedFailures.append(message)
        }
        defer { ObserveFilterDiagnostics.onAssertionFailure = nil }

        var blockedCount = 0
        let disabledRow = ObserveFilterRow(
            title: "Release",
            value: "Unavailable",
            isDisabled: true,
            action: { blockedCount += 1 }
        )
        let loadingRow = ObserveFilterRow(
            title: "Environment",
            value: "Fetching facets…",
            isLoading: true,
            action: { blockedCount += 1 }
        )
        let emptyRow = ObserveFilterRow(title: "   ", action: { blockedCount += 1 })

        disabledRow.performAction()
        loadingRow.performAction()
        emptyRow.performAction()

        #expect(blockedCount == 0)
        #expect(loadingRow.resolvedAccessibilityValue == "Fetching facets…, Loading")
        #expect(!emptyRow.isRenderable)
        #expect(capturedFailures.count == 1)
    }

    @Test("Filter row contrast resolution upgrades secondary and muted tones under increased contrast")
    func filterRowContrastStyles() {
        let row = ObserveFilterRow(title: "Service", value: "checkout-api", accessory: .add)
        let standard = row.resolveStyle(contrast: .standard)
        let increased = row.resolveStyle(contrast: .increased)

        #expect(standard.valueColor == ObserveColors.textSecondary)
        #expect(increased.valueColor == ObserveColors.textPrimary)
        #expect(standard.subtitleColor == ObserveColors.textMuted)
        #expect(increased.subtitleColor == ObserveColors.textSecondary)
        #expect(standard.accessoryColor == ObserveColors.accentText)
        #expect(increased.accessoryColor == ObserveColors.accent)
    }

    @Test("Search field, overflowing chip rail, and filter rows host cleanly across appearances and Dynamic Type")
    func hostingLayoutAcrossAppearancesWidthsAndDynamicType() {
        let configurations = [
            HostingConfiguration(scheme: .dark, contrast: .standard, dynamicTypeSize: .large, width: 390),
            HostingConfiguration(scheme: .light, contrast: .standard, dynamicTypeSize: .large, width: 390),
            HostingConfiguration(scheme: .dark, contrast: .increased, dynamicTypeSize: .accessibility5, width: 320),
            HostingConfiguration(scheme: .light, contrast: .increased, dynamicTypeSize: .accessibility5, width: 820),
        ]

        for config in configurations {
            let fitted = measureCompositeHeight(for: config)
            #expect(fitted.width > 0)
            #expect(fitted.width <= config.width + 1)
            #expect(fitted.height > 0)
        }

        let standardRowHeight = measureLongRowHeight(dynamicTypeSize: .large, width: 320)
        let accessibilityRowHeight = measureLongRowHeight(dynamicTypeSize: .accessibility5, width: 320)

        #expect(standardRowHeight >= ObserveFilterMetrics.minimumTouchTarget)
        #expect(accessibilityRowHeight > standardRowHeight)
    }

    private func measureCompositeHeight(for config: HostingConfiguration) -> CGSize {
        let view = makeCompositeFilterStack()
            .padding(.horizontal, ObserveSpacing.xl)
            .preferredColorScheme(config.scheme)
            .environment(\.dynamicTypeSize, config.dynamicTypeSize)

        let controller = UIHostingController(rootView: view)
        controller.overrideUserInterfaceStyle = config.scheme == .dark ? .dark : .light
        controller.view.frame = CGRect(x: 0, y: 0, width: config.width, height: 1_200)
        controller.view.layoutIfNeeded()
        return controller.sizeThatFits(
            in: CGSize(width: config.width, height: CGFloat.greatestFiniteMagnitude)
        )
    }

    private func measureLongRowHeight(dynamicTypeSize: DynamicTypeSize, width: CGFloat) -> CGFloat {
        let row = ObserveFilterRow(
            title: "Service and deployment environment scope",
            value: "very-long-checkout-payment-orchestration-service-eu-west-1",
            subtitle: "Matches any distributed trace containing a span from this service",
            countText: "1,284",
            isValueMonospaced: true,
            accessory: .disclosure
        )
        .environment(\.dynamicTypeSize, dynamicTypeSize)

        let controller = UIHostingController(rootView: row)
        return controller.sizeThatFits(in: CGSize(width: width, height: CGFloat.greatestFiniteMagnitude)).height
    }

    @ViewBuilder
    private func makeCompositeFilterStack() -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            ObserveTelemetrySearchField(
                text: .constant("POST /checkout/confirm/international-payment-processing"),
                prompt: "Search transaction names…",
                validation: .invalid(message: "Query contains an unsupported wildcard syntax"),
                accessibilityLabel: "Search transaction names"
            )

            ObserveFilterChipRail(bleedsToHorizontalEdges: true, accessibilityLabel: "Active trace filters") {
                ObserveFilterChip.toggle("error", isSelected: true, selectedTone: .severity(.critical)) {}
                ObserveFilterChip.toggle("warn", isSelected: true, selectedTone: .severity(.warning)) {}
                ObserveFilterChip.toggle("info", isSelected: false, selectedTone: .accent) {}
                ObserveFilterChip.removable(
                    "errors",
                    tone: .severity(.critical),
                    isMonospaced: false,
                    removeAccessibilityLabel: "Remove filter errors only",
                    onRemove: {}
                )
                ObserveFilterChip.removable(
                    "service=very-long-checkout-payment-orchestration-service-eu-west-1",
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter service equals very long checkout service",
                    onRemove: {}
                )
                ObserveFilterChip.removable(
                    "env=production-eu-central-1",
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter environment equals production",
                    onRemove: {}
                )
                ObserveFilterChip.addFilter("Filter", accessibilityLabel: "Add filter") {}
                ObserveFilterChip.clear("Clear", style: .inlineText) {}
            }

            ObserveFilterRow(
                title: "Service and deployment environment scope",
                value: "very-long-checkout-payment-orchestration-service-eu-west-1",
                subtitle: "Matches any distributed trace containing a span from this service",
                countText: "1,284",
                isValueMonospaced: true,
                accessory: .checkmark(isSelected: true),
                action: {}
            )

            ObserveFilterRow(
                title: "Add tag filter",
                subtitle: "Region, route, customer tier…",
                accessory: .add,
                action: {}
            )
        }
    }
}
