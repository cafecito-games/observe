// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Funnel Widget Anomaly & Gap Presentation")
struct FunnelWidgetAnomalyPresentationTests {
    private func makeWidget(unit: String? = "users") -> DashboardWidget {
        let steps = (0..<3).map { index in
            DashboardFunnelStep(id: "stage_\(index + 1)", label: "Stage \(index + 1)", query: "q_\(index + 1)")
        }
        return DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0),
            kind: .known(.funnel),
            title: "Checkout funnel",
            unit: unit,
            steps: steps
        )
    }

    private func makeDocument(widget: DashboardWidget) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "checkout",
            title: "Checkout",
            sections: [
                DashboardSection(
                    id: "conversion", title: "Conversion", rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }

    private func makeFunnelData(values: [Double?], unit: String? = "users") -> DashboardFunnelWidgetData {
        let labels = ["Cart viewed", "Shipping entered", "Payment succeeded"]
        let stages = values.enumerated().map { index, value in
            DashboardFunnelStageResult(
                stageID: "stage_\(index + 1)",
                label: labels[index],
                formulaName: "funnel_stage_\(index + 1)",
                effectiveAggregation: .sum,
                formulaResult: BatchFormulaResult(
                    name: "funnel_stage_\(index + 1)",
                    output: .scalar,
                    series: [BatchMetricSeries(value: value)]
                )
            )
        }
        return DashboardFunnelWidgetData(
            from: Date(timeIntervalSince1970: 1_700_000_000),
            to: Date(timeIntervalSince1970: 1_700_003_600),
            step: 60,
            unit: unit,
            stages: stages
        )
    }

    @Test("All-gap funnel returns explicit empty state")
    func allGapFunnelReturnsEmptyState() {
        let widget = makeWidget()
        let document = makeDocument(widget: widget)
        let data = makeFunnelData(values: [nil, nil, nil])

        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget, document: document, widgetPlan: nil, data: .funnel(data)
        )
        guard case .empty(let title, let subtitle) = outcome else {
            Issue.record("Expected empty outcome for all-gap funnel, got \(outcome)")
            return
        }
        #expect(title == "No funnel data")
        #expect(subtitle == "No matching stage counts in this time range.")
    }

    @Test("Partial gap flags affected stages without fabricating zeros")
    func partialGapFlagsMissingDataWithoutFabricatingZero() {
        let widget = makeWidget()
        let document = makeDocument(widget: widget)
        let data = makeFunnelData(values: [100, nil, 30])

        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget, document: document, widgetPlan: nil, data: .funnel(data)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation with gap warnings, got \(outcome)")
            return
        }

        #expect(model.severity == .warning && model.anomalyBanner != nil)
        #expect(model.stages[1].count == nil && model.stages[1].formattedCount == "No data")
        #expect(model.stages[1].anomalies.contains(.missingDataGap))
        #expect(model.stages[2].stepConversionPercent == nil && model.stages[2].overallConversionPercent == 30.0)
        #expect(model.stages[2].anomalies.contains(.missingDataGap))
    }

    @Test("Zero stage-1 and zero intermediate denominators flag zeroDenominator without dividing by zero")
    func zeroDenominatorsFlagWithoutDivisionByZero() {
        let widget = makeWidget()
        let document = makeDocument(widget: widget)

        let zeroBaselineOutcome = FunnelWidgetPresentationBuilder.build(
            widget: widget, document: document, widgetPlan: nil, data: .funnel(makeFunnelData(values: [0, 10, 5]))
        )
        guard case .loaded(let baselineModel) = zeroBaselineOutcome else {
            Issue.record("Expected loaded presentation for zero stage-1 denominator")
            return
        }
        #expect(baselineModel.severity == .warning)
        #expect(baselineModel.stages[0].overallConversionPercent == nil)
        #expect(baselineModel.stages[0].anomalies.contains(.zeroDenominator))
        #expect(baselineModel.stages[1].stepConversionPercent == nil)
        #expect(baselineModel.stages[1].overallConversionPercent == nil)
        #expect(baselineModel.stages[1].anomalies.contains(.zeroDenominator))
        #expect(baselineModel.stages[1].anomalies.contains(.nonMonotonicIncrease))

        let zeroMiddleOutcome = FunnelWidgetPresentationBuilder.build(
            widget: widget, document: document, widgetPlan: nil, data: .funnel(makeFunnelData(values: [100, 0, 10]))
        )
        guard case .loaded(let middleModel) = zeroMiddleOutcome else {
            Issue.record("Expected loaded presentation for zero intermediate denominator")
            return
        }
        #expect(middleModel.severity == .warning)
        #expect(middleModel.stages[1].stepConversionPercent == 0.0)
        #expect(middleModel.stages[2].stepConversionPercent == nil)
        #expect(middleModel.stages[2].overallConversionPercent == 10.0)
        #expect(middleModel.stages[2].anomalies.contains(.zeroDenominator))
        #expect(middleModel.stages[2].anomalies.contains(.nonMonotonicIncrease))
    }

    @Test("Non-monotonic increase [100, 120, 60] preserves order, scales bars to max, and flags warning unclamped")
    func nonMonotonicIncreasePreservesOrderAndUnclampedRatios() {
        let widget = makeWidget(unit: nil)
        let document = makeDocument(widget: widget)
        let data = makeFunnelData(values: [100, 120, 60], unit: nil)

        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget, document: document, widgetPlan: nil, data: .funnel(data)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded presentation for non-monotonic increase, got \(outcome)")
            return
        }

        #expect(model.severity == .warning)
        #expect(model.anomalyBanner?.contains("increased above the prior stage") == true)
        #expect(model.stages.map(\.count) == [100, 120, 60])
        #expect(abs(model.stages[0].barFraction - (100.0 / 120.0)) < 0.0001)
        #expect(model.stages[1].barFraction == 1.0 && model.stages[2].barFraction == 0.5)
        #expect(model.stages[1].stepConversionPercent == 120.0 && model.stages[1].formattedStepConversion == "120%")
        #expect(model.stages[1].stepDropOffCount == -20.0 && model.stages[1].formattedStepDelta == "+20 (+20% gain)")
        #expect(
            model.stages[1].overallConversionPercent == 120.0 && model.stages[1].formattedOverallConversion == "120%")
        #expect(model.stages[1].anomalies == [.nonMonotonicIncrease])
        #expect(model.stages[2].stepConversionPercent == 50.0 && model.stages[2].overallConversionPercent == 60.0)
        #expect(model.stages[2].anomalies.isEmpty)
    }
}
