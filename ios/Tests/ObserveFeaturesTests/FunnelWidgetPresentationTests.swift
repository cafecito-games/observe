// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Funnel Widget Presentation Builder")
struct FunnelWidgetPresentationTests {
    private static let start = Date(timeIntervalSince1970: 1_700_000_000)
    private static let end = Date(timeIntervalSince1970: 1_700_003_600)

    private func makeWidget(
        unit: String? = "users",
        layout: DashboardFunnelLayout = .vertical,
        stepCount: Int = 3
    ) -> DashboardWidget {
        let steps = (0..<stepCount).map { index in
            DashboardFunnelStep(
                id: "stage_\(index + 1)",
                label: "Stage \(index + 1)",
                query: "q_\(index + 1)"
            )
        }
        return DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0),
            kind: .known(.funnel),
            title: "Checkout funnel",
            unit: unit,
            steps: steps,
            funnelLayout: layout
        )
    }

    private func makeDocument(widget: DashboardWidget) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "checkout",
            title: "Checkout",
            sections: [
                DashboardSection(
                    id: "conversion",
                    title: "Conversion",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }

    private func makeFunnelData(
        values: [Double?],
        labels: [String] = ["Cart viewed", "Shipping entered", "Payment succeeded"],
        unit: String? = "users",
        layout: DashboardFunnelLayout = .vertical
    ) -> DashboardFunnelWidgetData {
        let stages = values.enumerated().map { index, value in
            let series: [BatchMetricSeries] = [BatchMetricSeries(value: value)]
            let result = BatchFormulaResult(
                name: "funnel_stage_\(index + 1)",
                output: .scalar,
                series: series
            )
            return DashboardFunnelStageResult(
                stageID: "stage_\(index + 1)",
                label: index < labels.count ? labels[index] : "Stage \(index + 1)",
                formulaName: "funnel_stage_\(index + 1)",
                effectiveAggregation: .sum,
                formulaResult: result
            )
        }
        return DashboardFunnelWidgetData(
            from: Self.start,
            to: Self.end,
            step: 60,
            unit: unit,
            layout: layout,
            stages: stages
        )
    }

    @Test("Computes exact step conversion, drop-off, and overall conversion for [100, 60, 30]")
    func computesStandardThreeStageFunnelMath() {
        let widget = makeWidget(unit: "users")
        let document = makeDocument(widget: widget)
        let data = makeFunnelData(values: [100, 60, 30])

        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget, document: document, widgetPlan: nil, data: .funnel(data)
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded funnel presentation, got \(outcome)")
            return
        }

        #expect(model.stages.count == 3 && model.severity == .neutral && model.anomalyBanner == nil)
        #expect(model.endToEndConversionText == "30%")

        let stage1 = model.stages[0]
        #expect(stage1.count == 100 && stage1.formattedCount == "100 users" && stage1.barFraction == 1.0)
        #expect(stage1.stepConversionPercent == nil && stage1.formattedStepConversion == "—")
        #expect(stage1.overallConversionPercent == 100.0 && stage1.formattedOverallConversion == "100%")
        #expect(stage1.anomalies.isEmpty)

        let stage2 = model.stages[1]
        #expect(stage2.count == 60 && stage2.barFraction == 0.6 && stage2.stepConversionPercent == 60.0)
        #expect(stage2.formattedStepConversion == "60%" && stage2.stepDropOffCount == 40.0)
        #expect(stage2.stepDropOffPercent == 40.0 && stage2.formattedStepDelta == "-40 users (40% drop)")
        #expect(stage2.overallConversionPercent == 60.0 && stage2.formattedOverallConversion == "60%")
        #expect(stage2.anomalies.isEmpty)

        let stage3 = model.stages[2]
        #expect(stage3.count == 30 && stage3.barFraction == 0.3 && stage3.stepConversionPercent == 50.0)
        #expect(stage3.formattedStepConversion == "50%" && stage3.stepDropOffCount == 30.0)
        #expect(stage3.stepDropOffPercent == 50.0 && stage3.formattedStepDelta == "-30 users (50% drop)")
        #expect(stage3.overallConversionPercent == 30.0 && stage3.formattedOverallConversion == "30%")
        #expect(stage3.anomalies.isEmpty)

        let replay = FunnelWidgetPresentationBuilder.build(
            widget: widget, document: document, widgetPlan: nil, data: .funnel(data)
        )
        #expect(replay == outcome)
    }

    @Test("Negative counts fail closed with dataError and never clamp to zero")
    func rejectsNegativeCountsFailClosed() {
        let widget = makeWidget()
        let document = makeDocument(widget: widget)
        let data = makeFunnelData(values: [100, -5, 30])

        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: nil,
            data: .funnel(data)
        )
        guard case .dataError(_, let message) = outcome else {
            Issue.record("Expected dataError for negative count, got \(outcome)")
            return
        }
        #expect(message.contains("negative"))
        #expect(!data.hasValidRuntimeTelemetry)
    }

    @Test("Non-finite counts fail closed with dataError")
    func rejectsNonFiniteCountsFailClosed() {
        let widget = makeWidget()
        let document = makeDocument(widget: widget)
        for badValue in [Double.nan, Double.infinity, -Double.infinity] {
            let data = makeFunnelData(values: [100, badValue, 30])
            let outcome = FunnelWidgetPresentationBuilder.build(
                widget: widget,
                document: document,
                widgetPlan: nil,
                data: .funnel(data)
            )
            guard case .dataError = outcome else {
                Issue.record("Expected dataError for non-finite value \(badValue), got \(outcome)")
                return
            }
            #expect(!data.hasValidRuntimeTelemetry)
        }
    }

    @Test("Multi-series stage response fails closed with dataError")
    func rejectsMultiSeriesStageFailClosed() {
        let widget = makeWidget(stepCount: 2)
        let document = makeDocument(widget: widget)
        let multiSeries = BatchFormulaResult(
            name: "funnel_stage_1",
            output: .scalar,
            series: [
                BatchMetricSeries(labels: ["region": "us"], value: 50),
                BatchMetricSeries(labels: ["region": "eu"], value: 50),
            ]
        )
        let okSeries = BatchFormulaResult(
            name: "funnel_stage_2",
            output: .scalar,
            series: [BatchMetricSeries(value: 30)]
        )
        let data = DashboardFunnelWidgetData(
            from: Self.start,
            to: Self.end,
            step: 60,
            stages: [
                DashboardFunnelStageResult(
                    stageID: "s1", label: "Start", formulaName: "funnel_stage_1",
                    effectiveAggregation: .sum, formulaResult: multiSeries
                ),
                DashboardFunnelStageResult(
                    stageID: "s2", label: "End", formulaName: "funnel_stage_2",
                    effectiveAggregation: .sum, formulaResult: okSeries
                ),
            ]
        )

        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: nil,
            data: .funnel(data)
        )
        guard case .dataError(_, let message) = outcome else {
            Issue.record("Expected dataError for multi-series stage, got \(outcome)")
            return
        }
        #expect(message.contains("multiple series"))
        #expect(!data.hasValidRuntimeTelemetry)
    }

    @Test("Missing stage formula in payload fails closed with dataError")
    func rejectsMissingFormulaFailClosed() {
        let widget = makeWidget(stepCount: 2)
        let document = makeDocument(widget: widget)
        let data = DashboardFunnelWidgetData(
            from: Self.start,
            to: Self.end,
            step: 60,
            stages: [
                DashboardFunnelStageResult(
                    stageID: "s1", label: "Start", formulaName: "funnel_stage_1",
                    effectiveAggregation: .sum,
                    formulaResult: BatchFormulaResult(
                        name: "funnel_stage_1", output: .scalar, series: [BatchMetricSeries(value: 100)]
                    )
                ),
                DashboardFunnelStageResult(
                    stageID: "s2", label: "End", formulaName: "funnel_stage_2",
                    effectiveAggregation: .sum, formulaResult: nil
                ),
            ]
        )

        let outcome = FunnelWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: nil,
            data: .funnel(data)
        )
        guard case .dataError(_, let message) = outcome else {
            Issue.record("Expected dataError for missing formula, got \(outcome)")
            return
        }
        #expect(message.contains("Missing formula result"))
    }
}
