// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Calendar Heatmap Query Planning, Resolvers & Store Stale-Discard")
struct CalendarHeatmapPlannerTests {
    private let now = Date(timeIntervalSince1970: 1_775_000_000)

    private func makeBoard(
        range: String = "2160h",
        widgets: [DashboardWidget],
        queries: [String: DashboardNamedQuery] = [:]
    ) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "daily-activity",
            title: "Daily activity",
            project: "prod-api",
            range: range,
            queries: queries,
            sections: [
                DashboardSection(
                    id: "activity",
                    title: "Activity",
                    rows: [DashboardRow(height: .medium, widgets: widgets)]
                )
            ]
        )
    }

    private func compileSingleWidget(
        _ widget: DashboardWidget,
        range: String = "2160h",
        queries: [String: DashboardNamedQuery] = [:]
    ) throws -> DashboardWidgetPlanState {
        let document = makeBoard(range: range, widgets: [widget], queries: queries)
        let plan = DashboardQueryPlanner.compile(document: document, viewerState: DashboardViewerState(), now: now)
        return try #require(plan.widgetPlan(at: widget.position)).state
    }

    @Test("DashboardTimeZoneResolver matches Go IsValidTimeZone acceptance and fail-closed rejections")
    func timeZoneResolverParity() {
        let validZones = [
            "UTC", "Etc/UTC", "America/New_York", "America/Argentina/Buenos_Aires",
            "Asia/Kolkata", "Asia/Kathmandu", "Europe/London",
        ]
        for zone in validZones {
            #expect(DashboardTimeZoneResolver.isValid(zone), "Expected valid zone: \(zone)")
            #expect(DashboardTimeZoneResolver.resolve(zone) != nil)
        }

        let invalidZones = [
            "", "   ", " UTC ", "Local", "EST", "PST", "+05:30", "GMT+5", "UTC+5",
            "america/new_york", "Mars/Olympus", "../Etc/UTC",
        ]
        for zone in invalidZones {
            #expect(!DashboardTimeZoneResolver.isValid(zone), "Expected invalid zone: \(zone)")
            #expect(DashboardTimeZoneResolver.resolve(zone) == nil)
        }
    }

    @Test("CalendarHeatmapStepResolver derives exact offset-aligned steps across UTC, DST, half-hour, and 45m zones")
    func stepResolverDerivesExactOffsetAlignedSteps() throws {
        let window = DashboardAbsoluteWindow(from: now.addingTimeInterval(-90 * 86_400), to: now)
        let utc = try #require(DashboardTimeZoneResolver.resolve("UTC"))
        let etcUTC = try #require(DashboardTimeZoneResolver.resolve("Etc/UTC"))
        let newYork = try #require(DashboardTimeZoneResolver.resolve("America/New_York"))
        let kolkata = try #require(DashboardTimeZoneResolver.resolve("Asia/Kolkata"))
        let kathmandu = try #require(DashboardTimeZoneResolver.resolve("Asia/Kathmandu"))

        #expect(CalendarHeatmapStepResolver.resolveStep(for: window, in: utc) == 86_400)
        #expect(CalendarHeatmapStepResolver.resolveStep(for: window, in: etcUTC) == 86_400)
        #expect(CalendarHeatmapStepResolver.resolveStep(for: window, in: newYork) == 3_600)
        #expect(CalendarHeatmapStepResolver.resolveStep(for: window, in: kolkata) == 1_800)
        #expect(CalendarHeatmapStepResolver.resolveStep(for: window, in: kathmandu) == 900)
    }

    @Test("Plans metric and log-backed calendar_heatmap with derived steps and request deduplication")
    func plansMetricAndLogBackedWidgetsWithDeduplication() throws {
        let position0 = DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 0)
        let position1 = DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 1)
        let position2 = DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 2)
        let position3 = DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 3)

        let widgets = [
            DashboardWidget(
                position: position0, kind: .known(.calendarHeatmap),
                metric: "incidents.total", aggregation: .sum, timeZone: "America/New_York"
            ),
            DashboardWidget(
                position: position1, kind: .known(.calendarHeatmap),
                metric: "incidents.total", aggregation: .sum, timeZone: "America/New_York"
            ),
            DashboardWidget(
                position: position2, kind: .known(.calendarHeatmap),
                source: .logs, timeZone: "Asia/Kolkata", levels: [.error, .fatal], search: "timeout"
            ),
            DashboardWidget(
                position: position3, kind: .known(.calendarHeatmap),
                source: .logs, timeZone: "Asia/Kolkata", levels: [.fatal, .error], search: "timeout"
            ),
        ]

        let plan = DashboardQueryPlanner.compile(
            document: makeBoard(widgets: widgets), viewerState: DashboardViewerState(), now: now
        )
        #expect(plan.requests.count == 2)

        guard case .executable(let metricExec) = plan.widgetPlan(at: position0)?.state,
            case .metric(let metricRequest) = metricExec.primaryRequest
        else {
            Issue.record("Expected metric execution for metric calendar_heatmap")
            return
        }
        #expect(metricRequest.step == 3_600 && metricRequest.aggregations == [.sum])
        #expect(metricRequest.groupBy.isEmpty && metricRequest.top == nil)

        guard case .executable(let logExec) = plan.widgetPlan(at: position2)?.state,
            case .metricBatch(let batchRequest) = logExec.primaryRequest
        else {
            Issue.record("Expected metricBatch execution for log calendar_heatmap")
            return
        }
        #expect(batchRequest.step == 1_800 && batchRequest.queries.first?.source == .logs)
        #expect(batchRequest.formulas.first?.output == .series)
        #expect(logExec.formulaTarget?.primaryFormulaName == "daily_logs")
    }

    @Test("Rejects invalid calendar_heatmap configurations and calendar options on other widgets")
    func rejectsInvalidConfigurationsAndDisallowedOptions() throws {
        let position = DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 0)
        let queries: [String: DashboardNamedQuery] = [
            "grouped": DashboardNamedQuery(metric: "m", groupBy: ["env"], aggregation: .sum),
            "topped": DashboardNamedQuery(metric: "m", top: 5, aggregation: .sum),
            "stepped": DashboardNamedQuery(metric: "m", aggregation: .sum, step: "1h"),
            "app_logs": DashboardNamedQuery(source: .logs),
        ]

        let invalidWidgets: [DashboardWidget] = [
            DashboardWidget(position: position, kind: .known(.calendarHeatmap)),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), formula: "grouped * 2"),
            DashboardWidget(
                position: position, kind: .known(.calendarHeatmap), metric: "m", groupBy: ["env"], aggregation: .sum
            ),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), metric: "m", top: 5, aggregation: .sum),
            DashboardWidget(
                position: position, kind: .known(.calendarHeatmap), metric: "m", aggregation: .sum, step: "1h"
            ),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), metric: "m", aggregation: .avg),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), metric: "m", aggregation: .p95),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), metric: "m"),
            DashboardWidget(
                position: position, kind: .known(.calendarHeatmap), metric: "m", aggregation: .sum, levels: [.error]
            ),
            DashboardWidget(
                position: position, kind: .known(.calendarHeatmap), metric: "m", aggregation: .sum, search: "err"
            ),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), source: .logs, aggregation: .count),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), source: .logs, limit: 10),
            DashboardWidget(
                position: position, kind: .known(.calendarHeatmap), metric: "m", aggregation: .sum, timeZone: "EST"
            ),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), query: "grouped"),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), query: "topped"),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), query: "stepped"),
            DashboardWidget(position: position, kind: .known(.calendarHeatmap), query: "app_logs", aggregation: .sum),
            DashboardWidget(position: position, kind: .known(.timeseries), metric: "m", timeZone: "UTC"),
            DashboardWidget(position: position, kind: .known(.serviceGraph), project: "prod", timeZone: "UTC"),
            DashboardWidget(
                position: position, kind: .known(.diagram), weekStart: .sunday, mermaid: "flowchart LR\n  a-->b"
            ),
        ]

        for widget in invalidWidgets {
            let state = try compileSingleWidget(widget, queries: queries)
            if case .failed = state {
            } else {
                Issue.record("Expected planning failure for widget \(widget.rawType), got \(state)")
            }
        }
    }

    @Test("DashboardStore discards stale calendar_heatmap responses from superseded refresh generations")
    @MainActor
    func discardsStaleRefreshResponse() async throws {
        let position = DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 0)
        let widget = DashboardWidget(
            position: position, kind: .known(.calendarHeatmap),
            metric: "incidents.total", whereFilters: ["env": "$env"], aggregation: .sum, timeZone: "UTC"
        )
        let document = DashboardDocument(
            version: 1, dashboard: "daily-activity", title: "Daily activity", project: "prod-api", range: "48h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            sections: [
                DashboardSection(
                    id: "activity", title: "Activity", rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
        let prodGate = FakeSuspensionGate()
        let services = FakeObserveServices()
        let clock = DashboardTestClock(now)
        let sleeper = DashboardSleepController()

        services.metrics.setMetricQueryHandler { query in
            let isProd = query.whereFilters["env"] == "prod"
            if isProd { try await prodGate.wait() }
            let dayValue = isProd ? 1.0 : 99.0
            let from = clock.now.addingTimeInterval(-48 * 3_600)
            let to = clock.now
            let point = MetricPoint(timestamp: to, values: ["sum": dayValue], count: 1)
            let series = MetricSeries(name: query.name, type: .counter, unit: nil, labels: [:], points: [point])
            return MetricQueryResult(
                name: query.name, from: from, to: to, step: 86_400, series: [series]
            )
        }

        let store = await DashboardStoreTestBoards.makeStore(
            for: document, services: services, clock: clock, sleeper: sleeper
        )
        store.onAppear()
        await prodGate.waitUntilArrivals(atLeast: 1)
        store.setSelectedVariable("staging", for: "env")
        await store.waitForActiveRefresh()
        prodGate.releaseAll()
        await Task.yield()

        let value = DashboardStoreTestBoards.metricValue(in: store, at: position)?
            .primary.series.first?.points.first?.value(for: .sum)
        #expect(value == 99.0)
        store.onDisappear()
    }
}
