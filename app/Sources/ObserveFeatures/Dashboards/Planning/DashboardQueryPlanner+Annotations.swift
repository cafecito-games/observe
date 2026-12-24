// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Shared fail-closed validation helpers for `timeseries` annotation fields mirroring
/// `sdk/go/dashboard/validate_widget.go`.
internal enum DashboardAnnotationValidation: Sendable {
    private static let promotedLabelFields: Set<String> = [
        "body", "release", "service", "environment", "server_id",
    ]

    static func containsControlOrBiDiScalar(_ value: String) -> Bool {
        value.unicodeScalars.contains { scalar in
            CharacterSet.controlCharacters.contains(scalar) || isBiDiControlScalar(scalar)
        }
    }

    static func isBiDiControlScalar(_ scalar: UnicodeScalar) -> Bool {
        let codePoint = scalar.value
        return (0x202A...0x202E).contains(codePoint)
            || (0x2066...0x2069).contains(codePoint)
            || (0x200E...0x200F).contains(codePoint)
    }

    static func isValidLabel(_ label: String) -> Bool {
        if label.isEmpty {
            return true
        }
        let trimmed = label.trimmingCharacters(in: .whitespacesAndNewlines)
        return !trimmed.isEmpty && !containsControlOrBiDiScalar(label)
    }

    static func isValidLabelField(_ labelField: String) -> Bool {
        if labelField.isEmpty {
            return true
        }
        if promotedLabelFields.contains(labelField) {
            return true
        }
        guard labelField.hasPrefix("attr.") else {
            return false
        }
        let attributeKey = String(labelField.dropFirst("attr.".count))
        guard !attributeKey.isEmpty else {
            return false
        }
        guard attributeKey.trimmingCharacters(in: .whitespacesAndNewlines) == attributeKey else {
            return false
        }
        return !containsControlOrBiDiScalar(attributeKey)
    }
}

extension DashboardQueryPlanner {
    internal static func validateAnnotationOptionShape(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        guard !widget.annotations.isEmpty else {
            return
        }
        guard widgetType == .timeseries else {
            throw .invalidWidgetConfiguration(reason: "annotations is only supported on timeseries widgets")
        }
        guard widget.annotations.count <= DashboardWidgetAnnotation.maxPerWidget else {
            throw .invalidWidgetConfiguration(
                reason: "annotations cannot exceed \(DashboardWidgetAnnotation.maxPerWidget) sources per widget"
            )
        }
        for (index, annotation) in widget.annotations.enumerated() {
            if let label = annotation.label, !DashboardAnnotationValidation.isValidLabel(label) {
                throw .invalidWidgetConfiguration(
                    reason: "annotations[\(index)].label must not be blank or contain control characters"
                )
            }
            if let labelField = annotation.labelField, !DashboardAnnotationValidation.isValidLabelField(labelField) {
                throw .invalidWidgetConfiguration(
                    reason:
                        "annotations[\(index)].label_field '\(labelField)' is invalid "
                        + "(must be body, release, service, environment, server_id, or attr.<key>)"
                )
            }
            if let limit = annotation.limit {
                if limit < 0 {
                    throw .invalidNumericField(
                        field: "annotations[\(index)].limit",
                        reason: "limit must be non-negative"
                    )
                }
                if limit > DashboardWidgetAnnotation.maxLimit {
                    throw .invalidNumericField(
                        field: "annotations[\(index)].limit",
                        reason: "limit \(limit) exceeds maximum of \(DashboardWidgetAnnotation.maxLimit)"
                    )
                }
            }
        }
    }

    internal static func compileAnnotations(
        for widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        window: DashboardAbsoluteWindow,
        context: BoardContext
    ) throws(DashboardPlanningError) -> [DashboardAnnotationExecution] {
        guard widgetType == .timeseries, !widget.annotations.isEmpty else {
            return []
        }

        var seenQueries: Set<String> = []
        var executions: [DashboardAnnotationExecution] = []
        executions.reserveCapacity(widget.annotations.count)

        for annotation in widget.annotations {
            let execution = try compileSingleAnnotation(
                annotation,
                widget: widget,
                window: window,
                seenQueries: &seenQueries,
                context: context
            )
            executions.append(execution)
        }
        return executions
    }

    private static func compileSingleAnnotation(
        _ annotation: DashboardWidgetAnnotation,
        widget: DashboardWidget,
        window: DashboardAbsoluteWindow,
        seenQueries: inout Set<String>,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardAnnotationExecution {
        let trimmedQuery = annotation.query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedQuery.isEmpty else {
            throw .invalidWidgetConfiguration(reason: "annotation query is required")
        }
        guard let namedQuery = context.document.queries[annotation.query] else {
            if context.document.formulas[annotation.query] != nil {
                throw .namedQueryIsFormula(name: annotation.query)
            }
            throw .missingNamedQuery(name: annotation.query)
        }
        guard namedQuery.source == .logs else {
            throw .invalidDataSource(reason: "annotation query '\(annotation.query)' must have source logs")
        }
        guard seenQueries.insert(annotation.query).inserted else {
            throw .invalidWidgetConfiguration(reason: "duplicate annotation query '\(annotation.query)'")
        }

        try validateNamedLogQuery(namedQuery)

        let resolvedProject = try resolveEffectiveProject(widget: widget, namedQuery: namedQuery, context: context)
        let resolvedSearch = try substituteOptionalString(
            DashboardVariableResolver.normalizeOptionalRawString(namedQuery.search),
            context: context
        )
        let splitFilters = try resolveNamedQueryLogWhereFilters(namedQuery, context: context)
        let request = CanonicalLogRequest(
            project: resolvedProject,
            window: window,
            search: resolvedSearch,
            levels: namedQuery.levels,
            service: splitFilters.service,
            serverID: splitFilters.serverID,
            environment: splitFilters.environment,
            release: splitFilters.release,
            traceID: splitFilters.traceID,
            attributes: splitFilters.attributes,
            limit: annotation.effectiveLimit
        )
        return DashboardAnnotationExecution(
            queryName: annotation.query,
            kind: annotation.kind,
            label: annotation.label,
            labelField: annotation.labelField,
            request: request
        )
    }
}
