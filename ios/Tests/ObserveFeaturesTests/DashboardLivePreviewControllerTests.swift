// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Live Preview Policy (#244)")
struct DashboardLivePreviewControllerTests {
    private func makeTestServices() -> (FakeObserveServices, ObserveServiceContainer) {
        let fakes = FakeObserveServices()
        let container = fakes.container
        return (fakes, container)
    }

    private func makeSampleMetricResult(name: String = "http.requests") -> MetricQueryResult {
        let now = Date(timeIntervalSince1970: 1_765_200_000)
        return MetricQueryResult(
            name: name,
            from: now.addingTimeInterval(-3600),
            to: now,
            step: 60,
            series: [
                MetricSeries(
                    name: name,
                    type: .counter,
                    unit: "req/s",
                    labels: [:],
                    points: [
                        MetricPoint(timestamp: now, values: ["sum": 42, "avg": 42, "max": 42], count: 1)
                    ],
                    summary: ["sum": 42, "avg": 42, "max": 42]
                )
            ]
        )
    }

    @Test("Incomplete widget withholds malformed preview requests and enters placeholder state")
    func incompleteWidgetWithholdsPreview() async throws {
        let (fakes, services) = makeTestServices()
        let session = try DashboardEditSession.makeNewBoard(name: "preview-inc", title: "Preview")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(
            DashboardWidgetDescriptorMatrix.makeStarterWidget(type: .stat),
            intoRow: rowID
        )
        try session.select(.widget(statID))

        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: services,
            debounceInterval: .zero
        )
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()

