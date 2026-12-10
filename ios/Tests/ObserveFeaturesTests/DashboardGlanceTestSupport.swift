// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit

@MainActor
internal final class FakeDashboardBrightnessController: DashboardBrightnessControlling {
    var brightness: Double
    var failWritesWith: (any Error)?
    private(set) var readCount: Int = 0
    private(set) var writeHistory: [Double] = []
    private(set) var failedWriteAttempts: [Double] = []

    init(initialBrightness: Double = 0.8) {
        self.brightness = initialBrightness
    }

    func currentBrightness() -> Double {
        readCount += 1
        return brightness
    }

    func setBrightness(_ value: Double) throws {
        if let failWritesWith {
            failedWriteAttempts.append(value)
            throw failWritesWith
        }
        brightness = value
        writeHistory.append(value)
    }

    func restoreWriteCount(matching expected: Double, tolerance: Double = 0.0001) -> Int {
        writeHistory.filter { abs($0 - expected) <= tolerance }.count
    }
}

internal final class MutableGlanceClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date

    init(_ initial: Date) {
        self.current = initial
    }

    func now() -> Date {
        lock.lock()
        defer { lock.unlock() }
        return current
    }

    func set(_ next: Date) {
        lock.lock()
        current = next
        lock.unlock()
    }

    func advance(by seconds: TimeInterval) {
        lock.lock()
        current = current.addingTimeInterval(seconds)
        lock.unlock()
    }
}

internal final class MutableTimeZoneProvider: @unchecked Sendable {
    private let lock = NSLock()
    private var current: TimeZone

    init(_ initial: TimeZone) {
        self.current = initial
    }

    func timeZone() -> TimeZone {
        lock.lock()
        defer { lock.unlock() }
        return current
    }

    func set(_ next: TimeZone) {
        lock.lock()
        current = next
        lock.unlock()
    }
}

/// Deterministic controllable sleep harness for Glance dim-threshold timer tests.
internal final class ControlledGlanceSleep: @unchecked Sendable {
    private struct Waiter {
        let id: UUID
        let duration: Duration
        let continuation: CheckedContinuation<Void, any Error>
    }

    private let lock = NSLock()
    private var waiters: [Waiter] = []
    private var recordedDurations: [Duration] = []
    private var cancelledCount: Int = 0

    var durations: [Duration] {
        lock.lock()
        defer { lock.unlock() }
        return recordedDurations
    }

    var activeWaiterCount: Int {
        lock.lock()
        defer { lock.unlock() }
        return waiters.count
    }

    var totalCancelledCount: Int {
        lock.lock()
        defer { lock.unlock() }
        return cancelledCount
    }

    func sleep(_ duration: Duration) async throws {
        try Task.checkCancellation()
        let waiterID = UUID()
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                lock.lock()
                recordedDurations.append(duration)
                waiters.append(Waiter(id: waiterID, duration: duration, continuation: continuation))
                lock.unlock()
            }
        } onCancel: {
            cancelWaiter(id: waiterID)
        }
    }

    func waitUntilScheduled(count expected: Int) async {
        for _ in 0..<200 {
            if durations.count >= expected {
                return
            }
            try? await Task.sleep(for: .milliseconds(5))
        }
    }

    func waitUntilActiveCount(_ expected: Int) async {
        for _ in 0..<200 {
            if activeWaiterCount == expected {
                return
            }
            try? await Task.sleep(for: .milliseconds(5))
        }
    }

    func resumeNext() {
        let next: Waiter?
        lock.lock()
        next = waiters.isEmpty ? nil : waiters.removeFirst()
        lock.unlock()
        next?.continuation.resume(returning: ())
    }

    private func cancelWaiter(id: UUID) {
        let removed: Waiter?
        lock.lock()
        if let index = waiters.firstIndex(where: { $0.id == id }) {
            removed = waiters.remove(at: index)
            cancelledCount += 1
        } else {
            removed = nil
        }
        lock.unlock()
        removed?.continuation.resume(throwing: CancellationError())
    }
}

internal enum DashboardGlanceTestFixtures {
    static let utcTimeZone = TimeZone(secondsFromGMT: 0)!
    static let pdtTimeZone = TimeZone(secondsFromGMT: -7 * 3600)!
    static let edtTimeZone = TimeZone(secondsFromGMT: -4 * 3600)!

