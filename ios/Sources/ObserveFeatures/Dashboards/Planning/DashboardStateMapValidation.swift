// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Shared fail-closed `state_map` validator mirroring `sdk/go/dashboard/validate_state_timeline.go`.
///
/// Used by both ``DashboardQueryPlanner`` and the iPad inspector descriptor matrix so local
/// authoring diagnostics, query planning, and server validation enforce identical rules.
internal enum DashboardStateMapValidator: Sendable {
    internal struct EntryInput: Sendable {
        let label: String
        let tone: DashboardStateTone?
        let value: Double?
        let min: Double?
        let max: Double?
    }

    internal struct Finding: Sendable, Equatable {
        let field: String
        let message: String
    }

    private struct ValidatedMatcher {
        let index: Int
        let exact: Double?
        let min: Double?
        let max: Double?
    }

    internal static func validate(mappings: [DashboardStateMapping]) -> [Finding] {
        let entries = mappings.map { mapping in
            EntryInput(
                label: mapping.label,
                tone: mapping.tone,
                value: mapping.value,
                min: mapping.min,
                max: mapping.max
            )
        }
        return validate(entries: entries)
    }

    internal static func validate(entries: [EntryInput]) -> [Finding] {
        guard !entries.isEmpty else {
            return [
                Finding(
                    field: "state_map",
                    message: "state_timeline widget requires at least one entry in state_map"
                )
            ]
        }

        var findings: [Finding] = []
        var seenLabels: Set<String> = []
        var validMatchers: [ValidatedMatcher] = []
        validMatchers.reserveCapacity(entries.count)

        for (index, entry) in entries.enumerated() {
            let prefix = "state_map[\(index)]"
            validateLabelAndTone(
                entry,
                prefix: prefix,
                seenLabels: &seenLabels,
                into: &findings
            )
            if let matcher = validateMatcher(entry, index: index, prefix: prefix, into: &findings) {
                validMatchers.append(matcher)
            }
        }

        validateDisjointness(validMatchers, into: &findings)
        return findings
    }

    private static func validateLabelAndTone(
        _ entry: EntryInput,
        prefix: String,
        seenLabels: inout Set<String>,
        into findings: inout [Finding]
    ) {
        let trimmedLabel = entry.label.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedLabel.isEmpty {
            findings.append(Finding(field: "\(prefix).label", message: "state_map label is required"))
        } else {
            let normalizedLabel = trimmedLabel.lowercased()
            if !seenLabels.insert(normalizedLabel).inserted {
                findings.append(
                    Finding(field: "\(prefix).label", message: "duplicate state_map label '\(trimmedLabel)'")
                )
            }
        }

        if entry.tone == nil {
            findings.append(
                Finding(
                    field: "\(prefix).tone",
                    message: "state_map tone is required (must be healthy, warning, critical, info, or neutral)"
                )
            )
        }
    }

    private static func validateMatcher(
        _ entry: EntryInput,
        index: Int,
        prefix: String,
        into findings: inout [Finding]
    ) -> ValidatedMatcher? {
        var isValid = true
        if entry.value == nil && entry.min == nil && entry.max == nil {
            findings.append(
                Finding(
                    field: prefix,
                    message: "state_map entry must specify either value or at least one of min/max"
                )
            )
            isValid = false
        } else if entry.value != nil && (entry.min != nil || entry.max != nil) {
            findings.append(
                Finding(
                    field: prefix,
                    message: "state_map entry cannot combine value with min or max"
                )
            )
            isValid = false
        }

        if !validateFiniteBounds(entry, prefix: prefix, into: &findings) {
            isValid = false
        }

        if isValid, let minBound = entry.min, let maxBound = entry.max, minBound >= maxBound {
            findings.append(
                Finding(
                    field: prefix,
                    message: "state_map min must be strictly less than max for half-open [min, max) range"
                )
            )
            isValid = false
        }

        guard isValid else {
            return nil
        }

        if let value = entry.value {
            return ValidatedMatcher(index: index, exact: normalizeZero(value), min: nil, max: nil)
        }
        return ValidatedMatcher(
            index: index,
            exact: nil,
            min: entry.min.map(normalizeZero),
            max: entry.max.map(normalizeZero)
        )
    }

