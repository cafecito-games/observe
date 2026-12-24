// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("ObservePieChart Models, Formatting, Accessibility & Layout")
struct ObservePieChartTests {
    private static let posix = Locale(identifier: "en_US_POSIX")

    private struct LayoutVariant {
        let style: ObservePieStyle
        let labelMode: ObservePieLabelMode
        let showTotal: Bool
        let sizeClass: UserInterfaceSizeClass
    }

    private static func sampleSlices() -> [ObservePieSlice] {
        [
            ObservePieSlice(
                id: "2xx",
                rank: 1,
                label: "2xx",
                value: 60,
                share: 0.60,
                formattedValue: "60",
                formattedPercentage: "60%",
                paletteIndex: 0
            ),
            ObservePieSlice(
                id: "3xx",
                rank: 2,
                label: "3xx",
                value: 25,
                share: 0.25,
                formattedValue: "25",
                formattedPercentage: "25%",
                paletteIndex: 1
            ),
            ObservePieSlice(
                id: "__observe_pie_other__",
                rank: 3,
                label: "Other",
                value: 15,
                share: 0.15,
                formattedValue: "15",
                formattedPercentage: "15%",
                isOther: true,
                groupedCount: 2,
                paletteIndex: 2
            ),
        ]
    }

    @Test("Formats whole, fractional, and tiny positive percentages accurately")
    func percentageFormatting() {
        #expect(ObservePieFormatting.formatPercentage(share: 0.60, locale: Self.posix) == "60%")
        #expect(ObservePieFormatting.formatPercentage(share: 0.25, locale: Self.posix) == "25%")
        #expect(ObservePieFormatting.formatPercentage(share: 0.15, locale: Self.posix) == "15%")
        #expect(ObservePieFormatting.formatPercentage(share: 1.0, locale: Self.posix) == "100%")
        #expect(ObservePieFormatting.formatPercentage(share: 1.0 / 3.0, locale: Self.posix) == "33.3%")
        #expect(ObservePieFormatting.formatPercentage(share: 0.125, locale: Self.posix) == "12.5%")
        #expect(ObservePieFormatting.formatPercentage(share: 0.0005, locale: Self.posix) == "<0.1%")
        #expect(ObservePieFormatting.formatPercentage(share: 0.00001, locale: Self.posix) == "<0.1%")
        #expect(ObservePieFormatting.formatPercentage(share: 0.0, locale: Self.posix) == "0%")
        #expect(ObservePieFormatting.formatPercentage(share: .nan, locale: Self.posix) == "0%")
    }

    @Test("Slice annotation modes and VoiceOver + Audio Graphs AXChartDescriptor model")
    func accessibilityModelAndAnnotations() {
        let slices = Self.sampleSlices()

        #expect(slices[0].annotationText(for: .percent) == "60%")
        #expect(slices[0].annotationText(for: .value) == "60")
        #expect(slices[0].annotationText(for: .both) == "60% (60)")
        #expect(slices[0].annotationText(for: .none) == nil)
        #expect(slices[2].accessibilitySummary == "Rank 3, Other (2 groups): 15%, 15")

        let model = ObservePieAccessibilityModel(
            title: "HTTP status classes",
            style: .donut,
            slices: slices,
            total: 100,
            formattedTotal: "100",
            unit: .count,
            locale: Self.posix
        )
        let summary = model.makeSummary()
        #expect(summary.contains("HTTP status classes"))
        #expect(summary.contains("donut chart"))
        #expect(summary.contains("3 slices"))
        #expect(summary.contains("total 100"))
        #expect(summary.contains("2xx at 60%"))
        #expect(summary.contains("Other at 15%"))

        let descriptor = model.makeChartDescriptor()
        #expect(descriptor.title == "HTTP status classes")
        #expect(descriptor.series.count == 1)
        #expect(descriptor.series[0].dataPoints.count == 3)
        let categoricalAxis = descriptor.xAxis as? AXCategoricalDataAxisDescriptor
        #expect(categoricalAxis?.categoryOrder == ["2xx", "3xx", "Other"])
        #expect(descriptor.series[0].dataPoints[0].yValue?.__number == 60)
        #expect(descriptor.series[0].dataPoints[0].label == "Rank 1, 2xx: 60%, 60")
        #expect(descriptor.series[0].dataPoints[2].yValue?.__number == 15)
        #expect(descriptor.series[0].dataPoints[2].label == "Rank 3, Other (2 groups): 15%, 15")

        let bridge = ObservePieAXBridge(model: model)
        #expect(bridge.makeChartDescriptor().title == "HTTP status classes")
    }

    @Test("ObservePieChart hosts cleanly in compact and regular layouts for pie and donut variants")
    @MainActor
    func hostsCleanlyInCompactAndRegularLayouts() {
        let slices = Self.sampleSlices()
        let variants: [LayoutVariant] = [
            LayoutVariant(style: .pie, labelMode: .percent, showTotal: false, sizeClass: .compact),
            LayoutVariant(style: .pie, labelMode: .value, showTotal: false, sizeClass: .regular),
            LayoutVariant(style: .donut, labelMode: .both, showTotal: true, sizeClass: .compact),
            LayoutVariant(style: .donut, labelMode: .none, showTotal: true, sizeClass: .regular),
        ]

        for variant in variants {
            let chart = ObservePieChart(
                slices: slices,
                style: variant.style,
                labelMode: variant.labelMode,
                showTotal: variant.showTotal,
                total: 100,
                formattedTotal: "100",
                unit: .count,
                accessibilityTitle: "HTTP status classes"
            )
            let descriptor = chart.makeAccessibilityDescriptor(locale: Self.posix)
            #expect(descriptor.series.first?.dataPoints.count == 3)

            let width: CGFloat = variant.sizeClass == .regular ? 520 : 320
            let controller = UIHostingController(
                rootView: chart.environment(\.horizontalSizeClass, variant.sizeClass)
            )
            controller.view.frame = CGRect(x: 0, y: 0, width: width, height: 340)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            let fit = controller.sizeThatFits(in: CGSize(width: width, height: 1_000))
            #expect(fit.height > 0)
        }
    }
}
