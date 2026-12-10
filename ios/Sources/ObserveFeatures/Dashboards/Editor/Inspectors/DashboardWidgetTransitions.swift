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
            let widgetType = widget.kind.knownType
        else {
            return nil
        }
        let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: widgetType)
        guard descriptor.supportedInputModes.contains(targetMode) else { return nil }
        let currentMode = DashboardWidgetDescriptorMatrix.activeInputMode(for: widget)
        guard currentMode != targetMode else { return nil }

        let targetAllowed = descriptor.allowedFields(for: targetMode)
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
        let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: widgetType)
        guard descriptor.supportedInputModes.contains(targetMode) else {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: widgetID, rawType: existing.rawType, field: "source"),
                reason: "input mode '\(targetMode.rawValue)' is not supported by \(widgetType.rawValue)."
            )
        }

        let targetAllowed = descriptor.allowedFields(for: targetMode)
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
        return false
    }
}
