// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

private struct StreamStateExpectation {
    let state: LogTailStreamState
    let badge: String
    let severity: ObserveSeverity
}

private struct NavigationFixture {
    let document: DashboardDocument
    let volumeWidget: DashboardWidget
    let streamWidget: DashboardWidget
}

private enum LogWidgetTestFactory {
    static let referenceNow = Date(timeIntervalSince1970: 1_765_000_000)

    static func makeLogRecord(
        recordID: Int64? = nil,
        secondsAgo: TimeInterval = 30,
        level: LogLevel = .info,
        service: String? = "checkout-api",
        environment: String? = "prod",
        traceID: String? = nil,
        body: String = "handled request",
        attributes: [String: JSONValue] = [:]
    ) -> LogRecord {
        LogRecord(
            recordID: recordID,
            timestamp: referenceNow.addingTimeInterval(-secondsAgo),
            projectID: "proj-1",
            level: level,
            service: service,
            environment: environment,
            traceID: traceID,
            body: body,
            attributes: attributes
        )
    }

    static func makeNavigationDocument() -> NavigationFixture {
        let volumeWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "logs", rowIndex: 0, widgetIndex: 0),
            kind: .known(.logVolume),
            title: "Checkout errors",
            range: "30m",
            whereFilters: ["service": "$svc", "env": "$env", "region": "us-east", "trace_id": "trace-42"],
            levels: [.error, .fatal],
            search: "timeout $env",
            limit: 200
        )
        let streamWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "logs", rowIndex: 0, widgetIndex: 1),
            kind: .known(.logStream),
            title: "Live checkout tail",
            whereFilters: ["service": "$svc", "environment": "$env", "http.route": "/checkout"],
            levels: [.warn, .error],
            search: "stripe",
            limit: 40
        )
        let document = DashboardDocument(
            dashboard: "ops-logs",
            title: "Ops logs",
            project: "payments",
            range: "1h",
            variables: [
                DashboardVariable(name: "svc", values: ["checkout-api"], defaultValue: "checkout-api"),
                DashboardVariable(name: "env", values: ["prod"], defaultValue: "prod"),
            ],
            sections: [
                DashboardSection(
                    id: "logs",
                    title: "Logs",
                    rows: [DashboardRow(height: .medium, widgets: [volumeWidget, streamWidget])]
                )
            ]
        )
        return NavigationFixture(document: document, volumeWidget: volumeWidget, streamWidget: streamWidget)
    }

    @MainActor
    static func makeRenderContext(
        widget: DashboardWidget,
        document: DashboardDocument,
        plan: DashboardQueryPlan,
        data: DashboardWidgetData,
        navigation: DashboardNavigationActions
    ) -> DashboardWidgetRenderContext {
        DashboardWidgetRenderContext(
            widget: widget,
            position: widget.position,
            rowHeight: .medium,
            columnSpan: 6,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: plan,
            widgetPlan: plan.widgetPlan(at: widget.position),
            data: data,
            isRefreshing: false,
            lastSucceededAt: referenceNow,
            effectiveTimeRange: .last1Hour,
            resolvedWindow: plan.resolvedBoardWindow,
            issueSparkline: { _ in nil },
            navigation: navigation,
            now: { referenceNow }
        )
    }
}

