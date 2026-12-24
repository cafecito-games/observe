// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("Dashboard Radial Meter Presentation")
struct DashboardRadialMeterWidgetTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    private struct RadialMeterSample {
        let value: Double
        let expectedFill: Double
        let expectedValue: String
        let expectedRatio: String
        let expectedSeverity: ObserveSeverity
        let overflowing: Bool
    }

    @Test("Meter presentation defaults omitted style to linear")
    func omittedStyleDefaultsToLinear() {
        let defaultWidget = Fixtures.makeWidget(
            type: .meter,
            metric: "db.pool.connections.acquired",
            aggregation: .last,
            of: 100
        )
        let defaultOutcome = MeterWidgetPresentationBuilder.build(
            widget: defaultWidget,
            document: Fixtures.makeDocument(widgets: [defaultWidget]),
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "db.pool.connections.acquired", agg: .last, value: 50),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let defaultModel) = defaultOutcome else {
            Issue.record("Expected loaded default meter, got \(defaultOutcome)")
            return
        }
        #expect(defaultModel.style == .linear)
    }

    @Test("Radial meter preserves unit, colour_by, and un-clamped values across 0, 50, and 125 of 100")
    func radialStyleAndBoundaryValues() {
        let radialWidget = Fixtures.makeWidget(
            type: .meter,
            title: "Connection pool",
            metric: "db.pool.connections.acquired",
            aggregation: .last,
            unit: "conns",
            colourBy: DashboardColourThresholds(warnAbove: 75, criticalAbove: 90),
            of: 100,
            style: .radial
        )
        let document = Fixtures.makeDocument(widgets: [radialWidget])
        let samples = [
            RadialMeterSample(
                value: 0,
                expectedFill: 0.0,
                expectedValue: "0 conns",
                expectedRatio: "0%",
                expectedSeverity: .healthy,
                overflowing: false
            ),
            RadialMeterSample(
                value: 50,
                expectedFill: 0.5,
                expectedValue: "50 conns",
                expectedRatio: "50%",
                expectedSeverity: .healthy,
                overflowing: false
            ),
            RadialMeterSample(
                value: 125,
                expectedFill: 1.0,
                expectedValue: "125 conns",
                expectedRatio: "125%",
                expectedSeverity: .critical,
                overflowing: true
            ),
        ]

        for sample in samples {
            assertRadialSample(sample, widget: radialWidget, document: document)
        }
    }

    @Test("Radial meter preserves formula with agg_order and colour_by severity")
    func radialFormulaWithAggregationOrder() {
        let formulaWidget = Fixtures.makeWidget(
            type: .meter,
            title: "Error budget",
            formula: "error_rate",
            aggregation: .avg,
            aggregationOrder: .after,
            unit: "%",
            colourBy: DashboardColourThresholds(warnAbove: 2.0, criticalAbove: 4.0),
            of: 5.0,
            style: .radial
        )
        let formulaData = DashboardWidgetData.formula(
            DashboardFormulaWidgetData(
                from: Fixtures.baseNow.addingTimeInterval(-3_600),
                to: Fixtures.baseNow,
                step: 60,
                primary: BatchFormulaResult(
                    name: "error_rate",
                    output: .scalar,
                    series: [BatchMetricSeries(labels: [:], value: 2.5)]
                )
            )
        )
        let formulaOutcome = MeterWidgetPresentationBuilder.build(
            widget: formulaWidget,
            document: Fixtures.makeDocument(widgets: [formulaWidget]),
            data: formulaData,
            locale: Fixtures.posix
        )
        guard case .loaded(let formulaModel) = formulaOutcome else {
            Issue.record("Expected loaded formula radial meter, got \(formulaOutcome)")
            return
        }
        #expect(formulaModel.style == .radial)
        #expect(formulaModel.subtitle == "avg · after")
        #expect(formulaModel.meter.formattedValue == "2.5%")
        #expect(formulaModel.meter.formattedTarget == "5%")
        #expect(formulaModel.meter.formattedRatio == "50%")
        #expect(formulaModel.severity == .warning)
    }

    @Test("Radial meter handles missing data as empty and non-positive of as dataError")
    func radialEmptyAndInvalidTarget() {
        let radialWidget = Fixtures.makeWidget(
            type: .meter,
            metric: "db.pool.connections.acquired",
            aggregation: .last,
            of: 100,
            style: .radial
        )
        let missingOutcome = MeterWidgetPresentationBuilder.build(
            widget: radialWidget,
            document: Fixtures.makeDocument(widgets: [radialWidget]),
            data: nil,
            locale: Fixtures.posix
        )
        if case .empty = missingOutcome {
        } else {
            Issue.record("Expected .empty when radial meter data is nil, got \(missingOutcome)")
        }

        let invalidRadial = Fixtures.makeWidget(
            type: .meter,
            metric: "db.pool.connections.acquired",
            aggregation: .last,
            of: -5,
            style: .radial
        )
        let invalidOutcome = MeterWidgetPresentationBuilder.build(
            widget: invalidRadial,
            document: Fixtures.makeDocument(widgets: [invalidRadial]),
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "db.pool.connections.acquired", agg: .last, value: 10),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        if case .dataError = invalidOutcome {
        } else {
            Issue.record("Expected .dataError for non-positive target on radial meter, got \(invalidOutcome)")
        }
    }

    @Test("Radial meter supports log-backed counts and MeterWidgetView renders compact and regular rows")
    @MainActor
    func radialLogBackedCountsAndWidgetViewHosting() {
        let logMeter = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.meter),
            title: "Error logs",
            source: .logs,
            of: 10,
            style: .radial,
            levels: [.error]
        )
        let logRecords = (0..<4).map { index in
            LogRecord(
                recordID: Int64(index + 1),
                timestamp: Fixtures.baseNow.addingTimeInterval(Double(-index * 10)),
                projectID: "proj-1",
                level: .error,
                service: "api",
                environment: "prod",
                traceID: nil,
                body: "connection pool exhausted",
                attributes: [:]
            )
        }
        let logPage = LogPage(logs: logRecords, nextCursor: nil, hasMore: false)
        let logOutcome = MeterWidgetPresentationBuilder.build(
            widget: logMeter,
            document: Fixtures.makeDocument(widgets: [logMeter]),
            data: .log(primary: logPage, previousWindow: nil, bucketStep: 60),
            locale: Fixtures.posix
        )
        guard case .loaded(let logModel) = logOutcome else {
            Issue.record("Expected loaded log-backed radial meter, got \(logOutcome)")
            return
        }
        #expect(logModel.style == .radial && logModel.subtitle == "logs")
        #expect(logModel.meter.formattedValue == "4" && logModel.meter.formattedRatio == "40%")
        #expect(abs(logModel.meter.fillFraction - 0.4) < 1e-12)

        let compactHost = UIHostingController(
            rootView: MeterWidgetView(title: "Error logs", rowHeight: .compact, outcome: logOutcome)
        )
        compactHost.view.frame = CGRect(x: 0, y: 0, width: 220, height: 110)
        compactHost.view.layoutIfNeeded()
        #expect(compactHost.view.bounds.width == 220)

        let regularHost = UIHostingController(
            rootView: MeterWidgetView(title: "Error logs", rowHeight: .medium, outcome: logOutcome)
        )
        regularHost.view.frame = CGRect(x: 0, y: 0, width: 320, height: 200)
        regularHost.view.layoutIfNeeded()
        #expect(regularHost.view.bounds.width == 320)
    }

    private func assertRadialSample(
        _ sample: RadialMeterSample,
        widget: DashboardWidget,
        document: DashboardDocument
    ) {
        let outcome = MeterWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(
                primary: Fixtures.makeScalarResult(
                    name: "db.pool.connections.acquired",
                    agg: .last,
                    value: sample.value
                ),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded radial meter for \(sample.value), got \(outcome)")
            return
        }
        #expect(model.style == .radial)
        #expect(abs(model.meter.fillFraction - sample.expectedFill) < 1e-12)
        #expect(model.meter.formattedValue == sample.expectedValue)
        #expect(model.meter.formattedTarget == "100 conns")
        #expect(model.meter.formattedRatio == sample.expectedRatio)
        #expect(model.meter.isOverflowing == sample.overflowing)
        #expect(model.severity == sample.expectedSeverity)
    }
}
