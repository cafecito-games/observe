// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("Dashboard Planner — Issue List Ordering & Projection")
struct DashboardPlannerIssueTests {
    @Test("issue_list retains server limit for last_seen and fetches bounded candidate window for events/first_seen")
    func issueListWireLimitsRespectServerOrdering() {
        let widgets = [
            makeIssueWidget(index: 0, orderBy: .events, limit: 1),
            makeIssueWidget(index: 1, orderBy: .firstSeen, limit: nil),
            makeIssueWidget(index: 2, orderBy: .lastSeen, limit: 1),
            makeIssueWidget(index: 3, orderBy: .events, limit: 1_500),
        ]
        let document = DashboardPlannerTestFixtures.makeSingleSectionDocument(widgets: widgets)
        let plan = DashboardQueryPlanner.compile(document: document, now: DashboardPlannerTestFixtures.referenceNow)

        #expect(plan.requests.count == 2)
        guard case .executable(let eventsExec) = plan.widgetPlan(at: widgets[0].position)?.state,
            case .issues(let eventsReq) = eventsExec.primaryRequest,
            case .executable(let firstSeenExec) = plan.widgetPlan(at: widgets[1].position)?.state,
            case .executable(let lastSeenExec) = plan.widgetPlan(at: widgets[2].position)?.state,
            case .issues(let lastSeenReq) = lastSeenExec.primaryRequest,
            case .executable(let hugeExec) = plan.widgetPlan(at: widgets[3].position)?.state,
            case .issues(let hugeReq) = hugeExec.primaryRequest
        else {
            Issue.record("Expected executable issue_list plans")
            return
        }
        #expect(eventsReq.limit == DashboardIssueProjection.alternateOrderCandidateLimit)
        #expect(eventsExec.issueProjection == DashboardIssueProjection(orderBy: .events, limit: 1))
        #expect(
            firstSeenExec.issueProjection
                == DashboardIssueProjection(
                    orderBy: .firstSeen,
                    limit: DashboardIssueProjection.defaultServerIssueLimit
                )
        )
        #expect(lastSeenReq.limit == 1)
        #expect(lastSeenExec.issueProjection == DashboardIssueProjection(orderBy: .lastSeen, limit: 1))
        #expect(hugeReq.limit == DashboardIssueProjection.alternateOrderCandidateLimit)
        #expect(hugeExec.issueProjection == DashboardIssueProjection(orderBy: .events, limit: 1_500))
    }

    private func makeIssueWidget(
        index: Int,
        orderBy: DashboardIssueOrderBy,
        limit: Int?
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardPlannerTestFixtures.position(widget: index),
            kind: .known(.issueList),
            orderBy: orderBy,
            limit: limit
        )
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
