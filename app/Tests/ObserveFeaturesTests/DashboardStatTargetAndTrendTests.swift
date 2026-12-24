// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("Dashboard Stat Target Progress, Display Modes, and Favorability")
struct DashboardStatTargetAndTrendTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    @Test("80 of 100 after 60 displays 80% target progress and both/absolute/relative deltas")
    func targetProgressAndDisplayModes() {
        let primary = Fixtures.makeScalarResult(name: "users.signups", agg: .sum, value: 80)
        let baseline = Fixtures.makeScalarResult(name: "users.signups", agg: .sum, value: 60)

        let cases: [(DashboardCompareDisplay?, String)] = [
            (nil, "+20 (+33.3%)"),
            (.both, "+20 (+33.3%)"),
            (.absolute, "+20"),
            (.relative, "+33.3%"),
        ]

        for (displayMode, expectedText) in cases {
            let widget = Fixtures.makeWidget(
                type: .stat,
                title: "Daily signups",
                metric: "users.signups",
                aggregation: .sum,
                compareOffset: "24h",
                compareDisplay: displayMode,
                trendPolarity: .higherIsBetter,
                target: 100
            )
            let outcome = StatWidgetPresentationBuilder.build(
                widget: widget,
                document: Fixtures.makeDocument(widgets: [widget]),
                data: .metric(primary: primary, previousWindow: baseline),
                locale: Fixtures.posix
            )
            guard case .loaded(let model) = outcome, case .delta(let delta) = model.comparison else {
                Issue.record("Expected loaded stat presentation with delta")
                return
            }
            #expect(model.targetProgress?.formattedPercent == "80%")
            #expect(model.targetProgress?.displayLabel == "80% of 100")
            #expect(model.targetProgress?.fillFraction == 0.8 && model.severity == .neutral)
            #expect(delta.displayText == expectedText && delta.direction == .up)
            #expect(delta.favorability == .favorable && delta.periodLabel == "vs 24h ago")
            #expect(model.accessibilitySummary.contains("80% of 100 target"))
            #expect(model.accessibilitySummary.contains("vs 24h ago"))
        }
    }

    @Test("Latency decrease favorability is independent of warning/critical colour_by severity")
    func favorabilityIndependentOfSeverity() {
        let thresholds = DashboardColourThresholds(warnAbove: 100, criticalAbove: 200)
        let primary = Fixtures.makeScalarResult(name: "checkout.latency", agg: .p99, value: 120)
        let baseline = Fixtures.makeScalarResult(name: "checkout.latency", agg: .p99, value: 150)

        let expectations: [(DashboardTrendPolarity?, StatDeltaFavorability)] = [
            (.lowerIsBetter, .favorable),
            (.higherIsBetter, .unfavorable),
            (nil, .neutral),
        ]

        for (polarity, expectedFavorability) in expectations {
            let widget = Fixtures.makeWidget(
                type: .stat,
                title: "Checkout p99",
                metric: "checkout.latency",
                aggregation: .p99,
                unit: "ms",
                compareOffset: "168h",
                compareDisplay: .both,
                trendPolarity: polarity,
                colourBy: thresholds
            )
            let outcome = StatWidgetPresentationBuilder.build(
                widget: widget,
                document: Fixtures.makeDocument(widgets: [widget]),
                data: .metric(primary: primary, previousWindow: baseline),
                locale: Fixtures.posix
            )
            guard case .loaded(let model) = outcome, case .delta(let delta) = model.comparison else {
                Issue.record("Expected loaded latency comparison")
                return
            }
            #expect(model.severity == .warning)
            #expect(delta.direction == .down)
            #expect(delta.favorability == expectedFavorability)
            #expect(delta.periodLabel == "vs 168h ago")
            if let suffix = expectedFavorability.accessibilitySuffix {
                #expect(delta.accessibilityDescription.contains(suffix))
            } else {
                #expect(!delta.accessibilityDescription.contains("favorable"))
            }
        }
    }

    @Test("Equal, at-target, above-target, and negative values keep fill clamped without severity promotion")
    func targetAndEqualityEdgeCases() {
        let widget = Fixtures.makeWidget(
            type: .stat,
            metric: "users.signups",
            aggregation: .sum,
            compareOffset: "24h",
            trendPolarity: .higherIsBetter,
            target: 100
        )

        let equalModel = buildMetricStat(widget: widget, current: 60, previous: 60)
        if case .delta(let delta) = equalModel?.comparison {
            #expect(delta.direction == .unchanged && delta.favorability == .neutral)
        } else {
            Issue.record("Expected unchanged comparison delta")
        }

        if let atTarget = buildMetricStat(widget: widget, current: 100, previous: 80) {
            #expect(atTarget.targetProgress?.formattedPercent == "100%")
            #expect(atTarget.targetProgress?.fillFraction == 1.0 && atTarget.targetProgress?.isAtTarget == true)
            #expect(atTarget.targetProgress?.isAboveTarget == false && atTarget.severity == .neutral)
        } else {
            Issue.record("Expected at-target presentation")
        }

        if let above = buildMetricStat(widget: widget, current: 125, previous: 100) {
            #expect(above.targetProgress?.displayLabel == "125% of 100")
            #expect(above.targetProgress?.fillFraction == 1.0 && above.targetProgress?.isAboveTarget == true)
            #expect(above.severity == .neutral)
        } else {
            Issue.record("Expected above-target presentation")
        }

        if let negative = buildMetricStat(widget: widget, current: -10, previous: 5) {
            #expect(negative.targetProgress?.fillFraction == 0.0 && negative.targetProgress?.isBelowZero == true)
            #expect(negative.targetProgress?.formattedPercent == "-10%")
        } else {
            Issue.record("Expected negative-value presentation")
        }
    }

    @Test("Programmatic invalid stat targets fail closed with dataError")
    func invalidProgrammaticTargetsFailClosed() {
        for badTarget in [0.0, -5.0, Double.nan, Double.infinity] {
            let badWidget = Fixtures.makeWidget(
                type: .stat,
                metric: "users.signups",
                aggregation: .sum,
                target: badTarget
            )
            let outcome = StatWidgetPresentationBuilder.build(
                widget: badWidget,
                document: Fixtures.makeDocument(widgets: [badWidget]),
                data: .metric(
                    primary: Fixtures.makeScalarResult(name: "users.signups", agg: .sum, value: 10),
                    previousWindow: nil
                ),
                locale: Fixtures.posix
            )
            if case .dataError = outcome {
            } else {
                Issue.record("Expected dataError for target \(badTarget)")
            }
        }
    }

    @Test("Zero baseline renders absolute change only across both, absolute, and relative display modes")
    func zeroBaselineAcrossAllDisplayModes() {
        let expected: [(DashboardCompareDisplay, String)] = [
            (.both, "+42 (from 0)"),
            (.absolute, "+42"),
            (.relative, "+42 (from 0)"),
        ]

        for (mode, expectedText) in expected {
            let widget = Fixtures.makeWidget(
                type: .stat,
                metric: "http.errors",
                aggregation: .sum,
                compareOffset: "24h",
                compareDisplay: mode,
                trendPolarity: .lowerIsBetter
            )
            guard let model = buildMetricStat(widget: widget, current: 42, previous: 0),
                case .delta(let delta) = model.comparison
            else {
                Issue.record("Expected zero-baseline delta for mode \(mode)")
                return
            }
            #expect(delta.isZeroBaseline && delta.percentDelta == nil && delta.formattedPercentDelta == nil)
            #expect(delta.displayText == expectedText && delta.favorability == .unfavorable)
        }
    }

    private func buildMetricStat(
        widget: DashboardWidget,
        current: Double,
        previous: Double
    ) -> StatWidgetPresentation? {
        let metricName = widget.metric ?? "users.signups"
        let agg = widget.aggregation ?? .sum
        let outcome = StatWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: Fixtures.makeScalarResult(name: metricName, agg: agg, value: current),
                previousWindow: Fixtures.makeScalarResult(name: metricName, agg: agg, value: previous)
            ),
            locale: Fixtures.posix
        )
        if case .loaded(let model) = outcome {
            return model
        }
        return nil
    }
}
