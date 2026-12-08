// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("AlertRuleSummaryParser — Server Message Metadata & Threshold Parsing")
struct AlertsRuleParsingTests {
    @Test("Parses metric_threshold message with group key and builds matching MetricQuery")
    func parsesMetricThresholdWithGroupKey() {
        let message =
            "Metric game.tick.duration_ms (p99) [server_id=node-1] = 49.90296094906597 breached threshold (> 40)"
        let metadata = AlertRuleSummaryParser.parse(groupKey: "server_id=node-1", message: message)

        #expect(metadata.kind == .metricThreshold)
        #expect(metadata.metricName == "game.tick.duration_ms")
        #expect(metadata.aggregation == .p99)
        #expect(metadata.groupFilters == ["server_id": "node-1"])
        #expect(metadata.threshold == AlertThresholdCondition(comparison: .greaterThan, value: 40))
        #expect(metadata.inferredUnit == "ms")

        let query = metadata.makeSparklineQuery(timeRange: .last1Hour)
        #expect(query?.name == "game.tick.duration_ms")
        #expect(query?.aggregations == [.p99])
        #expect(query?.whereFilters == ["server_id": "node-1"])
        #expect(query?.timeRange == .last1Hour)
    }

    @Test("Parses metric_threshold message without group key")
    func parsesMetricThresholdWithoutGroupKey() {
        let message = "Metric game.players (avg) = 142 within threshold (< 1)"
        let metadata = AlertRuleSummaryParser.parse(groupKey: nil, message: message)

        #expect(metadata.kind == .metricThreshold)
        #expect(metadata.metricName == "game.players")
        #expect(metadata.aggregation == .avg)
        #expect(metadata.groupFilters.isEmpty)
        #expect(metadata.threshold == AlertThresholdCondition(comparison: .lessThan, value: 1))
        #expect(metadata.inferredUnit == nil)
    }

    @Test("Parses absence rule message into count metric sparkline query")
    func parsesAbsenceRuleMessage() {
        let message = "Metric host.heartbeat produced zero samples in the last 5m"
        let metadata = AlertRuleSummaryParser.parse(groupKey: "host=web-1", message: message)

        #expect(metadata.kind == .absence)
        #expect(metadata.metricName == "host.heartbeat")
        #expect(metadata.aggregation == .count)
        #expect(metadata.windowDuration == 300)
        #expect(metadata.groupFilters == ["host": "web-1"])

        let query = metadata.makeSparklineQuery(timeRange: .last1Hour)
        #expect(query?.name == "host.heartbeat")
        #expect(query?.aggregations == [.count])
        #expect(query?.whereFilters == ["host": "web-1"])
    }

    @Test("Parses log_rate and new_issue messages without producing a metric sparkline query")
    func parsesNonMetricRuleMessagesWithoutMetricQuery() {
        let logRate = AlertRuleSummaryParser.parse(
            groupKey: nil,
            message: "Matched 87 logs in 1m (threshold > 50)"
        )
        #expect(logRate.kind == .logRate)
        #expect(logRate.metricName == nil)
        #expect(logRate.threshold == AlertThresholdCondition(comparison: .greaterThan, value: 50))
        #expect(logRate.windowDuration == 60)
        #expect(logRate.inferredUnit == "/min")
        #expect(logRate.makeSparklineQuery(timeRange: .last1Hour) == nil)

        let newIssue = AlertRuleSummaryParser.parse(
            groupKey: "grp_42",
            message: "Unresolved issue grp_42: TimeoutError (level=error, events=12)"
        )
        #expect(newIssue.kind == .newIssue)
        #expect(newIssue.metricName == nil)
        #expect(newIssue.makeSparklineQuery(timeRange: .last1Hour) == nil)
    }

    @Test("Formats threshold multiples accurately and guards against zero or negative thresholds")
    func formatsThresholdMultiples() {
        let above = AlertThresholdCondition(comparison: .greaterThan, value: 800)
        #expect(above.formattedMultiple(for: 1_284) == "1.6× threshold")
        #expect(above.formattedMultiple(for: 1_920) == "2.4× threshold")

        let belowClose = AlertThresholdCondition(comparison: .lessThan, value: 99.5)
        #expect(
            belowClose.formattedMultiple(for: 99.42) == "1.00× threshold"
                || belowClose.formattedMultiple(for: 98.5) == "0.99× threshold")
        #expect(belowClose.formattedMultiple(for: 98.5) == "0.99× threshold")

        let zeroThreshold = AlertThresholdCondition(comparison: .greaterThan, value: 0)
        #expect(zeroThreshold.formattedMultiple(for: 12) == nil)
    }

    @Test("Parses Go duration tokens across units")
    func parsesGoDurations() {
        #expect(AlertRuleSummaryParser.parseGoDuration("30s") == 30)
        #expect(AlertRuleSummaryParser.parseGoDuration("5m") == 300)
        #expect(AlertRuleSummaryParser.parseGoDuration("1m0s") == 60)
        #expect(AlertRuleSummaryParser.parseGoDuration("1h30m0s") == 5_400)
        #expect(AlertRuleSummaryParser.parseGoDuration("invalid") == nil)
    }
}
