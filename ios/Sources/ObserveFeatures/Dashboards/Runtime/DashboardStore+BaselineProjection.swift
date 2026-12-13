// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal func computeDegradableUnaryWidgetState(
        _ context: UnaryWidgetProjectionContext,
        isRefreshingAny: Bool
    ) -> DashboardWidgetExecutionState {
        var primaryFailure = context.primaryEntry?.effectiveError

        if primaryFailure == nil, let primaryPayload = context.primaryEntry?.payload {
            let previousError = context.previousEntry?.effectiveError
            let safePreviousPayload = previousError == nil ? context.previousEntry?.payload : nil
            switch assembleDegradableUnaryPayload(
                primaryPayload,
                previousPayload: safePreviousPayload,
                execution: context.execution
            ) {
            case .success(let result):
                let effectiveBaselineError = previousError ?? result.baselineError
                let hasCompleteBaseline =
                    context.execution.previousWindowRequest == nil
                    || (safePreviousPayload != nil && effectiveBaselineError == nil)
                return finalizeLoadedUnaryWidget(
                    result.data,
                    context: context,
                    isRefreshingAny: isRefreshingAny,
                    baselineError: effectiveBaselineError,
                    allowLastGoodCache: !isRefreshingAny && effectiveBaselineError == nil && hasCompleteBaseline
                )
            case .failure(let assemblyError):
                primaryFailure = assemblyError
            }
        }

        return computeFallbackUnaryWidgetState(
            context: context,
            isRefreshingAny: isRefreshingAny,
            failureError: primaryFailure
        )
    }

    private func assembleDegradableUnaryPayload(
        _ primaryPayload: DashboardRequestPayload,
        previousPayload: DashboardRequestPayload?,
        execution: DashboardWidgetExecution
    ) -> Result<(data: DashboardWidgetData, baselineError: ObserveError?), ObserveError> {
        switch primaryPayload {
        case .metric(let result):
            return .success(assembleDegradableMetric(primary: result, previousPayload: previousPayload))
        case .log(let page):
            return .success(
                assembleDegradableLog(
                    primary: page,
                    previousPayload: previousPayload,
                    bucketStep: execution.logBucketStep
                )
            )
        case .metricBatch(let result):
            return assembleDegradableFormulaWidgetData(
                result: result,
                previousPayload: previousPayload,
                target: execution.formulaTarget
            )
        default:
            return assembleFallbackDegradablePayload(
                primaryPayload,
                previousPayload: previousPayload,
                execution: execution
            )
        }
    }

    private func assembleDegradableMetric(
        primary: MetricQueryResult,
        previousPayload: DashboardRequestPayload?
    ) -> (data: DashboardWidgetData, baselineError: ObserveError?) {
        guard let previousPayload else {
            return (.metric(primary: primary, previousWindow: nil), nil)
        }
        guard case .metric(let previousResult) = previousPayload else {
            let mismatch = ObserveError.mappingFailed(
                type: "DashboardWidgetData",
                field: "previousWindow",
                reason: "Unexpected baseline payload type for metric time series."
            )
            return (.metric(primary: primary, previousWindow: nil), mismatch)
        }
        return (.metric(primary: primary, previousWindow: previousResult), nil)
    }

    private func assembleDegradableLog(
        primary: LogPage,
        previousPayload: DashboardRequestPayload?,
        bucketStep: TimeInterval?
    ) -> (data: DashboardWidgetData, baselineError: ObserveError?) {
        guard let previousPayload else {
            return (.log(primary: primary, previousWindow: nil, bucketStep: bucketStep), nil)
        }
        guard case .log(let previousPage) = previousPayload else {
            let mismatch = ObserveError.mappingFailed(
                type: "DashboardWidgetData",
                field: "previousWindow",
                reason: "Unexpected baseline payload type for log time series."
            )
            return (.log(primary: primary, previousWindow: nil, bucketStep: bucketStep), mismatch)
        }
        return (.log(primary: primary, previousWindow: previousPage, bucketStep: bucketStep), nil)
    }

    private func assembleFallbackDegradablePayload(
        _ primaryPayload: DashboardRequestPayload,
        previousPayload: DashboardRequestPayload?,
        execution: DashboardWidgetExecution
    ) -> Result<(data: DashboardWidgetData, baselineError: ObserveError?), ObserveError> {
        guard
            let assembled = assembleReadyUnaryPayload(
                primaryPayload,
                previousPayload: previousPayload,
                execution: execution
            )
        else {
            return .failure(
                .mappingFailed(
                    type: "DashboardWidgetData",
                    field: "primary",
                    reason: "Unable to assemble widget payload."
                )
            )
        }
        return assembled.map { ($0, nil) }
    }

    internal func assembleMetricWidgetData(
        primary: MetricQueryResult,
        previousPayload: DashboardRequestPayload?
    ) -> DashboardWidgetData? {
        guard let previousPayload else {
            return .metric(primary: primary, previousWindow: nil)
        }
        guard case .metric(let previousResult) = previousPayload else {
            return nil
        }
        return .metric(primary: primary, previousWindow: previousResult)
    }

    internal func assembleLogWidgetData(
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

    internal func resolvePreviousSignature(
        for execution: DashboardWidgetExecution,
        primaryWindow: DashboardAbsoluteWindow?,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticRequestKey? {
        guard let previousRequest = execution.previousWindowRequest else {
            return nil
        }
        guard case .metricBatch(let baselineBatch) = previousRequest,
            let target = execution.formulaTarget,
            let identity = target.semanticIdentity
        else {
            return semanticKey(for: previousRequest, primaryWindow: primaryWindow, in: currentPlan)
        }
        return .formulaWidget(
            windowSignature: semanticWindow(
                for: baselineBatch.window,
                primaryWindow: primaryWindow,
                in: currentPlan
            ),
            identity: identity
        )
    }
}
