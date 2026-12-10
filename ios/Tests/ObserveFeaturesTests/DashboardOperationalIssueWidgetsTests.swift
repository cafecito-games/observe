// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("Dashboard Operational Widgets — Issue List, Ordering, Sparklines & Navigation")
struct DashboardOperationalIssueWidgetsTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_324_800)

    @Test("issue_list applies schema filters, events/last_seen/first_seen ordering, groupID ties, and limits")
    func issueListFiltersOrderingTiesAndLimits() {
        let issues = makeSampleIssues()
        let filters = DashboardIssueListFilterSummary(status: .unresolved, level: nil, service: "checkout-api")

        // events descending with direct groupID ascending tie-break.
        let byEvents = DashboardIssueListPresentation.build(
            issues: issues,
            projection: DashboardIssueProjection(orderBy: .events, limit: 2),
            filters: filters,
            now: Self.baseNow
        )
        #expect(byEvents.rows.map(\.groupID) == ["grp-c", "grp-a"])
        #expect(byEvents.totalReturnedMatchingCount == 3 && byEvents.cardSeverity == .critical)
        #expect(byEvents.boundedOrderCaption?.contains("2 of 3 returned issues") == true)

        // last_seen descending with groupID ascending tie-break.
        let byLastSeen = DashboardIssueListPresentation.build(
            issues: issues,
            projection: DashboardIssueProjection(orderBy: .lastSeen, limit: nil),
            filters: filters,
            now: Self.baseNow
        )
        #expect(byLastSeen.rows.map(\.groupID) == ["grp-b", "grp-c", "grp-a"])
        #expect(byLastSeen.boundedOrderCaption == nil)

        // first_seen ascending with groupID ascending tie-break.
        let byFirstSeen = DashboardIssueListPresentation.build(
            issues: issues,
            projection: DashboardIssueProjection(orderBy: .firstSeen, limit: 2),
            filters: filters,
            now: Self.baseNow
        )
        #expect(byFirstSeen.rows.map(\.groupID) == ["grp-a", "grp-b"])
        #expect(byFirstSeen.rows[0].firstSeenSummary != nil)
        #expect(byFirstSeen.boundedOrderCaption?.contains("oldest first seen") == true)

        // Level filter isolates warnings only.
        let warningsOnly = DashboardIssueListPresentation.build(
            issues: issues,
            projection: DashboardIssueProjection(orderBy: .events, limit: nil),
            filters: DashboardIssueListFilterSummary(status: .unresolved, level: .warning, service: "checkout-api"),
            now: Self.baseNow
        )
        #expect(warningsOnly.rows.map(\.groupID) == ["grp-c"] && warningsOnly.cardSeverity == .warning)
    }

    @Test("issue_list isolates per-row sparkline failures and guards non-finite sparkline points")
    func issueListSparklineFailureIsolationAndNonFiniteGuard() {
        let issues = [
            makeIssue(groupID: "grp-ok", title: "Healthy sparkline", eventCount: 40),
            makeIssue(groupID: "grp-failed", title: "Failed sparkline", eventCount: 30),
            makeIssue(groupID: "grp-loading", title: "Loading sparkline", eventCount: 20),
            makeIssue(groupID: "grp-nan", title: "Corrupt sparkline", eventCount: 10),
        ]
        let window = Self.baseNow.addingTimeInterval(-86_400)...Self.baseNow
        let goodSeries = IssueSparklineSeries(
            points: [
                ObserveChartPoint(timestamp: Self.baseNow.addingTimeInterval(-3_600), value: 3),
                ObserveChartPoint(timestamp: Self.baseNow, value: 7),
            ],
            timeRange: window,
            totalEventsIn24Hours: 10
        )
        let badSeries = IssueSparklineSeries(
            points: [
                ObserveChartPoint(timestamp: Self.baseNow, value: .nan),
                ObserveChartPoint(timestamp: Self.baseNow, value: .infinity),
            ],
            timeRange: window,
            totalEventsIn24Hours: 0
        )
        let sparklines: [String: IssueSparklineState] = [
            "grp-ok": .loaded(goodSeries),
            "grp-failed": .failed,
            "grp-loading": .loading,
            "grp-nan": .loaded(badSeries),
        ]

        let presentation = DashboardIssueListPresentation.build(
            issues: issues,
            projection: DashboardIssueProjection(orderBy: .events, limit: 10),
            sparklineState: { sparklines[$0] },
            now: Self.baseNow
        )
        #expect(presentation.rows.count == 4)
        if case .loaded(let points, _, let total) = presentation.rows[0].sparkline {
            #expect(points.count == 2 && total == 10)
            #expect(presentation.rows[0].accessibilityLabel.contains("10 events in last 24 hours"))
        } else {
            Issue.record("Expected loaded sparkline for grp-ok")
        }
        #expect(presentation.rows[1].sparkline == .omitted && presentation.rows[1].title == "Failed sparkline")
        #expect(presentation.rows[2].sparkline == .loading && presentation.rows[3].sparkline == .omitted)
        #expect(presentation.accessibilityValue.contains("4 issues"))
        #expect(presentation.accessibilityValue.contains("ordered by events"))
    }

    @Test("DashboardStore fetches bounded sparklines for first_seen ascending top rows without duplicates")
    @MainActor
    func storeSparklineBoundsMatchFirstSeenAscendingAndIsolateFailures() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(DashboardRuntimeTestFixtures.baseNow)
        let oldest = makeIssue(groupID: "grp-oldest", title: "Oldest", firstSeenOffset: -7_200, lastSeenOffset: -600)
        let middle = makeIssue(groupID: "grp-middle", title: "Middle", firstSeenOffset: -3_600, lastSeenOffset: -300)
        let newest = makeIssue(groupID: "grp-newest", title: "Newest", firstSeenOffset: -60, lastSeenOffset: -10)

        services.issues.setIssuesHandler { _ in [newest, middle, oldest] }
        services.issues.setDetailHandler { request in
            if request.groupID == "grp-middle" {
                throw ObserveError.serverError(statusCode: 503, message: "sparkline unavailable")
            }
            return DashboardRuntimeTestFixtures.makeIssueDetail(
                groupID: request.groupID,
                eventCount: 5
            )
        }

        let pos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let document = makeFirstSeenBoard(position: pos)
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        await store.refresh()

        if case .loaded(.issues(let projected, _)) = store.widgetState(at: pos)?.loadState {
            #expect(projected.map(\.groupID) == ["grp-oldest", "grp-middle"])
        } else {
            Issue.record("Expected loaded issues widget state")
        }

        #expect(services.issues.fetchIssueDetailCallCount == 2)
        #expect(Set(services.issues.recordedDetailRequests.map(\.groupID)) == Set(["grp-oldest", "grp-middle"]))
        #expect(store.issueSparkline(for: "grp-newest") == nil)
        #expect(store.issueSparkline(for: "grp-middle") == .failed)
        if case .loaded = store.issueSparkline(for: "grp-oldest") {
        } else {
            Issue.record("Expected loaded sparkline for grp-oldest")
        }
    }

    @Test("Issue row tap routes to Issue Detail with active board range and preserves existing tab stacks")
    @MainActor
    func issueTapNavigationPreservesOtherTabStacks() {
        let router = AppRouter(selectedTab: .logs)
        router.logsPath = [.scoped(LogScope(timeRange: .last1Hour, query: "timeout"))]
        router.dashboardsPath = [.alertDetail(ruleID: "checkout/p99", timeRange: .last1Hour)]

        let navigation = DashboardNavigationActions(router: router)
        navigation.openIssueDetail?("grp-123", .last24Hours)

        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath == [.issueDetail(groupID: "grp-123", timeRange: .last24Hours)])
        #expect(router.logsPath.count == 1 && router.dashboardsPath.count == 1)
    }

    private func makeSampleIssues() -> [IssueGroup] {
        [
            makeIssue(
                groupID: "grp-b", title: "TimeoutError",
                eventCount: 50, firstSeenOffset: -3_600, lastSeenOffset: -10
            ),
            makeIssue(
                groupID: "grp-a", title: "NilCartError",
                eventCount: 50, firstSeenOffset: -3_600, lastSeenOffset: -300
            ),
            makeIssue(
                groupID: "grp-c", title: "SlowQueryWarning", level: .warning,
                eventCount: 200, firstSeenOffset: -120, lastSeenOffset: -10
            ),
            makeIssue(
                groupID: "grp-resolved", title: "OldFixedBug", status: .resolved,
                eventCount: 999, firstSeenOffset: -86_400, lastSeenOffset: -5
            ),
            makeIssue(
                groupID: "grp-other-svc", title: "PaymentFailure", service: "payments-api",
                eventCount: 500, firstSeenOffset: -7_200, lastSeenOffset: -5
            ),
        ]
    }

    private func makeFirstSeenBoard(position: DashboardWidgetPosition) -> DashboardDocument {
        DashboardDocument(
            dashboard: "issues-first-seen",
            title: "Issues",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Issues",
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: position,
                                    kind: .known(.issueList),
                                    orderBy: .firstSeen,
                                    limit: 2
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private func makeIssue(
        groupID: String,
        title: String,
        status: IssueStatus = .unresolved,
        level: EventLevel = .error,
        service: String? = "checkout-api",
        eventCount: Int64 = 10,
        firstSeenOffset: TimeInterval = -3_600,
        lastSeenOffset: TimeInterval = -60
    ) -> IssueGroup {
        IssueGroup(
            groupID: groupID,
            projectID: "1",
            status: status,
            level: level,
            title: title,
            culprit: "handler.go:42",
            service: service,
            firstSeen: Self.baseNow.addingTimeInterval(firstSeenOffset),
            lastSeen: Self.baseNow.addingTimeInterval(lastSeenOffset),
            eventCount: eventCount,
            lastEventID: "evt-\(groupID)",
            lastRelease: "v1.4.0"
        )
    }
}
