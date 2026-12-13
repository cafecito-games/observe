// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

private enum SessionTestFactory {
    // 2025-12-06T12:00:00Z (exact UTC hour boundary)
    static let hour12 = Date(timeIntervalSince1970: 1_765_022_400)
    static let hour13 = hour12.addingTimeInterval(3_600)
    static let hour14 = hour12.addingTimeInterval(7_200)

    static func makeRollup(
        projectID: String = "proj-ios",
        bucketHour: Date = hour12,
        release: String = "2.4.0",
        environment: String = "prod",
        total: Int64,
        ok: Int64,
        errored: Int64 = 0,
        crashed: Int64 = 0,
        abnormal: Int64 = 0,
        crashFreeRate: Double? = nil
    ) -> SessionRollup {
        let computedRate =
            crashFreeRate
            ?? (total > 0 ? Double(max(Int64(0), total - crashed)) / Double(total) : 0)
        return SessionRollup(
            projectID: projectID,
            bucketHour: bucketHour,
            release: release,
            environment: environment,
            total: total,
            ok: ok,
            errored: errored,
            crashed: crashed,
            abnormal: abnormal,
            crashFreeRate: computedRate
        )
    }
    @MainActor
    static func makeSessionContext(rollups: [SessionRollup]) -> DashboardWidgetRenderContext {
        let position = DashboardWidgetPosition(sectionID: "health", rowIndex: 0, widgetIndex: 0)
        let widget = DashboardWidget(
            position: position,
            kind: .known(.sessionHealth),
            title: "Release health",
            project: "proj-ios",
            environment: "prod"
        )
        let document = DashboardDocument(
            dashboard: "mobile-health",
            title: "Mobile health",
            range: "24h",
            sections: [
                DashboardSection(
                    id: "health",
                    title: "Health",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            metricDiscovery: DashboardMetricDiscovery(),
            now: hour13
        )
        return DashboardWidgetRenderContext(
            widget: widget,
            position: position,
            rowHeight: .medium,
            columnSpan: 6,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: plan,
            widgetPlan: plan.widgetPlan(at: position),
            data: .sessions(rollups),
            isRefreshing: false,
            lastSucceededAt: hour13,
            effectiveTimeRange: .last24Hours,
            resolvedWindow: plan.resolvedBoardWindow,
            issueSparkline: { _ in nil },
            navigation: DashboardNavigationActions(),
            now: { hour13 }
        )
    }
}

@Suite("Dashboard Session Health Widget Aggregation")
struct DashboardSessionHealthWidgetTests {
    @Test("groups rollups by release, computes crash-free sessions and adoption without user metrics")
    func aggregatesRollupsByReleaseAndNeverMentionsUsers() throws {
        let rollups = [
            SessionTestFactory.makeRollup(
                bucketHour: SessionTestFactory.hour12,
                release: "2.4.0",
                environment: "prod",
                total: 400,
                ok: 396,
                errored: 2,
                crashed: 2
            ),
            SessionTestFactory.makeRollup(
                bucketHour: SessionTestFactory.hour13,
                release: "2.4.0",
                environment: "staging",
                total: 200,
                ok: 199,
                crashed: 1
            ),
            SessionTestFactory.makeRollup(
                bucketHour: SessionTestFactory.hour12,
                release: "2.3.9",
                environment: "prod",
                total: 400,
                ok: 380,
                errored: 10,
                crashed: 8,
                abnormal: 2
            ),
        ]

        let presentation = DashboardSessionHealthBuilder.build(rollups: rollups)
        #expect(presentation.totalReleaseCount == 2)
        #expect(presentation.totalSessions == 1_000)
        #expect(presentation.crashedSessions == 11)
        #expect(presentation.overallCrashFreeSessionRate == 0.989)
        #expect(presentation.overallSeverity == .warning)
        #expect(presentation.releases.map(\.release) == ["2.4.0", "2.3.9"])

        let latest = try #require(presentation.releases.first)
        #expect(latest.crashFreeSessionRate == 0.995)
        #expect(latest.healthSeverity == .healthy)
        #expect(latest.sessionAdoptionRate == 0.6)
        #expect(latest.environments == ["prod", "staging"])

        let older = try #require(presentation.releases.last)
        #expect(older.crashFreeSessionRate == 0.98)
        #expect(older.sessionAdoptionRate == 0.4)

        let allCopy =
            ([presentation.subtitle, presentation.footerCaption ?? "", presentation.accessibilitySummary]
            + presentation.releases.map(\.accessibilityLabel))
            .joined(separator: " ")
            .lowercased()
        #expect(!allCopy.contains("user"))
    }

    @Test("computes adoption over all returned totals even when display limit truncates rows")
    func adoptionUsesAllReturnedTotalsBeforeLimit() {
        let rollups = [
            SessionTestFactory.makeRollup(release: "3.0.0", total: 500, ok: 500),
            SessionTestFactory.makeRollup(release: "2.9.0", total: 300, ok: 300),
            SessionTestFactory.makeRollup(release: "2.8.0", total: 200, ok: 200),
        ]

        let presentation = DashboardSessionHealthBuilder.build(rollups: rollups, limit: 2)
        #expect(presentation.releases.count == 2)
        #expect(presentation.totalReleaseCount == 3)
        #expect(presentation.releases[0].sessionAdoptionRate == 0.5)
        #expect(presentation.releases[1].sessionAdoptionRate == 0.3)
        #expect(presentation.footerCaption?.contains("top 2 of 3 releases") == true)
    }

    @Test("zero-total rollups never produce NaN, Inf, fabricated 100%, or healthy status")
    func zeroTotalRollupsStayHonestAndNeutral() throws {
        let allZero = DashboardSessionHealthBuilder.build(
            rollups: [SessionTestFactory.makeRollup(release: "2.5.0", total: 0, ok: 0)]
        )
        #expect(allZero.isEmpty == false)
        #expect(allZero.overallCrashFreeSessionRate == nil)
        #expect(allZero.overallSeverity == .neutral)
        #expect(allZero.formattedOverallCrashFreeRate == "—")

        let row = try #require(allZero.releases.first)
        #expect(row.crashFreeSessionRate == nil)
        #expect(row.sessionAdoptionRate == nil)
        #expect(row.formattedCrashFreeRate == "—")
        #expect(row.formattedSessionAdoption == "—")
        #expect(row.healthSeverity == .neutral)
        #expect(allZero.accessibilitySummary.contains("unavailable"))
    }

    @Test("near-100% crash-free rate with non-zero crashes never falsely rounds to 100%")
    func nonZeroCrashesNeverRoundTo100Percent() throws {
        let presentation = DashboardSessionHealthBuilder.build(
            rollups: [SessionTestFactory.makeRollup(release: "2.6.0", total: 100_000, ok: 99_999, crashed: 1)]
        )
        let row = try #require(presentation.releases.first)
        #expect(row.formattedCrashFreeRate == "99.99%")
        #expect(presentation.formattedOverallCrashFreeRate == "99.99%")
    }

    @Test("rejects negative counts, crashed > total, and non-finite rates without healthy fallback")
    func rejectsInvalidSessionRollups() {
        let invalidRollups = [
            SessionTestFactory.makeRollup(release: "neg", total: -10, ok: 0, crashFreeRate: 1),
            SessionTestFactory.makeRollup(release: "over", total: 5, ok: 0, crashed: 6, crashFreeRate: 0),
            SessionTestFactory.makeRollup(release: "nan", total: 10, ok: 10, crashFreeRate: .nan),
            SessionTestFactory.makeRollup(release: "inf", total: 10, ok: 10, crashFreeRate: .infinity),
        ]

        let allInvalid = DashboardSessionHealthBuilder.build(rollups: invalidRollups)
        #expect(allInvalid.releases.isEmpty)
        #expect(allInvalid.hasOnlyInvalidRollups == true)
        #expect(allInvalid.skippedInvalidCount == 4)
        #expect(allInvalid.overallSeverity == .neutral)
        #expect(allInvalid.accessibilitySummary.contains("unavailable"))
    }
}

@Suite("Dashboard Session Health Filtering and Registry")
struct DashboardSessionHealthRegistryTests {
    @Test("applies project, release, environment, and UTC-hour-aligned range filters from plan")
    func appliesPlanFiltersDefensively() throws {
        let rollups = [
            SessionTestFactory.makeRollup(
                projectID: "proj-ios",
                bucketHour: SessionTestFactory.hour12,
                release: "2.4.0",
                environment: "prod",
                total: 100,
                ok: 99,
                crashed: 1
            ),
            SessionTestFactory.makeRollup(projectID: "proj-other", total: 500, ok: 500),
            SessionTestFactory.makeRollup(release: "2.3.0", total: 300, ok: 300),
            SessionTestFactory.makeRollup(environment: "staging", total: 200, ok: 200),
            SessionTestFactory.makeRollup(bucketHour: SessionTestFactory.hour14, total: 400, ok: 400),
        ]

        let window = DashboardAbsoluteWindow(
            from: SessionTestFactory.hour12.addingTimeInterval(1_200),
            to: SessionTestFactory.hour13.addingTimeInterval(1_200)
        )
        let filter = DashboardSessionHealthFilter(
            project: "proj-ios",
            release: "2.4.0",
            environment: "prod",
            window: window
        )

        let presentation = DashboardSessionHealthBuilder.build(rollups: rollups, filter: filter)
        #expect(presentation.releases.count == 1)
        let row = try #require(presentation.releases.first)
        #expect(row.release == "2.4.0")
        #expect(row.totalSessions == 100)
        #expect(row.sessionAdoptionRate == 1.0)
    }

    @Test("telemetryWidgets registers all five widget types and session_health has no tap destination")
    @MainActor
    func telemetryRegistryCoverageAndSessionHealthHasNoTap() throws {
        let registry = DashboardWidgetRendererRegistry.telemetryWidgets()
        #expect(registry.registeredTypes == [.logVolume, .logStream, .transactions, .serviceGraph, .sessionHealth])

        let context = SessionTestFactory.makeSessionContext(rollups: [
            SessionTestFactory.makeRollup(total: 100, ok: 95, crashed: 5)
        ])
        let registration = try #require(registry.registration(for: .known(.sessionHealth)))
        let chrome = try #require(registration.chrome?(context))
        #expect(chrome.onTap == nil)
        #expect(chrome.accessibilityHint == nil)
        #expect(chrome.severity == .critical)
        #expect(chrome.subtitle?.contains("100 sessions") == true)
        #expect(chrome.accessibilityValue?.lowercased().contains("user") == false)
    }
}
