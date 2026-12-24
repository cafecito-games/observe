// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit

internal enum DashboardPlannerTestFixtures {
    internal static let referenceNow = Date(timeIntervalSince1970: 1_765_320_000)

    internal struct FailureCase: Sendable {
        let label: String
        let widget: DashboardWidget
        let expectedError: DashboardPlanningError
    }

    internal static func position(
        sectionID: String = "overview",
        row: Int = 0,
        widget: Int = 0
    ) -> DashboardWidgetPosition {
        DashboardWidgetPosition(sectionID: sectionID, rowIndex: row, widgetIndex: widget)
    }

    internal static func makeDocument(
        dashboard: String = "test-board",
        title: String = "Test Board",
        project: String? = "checkout-api",
        range: String = DashboardDocument.defaultRange,
        refresh: String = DashboardDocument.defaultRefresh,
        variables: [DashboardVariable] = [],
        queries: [String: DashboardNamedQuery] = [:],
        formulas: [String: String] = [:],
        sections: [DashboardSection]
    ) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: dashboard,
            title: title,
            project: project,
            range: range,
            refresh: refresh,
            variables: variables,
            queries: queries,
            formulas: formulas,
            sections: sections
        )
    }

    internal static func makeSingleSectionDocument(
        project: String? = "checkout-api",
        range: String = DashboardDocument.defaultRange,
        refresh: String = DashboardDocument.defaultRefresh,
        variables: [DashboardVariable] = [],
        queries: [String: DashboardNamedQuery] = [:],
        formulas: [String: String] = [:],
        collapsed: Bool = false,
        widgets: [DashboardWidget]
    ) -> DashboardDocument {
        let section = DashboardSection(
            id: "overview",
            title: "Overview",
            collapsed: collapsed,
            rows: [DashboardRow(height: .medium, widgets: widgets)]
        )
        return makeDocument(
            project: project,
            range: range,
            refresh: refresh,
            variables: variables,
            queries: queries,
            formulas: formulas,
            sections: [section]
        )
    }

    internal static func makeMetricWidget(
        _ type: DashboardWidgetType = .stat,
        position: DashboardWidgetPosition = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0),
        project: String? = nil,
        range: String? = nil,
        query: String? = nil,
        metric: String? = "api.latency",
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil,
        aggregation: MetricAggregation? = nil,
        aggregations: [MetricAggregation] = [],
        step: String? = nil,
        compare: DashboardCompareMode? = nil,
        compareOffset: String? = nil,
        compareDisplay: DashboardCompareDisplay? = nil,
        trendPolarity: DashboardTrendPolarity? = nil,
        target: Double? = nil,
        of: Double? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: position,
            kind: .known(type),
            project: project,
            range: range,
            query: query,
            metric: query == nil ? metric : nil,
            whereFilters: whereFilters,
            groupBy: groupBy,
            top: top,
            aggregation: aggregation,
            aggregations: aggregations,
            step: step,
            compare: compare,
            compareOffset: compareOffset,
            compareDisplay: compareDisplay,
            trendPolarity: trendPolarity,
            target: target,
            of: of
        )
    }

    internal static func metricInfo(
        projectID: String = "checkout-api",
        name: String = "api.latency",
        attributes: [String: [String]] = [:]
    ) -> MetricNameInfo {
        MetricNameInfo(
            projectID: projectID,
            name: name,
            type: .distribution,
            unit: "ms",
            seriesCount: 4,
            attributes: attributes
        )
    }

    internal static func makeAlertState(
        ruleID: String,
        status: AlertStatus,
        severity: AlertSeverity = .critical
    ) -> AlertState {
        AlertState(
            ruleID: ruleID,
            status: status,
            severity: severity,
            since: referenceNow,
            lastEvaluatedAt: referenceNow
        )
    }

    internal static func makeIssueGroup(
        groupID: String,
        eventCount: Int64,
        firstSeenOffset: TimeInterval,
        lastSeenOffset: TimeInterval
    ) -> IssueGroup {
        IssueGroup(
            groupID: groupID,
            projectID: "checkout-api",
            status: .unresolved,
            level: .error,
            title: "Issue \(groupID)",
            firstSeen: referenceNow.addingTimeInterval(firstSeenOffset),
            lastSeen: referenceNow.addingTimeInterval(lastSeenOffset),
            eventCount: eventCount,
            lastEventID: "evt-\(groupID)"
        )
    }

    internal static func metricRequest(
        from plan: DashboardQueryPlan,
        at position: DashboardWidgetPosition
    ) -> CanonicalMetricRequest? {
        guard case .executable(let exec) = plan.widgetPlan(at: position)?.state,
            case .metric(let request) = exec.primaryRequest
        else {
            return nil
        }
        return request
    }
}

internal final class AdvancingTestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var current: Date
    private(set) var callCount = 0

    internal init(start: Date) {
        self.current = start
    }

    internal func next() -> Date {
        lock.lock()
        defer { lock.unlock() }
        callCount += 1
        let value = current
        current = current.addingTimeInterval(17)
        return value
    }
}
