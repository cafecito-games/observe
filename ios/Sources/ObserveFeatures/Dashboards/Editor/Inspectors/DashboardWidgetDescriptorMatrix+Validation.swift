// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    /// Evaluates local validation diagnostics for `widget` against its descriptor and `draft`.
    static func validateWidget(
        _ widget: DashboardWidgetDraft,
        in draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex
    ) -> [DashboardInspectorDiagnostic] {
        guard let widgetType = widget.kind.knownType else {
            return []
        }
        let descriptor = self.descriptor(for: widgetType)
        var diagnostics: [DashboardInspectorDiagnostic] = []

        validateWidgetDataSource(
            widget,
            descriptor: descriptor,
            draft: draft,
            referenceIndex: referenceIndex,
            into: &diagnostics
        )
        validateWidgetTypeRules(
            widget,
            descriptor: descriptor,
            draft: draft,
            referenceIndex: referenceIndex,
            into: &diagnostics
        )
        validateWidgetNumericAndDurationFields(widget, into: &diagnostics)
        validateWidgetVariableRefs(widget, draft: draft, into: &diagnostics)
        return diagnostics
    }

    // MARK: - Data Source Validation

    private static func validateWidgetDataSource(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if needsDataSource(widget) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "Needs data source: choose a named query, formula, or inline source."
                )
            )
            return
        }

        validateSourceExclusivity(widget, into: &diagnostics)
        validateNamedQueryReference(widget, descriptor: descriptor, draft: draft, into: &diagnostics)
        validateFormulaField(
            widget,
            descriptor: descriptor,
            referenceIndex: referenceIndex,
            into: &diagnostics
        )
        validateInlineSourceConsistency(widget, into: &diagnostics)
    }

    private static func validateSourceExclusivity(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasQuery = !(widget.query?.isEmpty ?? true)
        let hasFormula = !(widget.formula?.isEmpty ?? true)
        let hasInlineMetric = !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasInline = hasInlineMetric || widget.source != nil
        let choices = (hasQuery ? 1 : 0) + (hasFormula ? 1 : 0) + (hasInline ? 1 : 0)
        if choices > 1 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "Widget cannot combine query, formula, and inline metric/source."
                )
            )
        }
    }

    private static func validateNamedQueryReference(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let queryName = widget.query, !queryName.isEmpty else { return }
        if let namedQuery = draft.queries.first(where: { $0.name == queryName }) {
            if !descriptor.namedQueryFilter.accepts(namedQuery) {
                let expected = descriptor.namedQueryFilter == .metricsOnly ? "metric" : "log"
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "query",
                        message: "\(descriptor.displayName) requires a \(expected) query."
                    )
                )
            }
        } else if draft.formulas.contains(where: { $0.name == queryName }) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "'\(queryName)' is a formula, not a query; select Formula mode instead."
                )
            )
        } else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "References undeclared query '\(queryName)'."
                )
            )
        }
    }

    private static func validateFormulaField(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let formulaText = widget.formula, !formulaText.isEmpty else { return }
        if !descriptor.supportedInputModes.contains(.formula) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "formula",
                    message: "\(descriptor.displayName) does not support formulas."
                )
            )
        } else {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: referenceIndex.formulaSymbols
            )
            for formulaDiag in analysis.diagnostics {
                diagnostics.append(
                    DashboardInspectorDiagnostic(field: "formula", message: formulaDiag.message)
                )
            }
        }
        if !widget.groupBy.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "group_by",
                    message: "Group by is not valid on a formula widget; group the referenced queries instead."
                )
            )
        }
    }

    private static func validateInlineSourceConsistency(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasInlineMetric = !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        if widget.source == .metrics, !hasInlineMetric {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "metric",
                    message: "Metric name is required when source is metrics."
                )
            )
        }
        if widget.source == .logs, hasInlineMetric {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "metric",
                    message: "Metric cannot be set when source is logs."
                )
            )
        }
    }

    // MARK: - Type-Specific Rules

    private static func validateWidgetTypeRules(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        switch descriptor.widgetType {
        case .meter:
            validateMeterDenominator(widget, into: &diagnostics)
        case .quantileBand:
            validateQuantileBandAggs(widget, into: &diagnostics)
        case .stackedArea:
            validateStackedAreaAggregations(
                widget,
                draft: draft,
                referenceIndex: referenceIndex,
                into: &diagnostics
            )
        case .note:
            if widget.markdown?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "markdown",
                        message: "Note widget requires non-empty Markdown."
                    )
                )
            }
        default:
            break
        }

        if widget.style != nil && descriptor.widgetType != .meter {
            let diagnostic = DashboardInspectorDiagnostic(
                field: "style", message: "Style is only supported on meter widgets.")
            diagnostics.append(diagnostic)
        }

        if widget.aggregationOrder != nil {
            validateAggregationOrder(widget, descriptor: descriptor, into: &diagnostics)
        }
    }

    private static func validateMeterDenominator(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let denominator = widget.of {
            if !denominator.isFinite || denominator <= 0 {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "of",
                        message: "Budget / target (of) must be a finite positive number."
                    )
                )
            }
        } else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "of",
                    message: "Meter widget requires a positive denominator in of."
                )
            )
        }
    }

    private static func validateQuantileBandAggs(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.aggregation != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg",
                    message: "Quantile band uses aggs (multiple percentiles) rather than a single agg."
                )
            )
        }
        guard !widget.aggregations.isEmpty else { return }
        let percentiles = Set(DashboardInspectorValidation.percentileAggregations)
        var seen: Set<MetricAggregation> = []
        for agg in widget.aggregations {
            if !percentiles.contains(agg) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "aggs",
                        message: "Quantile band aggregation '\(agg.rawValue)' must be p50, p90, p95, or p99."
                    )
                )
            } else if !seen.insert(agg).inserted {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "aggs",
                        message: "Duplicate quantile aggregation '\(agg.rawValue)'."
                    )
                )
            }
        }
        if seen.count < 2 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "aggs",
                    message: "Select at least two distinct percentiles."
                )
            )
        }
    }

    private static func validateAggregationOrder(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if !descriptor.supportsAggregationOrder {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg_order",
                    message: "Aggregation order only applies to stat and meter widgets."
                )
            )
        } else if widget.formula?.isEmpty ?? true {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg_order",
                    message: "Aggregation order only applies when a formula is set."
                )
            )
        }
    }

    private static func validateStackedAreaAggregations(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let additive = Set(DashboardInspectorValidation.additiveAggregations)
        let referencedQuery = widget.query.flatMap { name in draft.queries.first { $0.name == name } }
        let effectiveAgg = widget.aggregation ?? referencedQuery?.aggregation
        let hasFormula = !(widget.formula?.isEmpty ?? true)

        if let effectiveAgg {
            if !additive.contains(effectiveAgg) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "agg",
                        message: "Stacked area only allows additive aggregations (sum, count, or rate)."
                    )
                )
            }
        } else {
            let isMetricBacked =
                !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
                || (referencedQuery != nil && (referencedQuery?.source ?? .metrics) == .metrics)
            if isMetricBacked && !hasFormula {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "agg",
                        message: "Stacked area requires an additive aggregation (sum, count, or rate)."
                    )
                )
            }
        }

        if hasFormula, let formulaText = widget.formula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: referenceIndex.formulaSymbols
            )
            for leafName in analysis.resolvedLeafQueries {
                let leafQuery = draft.queries.first { $0.name == leafName }
                if let leafAgg = leafQuery?.aggregation, !additive.contains(leafAgg) {
                    let message =
                        "Formula references query '\(leafName)' with non-additive aggregation "
                        + "'\(leafAgg.rawValue)'."
                    diagnostics.append(DashboardInspectorDiagnostic(field: "formula", message: message))
                }
            }
        }
    }

    // MARK: - Numeric, Duration & Variable Ref Validation

    private static func validateWidgetNumericAndDurationFields(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let range = widget.range, !DashboardInspectorValidation.isValidPositiveDuration(range) {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "range", message: "Range '\(range)' must be a positive duration.")
            )
        }
        if let step = widget.step, !DashboardInspectorValidation.isValidPositiveDuration(step) {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "step", message: "Step '\(step)' must be a positive duration.")
            )
        }
        if let top = widget.top, top < 0 {
            diagnostics.append(DashboardInspectorDiagnostic(field: "top", message: "Top must be non-negative."))
        }
        if let limit = widget.limit, limit < 0 {
            diagnostics.append(DashboardInspectorDiagnostic(field: "limit", message: "Limit must be non-negative."))
        }
        if let minMs = widget.minimumDurationMilliseconds, !minMs.isFinite || minMs < 0 {
            let message = "Minimum duration must be a finite non-negative number."
            diagnostics.append(DashboardInspectorDiagnostic(field: "min_ms", message: message))
        }
        if let colourBy = widget.colourBy {
            diagnostics.append(contentsOf: DashboardInspectorValidation.validateColourThresholds(colourBy))
        }
        if let threshold = widget.threshold, !threshold.value.isFinite {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "threshold.value", message: "Threshold value must be finite."))
        }
    }
}
