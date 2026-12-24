// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure resolver mapping `#240` ``DashboardValidationFinding`` values back to the exact board,
/// glance, variable, named-query, named-formula, section, row, or widget control in a draft.
public enum DashboardValidationFindingMapper: Sendable {
    public static func map(
        _ finding: DashboardValidationFinding,
        index: Int = 0,
        in draft: DashboardDocumentDraft
    ) -> DashboardMappedValidationFinding {
        if let sectionID = finding.sectionID, !sectionID.isEmpty {
            return mapSectionScopedFinding(finding, index: index, sectionID: sectionID, in: draft)
        }
        return mapBoardScopedFinding(finding, index: index, in: draft)
    }

    public static func mapAll(
        _ findings: [DashboardValidationFinding],
        in draft: DashboardDocumentDraft
    ) -> [DashboardMappedValidationFinding] {
        findings.enumerated().map { index, finding in
            map(finding, index: index, in: draft)
        }
    }

    // MARK: - Section / Row / Widget Mapping

    private static func mapSectionScopedFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        sectionID: String,
        in draft: DashboardDocumentDraft
    ) -> DashboardMappedValidationFinding {
        guard let section = resolveSection(label: sectionID, in: draft) else {
            return DashboardMappedValidationFinding(
                index: index,
                finding: finding,
                target: .rawFallback(selection: .board, rawFieldPath: finding.field ?? sectionID),
                isRepresentedByControl: false
            )
        }
        guard let rowIndex = finding.rowIndex, section.rows.indices.contains(rowIndex) else {
            return mapSectionFinding(finding, index: index, section: section)
        }
        let row = section.rows[rowIndex]
        guard let widgetIndex = finding.widgetIndex, row.widgets.indices.contains(widgetIndex) else {
            return mapRowFinding(finding, index: index, row: row)
        }
        return mapWidgetFinding(finding, index: index, widget: row.widgets[widgetIndex], in: draft)
    }

    private static func mapSectionFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        section: DashboardSectionDraft
    ) -> DashboardMappedValidationFinding {
        let field = finding.field ?? ""
        let known: Set<String> = ["title", "collapsed"]
        let represented = known.contains(field)
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: represented
                ? .sectionField(id: section.id, field: field)
                : .rawFallback(selection: .section(section.id), rawFieldPath: field.isEmpty ? "section" : field),
            isRepresentedByControl: represented
        )
    }

    private static func mapRowFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        row: DashboardRowDraft
    ) -> DashboardMappedValidationFinding {
        let field = finding.field ?? ""
        let known: Set<String> = ["height"]
        let represented = known.contains(field)
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: represented
                ? .rowField(id: row.id, field: field)
                : .rawFallback(selection: .row(row.id), rawFieldPath: field.isEmpty ? "row" : field),
            isRepresentedByControl: represented
        )
    }

    private static func mapWidgetFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        widget: DashboardWidgetDraft,
        in draft: DashboardDocumentDraft
    ) -> DashboardMappedValidationFinding {
        let rawField = finding.field ?? ""
        let normalizedField = baseFieldKey(from: rawField)
        guard widget.isConfigurable,
            let widgetType = widget.kind.knownType,
            let widgetField = DashboardWidgetField(rawValue: normalizedField),
            representedFields(for: widget, widgetType: widgetType, in: draft).contains(widgetField)
        else {
            return DashboardMappedValidationFinding(
                index: index,
                finding: finding,
                target: .rawFallback(
                    selection: .widget(widget.id),
                    rawFieldPath: rawField.isEmpty ? "widget" : rawField
                ),
                isRepresentedByControl: false
            )
        }
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: .widgetField(id: widget.id, field: widgetField),
            isRepresentedByControl: true
        )
    }

    private static func representedFields(
        for widget: DashboardWidgetDraft,
        widgetType _: DashboardWidgetType,
        in draft: DashboardDocumentDraft
    ) -> Set<DashboardWidgetField> {
        let mode = DashboardWidgetDescriptorMatrix.activeInputMode(for: widget)
        let referencedSource = widget.query.flatMap { name in
            draft.queries.first { $0.name == name }?.source ?? .metrics
        }
        var represented = DashboardWidgetDescriptorMatrix.allowedFields(
            for: widget,
            inputMode: mode,
            referencedQuerySource: referencedSource
        )
        represented.insert(.title)
        represented.insert(.span)
        return represented
    }

    // MARK: - Board / Glance / Variable / Query / Formula Mapping
}