    private static func validateFiniteBounds(
        _ entry: EntryInput,
        prefix: String,
        into findings: inout [Finding]
    ) -> Bool {
        var allFinite = true
        if let value = entry.value, !value.isFinite {
            findings.append(Finding(field: "\(prefix).value", message: "state_map value must be a finite number"))
            allFinite = false
        }
        if let minBound = entry.min, !minBound.isFinite {
            findings.append(Finding(field: "\(prefix).min", message: "state_map min must be a finite number"))
            allFinite = false
        }
        if let maxBound = entry.max, !maxBound.isFinite {
            findings.append(Finding(field: "\(prefix).max", message: "state_map max must be a finite number"))
            allFinite = false
        }
        return allFinite
    }

    private static func validateDisjointness(
        _ matchers: [ValidatedMatcher],
        into findings: inout [Finding]
    ) {
        guard matchers.count > 1 else {
            return
        }
        for secondIndex in 1..<matchers.count {
            let second = matchers[secondIndex]
            for firstIndex in 0..<secondIndex {
                let first = matchers[firstIndex]
                if matchersOverlap(first, second) {
                    findings.append(
                        Finding(
                            field: "state_map[\(second.index)]",
                            message: "state_map entry overlaps with state_map[\(first.index)]"
                        )
                    )
                    break
                }
            }
        }
    }

    private static func matchersOverlap(_ first: ValidatedMatcher, _ second: ValidatedMatcher) -> Bool {
        if let exactFirst = first.exact, let exactSecond = second.exact {
            return exactFirst == exactSecond
        }
        if let exactFirst = first.exact {
            return exactMatchesRange(exactFirst, minBound: second.min, maxBound: second.max)
        }
        if let exactSecond = second.exact {
            return exactMatchesRange(exactSecond, minBound: first.min, maxBound: first.max)
        }
        let firstBeforeSecondEnd: Bool =
            switch (first.min, second.max) {
            case (let minA?, let maxB?): minA < maxB
            default: true
            }
        let secondBeforeFirstEnd: Bool =
            switch (second.min, first.max) {
            case (let minB?, let maxA?): minB < maxA
            default: true
            }
        return firstBeforeSecondEnd && secondBeforeFirstEnd
    }

    private static func exactMatchesRange(_ value: Double, minBound: Double?, maxBound: Double?) -> Bool {
        if let minBound, value < minBound {
            return false
        }
        if let maxBound, value >= maxBound {
            return false
        }
        return true
    }

    private static func normalizeZero(_ value: Double) -> Double {
        value == 0 ? 0 : value
    }
}

extension DashboardQueryPlanner {
    internal static func validateStateMap(
        _ stateMap: [DashboardStateMapping],
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) {
        if !stateMap.isEmpty && widgetType != .stateTimeline {
            throw .invalidWidgetConfiguration(reason: "state_map is only supported on state_timeline widgets")
        }
        guard widgetType == .stateTimeline else {
            return
        }
        let findings = DashboardStateMapValidator.validate(mappings: stateMap)
        if let firstFinding = findings.first {
            throw .invalidWidgetConfiguration(reason: "\(firstFinding.field): \(firstFinding.message)")
        }
    }
}

extension DashboardWidgetDescriptorMatrix {
    internal static func makeStateTimelineDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .stateTimeline,
            displayName: "State Timeline",
            systemImage: "rectangle.split.3x1.fill",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .formula, .inlineMetrics],
            namedQueryFilter: .metricsOnly,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project, .range],
            staticAndOperationalFields: [],
            visualizationFields: [.stateMap, .unit],
            requiredFields: [.stateMap],
            supportsLogBucketStep: false
        )
    }

    internal static func validateStateMapRules(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.source == .logs {
            let diagnostic = DashboardInspectorDiagnostic(
                field: "source",
                message: "State timeline requires a metric source, not logs."
            )
            diagnostics.append(diagnostic)
        }
        let entries = widget.stateMap.map { entry in
            DashboardStateMapValidator.EntryInput(
                label: entry.label, tone: entry.tone, value: entry.value, min: entry.min, max: entry.max
            )
        }
        for finding in DashboardStateMapValidator.validate(entries: entries) {
            diagnostics.append(DashboardInspectorDiagnostic(field: finding.field, message: finding.message))
        }
    }
}
