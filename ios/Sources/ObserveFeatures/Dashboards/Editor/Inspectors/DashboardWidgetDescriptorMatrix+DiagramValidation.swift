// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    private struct DiagramBindingDuplicateKey: Hashable {
        let target: String
        let query: String?
        let formula: String?
        let aggregation: MetricAggregation?
        let aggregationOrder: DashboardAggregationOrder?
    }

    private struct DiagramBindingValidationContext {
        let parsedDocument: DashboardMermaidDocument?
        let syntaxEnabled: Bool
        let draft: DashboardDocumentDraft
        let referenceIndex: DashboardInspectorReferenceIndex
    }

    internal static func validateCrossTypeWidgetOptions(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.style != nil && descriptor.widgetType != .meter {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "style", message: "Style is only supported on meter widgets.")
            )
        }
        if let mermaid = widget.mermaid, !mermaid.isEmpty, descriptor.widgetType != .diagram {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "mermaid",
                    message: "Mermaid source is only supported on diagram widgets."
                )
            )
        }
        if !widget.bindings.isEmpty, descriptor.widgetType != .diagram {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "bindings",
                    message: "Bindings are only supported on diagram widgets."
                )
            )
        }
    }

    internal static func validateDiagramWidget(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let (parsedDocument, syntaxEnabled) = parseDiagramSource(widget.mermaid, into: &diagnostics)
        guard !widget.bindings.isEmpty else { return }

        if widget.bindings.count > DashboardDiagramBinding.maxBindingsPerWidget {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "bindings",
                    message: "Diagram widget exceeds maximum of "
                        + "\(DashboardDiagramBinding.maxBindingsPerWidget) bindings."
                )
            )
        }

        let context = DiagramBindingValidationContext(
            parsedDocument: parsedDocument,
            syntaxEnabled: syntaxEnabled,
            draft: draft,
            referenceIndex: referenceIndex
        )
        var targetCounts: [String: Int] = [:]
        var seenBindings: Set<DiagramBindingDuplicateKey> = []

        for (index, binding) in widget.bindings.enumerated() {
            let prefix = "bindings[\(index)]"
            validateBindingTarget(
                binding,
                prefix: prefix,
                context: context,
                targetCounts: &targetCounts,
                into: &diagnostics
            )
            validateBindingDataSource(binding, prefix: prefix, context: context, into: &diagnostics)
            validateBindingDuplicate(binding, prefix: prefix, seenBindings: &seenBindings, into: &diagnostics)
            validateDiagramBindingThresholds(binding, prefix: prefix, into: &diagnostics)
        }
    }

    private static func parseDiagramSource(
        _ rawSource: String?,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> (DashboardMermaidDocument?, Bool) {
        let source = rawSource ?? ""
        guard !source.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "mermaid",
                    message: "Diagram widget requires non-empty Mermaid source."
                )
            )
            return (nil, false)
        }
        do {
            let doc = try DashboardMermaidParser.parse(source)
            guard DashboardDiagramSyntaxSupport.isEnabled(doc.syntax) else {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "mermaid",
                        message: "Mermaid syntax '\(doc.syntax.rawValue)' is not supported in diagram widgets yet."
                    )
                )
                return (nil, false)
            }
            return (doc, true)
        } catch {
            diagnostics.append(DashboardInspectorDiagnostic(field: "mermaid", message: error.localizedDescription))
            return (nil, false)
        }
    }

    private static func validateBindingTarget(
        _ binding: DashboardDiagramBindingDraft,
        prefix: String,
        context: DiagramBindingValidationContext,
        targetCounts: inout [String: Int],
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let trimmedTarget = binding.target.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedTarget.isEmpty else {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "\(prefix).target", message: "Binding target is required.")
            )
            return
        }
        if let doc = context.parsedDocument, context.syntaxEnabled {
            if let message = parsedDiagramTargetDiagnostic(for: binding.target, in: doc) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(field: "\(prefix).target", message: message)
                )
            }
        }
        let count = (targetCounts[binding.target] ?? 0) + 1
        targetCounts[binding.target] = count
        if count > DashboardDiagramBinding.maxBindingsPerTarget {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).target",
                    message: "Target '\(binding.target)' exceeds maximum of "
                        + "\(DashboardDiagramBinding.maxBindingsPerTarget) bindings per target."
                )
            )
        }
    }

    private static func parsedDiagramTargetDiagnostic(
        for target: String,
        in doc: DashboardMermaidDocument
    ) -> String? {
        if let ambiguous = doc.targets.isAmbiguous(target) {
            if doc.syntax == .state {
                return "Target '\(target)' matches \(ambiguous.spans.count) ambiguous transitions; "
                    + "give each parallel transition a distinct label."
            }
            if ambiguous.kind == .connection {
                return "Binding target '\(target)' matches multiple connections and is ambiguous."
            }
            return "Binding target '\(target)' is ambiguous in diagram."
        }
        if doc.architecture?.junctions.contains(where: { $0.id == target }) == true {
            return "Binding target '\(target)' is a junction, which is structural only and cannot be bound."
        }
        guard doc.targets.lookup(target) == nil else { return nil }
        if doc.syntax == .state {
            if DashboardDiagramSyntaxSupport.isStructuralStateDiagramTarget(target, in: doc.state) {
                return "Target '\(target)' is a structural state diagram element and cannot be bound."
            }
            return "Target '\(target)' does not match any bindable state or transition in diagram."
        }
        return "Binding target '\(target)' does not match any bindable element in diagram."
    }

    private static func validateBindingDataSource(
        _ binding: DashboardDiagramBindingDraft,
        prefix: String,
        context: DiagramBindingValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasQuery = !(binding.query?.isEmpty ?? true)
        let hasFormula = !(binding.formula?.isEmpty ?? true)
        if !hasQuery && !hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Binding must specify either a query or a formula."
                )
            )
        } else if hasQuery && hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Binding cannot specify both query and formula."
                )
            )
        } else if let queryName = binding.query, hasQuery {
            validateBindingNamedQuery(queryName, prefix: prefix, draft: context.draft, into: &diagnostics)
        } else if let formulaText = binding.formula, hasFormula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: context.referenceIndex.formulaSymbols
            )
            for formulaDiag in analysis.diagnostics {
                diagnostics.append(
                    DashboardInspectorDiagnostic(field: "\(prefix).formula", message: formulaDiag.message)
                )
            }
        }

        if binding.aggregationOrder != nil && !hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).agg_order",
                    message: "Aggregation order only applies to a binding with a formula."
                )
            )
        }
    }

    private static func validateBindingNamedQuery(
        _ queryName: String,
        prefix: String,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard !draft.queries.contains(where: { $0.name == queryName }) else { return }
        if draft.formulas.contains(where: { $0.name == queryName }) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "'\(queryName)' is a formula, not a query; reference it with formula instead."
                )
            )
        } else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "References undeclared query '\(queryName)'."
                )
            )
        }
    }

    private static func validateBindingDuplicate(
        _ binding: DashboardDiagramBindingDraft,
        prefix: String,
        seenBindings: inout Set<DiagramBindingDuplicateKey>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let trimmedTarget = binding.target.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasQuery = !(binding.query?.isEmpty ?? true)
        let hasFormula = !(binding.formula?.isEmpty ?? true)
        guard !trimmedTarget.isEmpty, hasQuery != hasFormula else { return }

        let normalizedOrder: DashboardAggregationOrder? = hasFormula ? binding.effectiveAggregationOrder : nil
        let key = DiagramBindingDuplicateKey(
            target: binding.target,
            query: binding.query,
            formula: binding.formula,
            aggregation: binding.aggregation,
            aggregationOrder: normalizedOrder
        )
        if !seenBindings.insert(key).inserted {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: prefix,
                    message: "Duplicate binding for target '\(binding.target)'."
                )
            )
        }
    }

    private static func validateDiagramBindingThresholds(
        _ binding: DashboardDiagramBindingDraft,
        prefix: String,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let fields: [(String, Double?)] = [
            ("warn_above", binding.warnAbove),
            ("critical_above", binding.criticalAbove),
            ("warn_below", binding.warnBelow),
            ("critical_below", binding.criticalBelow),
        ]
        for (name, value) in fields {
            if let value, !value.isFinite {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).\(name)",
                        message: "\(name) must be a finite number."
                    )
                )
            }
        }
        if isInvertedRange(lower: binding.warnAbove, upper: binding.criticalAbove) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: prefix,
                    message: "critical_above must be greater than or equal to warn_above."
                )
            )
        }
        if isInvertedRange(lower: binding.criticalBelow, upper: binding.warnBelow) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: prefix,
                    message: "critical_below must be less than or equal to warn_below."
                )
            )
        }
    }

    private static func isInvertedRange(lower: Double?, upper: Double?) -> Bool {
        guard let lower, let upper, lower.isFinite, upper.isFinite else { return false }
        return upper < lower
    }
}