@Suite("Dashboard Log Volume Widget")
struct DashboardLogVolumeWidgetTests {
    @Test("log_volume stacks levels deterministically with error and fatal strictly on top")
    func logVolumeStacksErrorAndFatalOnTop() throws {
        let records = [
            LogWidgetTestFactory.makeLogRecord(recordID: 1, secondsAgo: 600, level: .fatal, body: "panic"),
            LogWidgetTestFactory.makeLogRecord(recordID: 2, secondsAgo: 600, level: .trace, body: "trace"),
            LogWidgetTestFactory.makeLogRecord(recordID: 3, secondsAgo: 600, level: .error, body: "timeout"),
            LogWidgetTestFactory.makeLogRecord(recordID: 4, secondsAgo: 600, level: .info, body: "started"),
            LogWidgetTestFactory.makeLogRecord(recordID: 5, secondsAgo: 600, level: .warn, body: "retry"),
            LogWidgetTestFactory.makeLogRecord(recordID: 6, secondsAgo: 600, level: .debug, body: "payload"),
            LogWidgetTestFactory.makeLogRecord(recordID: 7, secondsAgo: 600, level: .error, body: "db error"),
        ]
        let presentation = DashboardLogVolumeBuilder.build(
            page: LogPage(logs: records, hasMore: false),
            timeRange: .last1Hour,
            bucketStep: 300,
            requestedLimit: 500,
            now: LogWidgetTestFactory.referenceNow
        )

        #expect(presentation.buckets.count == 12)
        #expect(presentation.returnedRecordCount == 7)
        #expect(presentation.peakBucketCount == 7)
        #expect(presentation.isTruncated == false)
        #expect(presentation.errorAndFatalCount == 3)

        let populatedBucket = try #require(presentation.buckets.first { $0.totalCount > 0 })
        #expect(populatedBucket.segments.map(\.level) == [.trace, .debug, .info, .warn, .error, .fatal])
        #expect(populatedBucket.segments.map(\.yStart) == [0, 1, 2, 3, 4, 6])
        #expect(populatedBucket.segments.map(\.yEnd) == [1, 2, 3, 4, 6, 7])
        #expect(populatedBucket.highestLevel == .fatal)
        #expect(presentation.levelSummaries.map(\.code) == ["FTL", "ERR", "WRN", "INF", "DBG", "TRC"])
        #expect(presentation.accessibilitySummary.contains("2 error"))
        #expect(presentation.accessibilitySummary.contains("1 fatal"))
    }

    @Test("log_volume states bounded sample truncation when hasMore, nextCursor, or limit is reached")
    func logVolumeReportsBoundedSampleTruncation() {
        let records = [
            LogWidgetTestFactory.makeLogRecord(recordID: 1, secondsAgo: 60, level: .error, body: "err-1"),
            LogWidgetTestFactory.makeLogRecord(recordID: 2, secondsAgo: 120, level: .info, body: "ok-2"),
        ]

        let hasMore = DashboardLogVolumeBuilder.build(
            page: LogPage(logs: records, nextCursor: "cur-page-2", hasMore: true),
            timeRange: .last15Minutes,
            requestedLimit: 100,
            now: LogWidgetTestFactory.referenceNow
        )
        #expect(hasMore.isTruncated == true)
        #expect(hasMore.subtitle.contains("bounded sample"))
        #expect(hasMore.sampleCaption?.contains("older logs remain unsearched") == true)
        #expect(hasMore.sampleCaption?.contains("limit 100 reached") == false)
        #expect(hasMore.accessibilitySummary.contains("Bounded sample"))
        #expect(hasMore.accessibilitySummary.contains("search incomplete"))

        let limitReached = DashboardLogVolumeBuilder.build(
            page: LogPage(logs: records, nextCursor: nil, hasMore: false),
            timeRange: .last15Minutes,
            requestedLimit: 2,
            now: LogWidgetTestFactory.referenceNow
        )
        #expect(limitReached.isTruncated == true)
        #expect(limitReached.sampleCaption?.contains("limit 2 reached") == true)

        let untruncated = DashboardLogVolumeBuilder.build(
            page: LogPage(logs: records, nextCursor: nil, hasMore: false),
            timeRange: .last15Minutes,
            requestedLimit: 50,
            now: LogWidgetTestFactory.referenceNow
        )
        #expect(untruncated.isTruncated == false)
        #expect(untruncated.sampleCaption == nil)
    }

