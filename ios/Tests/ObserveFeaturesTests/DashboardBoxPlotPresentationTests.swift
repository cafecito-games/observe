// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Box Plot Presentation & Histogram Coexistence")
struct DashboardBoxPlotPresentationTests {
    private typealias Support = DashboardBoxPlotTestSupport

    private struct InvalidQuartileCase {
        let name: String
        let p25: Double?
        let p50: Double?
        let p75: Double?
    }

    @Test("Renders shared success.json preserving skewed label, collapsed singleton, zero quartiles, and units")
    func rendersSharedSuccessFixture() throws {
        let fixture = try ObserveContractFixtures.boxPlotSuccessDistributionResult()
        let widget = Support.makeBoxPlotWidget(groupBy: ["release"], top: 5)
        let outcome = BoxPlotWidgetPresentationBuilder.build(
            widget: widget,
            document: Support.makeDocument(widgets: [widget]),
            data: .metricDistribution(fixture)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }

        #expect(
            presentation.unit == .milliseconds && presentation.groupCount == 3 && presentation.totalSampleCount == 9)
        #expect(presentation.subtitle == "box plot · by release · top 5")
        #expect(presentation.chartModel.approximationLabel == "Approx. quartiles (DDSketch ±1%)")
        #expect(presentation.chartModel.valueDomain == 0...500)
        #expect(presentation.chartModel.groups.map(\.label) == ["v1", "v2", "v3"])

        let skewed = presentation.chartModel.groups[0]
        #expect(skewed.sampleCount == 5 && skewed.minValue == 1 && skewed.maxValue == 500 && !skewed.isCollapsedBox)
        let zeroGroup = presentation.chartModel.groups[1]
        #expect(zeroGroup.sampleCount == 3 && zeroGroup.minValue == 0 && zeroGroup.maxValue == 0)
        #expect(zeroGroup.p25 == 0 && zeroGroup.p50 == 0 && zeroGroup.p75 == 0 && zeroGroup.isCollapsedBox)
        let singleton = presentation.chartModel.groups[2]
        #expect(singleton.sampleCount == 1 && singleton.minValue == 5 && singleton.p50 == 5 && singleton.isCollapsedBox)

