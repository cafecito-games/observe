// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardVariableResolver {
    private struct SubstitutionState {
        var outputBytes: [UInt8] = []
        var undeclared: [String] = []
        var seenUndeclared: Set<String> = []
        var unresolved: [String] = []
        var seenUnresolved: Set<String> = []

        mutating func recordUndeclared(_ name: String) {
            if seenUndeclared.insert(name).inserted {
                undeclared.append(name)
            }
        }

        mutating func recordUnresolved(_ name: String) {
            if seenUnresolved.insert(name).inserted {
                unresolved.append(name)
            }
        }
    }

    /// Substitutes `$name` variable references in a single pass with `$$` literal escaping.
    ///
    /// Never removes a filter or substitutes an empty wildcard; any undeclared or unresolved
    /// variable reference fails closed with a typed ``DashboardPlanningError``.
    internal static func substitute(
        _ input: String,
        selectedValues: [String: String],
        declaredNames: Set<String>
    ) -> SubstitutionOutcome {
        guard input.contains("$") else {
            return .resolved(input)
        }

        let bytes = Array(input.utf8)
        var state = SubstitutionState()
        state.outputBytes.reserveCapacity(bytes.count)

        var index = 0
        while index < bytes.count {
            index = advanceSubstitution(
                bytes: bytes,
                index: index,
                selectedValues: selectedValues,
                declaredNames: declaredNames,
                state: &state
            )
        }

        if !state.undeclared.isEmpty {
            return .failure(.undeclaredVariables(state.undeclared))
        }
        if !state.unresolved.isEmpty {
            return .failure(.unresolvedVariables(state.unresolved))
        }
        let decoded = String(bytes: state.outputBytes, encoding: .utf8) ?? input
        return .resolved(decoded)
    }

    /// Validates whether `name` matches `^[A-Za-z_][A-Za-z0-9_]{0,63}$`.
    internal static func isValidVariableName(_ name: String) -> Bool {
        let bytes = Array(name.utf8)
        guard !bytes.isEmpty, bytes.count <= 64, isVariableIdentifierStart(bytes[0]) else {
            return false
        }
        return bytes.dropFirst().allSatisfy(isVariableIdentifierContinue)
    }

    internal static func collectReferencedMetrics(in document: DashboardDocument) -> [MetricReference] {
        var seen: Set<MetricReference> = []
        var references: [MetricReference] = []

        func appendReference(metricName: String, rawProject: String?) {
            let trimmedMetric = metricName.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmedMetric.isEmpty else {
                return
            }
            let normalizedProject = normalizeOptionalRawString(rawProject)
            let reference = MetricReference(metricName: trimmedMetric, rawProject: normalizedProject)
            if seen.insert(reference).inserted {
                references.append(reference)
            }
        }

        for section in document.sections {
            for row in section.rows {
                for widget in row.widgets where widget.kind.knownType != nil {
                    collectWidgetMetricReferences(
                        widget: widget,
                        document: document,
                        record: appendReference
                    )
                }
            }
        }
        return references
    }

    internal static func normalizeOptionalRawString(_ raw: String?) -> String? {
        guard let raw, !raw.isEmpty else {
            return nil
        }
        return raw
    }

    private static func advanceSubstitution(
        bytes: [UInt8],
        index: Int,
        selectedValues: [String: String],
        declaredNames: Set<String>,
        state: inout SubstitutionState
    ) -> Int {
        let current = bytes[index]
        guard current == UInt8(ascii: "$") else {
            state.outputBytes.append(current)
            return index + 1
        }
        if index + 1 < bytes.count && bytes[index + 1] == UInt8(ascii: "$") {
            state.outputBytes.append(UInt8(ascii: "$"))
            return index + 2
        }

        let start = index + 1
        guard start < bytes.count, isVariableIdentifierStart(bytes[start]) else {
            state.outputBytes.append(current)
            return index + 1
        }

        var end = start + 1
        while end < bytes.count && isVariableIdentifierContinue(bytes[end]) {
            end += 1
        }

        let name = String(bytes: bytes[start..<end], encoding: .utf8) ?? ""
        if !declaredNames.contains(name) {
            state.recordUndeclared(name)
        } else if let replacement = selectedValues[name] {
            state.outputBytes.append(contentsOf: replacement.utf8)
        } else {
            state.recordUnresolved(name)
        }
        return end
    }

    private static func collectWidgetMetricReferences(
        widget: DashboardWidget,
        document: DashboardDocument,
        record: (String, String?) -> Void
    ) {
        if widget.kind == .known(.diagram) {
            collectDiagramMetricReferences(widget: widget, document: document, record: record)
            return
        }
        if !widget.columns.isEmpty {
            collectTableColumnMetricReferences(widget: widget, document: document, record: record)
            return
        }

        if widget.kind == .known(.scatter) {
            collectScatterMetricReferences(widget: widget, document: document, record: record)
            return
        }

        if widget.kind == .known(.funnel) {
            collectFunnelMetricReferences(widget: widget, document: document, record: record)
            return
        }

        if let queryName = normalizeOptionalRawString(widget.query) {
            recordNamedMetricQuery(
                queryName: queryName,
                widgetProject: widget.project,
                document: document,
                record: record
            )
            return
        }

        if let formulaText = normalizeOptionalRawString(widget.formula) {
            for queryName in extractReferencedFormulaQueries(expression: formulaText, document: document) {
                recordNamedMetricQuery(
                    queryName: queryName,
                    widgetProject: widget.project,
                    document: document,
                    record: record
                )
            }
            return
        }

        let isMetricInline = widget.source == nil || widget.source == .metrics
        if isMetricInline, let metricName = normalizeOptionalRawString(widget.metric) {
            let effectiveProject =
                normalizeOptionalRawString(widget.project)
                ?? normalizeOptionalRawString(document.project)
            record(metricName, effectiveProject)
        }
    }

    private static func collectScatterMetricReferences(
        widget: DashboardWidget,
        document: DashboardDocument,
        record: (String, String?) -> Void
    ) {
        for rawQuery in [widget.xQuery, widget.yQuery] {
            if let queryName = normalizeOptionalRawString(rawQuery) {
                recordNamedMetricQuery(
                    queryName: queryName,
                    widgetProject: widget.project,
                    document: document,
                    record: record
                )
            }
        }
    }

    private static func collectDiagramMetricReferences(
        widget: DashboardWidget,
        document: DashboardDocument,
        record: (String, String?) -> Void
    ) {
        for binding in widget.bindings {
            if let queryName = normalizeOptionalRawString(binding.query) {
                recordNamedMetricQuery(
                    queryName: queryName,
                    widgetProject: widget.project,
                    document: document,
                    record: record
                )
            } else if let formulaText = normalizeOptionalRawString(binding.formula) {
                for queryName in extractReferencedFormulaQueries(expression: formulaText, document: document) {
                    recordNamedMetricQuery(
                        queryName: queryName,
                        widgetProject: widget.project,
                        document: document,
                        record: record
                    )
                }
            }
        }
    }

    private static func collectTableColumnMetricReferences(
        widget: DashboardWidget,
        document: DashboardDocument,
        record: (String, String?) -> Void
    ) {
        for column in widget.columns {
            if let queryName = normalizeOptionalRawString(column.query) {
                recordNamedMetricQuery(
                    queryName: queryName,
                    widgetProject: widget.project,
                    document: document,
                    record: record
                )
            } else if let formulaText = normalizeOptionalRawString(column.formula) {
                for queryName in extractReferencedFormulaQueries(expression: formulaText, document: document) {
                    recordNamedMetricQuery(
                        queryName: queryName,
                        widgetProject: widget.project,
                        document: document,
                        record: record
                    )
                }
            }
        }
    }

    private static func collectFunnelMetricReferences(
        widget: DashboardWidget,
        document: DashboardDocument,
        record: (String, String?) -> Void
    ) {
        for step in widget.steps {
            if let queryName = normalizeOptionalRawString(step.query) {
                recordNamedMetricQuery(
                    queryName: queryName,
                    widgetProject: widget.project,
                    document: document,
                    record: record
                )
            } else if let formulaText = normalizeOptionalRawString(step.formula) {
                for queryName in extractReferencedFormulaQueries(expression: formulaText, document: document) {
                    recordNamedMetricQuery(
                        queryName: queryName,
                        widgetProject: widget.project,
                        document: document,
                        record: record
                    )
                }
            }
        }
    }

    private static func recordNamedMetricQuery(
        queryName: String,
        widgetProject: String?,
        document: DashboardDocument,
        record: (String, String?) -> Void
    ) {
        guard let namedQuery = document.queries[queryName],
            namedQuery.source == nil || namedQuery.source == .metrics,
            let metricName = normalizeOptionalRawString(namedQuery.metric)
        else {
            return
        }
        let effectiveProject =
            normalizeOptionalRawString(widgetProject)
            ?? normalizeOptionalRawString(namedQuery.project)
            ?? normalizeOptionalRawString(document.project)
        record(metricName, effectiveProject)
    }

    private static func extractReferencedFormulaQueries(
        expression: String,
        document: DashboardDocument
    ) -> [String] {
        var visitedFormulas: Set<String> = []
        var visitedQueries: Set<String> = []
        var orderedQueries: [String] = []

        func walk(_ text: String) {
            for identifier in extractIdentifiers(from: text) {
                if document.queries[identifier] != nil {
                    if visitedQueries.insert(identifier).inserted {
                        orderedQueries.append(identifier)
                    }
                } else if let namedFormula = document.formulas[identifier] {
                    if visitedFormulas.insert(identifier).inserted {
                        walk(namedFormula)
                    }
                }
            }
        }

        walk(expression)
        return orderedQueries
    }

    private static func extractIdentifiers(from text: String) -> [String] {
        let bytes = Array(text.utf8)
        var identifiers: [String] = []
        var index = 0
        while index < bytes.count {
            guard isVariableIdentifierStart(bytes[index]) else {
                index += 1
                continue
            }
            let start = index
            index += 1
            while index < bytes.count && isVariableIdentifierContinue(bytes[index]) {
                index += 1
            }
            if let identifier = String(bytes: bytes[start..<index], encoding: .utf8) {
                identifiers.append(identifier)
            }
        }
        return identifiers
    }

    private static func isVariableIdentifierStart(_ byte: UInt8) -> Bool {
        (byte >= UInt8(ascii: "a") && byte <= UInt8(ascii: "z"))
            || (byte >= UInt8(ascii: "A") && byte <= UInt8(ascii: "Z"))
            || byte == UInt8(ascii: "_")
    }

    private static func isVariableIdentifierContinue(_ byte: UInt8) -> Bool {
        isVariableIdentifierStart(byte)
            || (byte >= UInt8(ascii: "0") && byte <= UInt8(ascii: "9"))
    }
}
