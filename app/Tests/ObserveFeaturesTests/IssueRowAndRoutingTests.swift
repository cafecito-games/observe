// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("Issues Presentation, Sparklines, Status Mutator & Routing")
struct IssueRowAndRoutingTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)

    @Test("IssueSparklineBuilder buckets events across 24 hours and ignores events older than 24h")
    func sparklineBuilderBucketsLast24Hours() {
        let events = [
            EventRecord(
                eventID: "evt-old",
                groupID: "grp-1",
                timestamp: Self.referenceDate.addingTimeInterval(-25 * 3_600),
                projectID: "1",
                level: .error,
                title: "Too old"
            ),
            EventRecord(
                eventID: "evt-early",
                groupID: "grp-1",
                timestamp: Self.referenceDate.addingTimeInterval(-23 * 3_600),
                projectID: "1",
                level: .error,
                title: "First bucket"
            ),
            EventRecord(
                eventID: "evt-recent-1",
                groupID: "grp-1",
                timestamp: Self.referenceDate.addingTimeInterval(-600),
                projectID: "1",
                level: .error,
                title: "Last bucket 1"
            ),
            EventRecord(
                eventID: "evt-recent-2",
                groupID: "grp-1",
                timestamp: Self.referenceDate.addingTimeInterval(-120),
                projectID: "1",
                level: .error,
                title: "Last bucket 2"
            ),
        ]

        let series = IssueSparklineBuilder.build24HourSeries(
            from: events,
            referenceDate: Self.referenceDate,
            bucketCount: 12
        )

        #expect(series.points.count == 12)
        #expect(series.totalEventsIn24Hours == 3)
        #expect(series.points[0].value == 1)
        #expect(series.points[11].value == 2)
        #expect(series.points[1...10].allSatisfy { $0.value == 0 })
        #expect(series.timeRange.lowerBound == Self.referenceDate.addingTimeInterval(-24 * 3_600))
        #expect(series.timeRange.upperBound == Self.referenceDate)
    }

    @Test("IssuePresentation formats contract fixture rows and severity tokens accurately")
    func issuePresentationFormatsFixtureRows() throws {
        let fixtures = try ObserveContractFixtures.populatedIssues()
        let fixture = try #require(fixtures.first)
        let now = fixture.lastSeen.addingTimeInterval(3 * 3_600)

        #expect(IssuePresentation.severity(for: .fatal) == .critical)
        #expect(IssuePresentation.severity(for: .error) == .critical)
        #expect(IssuePresentation.severity(for: .warning) == .warning)
        #expect(IssuePresentation.severity(for: .info) == .neutral)
        #expect(IssuePresentation.severity(for: .debug) == .neutral)

        #expect(IssuePresentation.serviceAndCulpritSubtitle(for: fixture) == "gameserver · main.func1")
        #expect(IssuePresentation.formattedEventCount(1) == "1 event")
        #expect(IssuePresentation.formattedEventCount(1_204) == "1,204 events")
        #expect(
            IssuePresentation.metadataSummary(for: fixture, relativeTo: now)
                == "1 event · 3h ago · game-server@1.4.2"
        )
        #expect(
            IssuePresentation.headerSummary(
                issues: fixtures,
                status: .unresolved,
                hasMore: false,
                relativeTo: now
            ) == "1 unresolved · 1 new in 24h"
        )
        #expect(
            IssuePresentation.headerSummary(
                issues: fixtures,
                status: .unresolved,
                hasMore: true,
                relativeTo: now
            ) == "1+ unresolved · 1 new in 24h"
        )
    }

    @Test("ServiceIssueStatusMutator shares resolve, ignore, reopen, and error classification semantics")
    @MainActor
    func sharedServiceIssueStatusMutator() async throws {
        let fixture = try #require(try ObserveContractFixtures.populatedIssues().first)
        let fakeService = try FakeIssueService.populated()
        let mutator = ServiceIssueStatusMutator(issueService: fakeService)

        let resolveResult = await mutator.resolve(fixture)
        if case .success(let resolved) = resolveResult {
            #expect(resolved.status == .resolved)
        } else {
            Issue.record("Expected resolve to succeed")
        }

        let ignoreResult = await mutator.ignore(fixture)
        if case .success(let ignored) = ignoreResult {
            #expect(ignored.status == .ignored)
        } else {
            Issue.record("Expected ignore to succeed")
        }

        let reopenResult = await mutator.reopen(fixture)
        if case .success(let reopened) = reopenResult {
            #expect(reopened.status == .unresolved)
        } else {
            Issue.record("Expected reopen to succeed")
        }

        fakeService.setUpdateStatusHandler { _ in
            throw ObserveError.notFound(message: "missing")
        }
        let failureResult = await mutator.resolve(fixture)
        if case .failure(let error) = failureResult {
            #expect(error == .notFound(message: "missing"))
        } else {
            Issue.record("Expected resolve to return .notFound")
        }
    }

    @Test("Row selection pushes IssuesRoute.issueDetail inheriting the active TimeRange")
    @MainActor
    func rowSelectionPushesIssueDetailWithInheritedTimeRange() async throws {
        let fixture = try #require(try ObserveContractFixtures.populatedIssues().first)
        let fakeService = try FakeIssueService.populated()
        let router = AppRouter(selectedTab: .issues)
        let store = IssueStore(
            issueService: fakeService,
            initialQuery: IssueListQuery(timeRange: .last6Hours),
            now: { fixture.lastSeen.addingTimeInterval(600) }
        )

        await store.loadIssues()
        store.selectIssue(fixture, using: router)

        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath == [.issueDetail(groupID: fixture.groupID, timeRange: .last6Hours)])

        // Changing the active time range updates the inherited window for subsequent drill-downs.
        router.resetStack(for: .issues)
        await store.selectTimeRange(.last7Days)
        store.selectIssue(fixture, using: router)

        #expect(router.issuesPath == [.issueDetail(groupID: fixture.groupID, timeRange: .last7Days)])
    }

    @Test("IssuesView and IssueRowView instantiate cleanly from shell context and contract fixtures")
    @MainActor
    func viewsInstantiateCleanlyFromFixtures() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "Prod",
            url: ShellTestHarness.prodURL,
            token: "obs_tok_prod",
            fingerprintHex: String(repeating: "a", count: 64)
        )
        let shellStore = harness.makeShellStore()
        let context = try #require(shellStore.makeShellContext())
        let fixture = try #require(try ObserveContractFixtures.populatedIssues().first)
        let detail = try ObserveContractFixtures.populatedIssueDetail()

        let sparkline = IssueSparklineBuilder.build24HourSeries(
            from: detail.events,
            referenceDate: fixture.lastSeen.addingTimeInterval(600)
        )

        let rowView = IssueRowView(
            issue: fixture,
            sparklineState: .loaded(sparkline),
            referenceDate: fixture.lastSeen.addingTimeInterval(600),
            onSelect: {}
        )
        #expect(rowView.issue.groupID == fixture.groupID)

        let rootView = IssuesTabPlaceholderView(context: context)
        let issuesView = IssuesView(context: context)
        _ = rootView.body
        _ = issuesView.body
    }
}
