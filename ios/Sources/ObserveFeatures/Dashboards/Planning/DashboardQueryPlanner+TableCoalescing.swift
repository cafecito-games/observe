// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func buildBatchTarget(
        _ input: SingleWidgetBatchInput
    ) throws(DashboardPlanningError) -> (request: CanonicalMetricBatchRequest, target: DashboardFormulaTarget) {
        let assembled = try assembleFormulaBatch(input)
        let semanticIdentity = FormulaWidgetSemanticIdentity(
            leafQueries: input.leaves.queries,
            helperFormulas: input.graph.helperFormulas,
            primarySpec: input.primarySpec,
            sparklineSpec: input.sparklineSpec,
            step: input.leaves.step
        )
        let target = DashboardFormulaTarget(
            primaryFormulaName: assembled.primaryName,
            sparklineFormulaName: assembled.sparklineName,
            effectiveAggregation: input.effectiveAggregation,
            groupedDimensions: input.leaves.groupedDimensions,
            top: input.resolvedTop,
            semanticIdentity: semanticIdentity
        )
        return (request: assembled.request, target: target)
    }

    internal static func appendTableFormulaEntries(
        tablePlan: DashboardTableExecutionPlan,
        widgetPlan: DashboardWidgetPlan,
        execution: DashboardWidgetExecution,
        indices: (section: Int, widget: Int),
        into entries: inout [FormulaWidgetEntry]
    ) {
        for (columnIndex, column) in tablePlan.columns.enumerated() {
            guard case .metricBatch(let batchRequest) = column.requestKey,
                let target = column.formulaTarget,
                let identity = target.semanticIdentity
            else { continue }
            entries.append(
                FormulaWidgetEntry(
                    owner: .tableColumn(widgetPlan.position, columnIndex: columnIndex),
                    sectionIndex: indices.section,
                    widgetIndex: indices.widget,
                    widgetPlan: widgetPlan,
                    execution: execution,
                    batchRequest: batchRequest,
                    target: target,
                    identity: identity,
                    preferredPrimaryName: target.primaryFormulaName
                )
            )
        }
    }

    internal struct TableColumnCoalescingAccumulator {
        var updates: [DashboardWidgetPosition: [DashboardTableColumnExecution]] = [:]
        var plansByPosition: [DashboardWidgetPosition: (DashboardWidgetPlan, DashboardWidgetExecution)] = [:]

        mutating func record(
            entry: FormulaWidgetEntry,
            position: DashboardWidgetPosition,
            columnIndex: Int,
            remapped: (requestKey: DashboardRequestKey, target: DashboardFormulaTarget)
        ) {
            guard let tablePlan = entry.execution.tablePlan else { return }
            var columns = updates[position] ?? tablePlan.columns
            guard columns.indices.contains(columnIndex) else { return }
            columns[columnIndex] = columns[columnIndex].remapping(
                requestKey: remapped.requestKey,
                formulaTarget: remapped.target
            )
            updates[position] = columns
            plansByPosition[position] = (entry.widgetPlan, entry.execution)
        }
    }

    internal static func mergeTableColumnUpdates(
        _ updates: [DashboardWidgetPosition: [DashboardTableColumnExecution]],
        plansByPosition: [DashboardWidgetPosition: (DashboardWidgetPlan, DashboardWidgetExecution)],
        into result: inout [DashboardWidgetPosition: DashboardWidgetPlan]
    ) {
        for (position, updatedColumns) in updates {
            guard let (widgetPlan, execution) = plansByPosition[position],
                let tablePlan = execution.tablePlan,
                let firstColumn = updatedColumns.first
            else { continue }
            let updatedTablePlan = DashboardTableExecutionPlan(
                groupDimensions: tablePlan.groupDimensions,
                columns: updatedColumns,
                defaultSortColumnID: tablePlan.defaultSortColumnID,
                defaultSortDirection: tablePlan.defaultSortDirection,
                rowLimit: tablePlan.rowLimit
            )
            let updatedExecution = DashboardWidgetExecution(
                primaryRequest: firstColumn.requestKey,
                previousWindowRequest: execution.previousWindowRequest,
                alertFilter: execution.alertFilter,
                issueProjection: execution.issueProjection,
                logBucketStep: execution.logBucketStep,
                formulaTarget: execution.formulaTarget,
                tablePlan: updatedTablePlan
            )
            result[position] = DashboardWidgetPlan(
                position: position,
                kind: widgetPlan.kind,
                state: .executable(updatedExecution)
            )
        }
    }
}
