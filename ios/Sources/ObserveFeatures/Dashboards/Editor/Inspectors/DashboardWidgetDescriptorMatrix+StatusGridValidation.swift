// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    private struct StatusGridValidationContext {
        let widget: DashboardWidgetDraft
        let hasFormula: Bool
        let referencedQuery: DashboardNamedQueryDraft?
        let draft: DashboardDocumentDraft
        let referenceIndex: DashboardInspectorReferenceIndex
    }

    internal static func makeStatusGridDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .statusGrid,
            displayName: "Status Grid",
            systemImage: "square.grid.2x2.fill",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .formula, .inlineMetrics],
            namedQueryFilter: .metricsOnly,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project, .range],
            staticAndOperationalFields: [],
            visualizationFields: [.freshness, .statusSort, .tileValues, .unit, .colourBy],
            requiredFields: [.groupBy, .colourBy],
            supportsLogBucketStep: false
        )
    }

    internal static func validateStatusGridWidgetRules(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let referencedQuery = widget.query.flatMap { name in draft.queries.first { $0.name == name } }
        let hasFormula = !(widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let context = StatusGridValidationContext(
            widget: widget,
            hasFormula: hasFormula,
            referencedQuery: referencedQuery,
            draft: draft,
            referenceIndex: referenceIndex
        )

        if let queryName = widget.query, !queryName.isEmpty, let queryTop = referencedQuery?.top, queryTop > 0 {
            let message =
                "Status grid references query '\(queryName)' which sets top; "
                + "omit top on the query and set top on the status_grid widget instead."
            diagnostics.append(DashboardInspectorDiagnostic(field: "query", message: message))
        }

        validateStatusGridGrouping(context, into: &diagnostics)

        if widget.colourBy == nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "colour_by",
                    message: "Status grid requires colour_by thresholds to classify tile health."
                )
            )
        }

        validateStatusGridFreshness(context, into: &diagnostics)
    }

    internal static func validateStatusGridOptionConstraints(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let freshness = widget.freshness, !freshness.isEmpty, descriptor.widgetType != .statusGrid {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "freshness",
                    message: "Freshness window is only supported on status_grid widgets."
                )
            )
        }
        if widget.statusSort != nil && descriptor.widgetType != .statusGrid {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "status_sort",
                    message: "Tile sort order is only supported on status_grid widgets."
                )
            )
        }
        if widget.tileValues && descriptor.widgetType != .statusGrid {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "tile_values",
                    message: "Show tile values is only supported on status_grid widgets."
                )
            )
        }
    }

    private static func validateStatusGridGrouping(
        _ context: StatusGridValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if context.hasFormula, let formulaText = context.widget.formula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: context.referenceIndex.formulaSymbols
            )
            if !analysis.resolvedLeafQueries.isEmpty {
                let hasGroupedLeaf = analysis.resolvedLeafQueries.contains { leafName in
                    guard let leaf = context.draft.queries.first(where: { $0.name == leafName }) else {
                        return false
                    }
                    return !leaf.groupBy.isEmpty
                }
                if !hasGroupedLeaf {
                    diagnostics.append(
                        DashboardInspectorDiagnostic(
                            field: "formula",
                            message: "Status grid formula must reference at least one grouped query."
                        )
                    )
                }
            }
            return
        }

        let effectiveGroupBy =
            context.widget.groupBy.isEmpty ? (context.referencedQuery?.groupBy ?? []) : context.widget.groupBy
        if effectiveGroupBy.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "group_by",
                    message: "Status grid requires at least one group_by dimension."
                )
            )
        }
    }

    private static func validateStatusGridFreshness(
        _ context: StatusGridValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let rawFreshness = context.widget.freshness, !rawFreshness.isEmpty else {
            return
        }
        let trimmed = rawFreshness.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed == rawFreshness,
            let parsed = DashboardDurationParser.parsePositiveDuration(rawFreshness),
            parsed.isFinite
        else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "freshness",
                    message: "Freshness '\(rawFreshness)' must be a positive duration (e.g. 5m)."
                )
            )
            return
        }
        if parsed < TimeRange.minimumStep {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "freshness",
                    message: "Freshness '\(rawFreshness)' must be at least 10s."
                )
            )
        }
        if let effectiveRange = resolveStatusGridEffectiveRange(context), parsed > effectiveRange {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "freshness",
                    message: "Freshness '\(rawFreshness)' must not exceed effective range."
                )
            )
        }
        if let explicitStep = resolveStatusGridExplicitStep(context), parsed < explicitStep {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "freshness",
                    message: "Freshness '\(rawFreshness)' must be greater than or equal to effective step."
                )
            )
        }
    }

    private static func resolveStatusGridEffectiveRange(_ context: StatusGridValidationContext) -> TimeInterval? {
        if context.hasFormula, let formulaText = context.widget.formula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: context.referenceIndex.formulaSymbols
            )
            for leafName in analysis.resolvedLeafQueries {
                let leafRange = context.draft.queries.first { $0.name == leafName }?.range
                if let leafRange, !leafRange.isEmpty {
                    return DashboardDurationParser.parsePositiveDuration(leafRange)
                }
            }
        }
        if let widgetRange = context.widget.range, !widgetRange.isEmpty {
            return DashboardDurationParser.parsePositiveDuration(widgetRange)
        }
        if let queryRange = context.referencedQuery?.range, !queryRange.isEmpty {
            return DashboardDurationParser.parsePositiveDuration(queryRange)
        }
        let boardRange = context.draft.range ?? DashboardDocument.defaultRange
        return DashboardDurationParser.parsePositiveDuration(boardRange)
    }

    private static func resolveStatusGridExplicitStep(_ context: StatusGridValidationContext) -> TimeInterval? {
        if context.hasFormula, let formulaText = context.widget.formula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: context.referenceIndex.formulaSymbols
            )
            for leafName in analysis.resolvedLeafQueries {
                let leafStep = context.draft.queries.first { $0.name == leafName }?.step
                if let leafStep, !leafStep.isEmpty {
                    return DashboardDurationParser.parsePositiveDuration(leafStep)
                }
            }
        }
        if let widgetStep = context.widget.step, !widgetStep.isEmpty {
            return DashboardDurationParser.parsePositiveDuration(widgetStep)
        }
        if let queryStep = context.referencedQuery?.step, !queryStep.isEmpty {
            return DashboardDurationParser.parsePositiveDuration(queryStep)
        }
        return nil
    }
}
