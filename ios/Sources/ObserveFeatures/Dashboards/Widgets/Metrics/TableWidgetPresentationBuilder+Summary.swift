// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TableWidgetPresentationBuilder {
    /// Returns `true` when every column in a projected `.metricTable` payload evaluates cleanly
    /// without runtime key mismatches, duplicate keys, missing aggregations, or non-finite values.
    internal static func hasValidLoadedTelemetry(
        data: DashboardWidgetData,
        resolvedWindow: DashboardAbsoluteWindow? = nil
    ) -> Bool {
        guard case .metricTable(let plan, let columnData) = data, !plan.columns.isEmpty else {
            return false
        }
        let evalContext = ColumnEvaluationContext(
            plan: plan,
            resolvedWindow: resolvedWindow,
            locale: Locale(identifier: "en_US_POSIX")
        )
        let evaluatedColumns = columnData.map { evaluateColumn($0, context: evalContext) }
        return evaluatedColumns.allSatisfy { $0.presentation.status == .loaded }
    }

    static func computeHighestSeverity(in rows: [TableRowPresentation]) -> ObserveSeverity {
        var severity: ObserveSeverity = .neutral
        for row in rows {
            for cell in row.cells {
                severity = MetricWidgetResolvedConfig.highestSeverity(severity, cell.value.severity)
            }
        }
        return severity
    }

    static func buildPartialFailureSummary(columns: [TableColumnPresentation]) -> String? {
        let failedLabels = columns.filter(\.status.isError).map(\.label)
        guard !failedLabels.isEmpty else { return nil }
        let noun = failedLabels.count == 1 ? "column" : "columns"
        return "\(failedLabels.count) \(noun) unavailable: \(failedLabels.joined(separator: ", "))"
    }

    static func buildSubtitle(
        plan: DashboardTableExecutionPlan,
        visibleCount: Int,
        totalCount: Int
    ) -> String {
        var parts: [String] = []
        if !plan.groupDimensions.isEmpty {
            parts.append("by \(plan.groupDimensions.joined(separator: ", "))")
        }
        if totalCount > visibleCount {
            parts.append("top \(visibleCount) of \(totalCount)")
        } else {
            parts.append("\(visibleCount) \(visibleCount == 1 ? "row" : "rows")")
        }
        return parts.joined(separator: " · ")
    }

    static func buildAccessibilitySummary(
        visibleCount: Int,
        totalCount: Int,
        columnCount: Int,
        partialFailureSummary: String?
    ) -> String {
        var parts = ["Table with \(visibleCount) of \(totalCount) rows and \(columnCount) columns"]
        if let partialFailureSummary { parts.append(partialFailureSummary) }
        return parts.joined(separator: ". ")
    }
}