        #expect(controller.previewExecutionCount == 0)
        #expect(fakes.metrics.recordedMetricQueries.isEmpty)
        if case .incompletePlaceholder(let message) = controller.phase {
            #expect(message.contains("Needs data source"))
        } else {
            Issue.record("Expected incompletePlaceholder, got \(controller.phase)")
        }
    }

    @Test("Debounces rapid edits, cancels superseded preview work, and executes once for latest edit")
    func debounceCancelsSupersededWork() async throws {
        let (fakes, services) = makeTestServices()
        fakes.metrics.setMetricQueryResponse(.success(makeSampleMetricResult()))

        let session = try DashboardEditSession.makeNewBoard(name: "preview-debounce", title: "Debounce")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.requests")
            mutation.setAggregation(.sum)
        }
        try session.select(.widget(statID))

        let sleepController = DashboardSleepController()
        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: services,
            debounceInterval: .milliseconds(300),
            debounceSleep: { duration in try await sleepController.sleep(duration) }
        )

        // Rapid edits before debounce completes should cancel superseded tasks.
        controller.schedulePreview(for: session)
        await sleepController.waitUntilSleeps(atLeast: 1)

        try session.updateWidget(id: statID) { $0.setAggregation(.avg) }
        controller.schedulePreview(for: session)
        await sleepController.waitUntilSleeps(atLeast: 2)

        try session.updateWidget(id: statID) { $0.setAggregation(.max) }
        controller.schedulePreview(for: session)
        await sleepController.waitUntilSleeps(atLeast: 3)

        #expect(controller.cancelledPreviewCount == 2)
        sleepController.releaseAll()
        await controller.waitForPendingPreview()

        #expect(controller.previewExecutionCount == 1)
        #expect(controller.phase == .live)
        #expect(controller.lastGoodPreview(for: statID) != nil)
    }

    @Test("Retains last-good preview dimmed with explanatory overlay while editing into invalid state")
    func retainsLastGoodPreviewDimmedWhenInvalid() async throws {
        let (fakes, services) = makeTestServices()
        fakes.metrics.setMetricQueryResponse(.success(makeSampleMetricResult()))

        let session = try DashboardEditSession.makeNewBoard(name: "preview-lastgood", title: "Last Good")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.requests")
            mutation.setAggregation(.sum)
        }
        try session.select(.widget(statID))

        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: services,
            debounceInterval: .zero
        )
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        #expect(controller.phase == .live)
        #expect(controller.lastGoodPreview(for: statID) != nil)

        // Simulate invalid uncommitted numeric input: no new query, last-good retained dimmed.
        let countBefore = controller.previewExecutionCount
        controller.schedulePreview(
            for: session,
            hasUncommittedLocalInputError: true,
            uncommittedErrorMessage: "Top N must be a whole number."
        )
        #expect(controller.previewExecutionCount == countBefore)
        if case .dimmedLastGood(let lastGood, let overlay) = controller.phase {
            #expect(lastGood.widgetID == statID)
            #expect(overlay.contains("Top N"))
        } else {
            Issue.record("Expected dimmedLastGood phase, got \(controller.phase)")
        }

        // Clearing metric also dims last-good without issuing malformed preview request.
        try session.updateWidget(id: statID) { mutation in
            mutation.setMetric(nil)
            mutation.setSource(nil)
        }
        controller.schedulePreview(for: session)
        #expect(controller.previewExecutionCount == countBefore)
        if case .dimmedLastGood(_, let overlay) = controller.phase {
            #expect(overlay.contains("Needs data source"))
        } else {
            Issue.record("Expected dimmedLastGood phase after clearing metric, got \(controller.phase)")
        }
    }

    @Test("Preview errors surface without mutating the edit session")
    func previewErrorNeverMutatesSession() async throws {
        let (fakes, services) = makeTestServices()
        fakes.metrics.setMetricQueryResponse(.failure(.unreachable(message: "offline")))

        let session = try DashboardEditSession.makeNewBoard(name: "preview-err", title: "Error Isolation")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.requests")
        }
        try session.select(.widget(statID))
        let snapshotBefore = session.lastCompiledSnapshot
        let draftBefore = session.draft

        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: services,
            debounceInterval: .zero
        )
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()

        #expect(controller.lastPreviewError != nil)
        #expect(session.draft == draftBefore)
        #expect(session.lastCompiledSnapshot == snapshotBefore)
    }

    @Test("Log stream preview respects max-2 bound and closes streams on selection or widget-type change")
    func logStreamBoundsAndImmediateCloseOnSelectionOrTypeChange() async throws {
        let (fakes, services) = makeTestServices()
        let session = try DashboardEditSession.makeNewBoard(name: "preview-streams", title: "Streams")
        let rowID = session.draft.sections[0].rows[0].id
        let noteID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [noteID: nil])

        let stream1 = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .logStream), intoRow: rowID)
        try session.updateWidget(id: stream1) { $0.setSearch("service:api") }
        let stream2 = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .logStream), intoRow: rowID)
        try session.updateWidget(id: stream2) { $0.setSearch("service:worker") }
        let stream3 = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .logStream), intoRow: rowID)
        try session.updateWidget(id: stream3) { $0.setSearch("service:cron") }

        fakes.logs.setTailHandler { _ in
            AsyncThrowingStream { continuation in
                continuation.onTermination = { _ in }
            }
        }

        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: services,
            debounceInterval: .zero
        )

        try session.select(.widget(stream1))
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()

        // Stage 3 caps simultaneous open log streams at max 2 even with 3 widgets on the board.
        #expect(controller.activeLogStreamKeys.count <= DashboardStore.maxActiveLogStreams)

        // Switching selection away closes active log streams immediately.
        try session.select(.widget(noteID))
        controller.schedulePreview(for: session)
        #expect(controller.activeLogStreamKeys.isEmpty)

        // Switching widget type away from log_stream also closes streams immediately.
        try session.select(.widget(stream1))
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        try session.switchWidgetType(id: stream1, to: .note)
        controller.schedulePreview(for: session)
        #expect(controller.activeLogStreamKeys.isEmpty)

        controller.stop()
        #expect(controller.phase == .idle)
    }
}