    static func makeUTCDate(
        year: Int = 2026,
        month: Int = 6,
        day: Int = 15,
        hour: Int,
        minute: Int,
        second: Int = 0
    ) -> Date {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = utcTimeZone
        return calendar.date(
            from: DateComponents(
                year: year,
                month: month,
                day: day,
                hour: hour,
                minute: minute,
                second: second
            )
        )!
    }

    static func makeThreeSectionBoard(
        id: String = "ops-wall",
        refresh: String = "30s",
        glance: DashboardGlanceConfig? = nil,
        collapseOverviewByDefault: Bool = false,
        includeAlertWidgetInOverview: Bool = false,
        includeLogStreamInDetail: Bool = false
    ) -> DashboardDocument {
        let overviewSection = DashboardSection(
            id: "overview",
            title: "Overview",
            collapsed: collapseOverviewByDefault,
            rows: [
                DashboardRow(
                    height: .compact,
                    widgets: makeOverviewWidgets(includeAlert: includeAlertWidgetInOverview)
                )
            ]
        )
        let throughputSection = DashboardSection(
            id: "throughput",
            title: "Throughput",
            rows: [
                DashboardRow(
                    height: .medium,
                    widgets: [
                        DashboardWidget(
                            position: DashboardWidgetPosition(sectionID: "throughput", rowIndex: 0, widgetIndex: 0),
                            kind: .known(.stat),
                            title: "Error rate",
                            metric: "http.errors",
                            aggregation: .avg
                        )
                    ]
                )
            ]
        )
        let detailSection = DashboardSection(
            id: "detail",
            title: "Detail",
            rows: [
                DashboardRow(
                    height: .medium,
                    widgets: makeDetailWidgets(includeLogStream: includeLogStreamInDetail)
                )
            ]
        )
        return DashboardDocument(
            dashboard: id,
            title: "Operations Wall",
            project: "checkout",
            range: "1h",
            refresh: refresh,
            glance: glance,
            sections: [overviewSection, throughputSection, detailSection]
        )
    }

    private static func makeOverviewWidgets(includeAlert: Bool) -> [DashboardWidget] {
        var widgets: [DashboardWidget] = [
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0),
                kind: .known(.stat),
                title: "Request rate",
                metric: "http.requests",
                aggregation: .sum
            )
        ]
        if includeAlert {
            widgets.append(
                DashboardWidget(
                    position: DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1),
                    kind: .known(.alertStatus),
                    title: "Alerts"
                )
            )
        }
        return widgets
    }

    private static func makeDetailWidgets(includeLogStream: Bool) -> [DashboardWidget] {
        var widgets: [DashboardWidget] = [
            DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "detail", rowIndex: 0, widgetIndex: 0),
                kind: .known(.stat),
                title: "DB latency",
                metric: "db.latency",
                aggregation: .p95
            )
        ]
        if includeLogStream {
            widgets.append(
                DashboardWidget(
                    position: DashboardWidgetPosition(sectionID: "detail", rowIndex: 0, widgetIndex: 1),
                    kind: .known(.logStream),
                    title: "Live logs"
                )
            )
        }
        return widgets
    }

    @MainActor
    static func makeStore(
        document: DashboardDocument,
        services: FakeObserveServices,
        clock: MutableGlanceClock,
        sleep: @escaping DashboardSleepClosure = { _ in
            try await Task.sleep(for: .seconds(3600))
        },
        initialViewerState: DashboardViewerState = DashboardViewerState()
    ) async -> DashboardStore {
        let localRepo = InMemoryLocalDashboardRepository()
        _ = try? localRepo.upsertDashboard(
            serverProfileID: "server-1",
            stableID: document.dashboard,
            rawJSON: document.rawJSON,
            isBuiltInOverride: false,
            now: clock.now()
        )
        let catalogStore = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: services.dashboards,
            openLocalRepository: { localRepo }
        )
        await catalogStore.loadIfNeeded()

        return DashboardStore(
            boardID: DashboardCatalogID(source: .local, stableID: document.dashboard),
            catalogStore: catalogStore,
            services: services.container,
            initialViewerState: initialViewerState,
            now: { clock.now() },
            sleep: sleep
        )
    }

    static func makeAlert(
        ruleID: String,
        groupKey: String? = nil,
        status: AlertStatus = .firing,
        severity: AlertSeverity = .critical,
        since: Date,
        lastEvaluatedAt: Date,
        lastValue: Double? = nil,
        lastMessage: String? = nil
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            groupKey: groupKey,
            status: status,
            severity: severity,
            since: since,
            lastEvaluatedAt: lastEvaluatedAt,
            lastValue: lastValue,
            lastMessage: lastMessage
        )
    }
}
