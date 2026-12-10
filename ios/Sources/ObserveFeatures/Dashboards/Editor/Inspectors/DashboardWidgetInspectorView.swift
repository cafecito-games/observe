// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Declarative, descriptor-driven inspector covering all 16 recognized version-1 widget types.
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
    @State internal var pendingTypeSwitch: DashboardWidgetTypeSwitchPlan?
    @State internal var pendingModeSwitch: DashboardWidgetInputModeSwitchPlan?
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
        }
    }

    private func inspectorContent(
        for widget: DashboardWidgetDraft,
        widgetType: DashboardWidgetType
    ) -> some View {
        let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: widgetType)
        let referenceIndex = session.makeReferenceIndex()
        let inputMode = DashboardWidgetDescriptorMatrix.activeInputMode(for: widget)
        let allowedFields = descriptor.allowedFields(
            for: inputMode,
            referencedQuerySource: resolvedNamedQuerySource(for: widget)
        )
        let localDiagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            widget,
            in: session.draft,
            referenceIndex: referenceIndex
        )
        let allDiagnostics = serverDiagnostics + localDiagnostics

        return VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            if DashboardWidgetDescriptorMatrix.needsDataSource(widget) {
                needsDataSourceBanner(for: descriptor)
            }
            generalSection(
                widget: widget,
                descriptor: descriptor,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
            if descriptor.supportedInputModes != [.none] {
                dataInputSection(
                    widget: widget,
                    descriptor: descriptor,
                    inputMode: inputMode,
                    referenceIndex: referenceIndex,
                    allDiagnostics: allDiagnostics
                )
            }
            if hasAnyMetricOrChartControl(in: allowedFields) {
                metricAndChartSection(
                    widget: widget,
                    descriptor: descriptor,
                    allowedFields: allowedFields,
                    allDiagnostics: allDiagnostics
                )
            }
            if hasAnyOperationalOrNoteControl(in: allowedFields, inputMode: inputMode) {
                operationalAndNoteSection(
                    widget: widget,
                    descriptor: descriptor,
                    allowedFields: allowedFields,
                    allDiagnostics: allDiagnostics
                )
            }
            DashboardInspectorUnknownFieldsBanner(keys: widget.unknownFields.keys.sorted())
        }
    }

    @ViewBuilder
    private var typeSwitchDialogButtons: some View {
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
    private var modeSwitchDialogButtons: some View {
        if let plan = pendingModeSwitch {
            Button("Switch and Clear Populated Fields", role: .destructive) {
                try? session.applyWidgetInputModeSwitch(id: plan.widgetID, to: plan.toMode)
                pendingModeSwitch = nil
                onSessionMutated?()
            }
            Button("Cancel", role: .cancel) { pendingModeSwitch = nil }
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

    private func typeSwitchDisclosureMessage(for plan: DashboardWidgetTypeSwitchPlan) -> String {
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

    private func resolvedNamedQuerySource(for widget: DashboardWidgetDraft) -> DashboardQuerySource? {
        guard let queryName = widget.query,
            let namedQuery = session.draft.queries.first(where: { $0.name == queryName })
        else {
            return nil
        }
        return namedQuery.source ?? .metrics
    }

    internal func syncDurationDrafts(for widget: DashboardWidgetDraft) {
        rangeDraft = widget.range ?? ""
        rangeError = nil
        stepDraft = widget.step ?? ""
        stepError = nil
    }
}
