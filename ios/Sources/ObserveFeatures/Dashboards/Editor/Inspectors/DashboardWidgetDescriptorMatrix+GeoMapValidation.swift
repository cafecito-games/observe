// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func makeGeoMapDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .geoMap,
            displayName: "Geographic Map",
            systemImage: "globe.americas",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .formula, .inlineMetrics],
            namedQueryFilter: .metricsOnly,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project, .range],
            staticAndOperationalFields: [],
            visualizationFields: [.mapScope, .regionDimension, .unit, .colourBy],
            requiredFields: [.groupBy],
            supportsLogBucketStep: false
        )
    }

    internal static func validateGeoMapWidgetRules(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let referencedQuery = widget.query.flatMap { name in draft.queries.first { $0.name == name } }
        let hasFormula = !(widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)

        if let queryName = widget.query, !queryName.isEmpty, let queryTop = referencedQuery?.top, queryTop > 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message:
                        "geo_map query '\(queryName)' sets top, which truncates regions before mapping; "
                        + "remove top from the query and set top on the widget instead."
                )
            )
        }

        if hasFormula, let formulaText = widget.formula {
            validateGeoMapFormulaRules(
                widget: widget,
                formulaText: formulaText,
                draft: draft,
                referenceIndex: referenceIndex,
                into: &diagnostics
            )
            return
        }

        let effectiveGroupBy = widget.groupBy.isEmpty ? (referencedQuery?.groupBy ?? []) : widget.groupBy
        if effectiveGroupBy.count != 1 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "group_by",
                    message: "Geographic map requires exactly one group_by dimension; got \(effectiveGroupBy.count)."
                )
            )
        } else {
            validateGeoMapRegionDimensionMatch(widget, expectedDimension: effectiveGroupBy[0], into: &diagnostics)
        }
    }

    internal static func validateGeoMapOptionConstraints(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.mapScope != nil && descriptor.widgetType != .geoMap {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "map_scope", message: "map_scope is only supported on geo_map widgets.")
            )
        }
        if let regionDim = widget.regionDimension {
            if descriptor.widgetType != .geoMap {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "region_dimension",
                        message: "region_dimension is only supported on geo_map widgets."
                    )
                )
            } else if regionDim.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "region_dimension", message: "region_dimension must not be blank.")
                )
            }
        }
    }

    private static func validateGeoMapFormulaRules(
        widget: DashboardWidgetDraft,
        formulaText: String,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let analysis = DashboardFormulaLinter.analyze(formulaText, symbols: referenceIndex.formulaSymbols)
        guard !analysis.resolvedLeafQueries.isEmpty else { return }

        guard
            let groupedDimensions = resolveFormulaLeafGroupBy(
                leafNames: analysis.resolvedLeafQueries,
                draft: draft,
                into: &diagnostics
            )
        else { return }

        if groupedDimensions.count != 1 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "formula",
                    message:
                        "geo_map requires exactly one group_by dimension on referenced queries; "
                        + "got \(groupedDimensions.count)."
                )
            )
        } else {
            validateGeoMapRegionDimensionMatch(widget, expectedDimension: groupedDimensions[0], into: &diagnostics)
        }
    }

    private static func resolveFormulaLeafGroupBy(
        leafNames: [String],
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> [String]? {
        var groupedDimensions: [String] = []
        var firstKey: String?
        for leafName in leafNames {
            guard let leaf = draft.queries.first(where: { $0.name == leafName }) else { continue }
            if leaf.source == .logs {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "formula",
                        message: "geo_map formula references log query '\(leafName)'; geo_map requires metric queries."
                    )
                )
            }
            if leaf.groupBy.isEmpty { continue }
            let key = Array(Set(leaf.groupBy)).sorted().joined(separator: "\u{0}")
            if firstKey == nil {
                firstKey = key
                groupedDimensions = leaf.groupBy
            } else if firstKey != key {
                return nil
            }
        }
        return groupedDimensions
    }

    private static func validateGeoMapRegionDimensionMatch(
        _ widget: DashboardWidgetDraft,
        expectedDimension: String,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let regionDim = widget.regionDimension else { return }
        let trimmed = regionDim.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty && regionDim != expectedDimension {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "region_dimension",
                    message: "region_dimension '\(regionDim)' does not match group_by dimension '\(expectedDimension)'."
                )
            )
        }
    }
}
