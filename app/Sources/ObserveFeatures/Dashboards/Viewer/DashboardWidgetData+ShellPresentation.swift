// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetData {
    /// Returns `true` when this payload carries no displayable telemetry items for default shell rendering.
    public var isEmptyForShell: Bool {
        switch self {
        case .metric(let primary, _):
            return primary.series.allSatisfy { $0.points.isEmpty && $0.summary.isEmpty }
        case .metricPair(let x, let y):
            return x.series.allSatisfy { $0.points.isEmpty } || y.series.allSatisfy { $0.points.isEmpty }
        case .metricDistribution(let result):
            return result.series.isEmpty || result.series.allSatisfy { $0.buckets.isEmpty || $0.count < 1 }
        case .formula(let formulaData):
            return MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary)
        case .metricTable(_, let columns):
            return columns.allSatisfy { column in
                switch column.payload {
                case .metric(let result):
                    return result.series.allSatisfy { $0.points.isEmpty && $0.summary.isEmpty }
                case .formula(let formulaData):
                    return MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary)
                case .loading, .failed, .serverSupportRequired:
                    return false
                }
            }
        case .funnel(let funnelData):
            return funnelData.stages.allSatisfy { stage in
                guard let series = stage.formulaResult?.series, !series.isEmpty else {
                    return true
                }
                return series.allSatisfy { $0.value == nil }
            }
        case .log(let primary, _, _):
            return primary.logs.isEmpty
        case .logStream(let snapshot):
            return snapshot.entries.isEmpty
        case .issues(let issues, _):
            return issues.isEmpty
        case .alerts(_, let filteredStates, _):
            return filteredStates.isEmpty
        case .transactions(let records):
            return records.isEmpty
        case .serviceGraph(let graph):
            return graph.edges.isEmpty
        case .sessions(let rollups):
            return rollups.isEmpty
        case .diagram(let diagramData):
            return diagramData.readings.isEmpty
        }
    }

    /// Concise honest summary shown by the shell only when no concrete renderer is registered yet.
    public var shellFallbackSummary: String {
        switch self {
        case .metric(let primary, _):
            return "\(primary.series.count) metric series loaded"
        case .metricPair(let x, let y):
            return "\(x.series.count) X and \(y.series.count) Y metric series loaded"
        case .metricDistribution(let result):
            return "\(result.series.count) distribution series loaded"
        case .formula(let formulaData):
            return "\(formulaData.primary.series.count) formula series loaded"
        case .metricTable(_, let columns):
            let count = columns.count
            return "\(count) table \(count == 1 ? "column" : "columns") loaded"
        case .funnel(let funnelData):
            let count = funnelData.stages.count
            return "\(count) funnel \(count == 1 ? "stage" : "stages") loaded"
        case .log(let primary, _, _):
            let count = primary.logs.count
            return "\(count) log \(count == 1 ? "record" : "records") loaded"
        case .logStream(let snapshot):
            let count = snapshot.entries.count
            return "\(count) live log \(count == 1 ? "entry" : "entries") buffered"
        case .issues(let issues, _):
            let count = issues.count
            return "\(count) \(count == 1 ? "issue" : "issues") loaded"
        case .alerts(_, let filteredStates, _):
            let count = filteredStates.count
            return "\(count) \(count == 1 ? "alert rule" : "alert rules") loaded"
        case .transactions(let records):
            let count = records.count
            return "\(count) \(count == 1 ? "transaction" : "transactions") loaded"
        case .serviceGraph(let graph):
            let count = graph.edges.count
            return "\(count) service \(count == 1 ? "dependency" : "dependencies") loaded"
        case .sessions(let rollups):
            let count = rollups.count
            return "\(count) \(count == 1 ? "session rollup" : "session rollups") loaded"
        case .diagram(let diagramData):
            let count = diagramData.readings.count
            return "\(count) diagram \(count == 1 ? "binding" : "bindings") loaded"
        }
    }
}
