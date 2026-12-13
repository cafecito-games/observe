// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    private enum FormulaEntryOwner: Hashable {
        case widget(DashboardWidgetPosition)
        case diagramBinding(DashboardWidgetPosition, bindingIndex: Int)
    }

    private struct FormulaWidgetEntry {
        let owner: FormulaEntryOwner
        let sectionIndex: Int
        let widgetIndex: Int
        let widgetPlan: DashboardWidgetPlan
        let execution: DashboardWidgetExecution
        let batchRequest: CanonicalMetricBatchRequest
        let target: DashboardFormulaTarget
        let identity: FormulaWidgetSemanticIdentity
        let preferredPrimaryName: String
    }

    private struct FormulaSlotAccumulator {
        var usedNames: Set<String>
        var formulas: [CanonicalBatchMetricFormula] = []
        var helperSlotIndexByName: [String: Int] = [:]
        var claimedHelpers: Set<String> = []
        var assignedBySpec: [FormulaOutputSemanticSpec: String] = [:]

        mutating func seedHelpers(orderedNames: [String], helpersByName: [String: String]) {
            for helperName in orderedNames {
                guard let expression = helpersByName[helperName] else {
                    continue
                }
                usedNames.insert(helperName)
                helperSlotIndexByName[helperName] = formulas.count
                formulas.append(
                    CanonicalBatchMetricFormula(name: helperName, expression: expression, output: .scalar)
                )
            }
        }

        mutating func assign(
            preferred: String,
            spec: FormulaOutputSemanticSpec,
            helpersByName: [String: String]
        ) -> String {
            if let existingName = assignedBySpec[spec] {
                return existingName
            }
            if let claimed = tryClaimHelperSlot(preferred: preferred, spec: spec, helpersByName: helpersByName) {
                return claimed
            }
            let allocated = DashboardQueryPlanner.allocateFormulaIdentifier(
                preferred: preferred,
                usedNames: &usedNames
            )
            formulas.append(makeCanonicalFormula(name: allocated, spec: spec))
            assignedBySpec[spec] = allocated
            return allocated
        }

        private mutating func tryClaimHelperSlot(
            preferred: String,
            spec: FormulaOutputSemanticSpec,
            helpersByName: [String: String]
        ) -> String? {
            guard let helperExpr = helpersByName[preferred],
                helperExpr == spec.expression,
                !claimedHelpers.contains(preferred),
                let slotIndex = helperSlotIndexByName[preferred]
            else {
                return nil
            }
            claimedHelpers.insert(preferred)
            formulas[slotIndex] = makeCanonicalFormula(name: preferred, spec: spec)
            assignedBySpec[spec] = preferred
            return preferred
        }

        private func makeCanonicalFormula(
            name: String,
            spec: FormulaOutputSemanticSpec
        ) -> CanonicalBatchMetricFormula {
            CanonicalBatchMetricFormula(
                name: name,
                expression: spec.expression,
                output: spec.output,
                aggregation: spec.aggregation,
                aggregationOrder: spec.aggregationOrder,
                top: spec.top,
                compare: spec.compare
            )
        }
    }

    private struct FormulaBucket {
        let window: DashboardAbsoluteWindow
        let step: TimeInterval
        var queriesByName: [String: CanonicalBatchMetricQuery] = [:]
        var helpersByName: [String: String] = [:]
        var orderedHelperNames: [String] = []
        var entries: [FormulaWidgetEntry] = []

        func canAccept(_ entry: FormulaWidgetEntry) -> Bool {
            guard window == entry.batchRequest.window, step == entry.batchRequest.step else {
                return false
            }
            for query in entry.identity.leafQueries {
                if let existing = queriesByName[query.name], existing != query {
                    return false
                }
            }
            for helper in entry.identity.helperFormulas {
                if let existing = helpersByName[helper.name], existing != helper.expression {
                    return false
                }
            }
            var simulated = self
            simulated.append(entry)
            let finalized = simulated.buildFinalizedRequest()
            return finalized.request.queries.count <= BatchMetricsRequest.maxQueries
                && finalized.request.formulas.count <= BatchMetricsRequest.maxFormulas
        }

        mutating func append(_ entry: FormulaWidgetEntry) {
            for query in entry.identity.leafQueries {
                queriesByName[query.name] = query
            }
            for helper in entry.identity.helperFormulas where helpersByName[helper.name] == nil {
                helpersByName[helper.name] = helper.expression
                orderedHelperNames.append(helper.name)
            }
            entries.append(entry)
        }

        func buildFinalizedRequest() -> (
            request: CanonicalMetricBatchRequest,
            remappedTargets: [FormulaEntryOwner: DashboardFormulaTarget]
        ) {
            var slots = FormulaSlotAccumulator(usedNames: Set(queriesByName.keys))
            slots.seedHelpers(orderedNames: orderedHelperNames, helpersByName: helpersByName)

            var remappedTargets: [FormulaEntryOwner: DashboardFormulaTarget] = [:]
            for entry in entries {
                let primaryName = slots.assign(
                    preferred: entry.preferredPrimaryName,
                    spec: entry.identity.primarySpec,
                    helpersByName: helpersByName
                )
                let sparklineName = entry.identity.sparklineSpec.map { sparklineSpec in
                    slots.assign(
                        preferred: "\(primaryName)_sparkline",
                        spec: sparklineSpec,
                        helpersByName: helpersByName
                    )
                }
                remappedTargets[entry.owner] = entry.target.remapping(
                    primaryFormulaName: primaryName,
                    sparklineFormulaName: sparklineName
                )
            }

            let sortedQueries = queriesByName.values.sorted { $0.name < $1.name }
            let request = CanonicalMetricBatchRequest(
                window: window,
                step: step,
                queries: sortedQueries,
                formulas: slots.formulas
            )
            return (request: request, remappedTargets: remappedTargets)
        }
    }

    /// Coalesces compatible healthy formula-backed widgets and diagram bindings across expanded
    /// sections into shared ``CanonicalMetricBatchRequest`` batches while respecting query/formula
    /// limits and isolating leaf-query overrides cleanly.
    internal static func coalesceFormulaBatches(in accumulator: inout PlanAccumulator) {
        coalescePrimaryFormulaBatches(in: &accumulator)
        coalesceBaselineFormulaBatches(in: &accumulator)
    }

    private static func coalescePrimaryFormulaBatches(in accumulator: inout PlanAccumulator) {
        let entries = collectFormulaWidgetEntries(in: accumulator.sectionPlans)
        guard entries.count >= 2 else {
            return
        }

        let buckets = partitionIntoFormulaBuckets(entries)
        let updatedPlansByPosition = buildCoalescedWidgetPlans(from: buckets)
        rebuildAccumulator(in: &accumulator, replacing: updatedPlansByPosition)
    }

    private static func partitionIntoFormulaBuckets(_ entries: [FormulaWidgetEntry]) -> [FormulaBucket] {
        var buckets: [FormulaBucket] = []
        for entry in entries {
            if let bucketIndex = buckets.firstIndex(where: { $0.canAccept(entry) }) {
                buckets[bucketIndex].append(entry)
            } else {
                var newBucket = FormulaBucket(window: entry.batchRequest.window, step: entry.batchRequest.step)
                newBucket.append(entry)
                buckets.append(newBucket)
            }
        }
        return buckets
    }

    private static func buildCoalescedWidgetPlans(
        from buckets: [FormulaBucket]
    ) -> [DashboardWidgetPosition: DashboardWidgetPlan] {
        var updatedPlansByPosition: [DashboardWidgetPosition: DashboardWidgetPlan] = [:]
        var diagramBindingUpdates: [DashboardWidgetPosition: [Int: (DashboardRequestKey, DashboardFormulaTarget)]] = [:]
        var diagramPlansByPosition: [DashboardWidgetPosition: (DashboardWidgetPlan, DashboardWidgetExecution)] = [:]

        for bucket in buckets {
            let finalized = bucket.buildFinalizedRequest()
            let requestKey = DashboardRequestKey.metricBatch(finalized.request)
            for entry in bucket.entries {
                guard let target = finalized.remappedTargets[entry.owner] else { continue }
                switch entry.owner {
                case .widget(let position):
                    updatedPlansByPosition[position] = makeRemappedWidgetPlan(
                        entry: entry,
                        requestKey: requestKey,
                        target: target
                    )
                case .diagramBinding(let position, let bindingIndex):
                    diagramPlansByPosition[position] = (entry.widgetPlan, entry.execution)
                    diagramBindingUpdates[position, default: [:]][bindingIndex] = (requestKey, target)
                }
            }
        }

        mergeDiagramBindingUpdates(
            diagramBindingUpdates,
            plansByPosition: diagramPlansByPosition,
            into: &updatedPlansByPosition
        )
        return updatedPlansByPosition
    }

    private static func makeRemappedWidgetPlan(
        entry: FormulaWidgetEntry,
        requestKey: DashboardRequestKey,
        target: DashboardFormulaTarget
    ) -> DashboardWidgetPlan {
        let updatedExecution = DashboardWidgetExecution(
            primaryRequest: requestKey,
            previousWindowRequest: entry.execution.previousWindowRequest,
            comparisonOffset: entry.execution.comparisonOffset,
            allowsBaselineDegradation: entry.execution.allowsBaselineDegradation,
            alertFilter: entry.execution.alertFilter,
            issueProjection: entry.execution.issueProjection,
            logBucketStep: entry.execution.logBucketStep,
            formulaTarget: target
        )
        return DashboardWidgetPlan(
            position: entry.widgetPlan.position,
            kind: entry.widgetPlan.kind,
            state: .executable(updatedExecution)
        )
    }

    private static func mergeDiagramBindingUpdates(
        _ updates: [DashboardWidgetPosition: [Int: (DashboardRequestKey, DashboardFormulaTarget)]],
        plansByPosition: [DashboardWidgetPosition: (DashboardWidgetPlan, DashboardWidgetExecution)],
        into result: inout [DashboardWidgetPosition: DashboardWidgetPlan]
    ) {
        for (position, updatesByBindingIndex) in updates {
            guard let (widgetPlan, execution) = plansByPosition[position] else { continue }
            let updatedBindings = execution.diagramBindings.map { binding -> DashboardDiagramBindingExecution in
                guard let (newKey, newTarget) = updatesByBindingIndex[binding.bindingIndex] else {
                    return binding
                }
                return binding.remapping(primaryRequest: newKey, formulaTarget: newTarget)
            }
            let updatedExecution = DashboardWidgetExecution(
                primaryRequest: updatedBindings.first?.primaryRequest ?? execution.primaryRequest,
                previousWindowRequest: execution.previousWindowRequest,
                alertFilter: execution.alertFilter,
                issueProjection: execution.issueProjection,
                logBucketStep: execution.logBucketStep,
                formulaTarget: execution.formulaTarget,
                diagramBindings: updatedBindings
            )
            result[position] = DashboardWidgetPlan(
                position: position,
                kind: widgetPlan.kind,
                state: .executable(updatedExecution)
            )
        }
    }

    private static func coalesceBaselineFormulaBatches(in accumulator: inout PlanAccumulator) {
        let entries = collectBaselineFormulaWidgetEntries(in: accumulator.sectionPlans)
        guard entries.count >= 2 else {
            return
        }

        var buckets: [FormulaBucket] = []
        for entry in entries {
            if let bucketIndex = buckets.firstIndex(where: { $0.canAccept(entry) }) {
                buckets[bucketIndex].append(entry)
            } else {
                var newBucket = FormulaBucket(window: entry.batchRequest.window, step: entry.batchRequest.step)
                newBucket.append(entry)
                buckets.append(newBucket)
            }
        }

        var updatedPlansByPosition: [DashboardWidgetPosition: DashboardWidgetPlan] = [:]
        for bucket in buckets {
            let finalized = bucket.buildFinalizedRequest()
            let baselineRequestKey = DashboardRequestKey.metricBatch(finalized.request)
            for entry in bucket.entries {
                guard let remapped = finalized.remappedTargets[.widget(entry.widgetPlan.position)] else {
                    continue
                }
                let updatedTarget = entry.target.remappingBaseline(
                    baselineFormulaName: remapped.primaryFormulaName
                )
                let updatedExecution = DashboardWidgetExecution(
                    primaryRequest: entry.execution.primaryRequest,
                    previousWindowRequest: baselineRequestKey,
                    comparisonOffset: entry.execution.comparisonOffset,
                    allowsBaselineDegradation: entry.execution.allowsBaselineDegradation,
                    alertFilter: entry.execution.alertFilter,
                    issueProjection: entry.execution.issueProjection,
                    logBucketStep: entry.execution.logBucketStep,
                    formulaTarget: updatedTarget
                )
                updatedPlansByPosition[entry.widgetPlan.position] = DashboardWidgetPlan(
                    position: entry.widgetPlan.position,
                    kind: entry.widgetPlan.kind,
                    state: .executable(updatedExecution)
                )
            }
        }

        rebuildAccumulator(in: &accumulator, replacing: updatedPlansByPosition)
    }

    private static func collectFormulaWidgetEntries(
        in sections: [DashboardSectionPlan]
    ) -> [FormulaWidgetEntry] {
        var entries: [FormulaWidgetEntry] = []
        for (sectionIndex, section) in sections.enumerated() {
            for (widgetIndex, widgetPlan) in section.widgets.enumerated() {
                guard case .executable(let execution) = widgetPlan.state else { continue }
                appendFormulaEntries(
                    for: widgetPlan,
                    execution: execution,
                    sectionIndex: sectionIndex,
                    widgetIndex: widgetIndex,
                    into: &entries
                )
            }
        }
        return entries
    }

    private static func appendFormulaEntries(
        for widgetPlan: DashboardWidgetPlan,
        execution: DashboardWidgetExecution,
        sectionIndex: Int,
        widgetIndex: Int,
        into entries: inout [FormulaWidgetEntry]
    ) {
        if !execution.diagramBindings.isEmpty {
            for binding in execution.diagramBindings {
                guard case .metricBatch(let batchRequest) = binding.primaryRequest,
                    let target = binding.formulaTarget,
                    let identity = target.semanticIdentity
                else { continue }
                entries.append(
                    FormulaWidgetEntry(
                        owner: .diagramBinding(widgetPlan.position, bindingIndex: binding.bindingIndex),
                        sectionIndex: sectionIndex,
                        widgetIndex: widgetIndex,
                        widgetPlan: widgetPlan,
                        execution: execution,
                        batchRequest: batchRequest,
                        target: target,
                        identity: identity,
                        preferredPrimaryName: target.primaryFormulaName
                    )
                )
            }
            return
        }
        guard case .metricBatch(let batchRequest) = execution.primaryRequest,
            let target = execution.formulaTarget,
            let identity = target.semanticIdentity
        else { return }
        entries.append(
            FormulaWidgetEntry(
                owner: .widget(widgetPlan.position),
                sectionIndex: sectionIndex,
                widgetIndex: widgetIndex,
                widgetPlan: widgetPlan,
                execution: execution,
                batchRequest: batchRequest,
                target: target,
                identity: identity,
                preferredPrimaryName: target.primaryFormulaName
            )
        )
    }

    private static func collectBaselineFormulaWidgetEntries(
        in sections: [DashboardSectionPlan]
    ) -> [FormulaWidgetEntry] {
        var entries: [FormulaWidgetEntry] = []
        for (sectionIndex, section) in sections.enumerated() {
            for (widgetIndex, widgetPlan) in section.widgets.enumerated() {
                guard case .executable(let execution) = widgetPlan.state,
                    case .metricBatch(let baselineBatch) = execution.previousWindowRequest,
                    let target = execution.formulaTarget,
                    let baselineFormulaName = target.baselineFormulaName,
                    let identity = target.semanticIdentity
                else {
                    continue
                }
                let baselineIdentity = FormulaWidgetSemanticIdentity(
                    leafQueries: identity.leafQueries,
                    helperFormulas: identity.helperFormulas,
                    primarySpec: identity.primarySpec,
                    sparklineSpec: nil,
                    step: identity.step
                )
                entries.append(
                    FormulaWidgetEntry(
                        owner: .widget(widgetPlan.position),
                        sectionIndex: sectionIndex,
                        widgetIndex: widgetIndex,
                        widgetPlan: widgetPlan,
                        execution: execution,
                        batchRequest: baselineBatch,
                        target: target,
                        identity: baselineIdentity,
                        preferredPrimaryName: baselineFormulaName
                    )
                )
            }
        }
        return entries
    }

    private static func rebuildAccumulator(
        in accumulator: inout PlanAccumulator,
        replacing updatedByPosition: [DashboardWidgetPosition: DashboardWidgetPlan]
    ) {
        var rebuiltSections: [DashboardSectionPlan] = []
        rebuiltSections.reserveCapacity(accumulator.sectionPlans.count)
        accumulator.orderedRequests.removeAll(keepingCapacity: true)
        accumulator.seenRequests.removeAll(keepingCapacity: true)
        accumulator.dependentsByRequest.removeAll(keepingCapacity: true)

        for section in accumulator.sectionPlans {
            var rebuiltWidgets: [DashboardWidgetPlan] = []
            rebuiltWidgets.reserveCapacity(section.widgets.count)
            for widgetPlan in section.widgets {
                let effective = updatedByPosition[widgetPlan.position] ?? widgetPlan
                rebuiltWidgets.append(effective)
                accumulator.recordDependencies(for: effective)
            }
            rebuiltSections.append(
                DashboardSectionPlan(
                    sectionID: section.sectionID,
                    isExpanded: section.isExpanded,
                    widgets: rebuiltWidgets
                )
            )
        }
        accumulator.sectionPlans = rebuiltSections
    }
}
