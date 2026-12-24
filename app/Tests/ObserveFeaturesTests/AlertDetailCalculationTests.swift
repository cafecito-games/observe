// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("AlertDetail Calculations & Timeline")
struct AlertDetailCalculationTests {
    private let now = AlertDetailTestFixtures.fixtureNow

    @Test("State timeline reconstructs exact contiguous ok, pending, and firing segments")
    func timelineMatchesFixtureTransitions() {
        let windowStart = now.addingTimeInterval(-60 * 60)
        let windowEnd = now
        let transitions = AlertDetailTestFixtures.makeLatencyTransitions(now: now)
        let state = AlertDetailTestFixtures.makeLatencyAlertState(now: now)

        let timeline = AlertDetailTimelineBuilder.build(
            transitions: transitions,
            currentState: state,
            windowStart: windowStart,
            windowEnd: windowEnd
        )

        #expect(timeline.segments.count == 3)
        #expect(timeline.segments[0].status == .ok)
        #expect(timeline.segments[0].start == windowStart)
        #expect(timeline.segments[0].end == now.addingTimeInterval(-14 * 60))
        #expect(timeline.segments[0].duration == 46 * 60)

        #expect(timeline.segments[1].status == .pending)
        #expect(timeline.segments[1].start == now.addingTimeInterval(-14 * 60))
        #expect(timeline.segments[1].end == now.addingTimeInterval(-9 * 60))
        #expect(timeline.segments[1].duration == 5 * 60)

        #expect(timeline.segments[2].status == .firing)
        #expect(timeline.segments[2].start == now.addingTimeInterval(-9 * 60))
        #expect(timeline.segments[2].end == windowEnd)
        #expect(timeline.segments[2].duration == 9 * 60)

        #expect(timeline.duration(for: .ok) == 46 * 60)
        #expect(timeline.duration(for: .pending) == 5 * 60)
        #expect(timeline.duration(for: .firing) == 9 * 60)
        #expect(timeline.summaryCaption() == "rule state · ok 46m · pending 5m · firing 9m")
    }

    @Test("State timeline anchors starting state from transitions before the window")
    func timelineAnchorsFromPreWindowTransition() {
        let windowStart = now.addingTimeInterval(-60 * 60)
        let windowEnd = now
        let transitions = [
            AlertTransition(
                id: 1,
                ruleID: "api-latency-p99",
                transitionedAt: now.addingTimeInterval(-2 * 3_600),
                fromStatus: .pending,
                toStatus: .firing,
                summary: "Started firing 2h ago",
                notified: true
            ),
            AlertTransition(
                id: 2,
                ruleID: "api-latency-p99",
                transitionedAt: now.addingTimeInterval(-20 * 60),
                fromStatus: .firing,
                toStatus: .ok,
                summary: "Recovered 20m ago",
                notified: true
            ),
        ]

        let timeline = AlertDetailTimelineBuilder.build(
            transitions: transitions,
            currentState: nil,
            windowStart: windowStart,
            windowEnd: windowEnd
        )

        #expect(timeline.segments.count == 2)
        #expect(timeline.segments[0].status == .firing)
        #expect(timeline.segments[0].duration == 40 * 60)
        #expect(timeline.segments[1].status == .ok)
        #expect(timeline.segments[1].duration == 20 * 60)
    }

    @Test("State timeline uses post-window transition fromStatus for historical windows")
    func timelineUsesPostWindowTransitionForHistoricalWindow() {
        let windowStart = now.addingTimeInterval(-2 * 3_600)
        let windowEnd = now.addingTimeInterval(-1 * 3_600)
        let transitions = [
            AlertTransition(
                id: 1,
                ruleID: "api-latency-p99",
                transitionedAt: now.addingTimeInterval(-30 * 60),
                fromStatus: .pending,
                toStatus: .firing,
                summary: "Fired after historical window",
                notified: true
            )
        ]

        let timeline = AlertDetailTimelineBuilder.build(
            transitions: transitions,
            currentState: nil,
            windowStart: windowStart,
            windowEnd: windowEnd
        )

        #expect(timeline.segments.count == 1)
        #expect(timeline.segments[0].status == .pending)
        #expect(timeline.segments[0].duration == 3_600)
    }

    @Test("State timeline splits at current state since when transition history is empty")
    func timelineSynthesizesSplitWhenHistoryEmpty() {
        let windowStart = now.addingTimeInterval(-60 * 60)
        let windowEnd = now
        let state = AlertDetailTestFixtures.makeLatencyAlertState(now: now)

        let timeline = AlertDetailTimelineBuilder.build(
            transitions: [],
            currentState: state,
            windowStart: windowStart,
            windowEnd: windowEnd
        )

        #expect(timeline.segments.count == 2)
        #expect(timeline.segments[0].status == .ok)
        #expect(timeline.segments[0].duration == 51 * 60)
        #expect(timeline.segments[1].status == .firing)
        #expect(timeline.segments[1].duration == 9 * 60)
    }

