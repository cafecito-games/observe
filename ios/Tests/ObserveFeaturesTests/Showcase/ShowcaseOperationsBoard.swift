// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Builder for the Operations, Logs, Alerts & Traces gallery sheet (`gallery-operations-{dark,light}.png`).
internal enum ShowcaseOperationsBoard {
    typealias Factory = ShowcaseTelemetryFactory

    private struct LogBucketCounts {
        let info: Int
        let warn: Int
        let error: Int
    }

    private struct StreamLogSample {
        let recordID: Int64
        let secondsAgo: TimeInterval
        let level: LogLevel
        let service: String
        let traceID: String
        let body: String
    }

    static func makeBoard() -> ShowcaseBoard {
        let slug = "gallery-operations"
        let stateTimeline = makeStateTimelineEntry(sectionID: slug, row: 0, widgetIndex: 0, span: 7)
        let statusGrid = makeRegionalStatusGridEntry(sectionID: slug, row: 0, widgetIndex: 1, span: 5)
        let logVolume = makeLogVolumeEntry(sectionID: slug, row: 1, widgetIndex: 0, span: 5)
        let logStream = makeLogStreamEntry(sectionID: slug, row: 1, widgetIndex: 1, span: 7)
        let alertStatus = makeAlertStatusEntry(sectionID: slug, row: 2, widgetIndex: 0, span: 4)
        let alertList = makeAlertListEntry(sectionID: slug, row: 2, widgetIndex: 1, span: 8)
        let issueList = makeIssueListEntry(sectionID: slug, row: 3, widgetIndex: 0, span: 4)
        let transactions = makeTransactionsEntry(sectionID: slug, row: 3, widgetIndex: 1, span: 4)
        let sessionHealth = makeSessionHealthEntry(sectionID: slug, row: 3, widgetIndex: 2, span: 4)

        let subtitle =
            "state_timeline · status_grid · log_volume · log_stream · "
            + "alert_status · alert_list · issue_list · transactions · session_health"

        return ShowcaseBoard(
            slug: slug,
            eyebrow: "Widget Gallery · 04",
            title: "Operations, Logs, Alerts & Traces",
            subtitle: subtitle,
            badgeText: "Last 1h · Live SSE",
            rows: [
                ShowcaseRow(height: .medium, minimumHeightOverride: 244, entries: [stateTimeline, statusGrid]),
                ShowcaseRow(height: .medium, minimumHeightOverride: 268, entries: [logVolume, logStream]),
                ShowcaseRow(height: .medium, minimumHeightOverride: 248, entries: [alertStatus, alertList]),
                ShowcaseRow(
                    height: .medium,
                    minimumHeightOverride: 280,
                    entries: [issueList, transactions, sessionHealth]
                ),
            ]
        )
    }

