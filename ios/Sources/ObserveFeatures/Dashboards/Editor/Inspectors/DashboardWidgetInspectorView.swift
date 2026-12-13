// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Declarative, descriptor-driven inspector covering all 23 recognized version-1 widget types.
///
/// Only fields permitted by ``DashboardWidgetDescriptorMatrix`` for the active widget type and
/// input mode are rendered. Destructive type and input-mode transitions disclose exact field
/// losses and commit atomically via `#236` ``DashboardEditSession``.
@MainActor
public struct DashboardWidgetInspectorView: View {
    public let session: DashboardEditSession
    public let widgetID: UUID
    public let focusedTarget: DashboardInspectorFieldTarget?
    public let serverDiagnostics: [DashboardInspectorDiagnostic]
    public let onResizeWidget: ((UUID) -> Void)?
    public let onSessionMutated: (() -> Void)?
    public let onUncommittedErrorChanged: ((String?) -> Void)?

    @State internal var rangeDraft: String = ""
    @State internal var rangeError: String?
    @State internal var stepDraft: String = ""
    @State internal var stepError: String?
    @State internal var freshnessDraft: String = ""
    @State internal var freshnessError: String?
    @State internal var comparePickerOption: TimeseriesComparePickerOption = .off
    @State internal var timeseriesCompareDraft: String = ""
    @State internal var timeseriesCompareError: String?
    @State internal var compareOffsetDraft: String = ""
    @State internal var compareOffsetError: String?
    @State internal var timeZoneDraft: String = ""
    @State internal var timeZoneError: String?
    @State internal var pendingTypeSwitch: DashboardWidgetTypeSwitchPlan?
    @State internal var pendingModeSwitch: DashboardWidgetInputModeSwitchPlan?
    @State internal var pendingHeatmapModeSwitch: DashboardHeatmapModeSwitchPlan?
    @State internal var uncommittedFieldErrors: [String: String] = [:]

    public init(
        session: DashboardEditSession,
        widgetID: UUID,
        focusedTarget: DashboardInspectorFieldTarget? = nil,
        serverDiagnostics: [DashboardInspectorDiagnostic] = [],
        onResizeWidget: ((UUID) -> Void)? = nil,
        onSessionMutated: (() -> Void)? = nil,
        onUncommittedErrorChanged: ((String?) -> Void)? = nil
    ) {
        self.session = session
        self.widgetID = widgetID
        self.focusedTarget = focusedTarget
        self.serverDiagnostics = serverDiagnostics
        self.onResizeWidget = onResizeWidget
        self.onSessionMutated = onSessionMutated
        self.onUncommittedErrorChanged = onUncommittedErrorChanged
    }

    public var body: some View {
        if let widget = session.widget(id: widgetID), let widgetType = widget.kind.knownType {
            inspectorContent(for: widget, widgetType: widgetType)
                .onAppear { syncDurationDrafts(for: widget) }
                .onChange(of: widget.id) { _, _ in
                    uncommittedFieldErrors.removeAll()
                    reportUncommittedError()
                    syncDurationDrafts(for: widget)
                }
                .onChange(of: widget.rawType) { _, _ in
                    syncDurationDrafts(for: widget)
                }
                .onChange(of: widget.heatmapMode) { _, _ in
                    syncDurationDrafts(for: widget)
                }
                .confirmationDialog(
                    "Switch Widget Type?",
                    isPresented: Binding(
                        get: { pendingTypeSwitch != nil },
                        set: { if !$0 { pendingTypeSwitch = nil } }
                    ),
                    titleVisibility: .visible
                ) {
                    typeSwitchDialogButtons
                } message: {
                    if let plan = pendingTypeSwitch {
                        Text(typeSwitchDisclosureMessage(for: plan))
                    }
                }
                .confirmationDialog(
                    "Switch Data Input Mode?",
                    isPresented: Binding(
                        get: { pendingModeSwitch != nil },
                        set: { if !$0 { pendingModeSwitch = nil } }
                    ),
                    titleVisibility: .visible
                ) {
                    modeSwitchDialogButtons
                } message: {
                    if let plan = pendingModeSwitch {
                        let labels = plan.fieldsToClear.map(\.displayName).joined(separator: ", ")
                        Text("Switching to \(plan.toMode.displayName) will clear: \(labels).")
                    }
                }
                .confirmationDialog(
                    "Switch to Distribution Heatmap?",
                    isPresented: Binding(
                        get: { pendingHeatmapModeSwitch != nil },
                        set: { if !$0 { pendingHeatmapModeSwitch = nil } }
                    ),
                    titleVisibility: .visible
                ) {
                    heatmapModeSwitchDialogButtons
                } message: {
                    if let plan = pendingHeatmapModeSwitch {
                        let labels = plan.fieldsToClear.map(\.displayName).joined(separator: ", ")
                        Text("Switching to Distribution mode will clear: \(labels).")
                    }
                }
        }
    }

