// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard Annotations — Label Extraction, Sanitization, Scoped Logs & Rendering")
struct DashboardAnnotationsPresentationTests {
    private static let baseDate = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Follows exact label extraction fallback chain for deployment and incident defaults")
    func labelExtractionDefaultFallbackChain() {
        let depExec = Self.makeExecution(kind: .deployment)
        let depWithRelease = Self.makeLog(release: "v4.2.0", body: "body", attributes: ["version": .string("v4.1.0")])
        #expect(TimeSeriesAnnotationBuilder.extractLabel(for: depWithRelease, execution: depExec) == "v4.2.0")

        let depWithVersion = Self.makeLog(body: "body", attributes: ["version": .string("2026.12")])
        #expect(TimeSeriesAnnotationBuilder.extractLabel(for: depWithVersion, execution: depExec) == "2026.12")

        let depEmptyBody = Self.makeLog(body: "   ")
        #expect(TimeSeriesAnnotationBuilder.extractLabel(for: depEmptyBody, execution: depExec) == "Deployment")

        let incExec = Self.makeExecution(kind: .incident)
        let incWithTitle = Self.makeLog(
            level: .error,
            body: "raw error",
            attributes: ["title": .string("DB Pool Exhausted"), "incident_id": .string("INC-42")]
        )
        #expect(TimeSeriesAnnotationBuilder.extractLabel(for: incWithTitle, execution: incExec) == "DB Pool Exhausted")

        let incWithID = Self.makeLog(level: .error, body: "raw error", attributes: ["incident_id": .string("INC-42")])
        #expect(TimeSeriesAnnotationBuilder.extractLabel(for: incWithID, execution: incExec) == "INC-42")
    }

