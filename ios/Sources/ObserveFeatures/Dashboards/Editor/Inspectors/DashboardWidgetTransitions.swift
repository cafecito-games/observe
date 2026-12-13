// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Policy governing unrecognized raw sibling keys when switching a known widget's type.
public enum DashboardUnknownFieldsTransitionPolicy: String, Sendable, Hashable {
    /// Default lossless behavior: keep unrecognized sibling keys untouched.
    case preserveUnknown
    /// Explicit destructive option: "Replace and discard unknown configuration."
    case discardUnknown
}

/// Planned widget type switch disclosing exact populated known fields that will be removed and any
/// unrecognized raw sibling keys present on the widget.
public struct DashboardWidgetTypeSwitchPlan: Sendable, Hashable {
    public let widgetID: UUID
    public let fromType: DashboardWidgetType
    public let toType: DashboardWidgetType
    public let knownFieldsToRemove: [DashboardWidgetField]
    public let unknownFieldKeys: [String]

    public var requiresConfirmation: Bool {
        !knownFieldsToRemove.isEmpty || !unknownFieldKeys.isEmpty
    }

    public var hasUnknownFields: Bool {
        !unknownFieldKeys.isEmpty
    }

    public init(
        widgetID: UUID,
        fromType: DashboardWidgetType,
        toType: DashboardWidgetType,
        knownFieldsToRemove: [DashboardWidgetField],
        unknownFieldKeys: [String]
    ) {
        self.widgetID = widgetID
        self.fromType = fromType
        self.toType = toType
        self.knownFieldsToRemove = knownFieldsToRemove
        self.unknownFieldKeys = unknownFieldKeys
    }
}

/// Planned widget data-input mode switch disclosing exact populated fields that will be cleared.
public struct DashboardWidgetInputModeSwitchPlan: Sendable, Hashable {
    public let widgetID: UUID
    public let fromMode: DashboardWidgetInputMode
    public let toMode: DashboardWidgetInputMode
    public let fieldsToClear: [DashboardWidgetField]

    public var requiresConfirmation: Bool {
        !fieldsToClear.isEmpty
    }

    public init(
        widgetID: UUID,
        fromMode: DashboardWidgetInputMode,
        toMode: DashboardWidgetInputMode,
        fieldsToClear: [DashboardWidgetField]
    ) {
        self.widgetID = widgetID
        self.fromMode = fromMode
        self.toMode = toMode
        self.fieldsToClear = fieldsToClear
    }
}

/// Planned heatmap mode switch (`group` <-> `distribution`) disclosing populated fields to clear.
public struct DashboardHeatmapModeSwitchPlan: Sendable, Hashable {
    public let widgetID: UUID
    public let fromMode: DashboardHeatmapMode
    public let toMode: DashboardHeatmapMode
    public let fieldsToClear: [DashboardWidgetField]
    public let clearsNamedQueryWithAgg: Bool

    public var requiresConfirmation: Bool {
        !fieldsToClear.isEmpty
    }

    public init(
        widgetID: UUID,
        fromMode: DashboardHeatmapMode,
        toMode: DashboardHeatmapMode,
        fieldsToClear: [DashboardWidgetField],
        clearsNamedQueryWithAgg: Bool = false
    ) {
        self.widgetID = widgetID
        self.fromMode = fromMode
        self.toMode = toMode
        self.fieldsToClear = fieldsToClear
        self.clearsNamedQueryWithAgg = clearsNamedQueryWithAgg
    }
}

extension DashboardEditSession {
    // MARK: - Widget Type Switch Planning & Atomic Execution

    /// Computes which populated known fields would be removed and which unknown fields exist if
    /// `widgetID` switches to `targetType`. Returns `nil` for unsupported widgets or no-ops.
    public func planWidgetTypeSwitch(
        widgetID: UUID,
        to targetType: DashboardWidgetType
    ) -> DashboardWidgetTypeSwitchPlan? {
        guard let widget = widget(id: widgetID),
            let currentType = widget.kind.knownType,
            currentType != targetType
        else {
            return nil
        }

        let targetDescriptor = DashboardWidgetDescriptorMatrix.descriptor(for: targetType)
        let targetAllowed = targetDescriptor.allSupportedFields
        let populated = DashboardWidgetFieldCodec.populatedKnownFields(in: widget)
        let removed = populated.filter { field in
            isFieldIncompatible(
                field,
                in: widget,
                targetDescriptor: targetDescriptor,
                targetAllowed: targetAllowed
            )
        }

        return DashboardWidgetTypeSwitchPlan(
            widgetID: widgetID,
            fromType: currentType,
            toType: targetType,
            knownFieldsToRemove: removed,
            unknownFieldKeys: widget.unknownFields.keys.sorted()
        )
    }