    @Test("Current, peak, and quiet-period median baseline match exact fixture values")
    func currentPeakAndBaselineMatchFixture() {
        let snapshot = AlertDetailTestFixtures.makeLatencyAlertsSnapshot(now: now)
        let detail = AlertDetailCalculator.resolveRuleSnapshot(
            ruleID: AlertDetailTestFixtures.latencyRuleID,
            from: snapshot
        )
        #expect(detail != nil)

        let queryResult = AlertDetailTestFixtures.makeLatencyMetricResult(now: now)
        let window = AlertSeriesWindow(
            timeRange: .last1Hour,
            bounds: now.addingTimeInterval(-3_600)...now,
            step: 60
        )
        let state = AlertDetailCalculator.buildSeriesState(
            detail: detail!,
            window: window,
            queryResult: queryResult,
            baselineInput: AlertBaselineInput(
                samples: [410, 420, 441, 450, 460, 820, 1_050, 1_284],
                lookbackLabel: "24h"
            )
        )

        #expect(state.isMetricBacked)
        #expect(state.points.count == 8)
        #expect(state.currentValue == 1_284)
        #expect(state.peakValue == 1_284)
        #expect(state.baseline?.value == 441)
        #expect(state.baseline?.method == .quietPeriodMedian)
        #expect(state.baseline?.sampleCount == 5)
        #expect(state.baseline?.label == "24h quiet median")

        #expect(state.threshold?.value == 800)
        #expect(state.threshold?.direction == .above)
        #expect(state.threshold?.severity == .critical)
        #expect(state.threshold?.label == "threshold 800ms")

        let breachingPoints = state.points.filter { state.threshold?.isBreaching($0.value) == true }
        #expect(breachingPoints.map(\.value) == [820, 1_050, 1_284])

        let breachSegments = ObserveChartGeometry.breachSegments(
            points: state.points,
            threshold: state.threshold!
        )
        #expect(breachSegments.count == 1)
    }

    @Test("Baseline falls back to all-samples median when every sample breaches threshold")
    func baselineFallbackWhenAllSamplesBreach() {
        let threshold = AlertThresholdCondition(comparison: .greaterThan, value: 800)
        let baseline = AlertDetailCalculator.computeBaseline(
            lookbackValues: [900, 1_000, 1_200, 1_400],
            threshold: threshold,
            lookbackLabel: "24h"
        )

        #expect(baseline?.value == 1_100)
        #expect(baseline?.method == .allSamplesMedian)
        #expect(baseline?.sampleCount == 4)
        #expect(baseline?.label == "24h median")
    }

    @Test("Below-threshold baseline excludes below-threshold breaches as non-quiet")
    func belowThresholdBaselineExcludesBreachingPoints() {
        let threshold = AlertThresholdCondition(comparison: .lessThan, value: 99.5)
        let baseline = AlertDetailCalculator.computeBaseline(
            lookbackValues: [98.2, 99.1, 99.6, 99.8, 99.9, 100.0],
            threshold: threshold,
            lookbackLabel: "24h"
        )

        #expect(baseline?.value == 99.85)
        #expect(baseline?.method == .quietPeriodMedian)
        #expect(baseline?.sampleCount == 4)
        #expect(baseline?.label == "24h quiet median")
    }

    @Test("Rule resolution selects highest-priority grouped state and supports composite IDs")
    func ruleResolutionPriorityAndCompositeIDs() {
        let okState = AlertState(
            ruleID: "disk-usage",
            groupKey: "server_id=node-a",
            status: .ok,
            severity: .warning,
            since: now.addingTimeInterval(-3_600),
            lastEvaluatedAt: now
        )
        let firingState = AlertState(
            ruleID: "disk-usage",
            groupKey: "server_id=node-b",
            status: .firing,
            severity: .critical,
            since: now.addingTimeInterval(-120),
            lastEvaluatedAt: now
        )
        let snapshot = AlertsSnapshot(states: [okState, firingState], history: [])

        let byRuleID = AlertDetailCalculator.resolveRuleSnapshot(ruleID: "disk-usage", from: snapshot)
        #expect(byRuleID?.groupKey == "server_id=node-b")
        #expect(byRuleID?.status == .firing)

        let byComposite = AlertDetailCalculator.resolveRuleSnapshot(
            ruleID: "disk-usage:server_id=node-a",
            from: snapshot
        )
        #expect(byComposite?.groupKey == "server_id=node-a")
        #expect(byComposite?.status == .ok)
    }

    @Test("Correlated issue selection requires firstSeen inside window and prefers unresolved highest severity")
    func correlatedIssueSelectionInWindow() {
        let window = now.addingTimeInterval(-3_600)...now
        let issues = AlertDetailTestFixtures.makeCorrelatedIssues(now: now)
        let selected = AlertDetailCalculator.selectIssueFirstSeen(from: issues, in: window)

        #expect(selected?.groupID == "issue-timeout")
    }

    @Test("Slowest trace selection picks highest duration transaction with valid traceID")
    func slowestTraceSelection() {
        let transactions = AlertDetailTestFixtures.makeCorrelatedTransactions(now: now)
        let slowest = AlertDetailCalculator.selectSlowestTrace(from: transactions)

        #expect(slowest?.traceID == "trace-slowest")
        #expect(slowest?.durationMilliseconds == 1_284)
        #expect(slowest?.spanCount == 9)
        #expect(slowest?.subtitle == "POST /checkout · 9 spans")
    }

    @Test("Timeline palette tokens stay lightness-separated across dark and light modes")
    func timelineSeverityTokensAreLightnessSeparated() {
        for palette in [ObserveColorPalette.dark, ObserveColorPalette.light] {
            let okLightness = palette.surfaceTrack.perceptualLightness
            let pendingLightness = palette.severityWarning.perceptualLightness
            let firingLightness = palette.severityCritical.perceptualLightness

            #expect(abs(okLightness - pendingLightness) > 10)
            #expect(abs(okLightness - firingLightness) > 10)
            #expect(abs(pendingLightness - firingLightness) > 10)
        }
    }
}
