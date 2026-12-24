// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Provenance of an inspector validation message so client hints are never confused with
/// authoritative server `dry_run` acceptance.
public enum DashboardInspectorDiagnosticSource: String, Sendable, Hashable {
    case local
    case server
}

/// Severity of an inspector diagnostic banner or inline field hint.
public enum DashboardInspectorDiagnosticSeverity: String, Sendable, Hashable {
    case warning
    case error
}

/// Structured local or server diagnostic bound to an optional field key inside an inspector.
public struct DashboardInspectorDiagnostic: Sendable, Hashable, Identifiable {
    public let id: String
    public let source: DashboardInspectorDiagnosticSource
    public let severity: DashboardInspectorDiagnosticSeverity
    public let field: String?
    public let message: String

    public init(
        source: DashboardInspectorDiagnosticSource = .local,
        severity: DashboardInspectorDiagnosticSeverity = .error,
        field: String? = nil,
        message: String
    ) {
        self.source = source
        self.severity = severity
        self.field = field
        self.message = message
        self.id = "\(source.rawValue):\(severity.rawValue):\(field ?? ""):\(message)"
    }
}

/// Pure client-side validation helpers mirroring version-1 board, glance, variable, named-query,
/// and widget constraints that can be checked without server telemetry data.
///
/// Server `dry_run` remains the publication authority for all cross-field semantic checks.
public enum DashboardInspectorValidation: Sendable {
    /// Canonical ordered metric aggregations matching `sdk/go/dashboard/schema.go`.
    public static let canonicalMetricAggregations: [MetricAggregation] = [
        .avg, .sum, .min, .max, .last, .count, .rate, .p50, .p90, .p95, .p99,
    ]

    /// Percentile aggregations accepted by `quantile_band.aggs`.
    public static let percentileAggregations: [MetricAggregation] = [
        .p50, .p90, .p95, .p99,
    ]

    /// Additive aggregations accepted by `stacked_area`.
    public static let additiveAggregations: [MetricAggregation] = [
        .sum, .count, .rate,
    ]

    /// Canonical log severity levels matching `sdk/go/dashboard/validate.go`.
    public static let canonicalLogLevels: [LogLevel] = [
        .trace, .debug, .info, .warn, .error, .fatal,
    ]

    /// Canonical alert states for `alert_list.states`.
    public static let canonicalAlertStates: [AlertStatus] = [
        .firing, .pending, .ok,
    ]

    /// Canonical issue statuses for `issue_list.status`.
    public static let canonicalIssueStatuses: [IssueStatus] = [
        .unresolved, .resolved, .ignored,
    ]

    /// Canonical issue sort orders for `issue_list.order_by`.
    public static let canonicalIssueOrderBy: [DashboardIssueOrderBy] = [
        .events, .lastSeen, .firstSeen,
    ]

    // MARK: - Primitive Validators

    /// Reports whether `name` matches `^[A-Za-z_][A-Za-z0-9_]{0,63}$`.
    public static func isValidSymbolName(_ name: String) -> Bool {
        DashboardFormulaReservedNames.isValidIdentifier(name)
    }

    /// Reports whether `raw` is a strictly positive Go duration string (`1h`, `30s`, `1h30m`).
    public static func isValidPositiveDuration(_ raw: String) -> Bool {
        DashboardDurationParser.parsePositiveDuration(raw) != nil
    }

    /// Reports whether `raw` is a valid 24-hour `HH:MM` clock string (`00:00` through `23:59`).
    public static func isValidClockTime(_ raw: String) -> Bool {
        let bytes = Array(raw.utf8)
        guard bytes.count == 5, bytes[2] == UInt8(ascii: ":") else {
            return false
        }
        guard
            let h1 = asciiDigit(bytes[0]),
            let h2 = asciiDigit(bytes[1]),
            let m1 = asciiDigit(bytes[3]),
            let m2 = asciiDigit(bytes[4])
        else {
            return false
        }
        let hours = h1 * 10 + h2
        let minutes = m1 * 10 + m2
        return (0...23).contains(hours) && (0...59).contains(minutes)
    }