    private func inspectorContent(
        for widget: DashboardWidgetDraft,
        widgetType: DashboardWidgetType
    ) -> some View {
        let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: widgetType)
        let referenceIndex = session.makeReferenceIndex()
        let inputMode = DashboardWidgetDescriptorMatrix.activeInputMode(for: widget)
        let allowedFields = DashboardWidgetDescriptorMatrix.allowedFields(
            for: widget,
            inputMode: inputMode,
            referencedQuerySource: resolvedNamedQuerySource(for: widget)
        )
        let localDiagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            widget,
            in: session.draft,
            referenceIndex: referenceIndex
        )
        let allDiagnostics = serverDiagnostics + localDiagnostics
        return inspectorSections(
            widget: widget,
            descriptor: descriptor,
            inputMode: inputMode,
            allowedFields: allowedFields,
            referenceIndex: referenceIndex,
            allDiagnostics: allDiagnostics
        )
    }
}

extension DashboardWidgetInspectorView {
    // swiftlint:disable:next function_parameter_count
    private func inspectorSections(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        inputMode: DashboardWidgetInputMode,
        allowedFields: Set<DashboardWidgetField>,
        referenceIndex: DashboardInspectorReferenceIndex,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            if DashboardWidgetDescriptorMatrix.needsDataSource(widget) {
                needsDataSourceBanner(for: descriptor)
            }
            generalSection(
                widget: widget,
                descriptor: descriptor,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
            inspectorTypeSpecificSections(
                InspectorSectionContext(
                    widget: widget,
                    widgetType: descriptor.widgetType,
                    descriptor: descriptor,
                    inputMode: inputMode,
                    allowedFields: allowedFields,
                    referenceIndex: referenceIndex,
                    allDiagnostics: allDiagnostics
                )
            )
            DashboardInspectorUnknownFieldsBanner(keys: widget.unknownFields.keys.sorted())
        }
    }

    @ViewBuilder
    internal var typeSwitchDialogButtons: some View {
        if let plan = pendingTypeSwitch {
            Button("Switch Widget Type", role: .destructive) {
                try? session.switchWidgetType(
                    id: plan.widgetID,
                    to: plan.toType,
                    unknownFieldsPolicy: .preserveUnknown
                )
                pendingTypeSwitch = nil
                onSessionMutated?()
            }
            if plan.hasUnknownFields {
                Button("Replace and discard unknown configuration", role: .destructive) {
                    try? session.switchWidgetType(
                        id: plan.widgetID,
                        to: plan.toType,
                        unknownFieldsPolicy: .discardUnknown
                    )
                    pendingTypeSwitch = nil
                    onSessionMutated?()
                }
            }
            Button("Cancel", role: .cancel) { pendingTypeSwitch = nil }
        }
    }

    @ViewBuilder
    internal var modeSwitchDialogButtons: some View {
        if let plan = pendingModeSwitch {
            Button("Switch and Clear Populated Fields", role: .destructive) {
                try? session.applyWidgetInputModeSwitch(id: plan.widgetID, to: plan.toMode)
                pendingModeSwitch = nil
                onSessionMutated?()
            }
            Button("Cancel", role: .cancel) { pendingModeSwitch = nil }
        }
    }

    @ViewBuilder
    internal var heatmapModeSwitchDialogButtons: some View {
        if let plan = pendingHeatmapModeSwitch {
            Button("Switch to Distribution and Clear", role: .destructive) {
                try? session.applyHeatmapModeSwitch(id: plan.widgetID, to: plan.toMode)
                pendingHeatmapModeSwitch = nil
                if let updated = session.widget(id: widgetID) {
                    syncDurationDrafts(for: updated)
                }
                onSessionMutated?()
            }
            Button("Cancel", role: .cancel) { pendingHeatmapModeSwitch = nil }
        }
    }

    // MARK: - Helpers

    internal func mutateWidget(_ mutate: (inout DashboardKnownWidgetMutation) throws -> Void) {
        try? session.updateWidget(id: widgetID, mutate)
        onSessionMutated?()
    }

    internal func isFocused(_ field: DashboardWidgetField) -> Bool {
        focusedTarget == .widgetField(id: widgetID, field: field)
    }

    internal func diagnostics(
        for field: DashboardWidgetField,
        in list: [DashboardInspectorDiagnostic]
    ) -> [DashboardInspectorDiagnostic] {
        list.filter { diag in
            guard let diagField = diag.field else { return false }
            return diagField == field.rawValue
                || diagField.hasPrefix("\(field.rawValue).")
                || diagField.hasPrefix("\(field.rawValue)[")
        }
    }

    internal func setUncommittedError(_ message: String?, for key: String) {
        if let message {
            uncommittedFieldErrors[key] = message
        } else {
            uncommittedFieldErrors.removeValue(forKey: key)
        }
        reportUncommittedError()
    }

    private func reportUncommittedError() {
        let firstError = uncommittedFieldErrors.keys.sorted().first.flatMap { uncommittedFieldErrors[$0] }
        onUncommittedErrorChanged?(firstError)
    }

