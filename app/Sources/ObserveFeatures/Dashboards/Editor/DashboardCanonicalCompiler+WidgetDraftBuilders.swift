// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCanonicalCompiler {
    internal static func buildTableSort(
        _ sort: DashboardTableSort?,
        rawWidget: [String: JSONValue]
    ) -> DashboardTableSortDraft? {
        sort.map {
            DashboardTableSortDraft(
                column: $0.column,
                direction: $0.direction,
                rawObject: rawWidget["sort"]?.objectValue ?? [:]
            )
        }
    }

    internal static func buildColourThresholds(
        _ thresholds: DashboardColourThresholds?,
        rawWidget: [String: JSONValue]
    ) -> DashboardColourThresholdsDraft? {
        thresholds.map {
            DashboardColourThresholdsDraft(
                warnAbove: $0.warnAbove,
                criticalAbove: $0.criticalAbove,
                warnBelow: $0.warnBelow,
                criticalBelow: $0.criticalBelow,
                rawObject: rawWidget["colour_by"]?.objectValue ?? [:]
            )
        }
    }

    internal static func buildThresholdRule(
        _ rule: DashboardThresholdRule?,
        rawWidget: [String: JSONValue]
    ) -> DashboardThresholdRuleDraft? {
        rule.map {
            DashboardThresholdRuleDraft(
                op: $0.op,
                value: $0.value,
                label: $0.label,
                rawObject: rawWidget["threshold"]?.objectValue ?? [:]
            )
        }
    }

    internal static func buildDiagramBindings(
        _ bindings: [DashboardDiagramBinding],
        rawWidget: [String: JSONValue]
    ) -> [DashboardDiagramBindingDraft] {
        let rawElements = rawWidget["bindings"]?.arrayValue ?? []
        return bindings.enumerated().map { index, binding in
            let rawObject = (index < rawElements.count ? rawElements[index].objectValue : nil)
            return DashboardDiagramBindingDraft(
                target: binding.target,
                label: binding.label,
                query: binding.query,
                formula: binding.formula,
                aggregation: binding.aggregation,
                aggregationOrder: binding.aggregationOrder,
                unit: binding.unit,
                warnAbove: binding.warnAbove,
                criticalAbove: binding.criticalAbove,
                warnBelow: binding.warnBelow,
                criticalBelow: binding.criticalBelow,
                rawObject: rawObject
            )
        }
    }

    internal static func buildStateMap(
        _ mappings: [DashboardStateMapping],
        rawWidget: [String: JSONValue]
    ) -> [DashboardStateMappingDraft] {
        let rawEntries = rawWidget["state_map"]?.arrayValue ?? []
        return mappings.enumerated().map { index, mapping in
            let rawEntry = (index < rawEntries.count ? rawEntries[index].objectValue : nil)
            return DashboardStateMappingDraft(
                label: mapping.label,
                tone: mapping.tone,
                value: mapping.value,
                min: mapping.min,
                max: mapping.max,
                rawObject: rawEntry
            )
        }
    }

    internal static func buildFunnelSteps(
        _ steps: [DashboardFunnelStep],
        rawWidget: [String: JSONValue]
    ) -> [DashboardFunnelStepDraft] {
        let rawEntries = rawWidget["steps"]?.arrayValue ?? []
        return steps.enumerated().map { index, step in
            let rawEntry = (index < rawEntries.count ? rawEntries[index].objectValue : nil)
            return DashboardFunnelStepDraft(
                stepID: step.id,
                label: step.label,
                query: step.query,
                formula: step.formula,
                aggregation: step.aggregation,
                rawObject: rawEntry
            )
        }
    }
}