    @Test("log_volume handles empty pages, out-of-window timestamps, and clamps bucket counts")
    func logVolumeHandlesEmptyAndClampedBuckets() {
        let empty = DashboardLogVolumeBuilder.build(
            page: LogPage(logs: [], nextCursor: nil, hasMore: false),
            timeRange: .last1Hour,
            now: LogWidgetTestFactory.referenceNow
        )
        #expect(empty.isEmpty == true)
        #expect(empty.subtitle == "0 logs in the last 1h")
        #expect(empty.accessibilitySummary.contains("No matching logs"))

        let outOfWindow = LogWidgetTestFactory.makeLogRecord(recordID: 1, secondsAgo: 7_200, level: .warn, body: "old")
        let partial = DashboardLogVolumeBuilder.build(
            page: LogPage(logs: [outOfWindow], nextCursor: nil, hasMore: false),
            timeRange: .last15Minutes,
            bucketStep: 1,
            now: LogWidgetTestFactory.referenceNow
        )
        #expect(partial.buckets.count == DashboardLogVolumeBuilder.maxBucketCount)
        #expect(partial.inWindowRecordCount == 0)
        #expect(partial.sampleCaption?.contains("0 of 1") == true)
    }

    @Test("log_volume tap opens scoped Logs preserving effective search, levels, service, env, attributes, and range")
    @MainActor
    func logVolumeTapPreservesEffectiveScope() throws {
        let fixture = LogWidgetTestFactory.makeNavigationDocument()
        let plan = DashboardQueryPlanner.compile(
            document: fixture.document,
            viewerState: DashboardViewerState(),
            metricDiscovery: DashboardMetricDiscovery(),
            now: LogWidgetTestFactory.referenceNow
        )

        var capturedScopes: [LogScope] = []
        let navigation = DashboardNavigationActions(openScopedLogs: { capturedScopes.append($0) })
        let context = LogWidgetTestFactory.makeRenderContext(
            widget: fixture.volumeWidget,
            document: fixture.document,
            plan: plan,
            data: .log(
                primary: LogPage(
                    logs: [LogWidgetTestFactory.makeLogRecord(recordID: 1, level: .error)], hasMore: false),
                previousWindow: nil,
                bucketStep: 60
            ),
            navigation: navigation
        )

        let registry = DashboardWidgetRendererRegistry.telemetryWidgets()
        let registration = try #require(registry.registration(for: .known(.logVolume)))
        let chrome = try #require(registration.chrome?(context))
        chrome.onTap?()

        let scope = try #require(capturedScopes.first)
        #expect(scope.project == "payments")
        #expect(scope.timeRange == .relative(1_800))
        #expect(scope.query == "timeout prod")
        #expect(scope.levels == [.error, .fatal])
        #expect(scope.service == "checkout-api")
        #expect(scope.environment == "prod")
        #expect(scope.traceID == "trace-42")
        #expect(scope.attributes == ["region": "us-east"])
    }
}

@Suite("Dashboard Log Stream Widget")
struct DashboardLogStreamWidgetTests {
    @Test("log_stream projects every SSE lifecycle state with non-color cues and explicit limit caption")
    func logStreamProjectsAllLifecycleStates() {
        let entry = LogEntry(
            id: "10",
            record: LogWidgetTestFactory.makeLogRecord(
                recordID: 10,
                secondsAgo: 5,
                level: .error,
                service: "payments",
                traceID: "abcdef1234567890",
                body: "payment gateway rejected card",
                attributes: ["region": .string("us-east")]
            ),
            arrivalSequence: 1
        )
        let expectations = [
            StreamStateExpectation(state: .idle, badge: "Idle", severity: .neutral),
            StreamStateExpectation(state: .connecting, badge: "Connecting", severity: .neutral),
            StreamStateExpectation(state: .connected, badge: "Live", severity: .healthy),
            StreamStateExpectation(
                state: .reconnecting(attempt: 3, nextRetryDelay: 4.2),
                badge: "Reconnecting",
                severity: .warning
            ),
            StreamStateExpectation(state: .stopped, badge: "Paused", severity: .neutral),
            StreamStateExpectation(
                state: .failed(.unauthorized(message: "Token expired")),
                badge: "Failed",
                severity: .critical
            ),
        ]
        for expected in expectations {
            let snapshot = DashboardLogStreamSnapshot(
                entries: [entry],
                bufferLimit: 50,
                didEvictRecords: true,
                streamState: expected.state,
                lastUpdatedAt: LogWidgetTestFactory.referenceNow
            )
            let result = DashboardLogStreamPresentation.make(
                snapshot: snapshot,
                timeZone: TimeZone(secondsFromGMT: 0) ?? .current
            )
            #expect(result.status.badgeLabel == expected.badge)
            #expect(result.status.severity == expected.severity)
            #expect(!result.status.systemImage.isEmpty)
            #expect(result.limitCaption.lowercased().contains("limited to 50 newest"))
            #expect(result.rows.first?.service == "payments")
            #expect(result.rows.first?.levelCode == "ERR")
        }
    }