        let histogramWidget = Support.makeHistogramWidget(groupBy: ["release"], top: 5)
        let histogramOutcome = HistogramWidgetPresentationBuilder.build(
            widget: histogramWidget,
            document: Support.makeDocument(widgets: [histogramWidget]),
            data: .metricDistribution(fixture)
        )
        guard case .loaded(let histogramPresentation) = histogramOutcome else {
            Issue.record("Expected sibling histogram to load on box_plot success.json, got \(histogramOutcome)")
            return
        }
        #expect(histogramPresentation.totalSampleCount == 9 && histogramPresentation.chartModel.series.count == 3)
    }

    @Test("Widget unit overrides series unit and mixed accuracy falls back to generic DDSketch label")
    func widgetUnitOverrideAndMixedAccuracyLabel() {
        let result = Support.makeDistributionResult(series: [
            Support.makeSeries(release: "v1", count: 10, min: 1, max: 100, p25: 10, p50: 40, p75: 80),
            Support.makeSeries(
                release: "v2", count: 5, min: 2, max: 50, p25: 8, p50: 20, p75: 35, relativeAccuracy: 0.02
            ),
        ])
        let widget = Support.makeBoxPlotWidget(groupBy: ["release"], unit: "s")
        let outcome = BoxPlotWidgetPresentationBuilder.build(
            widget: widget,
            document: Support.makeDocument(widgets: [widget]),
            data: .metricDistribution(result)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }
        #expect(presentation.unit == .seconds)
        #expect(presentation.chartModel.approximationLabel == "Approx. quartiles (DDSketch)")
        #expect(presentation.subtitle == "box plot · by release")
    }

    @Test("Omits empty groups and returns empty state for empty response or all-empty groups")
    func emptyGroupOmissionAndEmptyResponse() throws {
        let emptyFixture = try ObserveContractFixtures.boxPlotEmptyDistributionResult()
        let widget = Support.makeBoxPlotWidget(groupBy: ["release"])
        let document = Support.makeDocument(widgets: [widget])
        let expectedEmpty = MetricWidgetOutcome<BoxPlotWidgetPresentation>.empty(
            title: "No distribution data",
            subtitle: "No matching samples in this time range."
        )

        #expect(
            BoxPlotWidgetPresentationBuilder.build(
                widget: widget, document: document, data: .metricDistribution(emptyFixture)
            ) == expectedEmpty
        )

        let emptyGroup = Support.makeSeries(release: "empty", count: 0, min: 0, max: 0)
        let validGroup = Support.makeSeries(release: "v1", count: 4, min: 2, max: 20, p25: 5, p50: 10, p75: 15)
        let mixed = Support.makeDistributionResult(series: [emptyGroup, validGroup])
        guard
            case .loaded(let presentation) = BoxPlotWidgetPresentationBuilder.build(
                widget: widget, document: document, data: .metricDistribution(mixed)
            )
        else {
            Issue.record("Expected empty group to be omitted while valid group loads")
            return
        }
        #expect(presentation.groupCount == 1 && presentation.chartModel.groups.map(\.label) == ["v1"])

        let allEmpty = Support.makeDistributionResult(series: [emptyGroup])
        #expect(
            BoxPlotWidgetPresentationBuilder.build(
                widget: widget, document: document, data: .metricDistribution(allEmpty)
            ) == expectedEmpty
        )
    }

    @Test("Older server omitting all quartiles degrades to serverSupportRequired without estimating from buckets")
    func missingQuartilesDegradesToServerSupportRequired() {
        let result = Support.makeDistributionResult(series: [
            Support.makeSeries(release: "v1", count: 10, min: 5, max: 100)
        ])
        let boxWidget = Support.makeBoxPlotWidget(groupBy: ["release"])
        let boxOutcome = BoxPlotWidgetPresentationBuilder.build(
            widget: boxWidget,
            document: Support.makeDocument(widgets: [boxWidget]),
            data: .metricDistribution(result)
        )
        guard case .serverSupportRequired(let copy) = boxOutcome else {
            Issue.record("Expected .serverSupportRequired for missing quartiles, got \(boxOutcome)")
            return
        }
        #expect(copy.title == "Quartiles unavailable" && copy.badgeText == "SERVER SUPPORT")
        #expect(copy.message.contains("p25, p50, p75"))

        let histogramWidget = Support.makeHistogramWidget(groupBy: ["release"])
        guard
            case .loaded(let histogramPresentation) = HistogramWidgetPresentationBuilder.build(
                widget: histogramWidget,
                document: Support.makeDocument(widgets: [histogramWidget]),
                data: .metricDistribution(result)
            )
        else {
            Issue.record("Expected histogram to render on older-server payload")
            return
        }
        #expect(histogramPresentation.totalSampleCount == 10)
    }

    @Test("Partial missing or nonmonotone quartiles fail closed to dataError while histogram renders normally")
    func partialMissingAndNonmonotoneQuartilesFailClosed() {
        let cases = [
            InvalidQuartileCase(name: "partial missing p75", p25: 15, p50: 25, p75: nil),
            InvalidQuartileCase(name: "partial missing p25", p25: nil, p50: 25, p75: 35),
            InvalidQuartileCase(name: "p25 < min", p25: 5, p50: 25, p75: 35),
            InvalidQuartileCase(name: "p25 > p50", p25: 30, p50: 20, p75: 35),
            InvalidQuartileCase(name: "p50 > p75", p25: 15, p50: 38, p75: 35),
            InvalidQuartileCase(name: "p75 > max", p25: 15, p50: 25, p75: 45),
        ]
        let boxWidget = Support.makeBoxPlotWidget(groupBy: ["release"])
        let histogramWidget = Support.makeHistogramWidget(groupBy: ["release"])

        for testCase in cases {
            let result = Support.makeDistributionResult(series: [
                Support.makeSeries(
                    release: "v1", count: 8, min: 10, max: 40,
                    p25: testCase.p25, p50: testCase.p50, p75: testCase.p75
                )
            ])
            let boxOutcome = BoxPlotWidgetPresentationBuilder.build(
                widget: boxWidget, document: Support.makeDocument(widgets: [boxWidget]),
                data: .metricDistribution(result)
            )
            guard case .dataError(let title, let message) = boxOutcome else {
                Issue.record("Expected .dataError for '\(testCase.name)', got \(boxOutcome)")
                continue
            }
            #expect(title == "Box plot unavailable" && message.contains("min ≤ p25 ≤ p50 ≤ p75 ≤ max"))

            let histogramOutcome = HistogramWidgetPresentationBuilder.build(
                widget: histogramWidget,
                document: Support.makeDocument(widgets: [histogramWidget]),
                data: .metricDistribution(result)
            )
            guard case .loaded(let histogramPresentation) = histogramOutcome else {
                Issue.record("Expected sibling histogram to load for '\(testCase.name)', got \(histogramOutcome)")
                continue
            }
            #expect(histogramPresentation.totalSampleCount == 8)
        }
    }

    @Test("Box plot drill-down scope preserves project, metric, range, filters, group_by, top, and empty aggregations")
    @MainActor
    func boxPlotDrilldownScopePreservesContext() {
        let widget = Support.makeBoxPlotWidget(
            project: "checkout-api", whereFilters: ["env": "prod"], groupBy: ["release"], top: 5
        )
        let document = Support.makeDocument(widgets: [widget])
        let plan = DashboardQueryPlanner.compile(document: document, now: Support.baseNow)
        let descriptor = MetricWidgetChromeDescriptor(
            subtitle: "box plot · by release · top 5",
            severity: .neutral,
            accessibilityValue: "Loaded",
            metricName: "api.latency",
            isPlaceholder: false
        )

        let plannedContext = Support.makeRenderContext(widget: widget, document: document, plan: plan)
        let plannedScope = MetricWidgetChromeFactory.resolveDrilldownScope(
            context: plannedContext, descriptor: descriptor
        )
        #expect(plannedScope?.project == "checkout-api" && plannedScope?.metricName == "api.latency")
        #expect(plannedScope?.aggregations.isEmpty == true && plannedScope?.groupBy == ["release"])
        #expect(plannedScope?.whereFilters == ["env": "prod"] && plannedScope?.topK == 5)

        let fallbackContext = Support.makeRenderContext(widget: widget, document: document, plan: nil)
        let fallbackScope = MetricWidgetChromeFactory.resolveDrilldownScope(
            context: fallbackContext, descriptor: descriptor
        )
        #expect(fallbackScope?.aggregations.isEmpty == true && fallbackScope?.groupBy == ["release"])
        #expect(fallbackScope?.topK == 5)
    }
}
