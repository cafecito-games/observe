// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal func pruneWidgetPositionCaches(validPositions: Set<DashboardWidgetPosition>) {
        lastGoodWidgets = lastGoodWidgets.filter { validPositions.contains($0.key) }
        tableSortOverrides = tableSortOverrides.filter { validPositions.contains($0.key) }
    }

    private struct TableProjectionSummary {
        var columnData: [DashboardTableColumnData] = []
        var loadedCount = 0
        var loadingCount = 0
        var failedCount = 0
        var unsupportedCount = 0
        var firstUnsupportedFeature: DashboardServerSupportFeature?
        var firstError: ObserveError?
        var isRefreshingAny = false
        var hasColumnRefreshError = false
        var latestSucceededAt: Date?

        mutating func record(
            payload: DashboardTableColumnPayload,
            column: DashboardTableColumnExecution,
            entry: DashboardRequestEntryState?
        ) {
            if entry?.isRefreshing == true { isRefreshingAny = true }
            if let refreshError = entry?.refreshError {
                hasColumnRefreshError = true
                if firstError == nil { firstError = refreshError }
            }
            recordPayloadCounts(payload, succeededAt: entry?.lastSucceededAt)
            columnData.append(
                DashboardTableColumnData(
                    column: column,
                    payload: payload,
                    isRefreshing: entry?.isRefreshing ?? false,
                    refreshError: entry?.refreshError,
                    lastSucceededAt: entry?.lastSucceededAt
                )
            )
        }

        private mutating func recordPayloadCounts(
            _ payload: DashboardTableColumnPayload,
            succeededAt: Date?
        ) {
            switch payload {
            case .metric, .formula:
                loadedCount += 1
                if let succeededAt {
                    latestSucceededAt = latestSucceededAt.map { max($0, succeededAt) } ?? succeededAt
                }
            case .loading:
                loadingCount += 1
            case .failed(let error):
                failedCount += 1
                if firstError == nil { firstError = error }
            case .serverSupportRequired(let feature):
                unsupportedCount += 1
                if firstUnsupportedFeature == nil { firstUnsupportedFeature = feature }
            }
        }
    }

    private struct LoadedTableFinalizationInput {
        let position: DashboardWidgetPosition
        let signature: WidgetSemanticSignature
        let execution: DashboardWidgetExecution
        let tablePlan: DashboardTableExecutionPlan
        let summary: TableProjectionSummary
        let matchingLastGood: LastGoodWidgetRecord?
        let resolvedWindow: DashboardAbsoluteWindow?
    }

    internal func computeTableWidgetRuntimeState(
        widgetPlan: DashboardWidgetPlan,
        execution: DashboardWidgetExecution,
        tablePlan: DashboardTableExecutionPlan,
        in currentPlan: DashboardQueryPlan
    ) -> DashboardWidgetRuntimeState {
        let signature = makeWidgetSignature(widgetPlan: widgetPlan, execution: execution, in: currentPlan)
        let matchingLastGood = matchingCachedLastGood(at: widgetPlan.position, signature: signature)
        let summary = projectTableColumns(tablePlan)

        if isAllUnsupported(tablePlan: tablePlan, summary: summary), let feature = summary.firstUnsupportedFeature {
            return .placeholder(.serverSupportRequired(feature))
        }
        if summary.loadedCount > 0 {
            let input = LoadedTableFinalizationInput(
                position: widgetPlan.position,
                signature: signature,
                execution: execution,
                tablePlan: tablePlan,
                summary: summary,
                matchingLastGood: matchingLastGood,
                resolvedWindow: currentPlan.resolvedBoardWindow
            )
            return .executable(finalizeLoadedTableState(input))
        }
        return .executable(
            fallbackTableExecutionState(
                execution: execution,
                summary: summary,
                matchingLastGood: matchingLastGood
            )
        )
    }

    private func matchingCachedLastGood(
        at position: DashboardWidgetPosition,
        signature: WidgetSemanticSignature
    ) -> LastGoodWidgetRecord? {
        guard let cached = lastGoodWidgets[position], cached.signature == signature else {
            return nil
        }
        return cached
    }

    private func isAllUnsupported(
        tablePlan: DashboardTableExecutionPlan,
        summary: TableProjectionSummary
    ) -> Bool {
        !tablePlan.columns.isEmpty
            && summary.unsupportedCount == tablePlan.columns.count
            && !summary.isRefreshingAny
    }

    private func finalizeLoadedTableState(
        _ input: LoadedTableFinalizationInput
    ) -> DashboardWidgetExecutionState {
        let summary = input.summary
        let tablePlan = input.tablePlan
        let data = DashboardWidgetData.metricTable(plan: tablePlan, columns: summary.columnData)
        let succeededAt = summary.latestSucceededAt ?? input.matchingLastGood?.lastSucceededAt ?? clock()
        let allColumnsClean =
            !summary.isRefreshingAny
            && summary.loadedCount == tablePlan.columns.count
            && summary.failedCount == 0
            && summary.unsupportedCount == 0
            && !summary.hasColumnRefreshError
            && TableWidgetPresentationBuilder.hasValidLoadedTelemetry(
                data: data,
                resolvedWindow: input.resolvedWindow
            )
        if allColumnsClean {
            lastGoodWidgets[input.position] = LastGoodWidgetRecord(
                signature: input.signature,
                data: data,
                lastSucceededAt: succeededAt
            )
        }
        return DashboardWidgetExecutionState(
            loadState: .loaded(data),
            isRefreshing: summary.isRefreshingAny,
            refreshError: summary.firstError,
            primaryRequest: input.execution.primaryRequest,
            lastSucceededAt: succeededAt
        )
    }

    private func fallbackTableExecutionState(
        execution: DashboardWidgetExecution,
        summary: TableProjectionSummary,
        matchingLastGood: LastGoodWidgetRecord?
    ) -> DashboardWidgetExecutionState {
        if let lastGood = matchingLastGood {
            return DashboardWidgetExecutionState(
                loadState: .loaded(lastGood.data),
                isRefreshing: summary.isRefreshingAny,
                refreshError: summary.firstError,
                primaryRequest: execution.primaryRequest,
                lastSucceededAt: lastGood.lastSucceededAt
            )
        }
        let fallbackState: Loadable<DashboardWidgetData>
        if summary.isRefreshingAny || summary.loadingCount > 0 {
            fallbackState = .loading
        } else if let failure = summary.firstError {
            fallbackState = .failed(failure)
        } else {
            fallbackState = .idle
        }
        return DashboardWidgetExecutionState(
            loadState: fallbackState,
            isRefreshing: summary.isRefreshingAny,
            primaryRequest: execution.primaryRequest
        )
    }

    private func projectTableColumns(_ tablePlan: DashboardTableExecutionPlan) -> TableProjectionSummary {
        var summary = TableProjectionSummary()
        summary.columnData.reserveCapacity(tablePlan.columns.count)
        for column in tablePlan.columns {
            let entry = requestStates[column.requestKey]
            let payload = projectSingleTableColumnPayload(column: column, entry: entry)
            summary.record(payload: payload, column: column, entry: entry)
        }
        return summary
    }

    private func projectSingleTableColumnPayload(
        column: DashboardTableColumnExecution,
        entry: DashboardRequestEntryState?
    ) -> DashboardTableColumnPayload {
        guard let entry else { return .loading }
        if let unsupported = unsupportedFeatureForTableColumn(column: column, entry: entry) {
            return .serverSupportRequired(unsupported)
        }
        if !entry.isRefreshing, let error = entry.effectiveError {
            return .failed(error)
        }
        if let payload = entry.payload {
            return decodeTableColumnPayload(payload, column: column)
        }
        return .loading
    }

    private func unsupportedFeatureForTableColumn(
        column: DashboardTableColumnExecution,
        entry: DashboardRequestEntryState
    ) -> DashboardServerSupportFeature? {
        guard !entry.isRefreshing,
            let error = entry.effectiveError,
            error.isUnsupportedEndpoint,
            let feature = column.requestKey.serverSupportFeature
        else { return nil }
        return feature
    }

    private func decodeTableColumnPayload(
        _ payload: DashboardRequestPayload,
        column: DashboardTableColumnExecution
    ) -> DashboardTableColumnPayload {
        switch payload {
        case .metric(let result):
            return .metric(result)
        case .metricBatch(let batchResult):
            switch assembleFormulaWidgetData(result: batchResult, target: column.formulaTarget) {
            case .success(.formula(let formulaData)):
                return .formula(formulaData)
            case .success:
                return .failed(
                    .mappingFailed(
                        type: "DashboardTableColumnPayload",
                        field: column.id,
                        reason: "Unexpected formula projection payload."
                    )
                )
            case .failure(let error):
                return .failed(error)
            }
        default:
            return .failed(
                .mappingFailed(
                    type: "DashboardTableColumnPayload",
                    field: column.id,
                    reason: "Unexpected payload type for table column '\(column.id)'."
                )
            )
        }
    }

    internal struct TableColumnSemanticSignature: Hashable, Sendable {
        let id: String
        let label: String
        let request: SemanticRequestKey
        let formulaTarget: DashboardFormulaTarget?
        let effectiveAggregation: MetricAggregation
        let explicitStep: TimeInterval?
        let unit: String?
        let sparkline: Bool
        let colourBy: DashboardColourThresholds?
    }

    internal struct TablePlanSemanticSignature: Hashable, Sendable {
        let groupDimensions: [String]
        let columns: [TableColumnSemanticSignature]
        let defaultSortColumnID: String
        let defaultSortDirection: DashboardTableSortDirection
        let rowLimit: Int
    }

    internal func makeTablePlanSignature(
        _ tablePlan: DashboardTableExecutionPlan,
        in currentPlan: DashboardQueryPlan
    ) -> TablePlanSemanticSignature {
        let columnSignatures = tablePlan.columns.map { makeTableColumnSignature($0, in: currentPlan) }
        return TablePlanSemanticSignature(
            groupDimensions: tablePlan.groupDimensions,
            columns: columnSignatures,
            defaultSortColumnID: tablePlan.defaultSortColumnID,
            defaultSortDirection: tablePlan.defaultSortDirection,
            rowLimit: tablePlan.rowLimit
        )
    }

    private func makeTableColumnSignature(
        _ column: DashboardTableColumnExecution,
        in currentPlan: DashboardQueryPlan
    ) -> TableColumnSemanticSignature {
        let resolved = resolveTableColumnRequestSignature(column, in: currentPlan)
        return TableColumnSemanticSignature(
            id: column.id,
            label: column.label,
            request: resolved.request,
            formulaTarget: resolved.target,
            effectiveAggregation: column.effectiveAggregation,
            explicitStep: column.explicitStep,
            unit: column.unit,
            sparkline: column.sparkline,
            colourBy: column.colourBy
        )
    }

    private func resolveTableColumnRequestSignature(
        _ column: DashboardTableColumnExecution,
        in currentPlan: DashboardQueryPlan
    ) -> (request: SemanticRequestKey, target: DashboardFormulaTarget?) {
        guard case .metricBatch(let batchRequest) = column.requestKey,
            let target = column.formulaTarget,
            let identity = target.semanticIdentity
        else {
            return (semanticKey(for: column.requestKey, in: currentPlan), column.formulaTarget)
        }
        let signature = SemanticRequestKey.formulaWidget(
            windowSignature: semanticWindow(for: batchRequest.window, in: currentPlan),
            identity: identity
        )
        return (signature, nil)
    }
}