    /// Parses a finite `Double` from user text, rejecting `NaN`, `inf`, and non-numeric input.
    public static func parseFiniteDouble(_ raw: String) -> Double? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let parsed = Double(trimmed), parsed.isFinite else {
            return nil
        }
        return parsed
    }

    /// Parses a non-negative integer from user text.
    public static func parseNonNegativeInt(_ raw: String) -> Int? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, let parsed = Int(trimmed), parsed >= 0 else {
            return nil
        }
        return parsed
    }

    // MARK: - Board & Glance Validation

    /// Validates editable board-scoped fields and glance settings on `draft`.
    public static func validateBoard(_ draft: DashboardDocumentDraft) -> [DashboardInspectorDiagnostic] {
        var diagnostics: [DashboardInspectorDiagnostic] = []
        let declaredVariables = Set(draft.variables.map(\.name))

        if draft.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "title", message: "Board title is required.")
            )
        }
        if let project = draft.project {
            appendUndeclaredVariableDiagnostics(
                in: project,
                field: "project",
                declaredVariables: declaredVariables,
                into: &diagnostics
            )
        }
        if let range = draft.range, !isValidPositiveDuration(range) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "range",
                    message: "Default range '\(range)' must be a positive duration (for example, 1h)."
                )
            )
        }
        if let refresh = draft.refresh, !isValidPositiveDuration(refresh) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "refresh",
                    message: "Refresh interval '\(refresh)' must be a positive duration (for example, 30s)."
                )
            )
        }
        if let glance = draft.glance {
            diagnostics.append(contentsOf: validateGlance(glance, in: draft))
        }
        return diagnostics
    }

    /// Validates `glance` sections, `dim_after`, and `alert_takeover` against declared section IDs.
    public static func validateGlance(
        _ glance: DashboardGlanceDraft,
        in draft: DashboardDocumentDraft
    ) -> [DashboardInspectorDiagnostic] {
        var diagnostics: [DashboardInspectorDiagnostic] = []
        let validSectionIDs = Set(draft.sections.map(\.sectionID))
        var seenSections: Set<String> = []

        for (index, sectionID) in glance.sections.enumerated() {
            if !validSectionIDs.contains(sectionID) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "glance.sections[\(index)]",
                        message: "Glance references unknown section '\(sectionID)'."
                    )
                )
            } else if !seenSections.insert(sectionID).inserted {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "glance.sections[\(index)]",
                        message: "Duplicate section '\(sectionID)' in glance sections."
                    )
                )
            }
        }

        if let dimAfter = glance.dimAfter, !isValidClockTime(dimAfter) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "glance.dim_after",
                    message: "Dim time '\(dimAfter)' must be 24-hour HH:MM (for example, 22:00)."
                )
            )
        }
        return diagnostics
    }

    // MARK: - Variable Validation

    /// Validates a proposed variable name before add or rename.
    public static func validateVariableName(
        _ candidate: String,
        excludingID: UUID? = nil,
        in draft: DashboardDocumentDraft
    ) -> DashboardInspectorDiagnostic? {
        if candidate.isEmpty {
            return DashboardInspectorDiagnostic(field: "name", message: "Variable name is required.")
        }
        if !isValidSymbolName(candidate) {
            return DashboardInspectorDiagnostic(
                field: "name",
                message:
                    "Variable name '\(candidate)' must start with a letter or underscore "
                    + "(max 64 letters, digits, or underscores)."
            )
        }
        if draft.variables.contains(where: { $0.id != excludingID && $0.name == candidate }) {
            return DashboardInspectorDiagnostic(
                field: "name",
                message: "Variable '\(candidate)' is already declared."
            )
        }
        return nil
    }

    /// Validates all local constraints on a single template variable draft.
    public static func validateVariable(
        _ variable: DashboardVariableDraft,
        in draft: DashboardDocumentDraft
    ) -> [DashboardInspectorDiagnostic] {
        var diagnostics: [DashboardInspectorDiagnostic] = []
        if let nameError = validateVariableName(variable.name, excludingID: variable.id, in: draft) {
            diagnostics.append(nameError)
        }

        let hasFrom = variable.from != nil
        let hasValues = !variable.values.isEmpty
        if hasFrom && hasValues {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "from",
                    message: "Variable cannot specify both dynamic dimension discovery and explicit values."
                )
            )
        } else if !hasFrom && !hasValues {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "values",
                    message: "Variable must use dimension discovery or declare at least one explicit value."
                )
            )
        }

        if hasValues {
            appendExplicitVariableValueDiagnostics(variable, into: &diagnostics)
        }
        return diagnostics
    }

    private static func appendExplicitVariableValueDiagnostics(
        _ variable: DashboardVariableDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        var seenValues: Set<String> = []
        for (index, value) in variable.values.enumerated() {
            if value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "values[\(index)]",
                        message: "Variable value must not be empty."
                    )
                )
            } else if !seenValues.insert(value).inserted {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "values[\(index)]",
                        message: "Duplicate variable value '\(value)'."
                    )
                )
            }
        }
        if let defaultValue = variable.defaultValue, !seenValues.contains(defaultValue) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "default",
                    message: "Default value '\(defaultValue)' must be one of the declared values."
                )
            )
        }
    }

    private static func asciiDigit(_ byte: UInt8) -> Int? {
        guard byte >= UInt8(ascii: "0"), byte <= UInt8(ascii: "9") else {
            return nil
        }
        return Int(byte - UInt8(ascii: "0"))
    }
}