    @Test("Explicit label_field reads promoted/scalar attributes and ignores non-scalar JSON values")
    func explicitLabelFieldExtraction() {
        let explicitAttrExec = Self.makeExecution(kind: .deployment, labelField: "attr.build_num")
        let numericAttrRecord = Self.makeLog(body: "fallback body", attributes: ["build_num": .integer(482)])
        #expect(TimeSeriesAnnotationBuilder.extractLabel(for: numericAttrRecord, execution: explicitAttrExec) == "482")

        let objectAttrRecord = Self.makeLog(
            body: "fallback body",
            attributes: ["build_num": .object(["nested": .string("ignored")])]
        )
        #expect(
            TimeSeriesAnnotationBuilder.extractLabel(for: objectAttrRecord, execution: explicitAttrExec)
                == "fallback body"
        )
    }

    @Test("Sanitizes control characters, BiDi overrides, newlines, whitespace, and enforces 64/32 length caps")
    func sanitizesControlBiDiAndLengthCaps() {
        let dirty = "  Deploy\u{0000} \u{202E}v2.5\n\t   rollout\u{2066}complete\u{200E}  "
        let cleaned = TimeSeriesAnnotationBuilder.sanitizeLabel(dirty)
        #expect(cleaned == "Deploy v2.5 rolloutcomplete")

        let longText = String(repeating: "a", count: 80)
        let capped64 = TimeSeriesAnnotationBuilder.sanitizeLabel(longText, maxLength: 64)
        #expect(capped64?.count == 64)
        #expect(capped64?.hasSuffix("…") == true)

        let capped32 = TimeSeriesAnnotationBuilder.sanitizeLabel(longText, maxLength: 32)
        #expect(capped32?.count == 32)
        #expect(capped32?.hasSuffix("…") == true)
    }

    @Test("Deduplicates identical persistedIDs while preserving two distinct simultaneous events")
    func deduplicatesReplayAndPreservesSimultaneousDistinctEvents() {
        let window = Self.baseDate...Self.baseDate.addingTimeInterval(3_600)
        let timestamp = Self.baseDate.addingTimeInterval(600)
        let execution = Self.makeExecution(kind: .deployment)
        let recordA = Self.makeLog(recordID: 10, timestamp: timestamp, release: "v1.0.0", body: "first")
        let recordB = Self.makeLog(recordID: 11, timestamp: timestamp, release: "v1.0.1", body: "second")
        let outOfWindow = Self.makeLog(
            recordID: 12,
            timestamp: Self.baseDate.addingTimeInterval(4_000),
            release: "v9.9.9",
            body: "outside"
        )

        let result = DashboardAnnotationRuntimeResult(
            execution: execution,
            state: .loaded(LogPage(logs: [recordA, recordA, recordB, outOfWindow], hasMore: false))
        )
        let overlay = TimeSeriesAnnotationBuilder.build(from: [result], window: window, isCompactLayout: false)
        #expect(overlay.events.count == 2)
        #expect(overlay.clusters.count == 1)
        #expect(overlay.clusters[0].count == 2)
    }

    @Test("Constructs exact scoped LogScope preserving project, filters, and tightened clamped absolute window")
    func buildsExactScopedLogScope() {
        let from = Self.baseDate
        let to = Self.baseDate.addingTimeInterval(3_600)
        let window = from...to
        let execution = Self.makeExecution(kind: .incident, project: "prod-api")
        let eventTime = from.addingTimeInterval(60)

        let scope = TimeSeriesAnnotationBuilder.makeLogScope(
            startTimestamp: eventTime,
            endTimestamp: eventTime,
            execution: execution,
            in: window
        )
        #expect(scope.project == "prod-api")
        #expect(scope.query == "rollout")
        #expect(scope.levels == [.error])
        #expect(scope.service == "checkout")
        #expect(scope.environment == "prod")
        #expect(scope.traceID == "trace-123")
        #expect(scope.attributes == ["event_type": "incident"])

        if case .absolute(let scopedFrom, let scopedTo) = scope.timeRange {
            #expect(scopedFrom == from)
            #expect(scopedTo == eventTime.addingTimeInterval(180))
        } else {
            Issue.record("Expected absolute timeRange for annotation LogScope")
        }
    }

    @Test("Preserves release and server_id filters through LogScope, toLogQuery, and LogFilterState(scope:)")
    func preservesReleaseAndServerIDFiltersInScopedLogDrilldown() throws {
        let from = Self.baseDate
        let to = Self.baseDate.addingTimeInterval(3_600)
        let document = Self.makeFilteredAnnotationDocument()
        let plan = DashboardQueryPlanner.compile(document: document, now: to)
        let position = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        guard case .executable(let widgetExecution) = plan.widgetPlan(at: position)?.state,
            let annotationExecution = widgetExecution.annotations.first
        else {
            Issue.record("Expected executable timeseries widget with compiled deployment annotation")
            return
        }

        let eventTime = from.addingTimeInterval(900)
        let scope = TimeSeriesAnnotationBuilder.makeLogScope(
            startTimestamp: eventTime,
            endTimestamp: eventTime,
            execution: annotationExecution,
            in: from...to
        )
        #expect(scope.release == "v2.4.0")
        #expect(scope.serverID == "api-01")
        #expect(scope.service == "checkout")

        let queryFromScope = scope.toLogQuery(limit: 50)
        #expect(queryFromScope.release == "v2.4.0")
        #expect(queryFromScope.serverID == "api-01")
        #expect(queryFromScope.service == "checkout")

        let filterState = LogFilterState(scope: scope)
        #expect(
            filterState.predicate(for: .promoted(.release))
                == LogPredicate.equals(.promoted(.release), "v2.4.0")
        )
        #expect(
            filterState.predicate(for: .promoted(.serverID))
                == LogPredicate.equals(.promoted(.serverID), "api-01")
        )
        #expect(filterState.service == "checkout")

        let queryFromFilter = filterState.toLogQuery(limit: 50)
        #expect(queryFromFilter.release == "v2.4.0")
        #expect(queryFromFilter.serverID == "api-01")
        #expect(queryFromFilter.service == "checkout")
    }

    @MainActor
    @Test("TimeSeriesWidgetView forwards annotations cleanly across compact, regular, and Glance modes")
    func timeSeriesWidgetViewRendersAnnotationsAcrossModes() {
        let outcome = Self.makeAnnotatedTimeSeriesOutcome()
        if case .loaded(let presentation) = outcome {
            #expect(presentation.annotationOverlay.clusters.count == 1)
            #expect(presentation.accessibilitySummary.contains("1 deployment"))
        } else {
            Issue.record("Expected loaded TimeSeriesWidgetPresentation")
        }

        let configurations: [(DashboardRowHeight, DashboardLayoutWidthMode)] = [
            (.medium, .regular),
            (.compact, .compact),
        ]
        for (height, widthMode) in configurations {
            for mode in [DashboardPresentationMode.viewer, .glance] {
                let view = TimeSeriesWidgetView(
                    title: "API Latency",
                    rowHeight: height,
                    widthMode: widthMode,
                    presentationMode: mode,
                    outcome: outcome,
                    onOpenScopedLogs: { _ in }
                )
                let controller = UIHostingController(rootView: view)
                controller.view.frame = CGRect(x: 0, y: 0, width: widthMode == .compact ? 240 : 480, height: 240)
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                #expect(controller.sizeThatFits(in: CGSize(width: 480, height: 400)).height > 0)
            }
        }
    }
}

