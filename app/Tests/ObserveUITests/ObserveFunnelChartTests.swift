// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import Testing

@Suite("ObserveFunnelChart Models & Accessibility")
struct ObserveFunnelChartTests {
    private func sampleStages() -> [ObserveFunnelStage] {
        [
            ObserveFunnelStage(
                id: "cart",
                ordinal: 1,
                label: "Cart viewed",
                count: 100,
                formattedCount: "100 users",
                barFraction: 1.0,
                stepConversionPercent: nil,
                formattedStepConversion: "—",
                stepDropOffCount: nil,
                stepDropOffPercent: nil,
                formattedStepDelta: nil,
                overallConversionPercent: 100,
                formattedOverallConversion: "100%"
            ),
            ObserveFunnelStage(
                id: "shipping",
                ordinal: 2,
                label: "Shipping entered",
                count: 60,
                formattedCount: "60 users",
                barFraction: 0.6,
                stepConversionPercent: 60,
                formattedStepConversion: "60%",
                stepDropOffCount: 40,
                stepDropOffPercent: 40,
                formattedStepDelta: "-40 users (40% drop)",
                overallConversionPercent: 60,
                formattedOverallConversion: "60%"
            ),
            ObserveFunnelStage(
                id: "paid",
                ordinal: 3,
                label: "Payment succeeded",
                count: 30,
                formattedCount: "30 users",
                barFraction: 0.3,
                stepConversionPercent: 50,
                formattedStepConversion: "50%",
                stepDropOffCount: 30,
                stepDropOffPercent: 50,
                formattedStepDelta: "-30 users (50% drop)",
                overallConversionPercent: 30,
                formattedOverallConversion: "30%"
            ),
        ]
    }

    @Test("Builds complete VoiceOver card summary, per-stage labels/values, and Audio Graphs descriptor")
    @MainActor
    func buildsVoiceOverAndAudioGraphAccessibility() {
        let stages = sampleStages()
        let chart = ObserveFunnelChart(
            stages: stages,
            layout: .vertical,
            endToEndConversionText: "30%",
            accessibilityTitle: "Checkout funnel"
        )
        let model = chart.accessibilityModel()
        let summary = model.makeSummary()
        #expect(summary.contains("Checkout funnel"))
        #expect(summary.contains("3 stages"))
        #expect(summary.contains("end-to-end conversion 30%"))

        #expect(stages[0].accessibilityLabel == "Stage 1: Cart viewed")
        #expect(stages[0].accessibilityValue.contains("100 users"))
        #expect(stages[0].accessibilityValue.contains("100% overall"))

        #expect(stages[1].accessibilityLabel == "Stage 2: Shipping entered")
        #expect(stages[1].accessibilityValue.contains("60 users"))
        #expect(stages[1].accessibilityValue.contains("60% from previous stage"))
        #expect(stages[1].accessibilityValue.contains("-40 users (40% drop)"))
        #expect(stages[1].accessibilityValue.contains("60% overall"))

        let descriptor = chart.makeAccessibilityDescriptor()
        #expect(descriptor.title == "Checkout funnel")
        #expect(descriptor.series.count == 1)
        #expect(descriptor.series[0].dataPoints.count == 3)
    }

    @Test("Compact width always adapts horizontal funnel layout to vertical")
    @MainActor
    func compactWidthForcesVerticalLayout() {
        let horizontalCompact = ObserveFunnelChart(
            stages: sampleStages(),
            layout: .horizontal,
            preferCompactLayout: true,
            accessibilityTitle: "Checkout funnel"
        )
        #expect(horizontalCompact.effectiveLayout == .vertical)

        let horizontalRegular = ObserveFunnelChart(
            stages: sampleStages(),
            layout: .horizontal,
            preferCompactLayout: false,
            accessibilityTitle: "Checkout funnel"
        )
        #expect(horizontalRegular.effectiveLayout == .horizontal)
    }

    private func sampleAnomalousStages() -> [ObserveFunnelStage] {
        [
            ObserveFunnelStage(
                id: "s1", ordinal: 1, label: "Start", count: 100, formattedCount: "100",
                barFraction: 100.0 / 120.0, stepConversionPercent: nil, formattedStepConversion: "—",
                stepDropOffCount: nil, stepDropOffPercent: nil, formattedStepDelta: nil,
                overallConversionPercent: 100, formattedOverallConversion: "100%"
            ),
            ObserveFunnelStage(
                id: "s2", ordinal: 2, label: "Middle", count: 120, formattedCount: "120",
                barFraction: 1.0, stepConversionPercent: 120, formattedStepConversion: "120%",
                stepDropOffCount: -20, stepDropOffPercent: -20, formattedStepDelta: "+20 (+20% gain)",
                overallConversionPercent: 120, formattedOverallConversion: "120%",
                anomalies: [.nonMonotonicIncrease]
            ),
            ObserveFunnelStage(
                id: "s3", ordinal: 3, label: "End", count: nil, formattedCount: "No data",
                barFraction: 0, stepConversionPercent: nil, formattedStepConversion: "—",
                stepDropOffCount: nil, stepDropOffPercent: nil, formattedStepDelta: nil,
                overallConversionPercent: nil, formattedOverallConversion: "—",
                anomalies: [.missingDataGap]
            ),
        ]
    }

