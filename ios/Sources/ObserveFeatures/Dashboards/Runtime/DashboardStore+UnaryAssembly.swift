// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal func assembleUnaryWidgetData(
        execution: DashboardWidgetExecution,
        primaryPayload: DashboardRequestPayload?,
        previousPayload: DashboardRequestPayload?,
        secondaryPayload: DashboardRequestPayload?
    ) -> Result<DashboardWidgetData, ObserveError>? {
        guard let primaryPayload else {
            return nil
        }
        if execution.previousWindowRequest != nil && previousPayload == nil {
            return nil
        }
        if execution.pairedSecondaryRequest != nil && secondaryPayload == nil {
            return nil
        }
        return assembleReadyUnaryPayload(
            primaryPayload,
            previousPayload: previousPayload,
            secondaryPayload: secondaryPayload,
            execution: execution
        )
    }

    private func assembleReadyUnaryPayload(
        _ primaryPayload: DashboardRequestPayload,
        previousPayload: DashboardRequestPayload?,
        secondaryPayload: DashboardRequestPayload?,
        execution: DashboardWidgetExecution
    ) -> Result<DashboardWidgetData, ObserveError>? {
        switch primaryPayload {
        case .metric(let result):
            return assembleMetricWidgetData(
                primary: result,
                previousPayload: previousPayload,
                secondaryPayload: secondaryPayload,
                isPaired: execution.pairedSecondaryRequest != nil
            ).map(Result.success)
        case .metricDistribution(let result):
            return .success(.metricDistribution(result))
        case .metricBatch(let result):
            return assembleFormulaWidgetData(result: result, target: execution.formulaTarget)
        case .log(let page):
            return assembleLogWidgetData(
                primary: page,
                previousPayload: previousPayload,
                bucketStep: execution.logBucketStep
            ).map(Result.success)
        case .logStream(let snapshot):
            return .success(.logStream(snapshot))
        case .issues(let groups):
            let projection = execution.issueProjection ?? DashboardIssueProjection()
            return .success(.issues(issues: projection.project(groups), projection: projection))
        case .alerts(let snapshot):
            let filter = execution.alertFilter ?? DashboardAlertFilter()
            return .success(
                .alerts(
                    snapshot: snapshot,
                    filteredStates: filter.filterStates(from: snapshot),
                    filter: filter
                )
            )
        case .transactions(let records):
            return .success(.transactions(records))
        case .serviceGraph(let graph):
            return .success(.serviceGraph(graph))
        case .sessions(let rollups):
            return .success(.sessions(rollups))
        }
    }

    private func assembleMetricWidgetData(
        primary: MetricQueryResult,
        previousPayload: DashboardRequestPayload?,
        secondaryPayload: DashboardRequestPayload?,
        isPaired: Bool
    ) -> DashboardWidgetData? {
        if isPaired {
            guard case .metric(let secondaryResult)? = secondaryPayload else {
                return nil
            }
            return .metricPair(x: primary, y: secondaryResult)
        }
        guard let previousPayload else {
            return .metric(primary: primary, previousWindow: nil)
        }
        guard case .metric(let previousResult) = previousPayload else {
            return nil
        }
        return .metric(primary: primary, previousWindow: previousResult)
    }

    private func assembleLogWidgetData(
        primary: LogPage,
        previousPayload: DashboardRequestPayload?,
        bucketStep: TimeInterval?
    ) -> DashboardWidgetData? {
        guard let previousPayload else {
            return .log(primary: primary, previousWindow: nil, bucketStep: bucketStep)
        }
        guard case .log(let previousPage) = previousPayload else {
            return nil
        }
        return .log(primary: primary, previousWindow: previousPage, bucketStep: bucketStep)
    }
}