extension DashboardAnnotationsPresentationTests {
    private static func makeExecution(
        kind: DashboardAnnotationKind,
        labelField: String? = nil,
        project: String? = "prod-api"
    ) -> DashboardAnnotationExecution {
        let window = DashboardAbsoluteWindow(from: baseDate, to: baseDate.addingTimeInterval(3_600))
        return DashboardAnnotationExecution(
            queryName: kind == .deployment ? "deploys" : "incidents",
            kind: kind,
            label: nil,
            labelField: labelField,
            request: CanonicalLogRequest(
                project: project,
                window: window,
                search: "rollout",
                levels: kind == .incident ? [.error] : [.info],
                service: "checkout",
                serverID: nil,
                environment: "prod",
                release: nil,
                traceID: "trace-123",
                attributes: [DashboardCanonicalFilter(key: "event_type", value: kind.rawValue)],
                limit: 50
            )
        )
    }

    private static func makeLog(
        recordID: Int64? = nil,
        timestamp: Date = baseDate,
        level: LogLevel = .info,
        release: String? = nil,
        body: String,
        attributes: [String: JSONValue] = [:]
    ) -> LogRecord {
        LogRecord(
            recordID: recordID,
            timestamp: timestamp,
            projectID: "prod-api",
            level: level,
            severity: level == .error ? 17 : 9,
            release: release,
            body: body,
            attributes: attributes
        )
    }

    private static func makeAnnotatedTimeSeriesOutcome() -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        let from = baseDate
        let to = baseDate.addingTimeInterval(3_600)
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
            kind: .known(.timeseries),
            title: "API Latency",
            metric: "http.server.duration",
            aggregation: .p99,
            annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment)]
        )
        let doc = DashboardDocument(
            version: 1,
            dashboard: "ts-render",
            title: "TS Render",
            project: "prod-api",
            queries: ["deploys": DashboardNamedQuery(source: .logs)],
            sections: [
                DashboardSection(id: "s1", title: "S1", rows: [DashboardRow(height: .medium, widgets: [widget])])
            ]
        )
        let annotationResult = DashboardAnnotationRuntimeResult(
            execution: makeExecution(kind: .deployment),
            state: .loaded(
                LogPage(
                    logs: [
                        makeLog(recordID: 55, timestamp: from.addingTimeInterval(900), release: "v2.5.0", body: "Rel")
                    ],
                    hasMore: false
                )
            )
        )
        return TimeSeriesWidgetPresentationBuilder.build(
            widget: widget,
            document: doc,
            data: .metric(primary: makeLatencyMetricResult(from: from, to: to), previousWindow: nil),
            annotationResults: [annotationResult],
            isCompactLayout: false,
            resolvedWindow: DashboardAbsoluteWindow(from: from, to: to)
        )
    }

    private static func makeFilteredAnnotationDocument() -> DashboardDocument {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
            kind: .known(.timeseries),
            metric: "http.server.duration",
            aggregation: .p99,
            annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment)]
        )
        return DashboardDocument(
            version: 1,
            dashboard: "deploy-filter-drilldown",
            title: "Deploy Filter Drilldown",
            project: "prod-api",
            queries: [
                "deploys": DashboardNamedQuery(
                    source: .logs,
                    whereFilters: [
                        "release": "v2.4.0",
                        "server_id": "api-01",
                        "service": "checkout",
                    ]
                )
            ],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "S1",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }

    private static func makeLatencyMetricResult(from: Date, to: Date) -> MetricQueryResult {
        MetricQueryResult(
            name: "http.server.duration",
            from: from,
            to: to,
            step: 60,
            series: [
                MetricSeries(
                    name: "http.server.duration",
                    type: .distribution,
                    unit: "ms",
                    points: [
                        MetricPoint(timestamp: from, values: ["p99": 40], count: 10),
                        MetricPoint(timestamp: to, values: ["p99": 85], count: 12),
                    ]
                )
            ]
        )
    }
}
