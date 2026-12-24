// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("Dashboard Stat Formula/Log Trends and Compact/Regular/Glance Layouts")
struct DashboardStatTargetAndTrendLayoutTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    private struct LayoutCase {
        let rowHeight: DashboardRowHeight
        let presentationMode: DashboardPresentationMode
        let containerHeight: CGFloat
    }

    @Test("Formula-backed stat resolves shifted comparisonBaseline and reports offset-specific unavailable state")
    func formulaStatShiftedBaselineAndUnavailable() {
        let from = Fixtures.baseNow.addingTimeInterval(-3_600)
        let to = Fixtures.baseNow
        let primaryFormula = BatchFormulaResult(
            name: "err_rate", output: .scalar, series: [BatchMetricSeries(labels: [:], value: 1.5)]
        )
        let baselineFormula = BatchFormulaResult(
            name: "err_rate", output: .scalar, series: [BatchMetricSeries(labels: [:], value: 3.0)]
        )
        let widget = Fixtures.makeWidget(
            type: .stat,
            title: "Error rate",
            formula: "errors / total * 100",
            aggregation: .avg,
            unit: "%",
            compareOffset: "24h",
            compareDisplay: .relative,
            trendPolarity: .lowerIsBetter,
            target: 2.0
        )
        let doc = Fixtures.makeDocument(widgets: [widget])

        let loadedData = DashboardFormulaWidgetData(
            from: from, to: to, step: 60, primary: primaryFormula, comparisonBaseline: baselineFormula
        )
        let loadedOutcome = StatWidgetPresentationBuilder.build(
            widget: widget, document: doc, data: .formula(loadedData), locale: Fixtures.posix
        )
        guard case .loaded(let loadedModel) = loadedOutcome,
            case .delta(let formulaDelta) = loadedModel.comparison
        else {
            Issue.record("Expected loaded formula comparison")
            return
        }
        #expect(loadedModel.targetProgress?.displayLabel == "75% of 2%")
        #expect(formulaDelta.displayText == "−50%" && formulaDelta.favorability == .favorable)
        #expect(formulaDelta.periodLabel == "vs 24h ago")

        let missingData = DashboardFormulaWidgetData(from: from, to: to, step: 60, primary: primaryFormula)
        let missingOutcome = StatWidgetPresentationBuilder.build(
            widget: widget, document: doc, data: .formula(missingData), locale: Fixtures.posix
        )
        guard case .loaded(let missingModel) = missingOutcome,
            case .unavailable(let label) = missingModel.comparison
        else {
            Issue.record("Expected unavailable comparison for missing shifted formula baseline")
            return
        }
        #expect(label == "24h ago unavailable")
    }

    @Test("Log-backed stat supports target progress and offset-specific truncated baseline copy")
    func logStatTargetAndTruncatedBaseline() {
        let logWidget = Fixtures.makeWidget(
            type: .stat,
            title: "Errors",
            compareOffset: "24h",
            trendPolarity: .lowerIsBetter,
            target: 10
        )
        let primaryLogs = LogPage(
            logs: [
                LogRecord(
                    recordID: 1,
                    timestamp: Fixtures.baseNow,
                    projectID: "api",
                    level: .error,
                    service: "api",
                    body: "boom"
                )
            ],
            hasMore: false
        )
        let truncatedBaseline = LogPage(logs: [], hasMore: true)
        let logOutcome = StatWidgetPresentationBuilder.build(
            widget: logWidget,
            document: Fixtures.makeDocument(widgets: [logWidget]),
            data: .log(primary: primaryLogs, previousWindow: truncatedBaseline, bucketStep: nil),
            locale: Fixtures.posix
        )
        guard case .loaded(let logModel) = logOutcome,
            case .unavailable(let label) = logModel.comparison
        else {
            Issue.record("Expected truncated baseline unavailable state for log stat")
            return
        }
        #expect(logModel.targetProgress?.displayLabel == "10% of 10")
        #expect(label == "24h ago truncated")
    }

    @MainActor
    @Test("StatWidgetView renders cleanly across compact, regular, and glance layouts with target and trend")
    func statWidgetViewLayoutsAndGlanceMode() {
        let widget = Fixtures.makeWidget(
            type: .stat,
            title: "Daily signups",
            metric: "users.signups",
            aggregation: .sum,
            compareOffset: "24h",
            compareDisplay: .both,
            trendPolarity: .higherIsBetter,
            target: 100,
            sparkline: true
        )
        let outcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: Fixtures.makeScalarResult(name: "users.signups", agg: .sum, value: 80),
                previousWindow: Fixtures.makeScalarResult(name: "users.signups", agg: .sum, value: 60)
            ),
            locale: Fixtures.posix
        )

        let cases = [
            LayoutCase(rowHeight: .compact, presentationMode: .viewer, containerHeight: 110),
            LayoutCase(rowHeight: .medium, presentationMode: .viewer, containerHeight: 180),
            LayoutCase(rowHeight: .tall, presentationMode: .viewer, containerHeight: 260),
            LayoutCase(rowHeight: .medium, presentationMode: .glance, containerHeight: 220),
        ]

        for layoutCase in cases {
            let view = StatWidgetView(title: "Daily signups", rowHeight: layoutCase.rowHeight, outcome: outcome)
                .environment(\.dashboardPresentationMode, layoutCase.presentationMode)
            let controller = UIHostingController(rootView: view)
            controller.view.frame = CGRect(x: 0, y: 0, width: 260, height: layoutCase.containerHeight)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            let fitted = controller.sizeThatFits(in: CGSize(width: 260, height: layoutCase.containerHeight))
            #expect(fitted.height > 0)
        }
    }
}
