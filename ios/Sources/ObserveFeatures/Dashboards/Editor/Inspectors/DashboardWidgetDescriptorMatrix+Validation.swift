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
            widget, descriptor: descriptor, draft: draft, referenceIndex: referenceIndex, into: &diagnostics
        )
        validateWidgetTypeRules(
            widget, descriptor: descriptor, draft: draft, referenceIndex: referenceIndex, into: &diagnostics
        )
        validateWidgetNumericAndDurationFields(widget, into: &diagnostics)
        validateWidgetAnnotations(widget, in: draft, into: &diagnostics)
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
        if descriptor.widgetType == .scatter {
            return
        }
        if needsDataSource(widget) {
            if descriptor.widgetType == .table {
                return
            }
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
        validateFormulaField(widget, descriptor: descriptor, referenceIndex: referenceIndex, into: &diagnostics)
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
                let effectiveSource = namedQuery.source ?? .metrics
                let message: String
                switch descriptor.namedQueryFilter {
                case .metricsWithoutAggOrStep:
                    if effectiveSource != .metrics {
                        message = "\(descriptor.displayName) requires a metric query."
                    } else {
                        message = "Box plot requires a metric query without agg or step; check '\(queryName)'."
                    }
                case .metricsOnly:
                    message = "\(descriptor.displayName) requires a metric query."
                case .logsOnly:
                    message = "\(descriptor.displayName) requires a log query."
                case .any:
                    message = "\(descriptor.displayName) requires a compatible query."
                }
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "query",
                        message: message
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
        if !supportedInputModes(for: widget).contains(.formula) {
            let label = formulaUnsupportedLabel(for: widget, descriptor: descriptor)
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "formula", message: "\(label) does not support formulas.")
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
        validateMetricWidgetTypeRules(
            widget, descriptor: descriptor, draft: draft, referenceIndex: referenceIndex, into: &diagnostics
        )
        validateOperationalWidgetTypeRules(
            widget, descriptor: descriptor, draft: draft, referenceIndex: referenceIndex, into: &diagnostics
        )
        validateWidgetTypeOptionRules(widget, descriptor: descriptor, into: &diagnostics)
        validateHeatmapModeRules(widget, widgetType: descriptor.widgetType, draft: draft, into: &diagnostics)
    }

    private static func validateMetricWidgetTypeRules(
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
            validateAdditiveAggregations(
                widget, widgetLabel: "Stacked area", draft: draft, referenceIndex: referenceIndex, into: &diagnostics
            )
        case .pie:
            validateAdditiveAggregations(
                widget, widgetLabel: "Pie", draft: draft, referenceIndex: referenceIndex, into: &diagnostics
            )
            validatePieReferencedQueryTop(widget, draft: draft, into: &diagnostics)
        case .bar:
            validateBarWidgetRules(widget, draft: draft, referenceIndex: referenceIndex, into: &diagnostics)
        case .calendarHeatmap:
            validateCalendarHeatmapWidgetRules(widget, draft: draft, into: &diagnostics)
        case .statusGrid:
            validateStatusGridWidgetRules(widget, draft: draft, referenceIndex: referenceIndex, into: &diagnostics)
        case .boxPlot:
            validateBoxPlotRules(widget, into: &diagnostics)
        case .funnel:
            validateFunnelWidget(widget, draft: draft, referenceIndex: referenceIndex, into: &diagnostics)
        case .geoMap:
            validateGeoMapWidgetRules(widget, draft: draft, referenceIndex: referenceIndex, into: &diagnostics)
        case .stateTimeline:
            validateStateMapRules(widget, into: &diagnostics)
        case .scatter:
            validateScatterWidgetRules(widget, draft: draft, into: &diagnostics)
        case .table:
            validateTableRules(widget, draft: draft, referenceIndex: referenceIndex, into: &diagnostics)
        default:
            break
        }
    }

    private static func validateOperationalWidgetTypeRules(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        switch descriptor.widgetType {
        case .treemap:
            validateTreemapWidgetRules(widget, draft: draft, referenceIndex: referenceIndex, into: &diagnostics)
        case .serviceGraph:
            validateServiceGraphWidget(widget, descriptor: descriptor, draft: draft, into: &diagnostics)
        case .diagram:
            validateDiagramWidget(widget, draft: draft, referenceIndex: referenceIndex, into: &diagnostics)
        case .note:
            if widget.markdown?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true {
                let message = "Note widget requires non-empty Markdown."
                diagnostics.append(DashboardInspectorDiagnostic(field: "markdown", message: message))
            }
        default:
            break
        }
    }

    private static func validateWidgetTypeOptionRules(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        validateCrossTypeWidgetOptions(widget, descriptor: descriptor, into: &diagnostics)
        if descriptor.widgetType != .bar {
            validateBarFieldsDisallowed(widget, into: &diagnostics)
        }
        validateStatTargetAndComparisonRules(widget, descriptor: descriptor, into: &diagnostics)
        if !widget.columns.isEmpty && descriptor.widgetType != .table {
            diagnostics.append(.init(field: "columns", message: "Columns are only supported on table widgets."))
        }
        if widget.sort != nil && descriptor.widgetType != .table {
            diagnostics.append(.init(field: "sort", message: "Sort is only supported on table widgets."))
        }
        if widget.aggregationOrder != nil {
            validateAggregationOrder(widget, descriptor: descriptor, into: &diagnostics)
        }
        if widget.stackMode != nil { validateStackMode(widget, descriptor: descriptor, into: &diagnostics) }
        validatePieOptionConstraints(widget, descriptor: descriptor, into: &diagnostics)
        validateTreemapOptionConstraints(widget, descriptor: descriptor, into: &diagnostics)
        validateHistogramMode(widget, descriptor: descriptor, into: &diagnostics)
        if !widget.stateMap.isEmpty && descriptor.widgetType != .stateTimeline {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "state_map", message: "state_map is only supported on state_timeline widgets.")
            )
        }
        validateStatusGridOptionConstraints(widget, descriptor: descriptor, into: &diagnostics)
        validateScatterOptionConstraints(widget, descriptor: descriptor, into: &diagnostics)
        validateCalendarHeatmapOptionConstraints(widget, descriptor: descriptor, into: &diagnostics)
        validateFunnelOptionConstraints(widget, descriptor: descriptor, into: &diagnostics)
        validateGeoMapOptionConstraints(widget, descriptor: descriptor, into: &diagnostics)
        if widget.compare != nil {
            validateCompare(widget, descriptor: descriptor, into: &diagnostics)
        }
    }

    private static func validateHistogramMode(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.histogramMode != nil, descriptor.widgetType != .histogram {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "histogram_mode", message: "histogram_mode is only supported on histogram widgets.")
            )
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
                DashboardInspectorDiagnostic(field: "aggs", message: "Select at least two distinct percentiles.")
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
                    field: "agg_order", message: "Aggregation order only applies to stat and meter widgets."
                )
            )
        } else if widget.formula?.isEmpty ?? true {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg_order", message: "Aggregation order only applies when a formula is set."
                )
            )
        }
    }
}
