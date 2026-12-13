// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    /// Window-invariant semantic identity of a canonical request used to determine whether a
    /// widget's last-good value remains valid across periodic refreshes vs control/revision changes.
    internal enum SemanticRequestKey: Hashable, Sendable {
        case metric(
            project: String?,
            name: String,
            windowSignature: SemanticWindowSignature,
            step: TimeInterval,
            aggregations: [MetricAggregation],
            whereFilters: [DashboardCanonicalFilter],
            groupBy: [String],
            top: Int?
        )
        case metricDistribution(
            project: String?,
            name: String,
            windowSignature: SemanticWindowSignature,
            step: TimeInterval?,
            whereFilters: [DashboardCanonicalFilter],
            groupBy: [String],
            top: Int?
        )
        case metricBatch(
            windowSignature: SemanticWindowSignature,
            step: TimeInterval,
            queries: [CanonicalBatchMetricQuery],
            formulas: [CanonicalBatchMetricFormula]
        )
        case formulaWidget(
            windowSignature: SemanticWindowSignature,
            identity: FormulaWidgetSemanticIdentity
        )
        case funnelWidget(
            windowSignature: SemanticWindowSignature,
            identity: FunnelWidgetSemanticIdentity
        )
        case log(
            project: String?,
            windowSignature: SemanticWindowSignature,
            search: String?,
            levels: [LogLevel],
            service: String?,
            serverID: String?,
            environment: String?,
            release: String?,
            traceID: String?,
            attributes: [DashboardCanonicalFilter],
            limit: Int?
        )
        case logStream(CanonicalLogStreamRequest)
        case issues(CanonicalIssueRequest)
        case alerts(CanonicalAlertRequest)
        case transactions(
            project: String?,
            windowSignature: SemanticWindowSignature,
            operation: String?,
            name: String?,
            service: String?,
            minimumDurationMilliseconds: Double?,
            limit: Int?
        )
        case serviceGraph(
            project: String,
            windowSignature: SemanticWindowSignature,
            limit: Int?
        )
        case sessions(
            project: String?,
            windowSignature: SemanticWindowSignature,
            release: String?,
            environment: String?
        )
    }

    internal enum SemanticWindowSignature: Hashable, Sendable {
        case relative(duration: TimeInterval, offset: TimeInterval = 0)
        case absolute(from: Date, to: Date)
    }

    internal struct WidgetSemanticSignature: Hashable, Sendable {
        let kind: DashboardWidgetKind
        let primary: SemanticRequestKey
        let previousWindow: SemanticRequestKey?
        let comparisonOffset: TimeInterval?
        let pairedSecondary: SemanticRequestKey?
        let alertFilter: DashboardAlertFilter?
        let issueProjection: DashboardIssueProjection?
        let logBucketStep: TimeInterval?
        let formulaTarget: DashboardFormulaTarget?
        let tablePlan: TablePlanSemanticSignature?
        let annotations: [SemanticRequestKey]
        let funnelTarget: DashboardFunnelTarget?
    }

    internal struct LastGoodWidgetRecord: Sendable {
        let signature: WidgetSemanticSignature
        let data: DashboardWidgetData
        let lastSucceededAt: Date
    }

    internal struct DiagramBindingCacheKey: Hashable, Sendable {
        let position: DashboardWidgetPosition
        let bindingIndex: Int
    }

    internal struct DiagramBindingSemanticSignature: Hashable, Sendable {
        let target: String
        let queryName: String?
        let formulaExpression: String?
        let aggregation: MetricAggregation
        let unit: String?
        let colourThresholds: DashboardColourThresholds?
        let requestKey: SemanticRequestKey
    }

    internal struct LastGoodDiagramBindingRecord: Sendable {
        let signature: DiagramBindingSemanticSignature
        let reading: DashboardDiagramBindingReading
        let lastSucceededAt: Date
    }

    internal func partitionStreamRequests(
        in currentPlan: DashboardQueryPlan
    ) -> (allowed: [CanonicalLogStreamRequest], excess: Set<CanonicalLogStreamRequest>) {
        var orderedStreams: [CanonicalLogStreamRequest] = []
        for key in currentPlan.streamRequests {
            if case .logStream(let request) = key {
                orderedStreams.append(request)
            }
        }
        let allowed = Array(orderedStreams.prefix(DashboardStore.maxActiveLogStreams))
        let excess = Set(orderedStreams.dropFirst(DashboardStore.maxActiveLogStreams))
        return (allowed: allowed, excess: excess)
    }

    internal func makeWidgetSignature(
        widgetPlan: DashboardWidgetPlan,
        execution: DashboardWidgetExecution,
        in currentPlan: DashboardQueryPlan
    ) -> WidgetSemanticSignature {
        let primaryWindow = requestWindow(for: execution.primaryRequest)
        let resolved = resolvePrimarySignature(for: execution, in: currentPlan)
        let previousKey = resolvePreviousSignature(
            for: execution,
            primaryWindow: primaryWindow,
            in: currentPlan
        )
        let tableSignature = execution.tablePlan.map { tablePlan in
            makeTablePlanSignature(tablePlan, in: currentPlan)
        }
        return WidgetSemanticSignature(
            kind: widgetPlan.kind,
            primary: resolved.primaryKey,
            previousWindow: previousKey,
            comparisonOffset: execution.comparisonOffset,
            pairedSecondary: execution.pairedSecondaryRequest.map {
                semanticKey(for: $0, in: currentPlan)
            },
            alertFilter: execution.alertFilter,
            issueProjection: execution.issueProjection,
            logBucketStep: execution.logBucketStep,
            formulaTarget: resolved.formulaTarget,
            tablePlan: tableSignature,
            annotations: execution.annotations.map {
                semanticKey(for: .log($0.request), in: currentPlan)
            },
            funnelTarget: resolved.funnelTarget
        )
    }

    private func requestWindow(for key: DashboardRequestKey) -> DashboardAbsoluteWindow? {
        switch key {
        case .metric(let request):
            return request.window
        case .metricDistribution(let request):
            return request.window
        case .metricBatch(let request):
            return request.window
        case .log(let request):
            return request.window
        case .transactions(let request):
            return request.window
        case .serviceGraph(let request):
            return request.window
        case .sessions(let request):
            return request.window
        case .logStream, .issues, .alerts:
            return nil
        }
    }

    private struct ResolvedPrimarySignature {
        let primaryKey: SemanticRequestKey
        let formulaTarget: DashboardFormulaTarget?
        let funnelTarget: DashboardFunnelTarget?
    }

    private func resolvePrimarySignature(
        for execution: DashboardWidgetExecution,
        in currentPlan: DashboardQueryPlan
    ) -> ResolvedPrimarySignature {
        if case .metricBatch(let batchRequest) = execution.primaryRequest {
            if let identity = execution.funnelTarget?.semanticIdentity {
                let primaryKey = SemanticRequestKey.funnelWidget(
                    windowSignature: semanticWindow(for: batchRequest.window, in: currentPlan),
                    identity: identity
                )
                return ResolvedPrimarySignature(primaryKey: primaryKey, formulaTarget: nil, funnelTarget: nil)
            }
        }
        guard case .metricBatch(let batchRequest) = execution.primaryRequest,
            let target = execution.formulaTarget,
            let identity = target.semanticIdentity
        else {
            return ResolvedPrimarySignature(
                primaryKey: semanticKey(for: execution.primaryRequest, primaryWindow: nil, in: currentPlan),
                formulaTarget: execution.formulaTarget,
                funnelTarget: execution.funnelTarget
            )
        }
        let primaryKey = SemanticRequestKey.formulaWidget(
            windowSignature: semanticWindow(for: batchRequest.window, primaryWindow: nil, in: currentPlan),
            identity: identity
        )
        return ResolvedPrimarySignature(
            primaryKey: primaryKey,
            formulaTarget: nil,
            funnelTarget: execution.funnelTarget
        )
    }

    internal func makeDiagramBindingSignature(
        _ binding: DashboardDiagramBindingExecution,
        in currentPlan: DashboardQueryPlan
    ) -> DiagramBindingSemanticSignature {
        let resolvedRequestKey = resolveDiagramBindingRequestSignature(binding, in: currentPlan)
        return DiagramBindingSemanticSignature(
            target: binding.target,
            queryName: binding.queryName,
            formulaExpression: binding.formulaExpression,
            aggregation: binding.aggregation,
            unit: binding.unit,
            colourThresholds: binding.colourThresholds,
            requestKey: resolvedRequestKey
        )
    }

    private func resolveDiagramBindingRequestSignature(
        _ binding: DashboardDiagramBindingExecution,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticRequestKey {
        guard case .metricBatch(let batchRequest) = binding.primaryRequest,
            let target = binding.formulaTarget,
            let identity = target.semanticIdentity
        else {
            return semanticKey(for: binding.primaryRequest, in: currentPlan)
        }
        return .formulaWidget(
            windowSignature: semanticWindow(for: batchRequest.window, in: currentPlan),
            identity: identity
        )
    }

    internal func semanticKey(
        for key: DashboardRequestKey,
        primaryWindow: DashboardAbsoluteWindow? = nil,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticRequestKey {
        switch key {
        case .metric(let request):
            return metricSemanticKey(request, primaryWindow: primaryWindow, in: currentPlan)
        case .metricDistribution(let request):
            return metricDistributionSemanticKey(request, primaryWindow: primaryWindow, in: currentPlan)
        case .metricBatch(let request):
            return metricBatchSemanticKey(request, primaryWindow: primaryWindow, in: currentPlan)
        case .log(let request):
            return logSemanticKey(request, primaryWindow: primaryWindow, in: currentPlan)
        case .logStream(let request):
            return .logStream(request)
        case .issues(let request):
            return .issues(request)
        case .alerts(let request):
            return .alerts(request)
        case .transactions(let request):
            return .transactions(
                project: request.project,
                windowSignature: semanticWindow(for: request.window, primaryWindow: primaryWindow, in: currentPlan),
                operation: request.operation,
                name: request.name,
                service: request.service,
                minimumDurationMilliseconds: request.minimumDurationMilliseconds,
                limit: request.limit
            )
        case .serviceGraph(let request):
            return .serviceGraph(
                project: request.project,
                windowSignature: semanticWindow(for: request.window, primaryWindow: primaryWindow, in: currentPlan),
                limit: request.limit
            )
        case .sessions(let request):
            return .sessions(
                project: request.project,
                windowSignature: semanticWindow(for: request.window, primaryWindow: primaryWindow, in: currentPlan),
                release: request.release,
                environment: request.environment
            )
        }
    }

    private func metricSemanticKey(
        _ request: CanonicalMetricRequest,
        primaryWindow: DashboardAbsoluteWindow?,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticRequestKey {
        .metric(
            project: request.project,
            name: request.name,
            windowSignature: semanticWindow(for: request.window, primaryWindow: primaryWindow, in: currentPlan),
            step: request.step,
            aggregations: request.aggregations,
            whereFilters: request.whereFilters,
            groupBy: request.groupBy,
            top: request.top
        )
    }

    private func metricDistributionSemanticKey(
        _ request: CanonicalMetricDistributionRequest,
        primaryWindow: DashboardAbsoluteWindow?,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticRequestKey {
        .metricDistribution(
            project: request.project,
            name: request.name,
            windowSignature: semanticWindow(for: request.window, primaryWindow: primaryWindow, in: currentPlan),
            step: request.step,
            whereFilters: request.whereFilters,
            groupBy: request.groupBy,
            top: request.top
        )
    }

    private func metricBatchSemanticKey(
        _ request: CanonicalMetricBatchRequest,
        primaryWindow: DashboardAbsoluteWindow?,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticRequestKey {
        .metricBatch(
            windowSignature: semanticWindow(for: request.window, primaryWindow: primaryWindow, in: currentPlan),
            step: request.step,
            queries: request.queries,
            formulas: request.formulas
        )
    }

    private func logSemanticKey(
        _ request: CanonicalLogRequest,
        primaryWindow: DashboardAbsoluteWindow?,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticRequestKey {
        .log(
            project: request.project,
            windowSignature: semanticWindow(for: request.window, primaryWindow: primaryWindow, in: currentPlan),
            search: request.search,
            levels: request.levels,
            service: request.service,
            serverID: request.serverID,
            environment: request.environment,
            release: request.release,
            traceID: request.traceID,
            attributes: request.attributes,
            limit: request.limit
        )
    }

    internal func semanticWindow(
        for window: DashboardAbsoluteWindow,
        primaryWindow: DashboardAbsoluteWindow? = nil,
        in currentPlan: DashboardQueryPlan
    ) -> SemanticWindowSignature {
        if case .absolute = currentPlan.resolvedRange {
            return .absolute(from: window.from, to: window.to)
        }
        let offset: TimeInterval
        if let primaryWindow {
            let rawOffset = primaryWindow.to.timeIntervalSince(window.to)
            offset = rawOffset == 0 ? 0 : rawOffset
        } else {
            offset = 0
        }
        return .relative(duration: window.duration, offset: offset)
    }

    internal func pruneInactiveIssueSparklines() {
        var activeGroupIDs: Set<String> = []
        for runtimeState in widgetStates.values {
            guard case .executable(let executionState) = runtimeState else {
                continue
            }
            if case .loaded(.issues(let issues, _)) = executionState.loadState {
                for issue in issues {
                    activeGroupIDs.insert(issue.groupID)
                }
            }
        }
        issueSparklines = issueSparklines.filter { activeGroupIDs.contains($0.key) }
    }

    internal func isUnsupportedSlicedDistribution(
        key: DashboardRequestKey,
        payload: DashboardRequestPayload?
    ) -> Bool {
        guard case .metricDistribution(let request) = key, request.step != nil else { return false }
        guard case .metricDistribution(let result) = payload else { return false }
        return result.stepSeconds == nil
    }
}
