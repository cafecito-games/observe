// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("Dashboard Planner — Issue List Ordering & Projection")
struct DashboardPlannerIssueTests {
    @Test("issue_list retains server limit for last_seen and omits wire limit for events/first_seen")
    func issueListWireLimitsRespectServerOrdering() {
        let now = DashboardPlannerTestFixtures.referenceNow
        let byEvents = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 0),
            kind: .known(.issueList),
            orderBy: .events,
            limit: 1
        )
        let byFirstSeen = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 1),
            kind: .known(.issueList),
            orderBy: .firstSeen,
            limit: 2
        )
        let byLastSeen = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 2),
            kind: .known(.issueList),
            orderBy: .lastSeen,
            limit: 1
        )
        let largeEvents = DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: 3),
            kind: .known(.issueList),
            orderBy: .events,
            limit: 150
        )
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(
            widgets: [byEvents, byFirstSeen, byLastSeen, largeEvents]
        )
        let plan = DashboardQueryPlanner.compile(document: document, now: now)

        #expect(plan.requests.count == 3)
        guard case .executable(let eventsExec) = plan.widgetPlan(at: byEvents.position)?.state,
            case .issues(let eventsReq) = eventsExec.primaryRequest,
            case .executable(let lastSeenExec) = plan.widgetPlan(at: byLastSeen.position)?.state,
            case .issues(let lastSeenReq) = lastSeenExec.primaryRequest,
            case .executable(let largeExec) = plan.widgetPlan(at: largeEvents.position)?.state,
            case .issues(let largeReq) = largeExec.primaryRequest
        else {
            Issue.record("Expected executable issue_list plans")
            return
        }
        #expect(eventsReq.limit == nil)
        #expect(eventsExec.issueProjection == DashboardIssueProjection(orderBy: .events, limit: 1))
        #expect(lastSeenReq.limit == 1)
        #expect(lastSeenExec.issueProjection == DashboardIssueProjection(orderBy: .lastSeen, limit: 1))
        #expect(largeReq.limit == 150)
    }

    @Test("DashboardIssueProjection sorts by events, first_seen, and last_seen before applying limit")
    func issueProjectionSortsBeforeLimiting() {
        let issues = [
            DashboardPlannerTestFixtures.makeIssueGroup(
                groupID: "newer-low-volume",
                eventCount: 1,
                firstSeenOffset: -300,
                lastSeenOffset: -10
            ),
            DashboardPlannerTestFixtures.makeIssueGroup(
                groupID: "older-high-volume",
                eventCount: 100,
                firstSeenOffset: -3_600,
                lastSeenOffset: -600
            ),
            DashboardPlannerTestFixtures.makeIssueGroup(
                groupID: "brand-new-mid-volume",
                eventCount: 25,
                firstSeenOffset: -60,
                lastSeenOffset: -30
            ),
        ]

        let topByEvents = DashboardIssueProjection(orderBy: .events, limit: 1).project(issues)
        #expect(topByEvents.map(\.groupID) == ["older-high-volume"])

        let topByFirstSeen = DashboardIssueProjection(orderBy: .firstSeen, limit: 2).project(issues)
        #expect(topByFirstSeen.map(\.groupID) == ["brand-new-mid-volume", "newer-low-volume"])

        let topByLastSeen = DashboardIssueProjection(orderBy: .lastSeen, limit: 2).project(issues)
        #expect(topByLastSeen.map(\.groupID) == ["newer-low-volume", "brand-new-mid-volume"])
    }
}