    /// Atomically switches a recognized widget's type in one edit-session transaction while keeping
    /// its ephemeral UUID stable, clearing incompatible known fields, and applying the explicit
    /// unknown-field preservation policy.
    public func switchWidgetType(
        id widgetID: UUID,
        to targetType: DashboardWidgetType,
        unknownFieldsPolicy: DashboardUnknownFieldsTransitionPolicy = .preserveUnknown
    ) throws {
        guard let source = location(forWidgetID: widgetID) else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: "type")
            )
        }
        let existing = draft.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex]
        guard let currentType = existing.kind.knownType else {
            throw DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: existing.id,
                rawType: existing.rawType
            )
        }
        guard currentType != targetType else { return }

        let targetDescriptor = DashboardWidgetDescriptorMatrix.descriptor(for: targetType)
        let rebuilt = DashboardWidgetFieldCodec.rebuildWidget(
            existing,
            targetDescriptor: targetDescriptor,
            unknownFieldsPolicy: unknownFieldsPolicy,
            queries: draft.queries
        )

        var candidate = draft
        candidate.sections[source.sectionIndex].rows[source.rowIndex].widgets[source.widgetIndex] = rebuilt
        try commitCandidate(candidate, preferredSelection: .widget(widgetID))
    }

    // MARK: - Input-Mode Switch Planning & Atomic Execution

    /// Computes which populated fields would be discarded when switching `widgetID` to `targetMode`.
    public func planWidgetInputModeSwitch(
        widgetID: UUID,
        to targetMode: DashboardWidgetInputMode
    ) -> DashboardWidgetInputModeSwitchPlan? {
        guard let widget = widget(id: widgetID),
            widget.kind.knownType != nil
        else {
            return nil
        }
        let supportedModes = DashboardWidgetDescriptorMatrix.supportedInputModes(for: widget)
        guard supportedModes.contains(targetMode) else { return nil }
        let currentMode = DashboardWidgetDescriptorMatrix.activeInputMode(for: widget)
        guard currentMode != targetMode else { return nil }

        let targetAllowed = DashboardWidgetDescriptorMatrix.allowedFields(for: widget, inputMode: targetMode)
        let populated = DashboardWidgetFieldCodec.populatedKnownFields(in: widget)
        let fieldsToClear = populated.filter { field in
            if !targetAllowed.contains(field) { return true }
            if targetMode == .inlineLogs, field == .source, widget.source == .metrics { return true }
            if targetMode == .inlineMetrics, field == .source, widget.source == .logs { return true }
            return false
        }

        return DashboardWidgetInputModeSwitchPlan(
            widgetID: widgetID,
            fromMode: currentMode,
            toMode: targetMode,
            fieldsToClear: fieldsToClear
        )
    }

    /// Atomically switches a recognized widget's data-input mode in one transaction, clearing only
    /// fields incompatible with `targetMode` while preserving unknown raw keys verbatim.
    public func applyWidgetInputModeSwitch(
        id widgetID: UUID,
        to targetMode: DashboardWidgetInputMode
    ) throws {
        guard let existing = widget(id: widgetID),
            let widgetType = existing.kind.knownType
        else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: "source")
            )
        }
        let supportedModes = DashboardWidgetDescriptorMatrix.supportedInputModes(for: existing)
        guard supportedModes.contains(targetMode) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: widgetID, rawType: existing.rawType, field: "source"),
                reason: "input mode '\(targetMode.rawValue)' is not supported by \(widgetType.rawValue)."
            )
        }

        let targetAllowed = DashboardWidgetDescriptorMatrix.allowedFields(for: existing, inputMode: targetMode)
        try updateWidget(id: widgetID) { mutation in
            DashboardWidgetFieldCodec.clearDisallowedFields(in: &mutation, keeping: targetAllowed)
            switch targetMode {
            case .none:
                break
            case .namedQuery:
                mutation.setSource(nil)
                mutation.setMetric(nil)
                mutation.setFormula(nil)
            case .formula:
                mutation.setQuery(nil)
                mutation.setSource(nil)
                mutation.setMetric(nil)
                mutation.setGroupBy([])
            case .inlineMetrics:
                mutation.setQuery(nil)
                mutation.setFormula(nil)
                mutation.setSource(.metrics)
            case .inlineLogs:
                mutation.setQuery(nil)
                mutation.setFormula(nil)
                mutation.setMetric(nil)
                mutation.setSource(.logs)
            case .pairedQueries:
                mutation.setQuery(nil)
                mutation.setFormula(nil)
                mutation.setSource(nil)
                mutation.setMetric(nil)
            }
        }
    }

    private func isFieldIncompatible(
        _ field: DashboardWidgetField,
        in widget: DashboardWidgetDraft,
        targetDescriptor: DashboardWidgetDescriptor,
        targetAllowed: Set<DashboardWidgetField>
    ) -> Bool {
        if !targetAllowed.contains(field) { return true }
        if field == .aggregation, let agg = widget.aggregation {
            return !targetDescriptor.aggregationPolicy.allowedSingleAggregations.contains(agg)
        }
        if field == .query, let queryName = widget.query {
            if let namedQuery = draft.queries.first(where: { $0.name == queryName }) {
                return !targetDescriptor.namedQueryFilter.accepts(namedQuery)
            }
        }
        if field == .source, let source = widget.source {
            let mode: DashboardWidgetInputMode = source == .logs ? .inlineLogs : .inlineMetrics
            return !targetDescriptor.supportedInputModes.contains(mode)
        }
        if field == .compare && targetDescriptor.widgetType == .stat, let compare = widget.compare {
            return compare != .previousWindow
        }
        return false
    }

    // MARK: - Heatmap Mode Switch Planning & Atomic Execution

    /// Computes populated fields that would be cleared when switching a heatmap widget between
    /// `.group` and `.distribution` modes. Returns `nil` for non-heatmaps or no-op switches.
    public func planHeatmapModeSwitch(
        widgetID: UUID,
        to targetMode: DashboardHeatmapMode
    ) -> DashboardHeatmapModeSwitchPlan? {
        guard let widget = widget(id: widgetID),
            widget.kind.knownType == .heatmap
        else {
            return nil
        }
        let currentMode = widget.effectiveHeatmapMode
        guard currentMode != targetMode else {
            return nil
        }
        if targetMode == .group {
            return DashboardHeatmapModeSwitchPlan(
                widgetID: widgetID,
                fromMode: currentMode,
                toMode: .group,
                fieldsToClear: []
            )
        }

        let distributionAllowed: Set<DashboardWidgetField> = [
            .title, .span, .project, .range, .heatmapMode,
            .query, .source, .metric, .whereFilters, .groupBy, .top, .step, .unit,
        ]
        let populated = DashboardWidgetFieldCodec.populatedKnownFields(in: widget)
        var clearsQueryWithAgg = false
        var fieldsToClear: [DashboardWidgetField] = []
        for field in populated {
            if !distributionAllowed.contains(field) {
                fieldsToClear.append(field)
            } else if field == .query, let queryName = widget.query {
                let hasAgg = draft.queries.first(where: { $0.name == queryName })?.aggregation != nil
                if hasAgg {
                    clearsQueryWithAgg = true
                    fieldsToClear.append(.query)
                }
            }
        }
        return DashboardHeatmapModeSwitchPlan(
            widgetID: widgetID,
            fromMode: currentMode,
            toMode: .distribution,
            fieldsToClear: fieldsToClear,
            clearsNamedQueryWithAgg: clearsQueryWithAgg
        )
    }

    /// Atomically switches a heatmap widget's mode in one edit-session transaction.
    ///
    /// Switching to `.distribution` clears incompatible fields and seeds `step = "1m"` when neither
    /// the widget nor its retained named query already defines a `step`. Switching to `.group`
    /// sets `heatmapMode = nil` (canonical omission) while preserving shared metric/query fields.
    public func applyHeatmapModeSwitch(
        id widgetID: UUID,
        to targetMode: DashboardHeatmapMode
    ) throws {
        guard let existing = widget(id: widgetID),
            existing.kind.knownType == .heatmap
        else {
            throw DashboardEditError.entityNotFound(
                entity: .widget(id: widgetID, rawType: "unknown", field: "heatmap_mode")
            )
        }
        guard existing.effectiveHeatmapMode != targetMode else {
            return
        }

        if targetMode == .group {
            try updateWidget(id: widgetID) { mutation in
                mutation.setHeatmapMode(nil)
            }
            return
        }

        let distributionAllowed: Set<DashboardWidgetField> = [
            .title, .span, .project, .range, .heatmapMode,
            .query, .source, .metric, .whereFilters, .groupBy, .top, .step, .unit,
        ]
        let queries = draft.queries
        try updateWidget(id: widgetID) { mutation in
            mutation.setHeatmapMode(.distribution)
            DashboardWidgetFieldCodec.clearDisallowedFields(in: &mutation, keeping: distributionAllowed)
            var retainedQuery: DashboardNamedQueryDraft?
            if let queryName = mutation.widget.query {
                if let namedQuery = queries.first(where: { $0.name == queryName }) {
                    if namedQuery.aggregation != nil {
                        mutation.setQuery(nil)
                    } else {
                        retainedQuery = namedQuery
                    }
                }
            }
            let hasWidgetStep =
                !(mutation.widget.step?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
            let hasQueryStep =
                !(retainedQuery?.step?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
            if !hasWidgetStep && !hasQueryStep {
                mutation.setStep("1m")
            }
        }
    }
}