    internal func requestTypeSwitch(to targetType: DashboardWidgetType) {
        guard let plan = session.planWidgetTypeSwitch(widgetID: widgetID, to: targetType) else { return }
        if plan.requiresConfirmation {
            pendingTypeSwitch = plan
        } else {
            try? session.switchWidgetType(
                id: widgetID,
                to: targetType,
                unknownFieldsPolicy: .preserveUnknown
            )
            onSessionMutated?()
        }
    }

    internal func requestInputModeSwitch(to targetMode: DashboardWidgetInputMode) {
        guard let plan = session.planWidgetInputModeSwitch(widgetID: widgetID, to: targetMode) else {
            return
        }
        if plan.requiresConfirmation {
            pendingModeSwitch = plan
        } else {
            try? session.applyWidgetInputModeSwitch(id: widgetID, to: targetMode)
            onSessionMutated?()
        }
    }

    internal func requestHeatmapModeSwitch(to targetMode: DashboardHeatmapMode) {
        guard let plan = session.planHeatmapModeSwitch(widgetID: widgetID, to: targetMode) else {
            return
        }
        if plan.requiresConfirmation {
            pendingHeatmapModeSwitch = plan
        } else {
            try? session.applyHeatmapModeSwitch(id: widgetID, to: targetMode)
            if let updated = session.widget(id: widgetID) {
                syncDurationDrafts(for: updated)
            }
            onSessionMutated?()
        }
    }

    internal func syncDurationDrafts(for widget: DashboardWidgetDraft) {
        rangeDraft = widget.range ?? ""
        rangeError = nil
        stepDraft = widget.step ?? ""
        stepError = nil
        freshnessDraft = widget.freshness ?? ""
        freshnessError = nil
        compareOffsetDraft = widget.compareOffset ?? ""
        compareOffsetError = nil
        let resolvedCompare = TimeseriesComparePickerOption.resolve(from: widget.compare)
        comparePickerOption = resolvedCompare.option
        timeseriesCompareDraft = resolvedCompare.customText
        timeseriesCompareError = nil
        timeZoneDraft = widget.timeZone ?? ""
        timeZoneError = nil
    }

    internal struct InspectorSectionContext {
        let widget: DashboardWidgetDraft
        let widgetType: DashboardWidgetType
        let descriptor: DashboardWidgetDescriptor
        let inputMode: DashboardWidgetInputMode
        let allowedFields: Set<DashboardWidgetField>
        let referenceIndex: DashboardInspectorReferenceIndex
        let allDiagnostics: [DashboardInspectorDiagnostic]
    }

    @ViewBuilder
    internal func inspectorTypeSpecificSections(_ context: InspectorSectionContext) -> some View {
        if context.descriptor.supportedInputModes != [.none] {
            dataInputSection(
                widget: context.widget,
                descriptor: context.descriptor,
                inputMode: context.inputMode,
                referenceIndex: context.referenceIndex,
                allDiagnostics: context.allDiagnostics
            )
        }
        if context.widgetType == .diagram {
            diagramSection(widget: context.widget, allDiagnostics: context.allDiagnostics)
        }
        if context.allowedFields.contains(.columns) || context.allowedFields.contains(.sort) {
            tableSection(widget: context.widget, allDiagnostics: context.allDiagnostics)
        }
        if context.widgetType == .funnel {
            funnelSection(widget: context.widget, allDiagnostics: context.allDiagnostics)
        }
        if hasAnyMetricOrChartControl(in: context.allowedFields) {
            metricAndChartSection(
                widget: context.widget,
                descriptor: context.descriptor,
                allowedFields: context.allowedFields,
                allDiagnostics: context.allDiagnostics
            )
        }
        if hasAnyOperationalOrNoteControl(in: context.allowedFields, inputMode: context.inputMode) {
            operationalAndNoteSection(
                widget: context.widget,
                descriptor: context.descriptor,
                allowedFields: context.allowedFields,
                allDiagnostics: context.allDiagnostics
            )
        }
    }

    internal func typeSwitchDisclosureMessage(for plan: DashboardWidgetTypeSwitchPlan) -> String {
        var parts: [String] = []
        if !plan.knownFieldsToRemove.isEmpty {
            let names = plan.knownFieldsToRemove.map(\.displayName).joined(separator: ", ")
            parts.append("Switching to \(plan.toType.rawValue) will remove: \(names).")
        }
        if plan.hasUnknownFields {
            let keys = plan.unknownFieldKeys.joined(separator: ", ")
            parts.append(
                "Unknown fields (\(keys)) will be preserved unless you choose "
                    + "'Replace and discard unknown configuration'."
            )
        }
        return parts.joined(separator: " ")
    }

    internal func resolvedNamedQuerySource(for widget: DashboardWidgetDraft) -> DashboardQuerySource? {
        guard let queryName = widget.query,
            let namedQuery = session.draft.queries.first(where: { $0.name == queryName })
        else {
            return nil
        }
        return namedQuery.source ?? .metrics
    }
}