extension DashboardValidationFindingMapper {
    internal static func mapBoardScopedFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        in draft: DashboardDocumentDraft
    ) -> DashboardMappedValidationFinding {
        let rawField = finding.field ?? ""
        if rawField.hasPrefix("variables[") {
            return mapVariableFinding(finding, index: index, rawField: rawField, in: draft)
        }
        if rawField.hasPrefix("queries.") {
            return mapNamedQueryFinding(finding, index: index, rawField: rawField, in: draft)
        }
        if rawField.hasPrefix("formulas.") {
            return mapNamedFormulaFinding(finding, index: index, rawField: rawField, in: draft)
        }
        if rawField == "glance" || rawField.hasPrefix("glance.") {
            return mapGlanceFinding(finding, index: index, rawField: rawField)
        }

        let knownBoardFields: Set<String> = ["dashboard", "title", "project", "range", "refresh"]
        if knownBoardFields.contains(rawField) {
            return DashboardMappedValidationFinding(
                index: index,
                finding: finding,
                target: .boardField(rawField),
                isRepresentedByControl: true
            )
        }
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: .rawFallback(selection: .board, rawFieldPath: rawField.isEmpty ? "board" : rawField),
            isRepresentedByControl: false
        )
    }

    private static func mapGlanceFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        rawField: String
    ) -> DashboardMappedValidationFinding {
        let subField = rawField == "glance" ? "sections" : String(rawField.dropFirst("glance.".count))
        let base = baseFieldKey(from: subField)
        let knownGlanceFields: Set<String> = ["sections", "dim_after", "alert_takeover"]
        let represented = knownGlanceFields.contains(base)
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: represented
                ? .glanceField(base)
                : .rawFallback(selection: .board, rawFieldPath: rawField),
            isRepresentedByControl: represented
        )
    }

    private static func mapVariableFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        rawField: String,
        in draft: DashboardDocumentDraft
    ) -> DashboardMappedValidationFinding {
        let prefixCount = "variables[".count
        guard let closeBracket = rawField.firstIndex(of: "]"),
            let start = rawField.index(rawField.startIndex, offsetBy: prefixCount, limitedBy: closeBracket),
            let varIndex = Int(rawField[start..<closeBracket]),
            draft.variables.indices.contains(varIndex)
        else {
            return DashboardMappedValidationFinding(
                index: index,
                finding: finding,
                target: .rawFallback(selection: .board, rawFieldPath: rawField),
                isRepresentedByControl: false
            )
        }
        let variable = draft.variables[varIndex]
        let suffixStart = rawField.index(after: closeBracket)
        let suffix =
            suffixStart < rawField.endIndex && rawField[suffixStart] == "."
            ? String(rawField[rawField.index(after: suffixStart)...])
            : "name"
        let base = baseFieldKey(from: suffix)
        let knownFields: Set<String> = ["name", "from", "values", "default"]
        let represented = knownFields.contains(base)
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: represented
                ? .variableField(id: variable.id, field: base)
                : .rawFallback(selection: .variable(variable.id), rawFieldPath: rawField),
            isRepresentedByControl: represented
        )
    }

    private static func mapNamedQueryFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        rawField: String,
        in draft: DashboardDocumentDraft
    ) -> DashboardMappedValidationFinding {
        let remainder = String(rawField.dropFirst("queries.".count))
        let parts = remainder.split(separator: ".", maxSplits: 1, omittingEmptySubsequences: false)
        let queryName = String(parts[0])
        guard let query = draft.queries.first(where: { $0.name == queryName }) else {
            return DashboardMappedValidationFinding(
                index: index,
                finding: finding,
                target: .rawFallback(selection: .board, rawFieldPath: rawField),
                isRepresentedByControl: false
            )
        }
        let subField = parts.count > 1 ? baseFieldKey(from: String(parts[1])) : "name"
        let knownFields: Set<String> = [
            "name", "project", "source", "metric", "q", "levels",
            "where", "group_by", "top", "agg", "step", "range",
        ]
        let represented = knownFields.contains(subField)
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: represented
                ? .namedQueryField(id: query.id, field: subField)
                : .rawFallback(selection: .namedQuery(query.id), rawFieldPath: rawField),
            isRepresentedByControl: represented
        )
    }

    private static func mapNamedFormulaFinding(
        _ finding: DashboardValidationFinding,
        index: Int,
        rawField: String,
        in draft: DashboardDocumentDraft
    ) -> DashboardMappedValidationFinding {
        let remainder = String(rawField.dropFirst("formulas.".count))
        let parts = remainder.split(separator: ".", maxSplits: 1, omittingEmptySubsequences: false)
        let formulaName = String(parts[0])
        guard let formula = draft.formulas.first(where: { $0.name == formulaName }) else {
            return DashboardMappedValidationFinding(
                index: index,
                finding: finding,
                target: .rawFallback(selection: .board, rawFieldPath: rawField),
                isRepresentedByControl: false
            )
        }
        let subField = parts.count > 1 ? baseFieldKey(from: String(parts[1])) : "expression"
        let knownFields: Set<String> = ["name", "expression"]
        let represented = knownFields.contains(subField)
        return DashboardMappedValidationFinding(
            index: index,
            finding: finding,
            target: represented
                ? .namedFormulaField(id: formula.id, field: subField)
                : .rawFallback(selection: .namedFormula(formula.id), rawFieldPath: rawField),
            isRepresentedByControl: represented
        )
    }

    private static func resolveSection(label: String, in draft: DashboardDocumentDraft) -> DashboardSectionDraft? {
        if let exact = draft.sections.first(where: { $0.sectionID == label }) {
            return exact
        }
        if label.hasPrefix("#"), let index = Int(label.dropFirst()), draft.sections.indices.contains(index) {
            return draft.sections[index]
        }
        return nil
    }

    internal static func baseFieldKey(from rawField: String) -> String {
        let beforeDot = rawField.split(separator: ".", maxSplits: 1).first.map(String.init) ?? rawField
        if let bracket = beforeDot.firstIndex(of: "[") {
            return String(beforeDot[..<bracket])
        }
        return beforeDot
    }
}
