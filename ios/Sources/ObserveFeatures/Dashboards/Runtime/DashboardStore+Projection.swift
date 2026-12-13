// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal struct UnaryWidgetProjectionContext {
        let position: DashboardWidgetPosition
        let signature: WidgetSemanticSignature
        let execution: DashboardWidgetExecution
        let primaryEntry: DashboardRequestEntryState?
        let previousEntry: DashboardRequestEntryState?
        let matchingLastGood: LastGoodWidgetRecord?
        let annotationResults: [DashboardAnnotationRuntimeResult]
    }

    // MARK: - Plan State Initialization & Projection

    internal func prepareStateForPlan(_ newPlan: DashboardQueryPlan) {
        let streamPartition = partitionStreamRequests(in: newPlan)
        excessStreamKeys = streamPartition.excess

        var allowedRequests = newPlan.requests.filter { isAllowedRequestKey($0) }
        if requiresAlertsEvidence {
            let alertsKey = DashboardRequestKey.alerts(CanonicalAlertRequest())
            if !allowedRequests.contains(alertsKey) {
                allowedRequests.append(alertsKey)
            }
        }
        var nextRequestStates: [DashboardRequestKey: DashboardRequestEntryState] = [:]
        nextRequestStates.reserveCapacity(allowedRequests.count)
        for key in allowedRequests {
            nextRequestStates[key] = initialRequestEntryState(for: key)
        }
        requestStates = nextRequestStates

        let validPositions = Set(newPlan.allWidgets.map(\.position))
        pruneWidgetPositionCaches(validPositions: validPositions)
        pruneMismatchedDiagramBindingCaches(for: newPlan)

        plan = newPlan
        rebuildAllWidgetStates(for: newPlan)
    }

    private func isAllowedRequestKey(_ key: DashboardRequestKey) -> Bool {
        if case .logStream(let request) = key {
            return !excessStreamKeys.contains(request)
        }
        return true
    }

    private func initialRequestEntryState(for key: DashboardRequestKey) -> DashboardRequestEntryState {
        if case .logStream(let streamRequest) = key {
            if let existing = requestStates[key] {
                return existing
            }
            let initialSnapshot = DashboardLogStreamSnapshot(
                entries: [],
                bufferLimit: streamRequest.effectiveBufferLimit,
                didEvictRecords: false,
                streamState: .idle,
                lastUpdatedAt: nil
            )
            return DashboardRequestEntryState(
                loadState: .loaded(.logStream(initialSnapshot)),
                isRefreshing: false
            )
        }

        if let existing = requestStates[key], existing.loadState.isLoaded {
            return DashboardRequestEntryState(
                loadState: existing.loadState,
                isRefreshing: true,
                refreshError: existing.refreshError,
                lastSucceededAt: existing.lastSucceededAt
            )
        }
        return DashboardRequestEntryState(loadState: .loading, isRefreshing: true)
    }

    internal func rebuildAllWidgetStates(for currentPlan: DashboardQueryPlan) {
        var nextWidgets: [DashboardWidgetPosition: DashboardWidgetRuntimeState] = [:]
        nextWidgets.reserveCapacity(currentPlan.allWidgets.count)
        for widgetPlan in currentPlan.allWidgets {
            nextWidgets[widgetPlan.position] = computeWidgetRuntimeState(
                for: widgetPlan,
                in: currentPlan
            )
        }
        widgetStates = nextWidgets
    }

    internal func projectDependents(
        of requestKey: DashboardRequestKey,
        in currentPlan: DashboardQueryPlan
    ) {
        guard let dependents = currentPlan.dependentsByRequest[requestKey] else { return }
        let lookup = currentPlan.widgetsByPosition
        for position in dependents {
            guard let widgetPlan = lookup[position] else { continue }
            widgetStates[position] = computeWidgetRuntimeState(for: widgetPlan, in: currentPlan)
        }
    }

    internal func computeWidgetRuntimeState(
        for widgetPlan: DashboardWidgetPlan,
        in currentPlan: DashboardQueryPlan
    ) -> DashboardWidgetRuntimeState {
        switch widgetPlan.state {
        case .collapsed:
            return .collapsed
        case .noRequest:
            return .staticWidget
        case .placeholder(let reason):
            return .placeholder(reason)
        case .failed(let planningError):
            return .planningFailed(planningError)
        case .executable(let execution):
            if isExcessLogStream(execution.primaryRequest) {
                return .planningFailed(
                    .logStreamLimitExceeded(maximum: DashboardStore.maxActiveLogStreams)
                )
            }
            if let tablePlan = execution.tablePlan {
                return computeTableWidgetRuntimeState(
                    widgetPlan: widgetPlan, execution: execution, tablePlan: tablePlan, in: currentPlan)
            }
            if let unsupportedFeature = unsupportedServerFeature(for: execution) {
                return .placeholder(.serverSupportRequired(unsupportedFeature))
            }
            return .executable(
                computeExecutableWidgetState(
                    widgetPlan: widgetPlan,
                    execution: execution,
                    in: currentPlan
                )
            )
        }
    }

    private func unsupportedServerFeature(
        for execution: DashboardWidgetExecution
    ) -> DashboardServerSupportFeature? {
        for key in execution.requestKeys {
            guard let feature = key.serverSupportFeature, let entry = requestStates[key] else {
                continue
            }
            if isUnsupportedSlicedDistribution(key: key, payload: entry.payload) {
                return .distributionHeatmap
            }
            if !entry.isRefreshing, entry.effectiveError?.isUnsupportedEndpoint == true {
                return feature
            }
        }
        return nil
    }

    private func isExcessLogStream(_ key: DashboardRequestKey) -> Bool {
        if case .logStream(let streamRequest) = key {
            return excessStreamKeys.contains(streamRequest)
        }
        return false
    }

    private func computeExecutableWidgetState(
        widgetPlan: DashboardWidgetPlan,
        execution: DashboardWidgetExecution,
        in currentPlan: DashboardQueryPlan
    ) -> DashboardWidgetExecutionState {
        if !execution.diagramBindings.isEmpty {
            return computeDiagramWidgetState(widgetPlan: widgetPlan, execution: execution, in: currentPlan)
        }
        let primaryEntry = requestStates[execution.primaryRequest]
        if execution.primaryRequest.isStream {
            return computeStreamWidgetState(execution: execution, primaryEntry: primaryEntry)
        }

        let signature = makeWidgetSignature(
            widgetPlan: widgetPlan,
            execution: execution,
            in: currentPlan
        )
        let matchingLastGood: LastGoodWidgetRecord?
        if let cached = lastGoodWidgets[widgetPlan.position], cached.signature == signature {
            matchingLastGood = cached
        } else {
            matchingLastGood = nil
        }

        let context = UnaryWidgetProjectionContext(
            position: widgetPlan.position,
            signature: signature,
            execution: execution,
            primaryEntry: primaryEntry,
            previousEntry: execution.previousWindowRequest.flatMap { requestStates[$0] },
            matchingLastGood: matchingLastGood,
            annotationResults: projectAnnotationResults(for: execution)
        )
        return computeUnaryWidgetState(context)
    }

    private func computeStreamWidgetState(
        execution: DashboardWidgetExecution,
        primaryEntry: DashboardRequestEntryState?
    ) -> DashboardWidgetExecutionState {
        guard let primaryEntry else {
            return DashboardWidgetExecutionState(
                loadState: .idle,
                isRefreshing: false,
                primaryRequest: execution.primaryRequest
            )
        }

        let widgetLoadState: Loadable<DashboardWidgetData> = primaryEntry.loadState.flatMap { payload in
            if case .logStream(let snapshot) = payload {
                return .loaded(.logStream(snapshot))
            }
            return .failed(
                .mappingFailed(
                    type: "DashboardWidgetData",
                    field: "logStream",
                    reason: "Unexpected payload type for log_stream widget."
                )
            )
        }
        return DashboardWidgetExecutionState(
            loadState: widgetLoadState,
            isRefreshing: primaryEntry.isRefreshing,
            refreshError: primaryEntry.refreshError,
            primaryRequest: execution.primaryRequest,
            lastSucceededAt: primaryEntry.lastSucceededAt
        )
    }

    private func computeUnaryWidgetState(
        _ context: UnaryWidgetProjectionContext
    ) -> DashboardWidgetExecutionState {
        let isRefreshingAny =
            (context.primaryEntry?.isRefreshing ?? false)
            || (context.previousEntry?.isRefreshing ?? false)

        if context.execution.allowsBaselineDegradation {
            return computeDegradableUnaryWidgetState(context, isRefreshingAny: isRefreshingAny)
        }

        var combinedError = context.primaryEntry?.effectiveError ?? context.previousEntry?.effectiveError

        if combinedError == nil {
            switch assembleUnaryWidgetData(
                execution: context.execution,
                primaryPayload: context.primaryEntry?.payload,
                previousPayload: context.previousEntry?.payload
            ) {
            case .success(let assembled):
                return finalizeLoadedUnaryWidget(
                    assembled,
                    context: context,
                    isRefreshingAny: isRefreshingAny,
                    baselineError: nil,
                    allowLastGoodCache: !isRefreshingAny
                )
            case .failure(let assemblyError):
                combinedError = assemblyError
            case nil:
                break
            }
        }

        return computeFallbackUnaryWidgetState(
            context: context,
            isRefreshingAny: isRefreshingAny,
            failureError: combinedError
        )
    }

    internal func computeFallbackUnaryWidgetState(
        context: UnaryWidgetProjectionContext,
        isRefreshingAny: Bool,
        failureError: ObserveError?
    ) -> DashboardWidgetExecutionState {
        if let lastGood = context.matchingLastGood {
            return DashboardWidgetExecutionState(
                loadState: .loaded(lastGood.data),
                isRefreshing: isRefreshingAny,
                refreshError: failureError,
                baselineError: nil,
                primaryRequest: context.execution.primaryRequest,
                previousWindowRequest: context.execution.previousWindowRequest,
                lastSucceededAt: lastGood.lastSucceededAt,
                annotationResults: context.annotationResults
            )
        }

        let fallbackState: Loadable<DashboardWidgetData>
        if isRefreshingAny {
            fallbackState = .loading
        } else if let failure = failureError {
            fallbackState = .failed(failure)
        } else {
            fallbackState = .idle
        }
        return DashboardWidgetExecutionState(
            loadState: fallbackState, isRefreshing: isRefreshingAny,
            primaryRequest: context.execution.primaryRequest,
            previousWindowRequest: context.execution.previousWindowRequest,
            annotationResults: context.annotationResults
        )
    }

    internal func finalizeLoadedUnaryWidget(
        _ assembled: DashboardWidgetData,
        context: UnaryWidgetProjectionContext,
        isRefreshingAny: Bool,
        baselineError: ObserveError?,
        allowLastGoodCache: Bool
    ) -> DashboardWidgetExecutionState {
        let succeededAt =
            context.primaryEntry?.lastSucceededAt
            ?? context.previousEntry?.lastSucceededAt
            ?? context.matchingLastGood?.lastSucceededAt
            ?? clock()
        if allowLastGoodCache {
            lastGoodWidgets[context.position] = LastGoodWidgetRecord(
                signature: context.signature,
                data: assembled,
                lastSucceededAt: succeededAt
            )
        }
        return DashboardWidgetExecutionState(
            loadState: .loaded(assembled),
            isRefreshing: isRefreshingAny,
            refreshError: nil,
            baselineError: baselineError,
            primaryRequest: context.execution.primaryRequest,
            previousWindowRequest: context.execution.previousWindowRequest,
            lastSucceededAt: succeededAt,
            annotationResults: context.annotationResults
        )
    }

    private func assembleUnaryWidgetData(
        execution: DashboardWidgetExecution,
        primaryPayload: DashboardRequestPayload?,
        previousPayload: DashboardRequestPayload?
    ) -> Result<DashboardWidgetData, ObserveError>? {
        guard let primaryPayload else {
            return nil
        }
        if execution.previousWindowRequest != nil && previousPayload == nil {
            return nil
        }
        return assembleReadyUnaryPayload(
            primaryPayload,
            previousPayload: previousPayload,
            execution: execution
        )
    }

    internal func assembleReadyUnaryPayload(
        _ primaryPayload: DashboardRequestPayload,
        previousPayload: DashboardRequestPayload?,
        execution: DashboardWidgetExecution
    ) -> Result<DashboardWidgetData, ObserveError>? {
        switch primaryPayload {
        case .metric(let result):
            return assembleMetricWidgetData(primary: result, previousPayload: previousPayload).map(Result.success)
        case .metricDistribution(let result):
            return .success(.metricDistribution(result))
        case .metricBatch(let result):
            return assembleFormulaWidgetData(
                result: result,
                previousPayload: previousPayload,
                requiresComparisonBaseline: execution.previousWindowRequest != nil,
                target: execution.formulaTarget
            )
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
                .alerts(snapshot: snapshot, filteredStates: filter.filterStates(from: snapshot), filter: filter))
        case .transactions(let records):
            return .success(.transactions(records))
        case .serviceGraph(let graph):
            return .success(.serviceGraph(graph))
        case .sessions(let rollups):
            return .success(.sessions(rollups))
        }
    }
}