    private static func makeStateTimelineEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let stateMap = [
            DashboardStateMapping(label: "Healthy", tone: .healthy, value: 1),
            DashboardStateMapping(label: "Degraded", tone: .warning, value: 2),
            DashboardStateMapping(label: "Maintenance", tone: .info, value: 3),
            DashboardStateMapping(label: "Down", tone: .critical, value: 0),
        ]
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.stateTimeline),
            title: "Service Availability Timeline",
            span: span,
            metric: "service.probe.state",
            groupBy: ["service"],
            aggregation: .last,
            step: "5m",
            stateMap: stateMap
        )
        let serviceStates: [(String, [Double])] = [
            ("edge-gateway", [1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1]),
            ("checkout-api", [1, 1, 1, 1, 2, 2, 1, 1, 1, 1, 1, 1]),
            ("payments", [1, 1, 1, 1, 2, 0, 2, 1, 1, 1, 1, 1]),
            ("inventory", [1, 1, 3, 3, 1, 1, 1, 1, 1, 1, 1, 1]),
        ]
        let series = serviceStates.map { service, states in
            Factory.makeSeries(
                name: "service.probe.state",
                labels: ["service": service],
                aggregation: .last,
                values: states,
                stepSeconds: 300
            )
        }
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "service.probe.state", step: 300, series: series),
                previousWindow: nil
            )
        )
    }

    private static func makeRegionalStatusGridEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.statusGrid),
            title: "Regional Edge Nodes",
            span: span,
            metric: "edge.node.cpu",
            groupBy: ["region"],
            aggregation: .last,
            unit: "%",
            colourBy: DashboardColourThresholds(warnAbove: 75, criticalAbove: 90),
            freshness: "5m",
            statusSort: .severity,
            tileValues: true
        )
        let nodes: [(String, Double)] = [
            ("us-east-1", 92.4), ("eu-west-1", 79.8), ("us-west-2", 61.2),
            ("eu-central", 54.6), ("ap-south-1", 46.1), ("ap-east-1", 38.4),
        ]
        let series = nodes.map { region, cpu in
            Factory.makeScalarSeries(
                name: "edge.node.cpu",
                unit: "%",
                labels: ["region": region],
                aggregation: .last,
                value: cpu,
                timestamp: Factory.referenceNow.addingTimeInterval(-25)
            )
        }
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "edge.node.cpu", series: series),
                previousWindow: nil
            )
        )
    }

    private static func makeLogVolumeEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.logVolume),
            title: "Structured Log Volume",
            span: span,
            levels: [.info, .warn, .error],
            limit: 500
        )
        let countsList = [
            LogBucketCounts(info: 9, warn: 2, error: 0), LogBucketCounts(info: 11, warn: 2, error: 1),
            LogBucketCounts(info: 10, warn: 3, error: 0), LogBucketCounts(info: 12, warn: 3, error: 1),
            LogBucketCounts(info: 14, warn: 5, error: 3), LogBucketCounts(info: 13, warn: 7, error: 5),
            LogBucketCounts(info: 11, warn: 6, error: 4), LogBucketCounts(info: 10, warn: 4, error: 2),
            LogBucketCounts(info: 12, warn: 3, error: 1), LogBucketCounts(info: 11, warn: 2, error: 0),
            LogBucketCounts(info: 10, warn: 2, error: 1), LogBucketCounts(info: 9, warn: 2, error: 0),
        ]
        var records: [LogRecord] = []
        var nextID: Int64 = 1
        for (bucketIndex, counts) in countsList.enumerated() {
            let bucketStart = Factory.oneHourStart.addingTimeInterval(Double(bucketIndex) * 300)
            appendLogBucket(into: &records, nextID: &nextID, start: bucketStart, level: .info, count: counts.info)
            appendLogBucket(into: &records, nextID: &nextID, start: bucketStart, level: .warn, count: counts.warn)
            appendLogBucket(into: &records, nextID: &nextID, start: bucketStart, level: .error, count: counts.error)
        }
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .log(primary: LogPage(logs: records, hasMore: false), previousWindow: nil, bucketStep: 300)
        )
    }

    private static func appendLogBucket(
        into records: inout [LogRecord],
        nextID: inout Int64,
        start: Date,
        level: LogLevel,
        count: Int
    ) {
        for offset in 0..<count {
            records.append(
                LogRecord(
                    recordID: nextID,
                    timestamp: start.addingTimeInterval(Double(offset) * 12 + 10),
                    projectID: "observe-prod",
                    level: level,
                    service: "checkout-api",
                    environment: "prod",
                    body: "checkout request processed"
                )
            )
            nextID += 1
        }
    }
}

extension ShowcaseOperationsBoard {
    private static func makeLogStreamEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.logStream),
            title: "Live Checkout Logs",
            span: span,
            whereFilters: ["service": "checkout-api"],
            levels: [.info, .warn, .error],
            limit: 40
        )
        let samples = makeStreamLogSamples()
        let entries = samples.enumerated().map { index, sample in
            LogEntry(
                id: "stream-\(sample.recordID)",
                record: LogRecord(
                    recordID: sample.recordID,
                    timestamp: Factory.referenceNow.addingTimeInterval(-sample.secondsAgo),
                    projectID: "observe-prod",
                    level: sample.level,
                    service: sample.service,
                    environment: "prod",
                    traceID: sample.traceID,
                    body: sample.body
                ),
                arrivalSequence: UInt64(index + 1)
            )
        }
        let snapshot = DashboardLogStreamSnapshot(
            entries: entries,
            bufferLimit: 40,
            didEvictRecords: false,
            streamState: .connected,
            lastUpdatedAt: Factory.referenceNow
        )
        return ShowcaseWidgetEntry(widget: widget, data: .logStream(snapshot))
    }

    private static func makeStreamLogSamples() -> [StreamLogSample] {
        [
            StreamLogSample(
                recordID: 901, secondsAgo: 4, level: .error, service: "payments", traceID: "9f42c1a80e7b4412",
                body: "stripe capture failed: upstream 502 after 2 retries (order_id=ord_88412)"
            ),
            StreamLogSample(
                recordID: 902, secondsAgo: 14, level: .warn, service: "checkout-api", traceID: "7a18d2f93c114088",
                body: "redis connection pool at 88% capacity; queued 14ms before acquire"
            ),
            StreamLogSample(
                recordID: 903, secondsAgo: 29, level: .info, service: "checkout-api", traceID: "3c65e0b19d224109",
                body: "POST /v2/checkout completed 201 Created in 118ms (region=us-east)"
            ),
            StreamLogSample(
                recordID: 904, secondsAgo: 48, level: .warn, service: "inventory", traceID: "4e09b7c42a314950",
                body: "SKU reservation lock contention detected on warehouse=east-2"
            ),
            StreamLogSample(
                recordID: 905, secondsAgo: 63, level: .info, service: "edge-gateway", traceID: "1b82f5d64e704318",
                body: "TLS session cache hit rate 98.4% across edge pop iad-03"
            ),
        ]
    }
}
