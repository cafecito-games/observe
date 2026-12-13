// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static let funnelAdditiveAggs = Set(DashboardInspectorValidation.additiveAggregations)

    internal struct FunnelValidationContext {
        let widget: DashboardWidgetDraft
        let queriesByName: [String: DashboardNamedQueryDraft]
        let declaredFormulaNames: Set<String>
        let referenceIndex: DashboardInspectorReferenceIndex
    }

    internal static func makeFunnelDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .funnel,
            displayName: "Conversion Funnel",
            systemImage: "line.3.horizontal.decrease.circle",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .additiveOnly,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project, .range],
            staticAndOperationalFields: [.whereFilters, .aggregation, .step],
            visualizationFields: [.unit, .steps, .funnelLayout],
            requiredFields: [.steps],
            supportsLogBucketStep: false
        )
    }

    internal static func validateFunnelOptionConstraints(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if !widget.steps.isEmpty && descriptor.widgetType != .funnel {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "steps",
                    message: "steps is only supported on funnel widgets."
                )
            )
        }
        if widget.funnelLayout != nil && descriptor.widgetType != .funnel {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "funnel_layout",
                    message: "funnel_layout is only supported on funnel widgets."
                )
            )
        }
    }

    internal static func validateFunnelWidget(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        validateFunnelDisallowedOptions(widget, into: &diagnostics)

        if let widgetAgg = widget.aggregation, !Self.funnelAdditiveAggs.contains(widgetAgg) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg",
                    message: "Funnel does not allow non-additive aggregation '\(widgetAgg.rawValue)'; "
                        + "only sum, count, and rate are additive."
                )
            )
        }

        if widget.steps.count < 2 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "steps", message: "Funnel widget requires at least 2 steps (got \(widget.steps.count))."
                )
            )
        } else if widget.steps.count > DashboardFunnelStep.maxStepsPerWidget {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "steps",
                    message: "Funnel widget exceeds maximum of \(DashboardFunnelStep.maxStepsPerWidget) steps."
                )
            )
        }

        let queriesByName = Dictionary(uniqueKeysWithValues: draft.queries.map { ($0.name, $0) })
        let context = FunnelValidationContext(
            widget: widget,
            queriesByName: queriesByName,
            declaredFormulaNames: Set(draft.formulas.map(\.name)),
            referenceIndex: referenceIndex
        )
        var seenStepIDs: Set<String> = []
        var allLeafNames: [String] = []

        for (index, step) in widget.steps.enumerated() {
            let stepLeaves = validateSingleFunnelStep(
                step,
                index: index,
                context: context,
                seenStepIDs: &seenStepIDs,
                into: &diagnostics
            )
            allLeafNames.append(contentsOf: stepLeaves)
        }

        validateFunnelCrossStageAgreement(
            leafNames: allLeafNames,
            widget: widget,
            draft: draft,
            queriesByName: queriesByName,
            into: &diagnostics
        )
    }

    private static func validateFunnelDisallowedOptions(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let disallowed: [(String, Bool)] = [
            ("query", !(widget.query?.isEmpty ?? true)),
            ("formula", !(widget.formula?.isEmpty ?? true)),
            ("metric", !(widget.metric?.isEmpty ?? true)),
            ("source", widget.source != nil),
            ("group_by", !widget.groupBy.isEmpty),
            ("top", (widget.top ?? 0) != 0),
            ("compare", widget.compare != nil),
            ("sparkline", widget.sparkline),
            ("colour_by", widget.colourBy != nil),
            ("threshold", widget.threshold != nil),
            ("of", widget.of != nil),
            ("q", !(widget.search?.isEmpty ?? true)),
            ("levels", !widget.levels.isEmpty),
            ("ruleset", !(widget.ruleset?.isEmpty ?? true)),
            ("states", !widget.states.isEmpty),
            ("status", widget.status != nil),
            ("level", widget.level != nil),
            ("order_by", widget.orderBy != nil),
            ("service", !(widget.service?.isEmpty ?? true)),
            ("op", !(widget.operation?.isEmpty ?? true)),
            ("name", !(widget.name?.isEmpty ?? true)),
            ("min_ms", widget.minimumDurationMilliseconds != nil),
            ("release", !(widget.release?.isEmpty ?? true)),
            ("env", !(widget.environment?.isEmpty ?? true)),
            ("limit", (widget.limit ?? 0) != 0),
            ("markdown", !(widget.markdown?.isEmpty ?? true)),
        ]
        for (field, isSet) in disallowed where isSet {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: field, message: "Funnel widget does not accept \(field).")
            )
        }
    }

    private static func validateFunnelCrossStageAgreement(
        leafNames: [String],
        widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        queriesByName: [String: DashboardNamedQueryDraft],
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        var seen: Set<String> = []
        let uniqueLeaves = leafNames.filter { seen.insert($0).inserted }
        if uniqueLeaves.count > BatchMetricsRequest.maxQueries {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "steps",
                    message: "Funnel widget references \(uniqueLeaves.count) unique queries, "
                        + "exceeding maximum of \(BatchMetricsRequest.maxQueries)."
                )
            )
        }
        guard uniqueLeaves.count >= 2 else { return }

        let fallbackRange = DashboardDurationParser.parsePositiveDuration(widget.range ?? draft.effectiveRange)
        let widgetStep = widget.step.flatMap(DashboardDurationParser.parsePositiveDuration)
        var resolvedWindows: Set<TimeInterval> = []
        var resolvedSteps: Set<TimeInterval?> = []

        for name in uniqueLeaves {
            guard let query = queriesByName[name] else { continue }
            if let window = query.range.flatMap(DashboardDurationParser.parsePositiveDuration) ?? fallbackRange {
                resolvedWindows.insert(window)
            }
            if let queryStep = query.step {
                if let parsed = DashboardDurationParser.parsePositiveDuration(queryStep) {
                    resolvedSteps.insert(parsed)
                }
            } else {
                resolvedSteps.insert(widgetStep)
            }
        }
        if resolvedWindows.count > 1 {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "steps", message: "Funnel steps resolve to different time windows.")
            )
        }
        if resolvedSteps.count > 1 {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "steps", message: "Funnel steps resolve to different bucket steps.")
            )
        }
    }
}