    @Test("Anomaly stages announce missing data and non-monotonic warnings in VoiceOver")
    @MainActor
    func anomalyAccessibilityTextIncludesWarnings() {
        let anomalousStages = sampleAnomalousStages()

        #expect(anomalousStages[1].accessibilityValue.contains("120% from previous stage"))
        #expect(anomalousStages[1].accessibilityValue.contains("warning: stage count increased above previous stage"))
        #expect(anomalousStages[2].accessibilityValue.contains("no data"))
        #expect(anomalousStages[2].accessibilityValue.contains("warning: missing stage data"))

        let chart = ObserveFunnelChart(
            stages: anomalousStages,
            anomalyBanner: "1 stage increased above the previous stage; 1 stage missing data.",
            accessibilityTitle: "Onboarding funnel"
        )
        #expect(chart.accessibilityModel().makeSummary().contains("warning:"))
    }

    @Test("Formatting helpers format whole and fractional percentages and counts deterministically")
    func formatsPercentagesAndCounts() {
        #expect(ObserveFunnelFormatting.formatPercent(100) == "100%")
        #expect(ObserveFunnelFormatting.formatPercent(60) == "60%")
        #expect(ObserveFunnelFormatting.formatPercent(33.33) == "33.3%")
        #expect(ObserveFunnelFormatting.formatPercent(120) == "120%")
        #expect(ObserveFunnelFormatting.formatCount(100, unit: "users") == "100 users")
        #expect(ObserveFunnelFormatting.formatCount(42, unit: nil) == "42")
        #expect(ObserveFunnelFormatting.formatCount(12_500, unit: "orders") == "12.5K orders")
    }

    @Test("Audio Graphs omits missing stage counts instead of fabricating zero while keeping category order")
    @MainActor
    func audioGraphOmitsMissingStageCountsWithoutFabricatingZero() throws {
        let stages: [ObserveFunnelStage] = [
            ObserveFunnelStage(
                id: "cart", ordinal: 1, label: "Cart viewed", count: 100, formattedCount: "100",
                barFraction: 1.0, stepConversionPercent: nil, formattedStepConversion: "—",
                stepDropOffCount: nil, stepDropOffPercent: nil, formattedStepDelta: nil,
                overallConversionPercent: 100, formattedOverallConversion: "100%"
            ),
            ObserveFunnelStage(
                id: "shipping", ordinal: 2, label: "Shipping entered", count: nil, formattedCount: "No data",
                barFraction: 0, stepConversionPercent: nil, formattedStepConversion: "—",
                stepDropOffCount: nil, stepDropOffPercent: nil, formattedStepDelta: nil,
                overallConversionPercent: nil, formattedOverallConversion: "—",
                anomalies: [.missingDataGap]
            ),
            ObserveFunnelStage(
                id: "paid", ordinal: 3, label: "Payment succeeded", count: 30, formattedCount: "30",
                barFraction: 0.3, stepConversionPercent: nil, formattedStepConversion: "—",
                stepDropOffCount: nil, stepDropOffPercent: nil, formattedStepDelta: nil,
                overallConversionPercent: 30, formattedOverallConversion: "30%",
                anomalies: [.missingDataGap]
            ),
        ]

        let chart = ObserveFunnelChart(
            stages: stages,
            endToEndConversionText: "30%",
            accessibilityTitle: "Checkout funnel"
        )
        let descriptor = chart.makeAccessibilityDescriptor()
        let xAxis = try #require(descriptor.xAxis as? AXCategoricalDataAxisDescriptor)
        #expect(xAxis.categoryOrder == ["Cart viewed", "Shipping entered", "Payment succeeded"])

        let series = try #require(descriptor.series.first)
        #expect(series.dataPoints.count == 2)
        #expect(series.dataPoints[0].label?.contains("Cart viewed") == true)
        #expect(series.dataPoints[0].yValue?.__number == 100)
        #expect(series.dataPoints[1].label?.contains("Payment succeeded") == true)
        #expect(series.dataPoints[1].yValue?.__number == 30)
        #expect(stages[1].accessibilityValue.contains("no data"))
    }
}