    @Test("log_stream caps visible rows to bufferLimit and bounds expanded row count")
    func logStreamBoundsRowsAndExpansion() {
        let entries = (1...6).map { index in
            LogEntry(
                id: "\(index)",
                record: LogWidgetTestFactory.makeLogRecord(
                    recordID: Int64(index),
                    secondsAgo: TimeInterval(index),
                    body: "msg-\(index)"
                ),
                arrivalSequence: UInt64(index)
            )
        }
        let presentation = DashboardLogStreamPresentation.make(
            snapshot: DashboardLogStreamSnapshot(
                entries: entries,
                bufferLimit: 4,
                didEvictRecords: true,
                streamState: .connected
            )
        )
        #expect(presentation.rows.map(\.id) == ["1", "2", "3", "4"])

        var expanded: [String] = []
        for id in ["1", "2", "3", "4"] {
            expanded = DashboardLogStreamPresentation.togglingExpanded(
                rowID: id,
                in: expanded,
                visibleRows: presentation.rows,
                maxExpanded: 2
            )
        }
        #expect(expanded == ["3", "4"])

        let pruned = DashboardLogStreamPresentation.pruneExpandedIDs(
            ["1", "4", "evicted-99"],
            visibleRows: presentation.rows,
            maxExpanded: 2
        )
        #expect(pruned == ["1", "4"])
    }

    @Test("log_stream preserves effective filters for scoped Logs and avoids nested card tap")
    @MainActor
    func logStreamPreservesEffectiveScopeAndChrome() throws {
        let fixture = LogWidgetTestFactory.makeNavigationDocument()
        let plan = DashboardQueryPlanner.compile(
            document: fixture.document,
            viewerState: DashboardViewerState(),
            metricDiscovery: DashboardMetricDiscovery(),
            now: LogWidgetTestFactory.referenceNow
        )

        let context = LogWidgetTestFactory.makeRenderContext(
            widget: fixture.streamWidget,
            document: fixture.document,
            plan: plan,
            data: .logStream(
                DashboardLogStreamSnapshot(
                    entries: [],
                    bufferLimit: 40,
                    didEvictRecords: false,
                    streamState: .reconnecting(attempt: 2, nextRetryDelay: 3.1)
                )
            ),
            navigation: DashboardNavigationActions()
        )

        let scope = DashboardTelemetryNavigation.logScope(for: context)
        #expect(scope.project == "payments")
        #expect(scope.timeRange == .last1Hour)
        #expect(scope.query == "stripe")
        #expect(scope.levels == [.warn, .error])
        #expect(scope.service == "checkout-api")
        #expect(scope.environment == "prod")
        #expect(scope.attributes == ["http.route": "/checkout"])

        let registry = DashboardWidgetRendererRegistry.telemetryWidgets()
        let registration = try #require(registry.registration(for: .known(.logStream)))
        let chrome = try #require(registration.chrome?(context))
        #expect(chrome.onTap == nil)
        #expect(chrome.headerStatus?.label == "Reconnecting")
        #expect(chrome.severity == .warning)
    }
}
