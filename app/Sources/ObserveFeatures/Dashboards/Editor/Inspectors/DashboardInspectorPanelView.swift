// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Board-scoped inspector section selector shown when inspecting board-level entities.
public enum DashboardBoardInspectorTab: String, Sendable, Hashable, CaseIterable {
    case board
    case variables
    case queries
    case formulas

    public var displayName: String {
        switch self {
        case .board: return "Board"
        case .variables: return "Variables"
        case .queries: return "Queries"
        case .formulas: return "Formulas"
        }
    }
}

/// Persistent right-hand inspector shell unifying board, variable, named-query, named-formula,
/// type-specific widget, and unsupported-widget inspectors with `#240` server finding navigation
/// and Stage 3 live preview.
@MainActor
public struct DashboardInspectorPanelView: View {
    public let session: DashboardEditSession
    public let findingNavigator: DashboardValidationFindingNavigator
    public let previewController: DashboardLivePreviewController?
    public let serverURL: URL?
    public let onResizeWidget: ((UUID) -> Void)?
    public let onMoveUnsupportedWidget: ((UUID) -> Void)?
    public let onDuplicateUnsupportedWidget: ((UUID) -> Void)?
    public let onDeleteUnsupportedWidget: ((UUID) -> Void)?
    public let onUncommittedErrorChanged: ((DashboardEditSelection, String?) -> Void)?
    public let onCopyYAML: (() -> Void)?

    @State internal var boardTab: DashboardBoardInspectorTab = .board
    @State internal var uncommittedWidgetError: String?

    public init(
        session: DashboardEditSession,
        findingNavigator: DashboardValidationFindingNavigator,
        previewController: DashboardLivePreviewController? = nil,
        serverURL: URL? = nil,
        onResizeWidget: ((UUID) -> Void)? = nil,
        onMoveUnsupportedWidget: ((UUID) -> Void)? = nil,
        onDuplicateUnsupportedWidget: ((UUID) -> Void)? = nil,
        onDeleteUnsupportedWidget: ((UUID) -> Void)? = nil,
        onUncommittedErrorChanged: ((DashboardEditSelection, String?) -> Void)? = nil,
        onCopyYAML: (() -> Void)? = nil
    ) {
        self.session = session
        self.findingNavigator = findingNavigator
        self.previewController = previewController
        self.serverURL = serverURL
        self.onResizeWidget = onResizeWidget
        self.onMoveUnsupportedWidget = onMoveUnsupportedWidget
        self.onDuplicateUnsupportedWidget = onDuplicateUnsupportedWidget
        self.onDeleteUnsupportedWidget = onDeleteUnsupportedWidget
        self.onUncommittedErrorChanged = onUncommittedErrorChanged
        self.onCopyYAML = onCopyYAML
    }

    public var body: some View {
        GeometryReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                    if findingNavigator.hasFindings { serverFindingNavigationBar }
                    if isShowingBoardTabs { boardTabPicker }
                    selectedWidgetPreviewStrip
                    inspectorBody
                }
                .frame(width: max(0, proxy.size.width - ObserveSpacing.md * 2), alignment: .leading)
                .padding(ObserveSpacing.md)
            }
        }
        .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity)
        .background(ObserveColors.backgroundSecondary)
        .onAppear {
            syncBoardTabFromSelection()
            schedulePreviewIfNeeded()
        }
        .onChange(of: session.selection) { oldSelection, _ in
            if uncommittedWidgetError != nil {
                uncommittedWidgetError = nil
                onUncommittedErrorChanged?(oldSelection, nil)
            }
            syncBoardTabFromSelection()
            schedulePreviewIfNeeded()
        }
        .onChange(of: session.draft) { _, _ in
            findingNavigator.refreshMappings(against: session.draft)
            schedulePreviewIfNeeded()
        }
    }

    private var isShowingBoardTabs: Bool {
        switch session.selection {
        case .board, .variable, .namedQuery, .namedFormula:
            return true
        case .section, .row, .widget:
            return false
        }
    }

    private var boardTabPicker: some View {
        Picker("Inspector Section", selection: $boardTab) {
            ForEach(DashboardBoardInspectorTab.allCases, id: \.self) { Text($0.displayName).tag($0) }
        }
        .pickerStyle(.segmented)
        #if os(macOS)
            .labelsHidden().controlSize(.small)
        #endif
        .accessibilityLabel("Board inspector section")
    }

    @ViewBuilder
    private var selectedWidgetPreviewStrip: some View {
        if let previewContext = activePreviewContext() {
            DashboardWidgetLivePreviewView(
                controller: previewContext.controller,
                rowHeight: previewContext.rowHeight,
                serverURL: serverURL
            )
        }
    }

    private func activePreviewContext() -> (
        controller: DashboardLivePreviewController,
        rowHeight: DashboardRowHeight
    )? {
        guard case .widget(let widgetID) = session.selection,
            let previewController,
            let widget = session.widget(id: widgetID),
            widget.isConfigurable
        else {
            return nil
        }
        let rowHeight =
            session.location(forWidgetID: widgetID).map {
                session.draft.sections[$0.sectionIndex].rows[$0.rowIndex].height
            } ?? .medium
        return (previewController, rowHeight)
    }

    private var serverFindingNavigationBar: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "exclamationmark.octagon.fill")
                    .foregroundStyle(ObserveColors.severityCritical)
                    .accessibilityHidden(true)

                Text(findingNavigator.statusSummary ?? "Server Validation Errors")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.severityCritical)

                Spacer(minLength: 0)

                Button {
                    findingNavigator.navigatePrevious(in: session)
                } label: {
                    Image(systemName: "chevron.up")
                }
                .buttonStyle(.bordered)
                .controlSize(.mini)
                .accessibilityLabel("Previous validation error")

                Button {
                    findingNavigator.navigateNext(in: session)
                } label: {
                    Image(systemName: "chevron.down")
                }
                .buttonStyle(.bordered)
                .controlSize(.mini)
                .accessibilityLabel("Next validation error")
            }

            if let current = findingNavigator.currentFinding {
                Text(current.finding.formattedDescription)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)

                if !current.isRepresentedByControl {
                    HStack(spacing: ObserveSpacing.xs) {
                        Text("Raw field path: \(current.target.rawFieldKey)")
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                        Spacer(minLength: 0)
                        if let onCopyYAML {
                            Button("Copy YAML", action: onCopyYAML)
                                .font(ObserveTypography.captionSemibold)
                                .buttonStyle(.bordered)
                                .controlSize(.mini)
                        }
                    }
                }
            }
        }
        .padding(ObserveSpacing.sm)
        .background(
            ObserveColors.severityCriticalSurface,
            in: RoundedRectangle(cornerRadius: ObserveRadius.md)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.severityCriticalBorder, lineWidth: 1)
        )
    }

    @ViewBuilder
    private var inspectorBody: some View {
        let serverDiags = findingNavigator.serverDiagnostics(for: session.selection)
        let focused = findingNavigator.focusedTarget
        switch session.selection {
        case .board:
            boardTabBody(focused: focused, serverDiags: serverDiags)
        case .variable(let id) where boardTab == .variables:
            DashboardVariableInspectorView(
                session: session,
                selectedVariableID: id,
                focusedTarget: focused,
                serverDiagnostics: serverDiags,
                onSessionMutated: schedulePreviewIfNeeded
            )
        case .namedQuery(let id) where boardTab == .queries:
            DashboardNamedQueryInspectorView(
                session: session,
                selectedQueryID: id,
                focusedTarget: focused,
                serverDiagnostics: serverDiags,
                onSessionMutated: schedulePreviewIfNeeded
            )
        case .namedFormula(let id) where boardTab == .formulas:
            DashboardNamedFormulaInspectorView(
                session: session,
                selectedFormulaID: id,
                focusedTarget: focused,
                serverDiagnostics: serverDiags,
                onSessionMutated: schedulePreviewIfNeeded
            )
        case .variable, .namedQuery, .namedFormula:
            boardTabBody(focused: focused, serverDiags: serverDiags)
        case .widget(let widgetID):
            widgetInspectorBody(widgetID: widgetID, focused: focused, serverDiags: serverDiags)
        case .section(let sectionID):
            if let section = session.section(id: sectionID) { sectionSummaryCard(section) }
        case .row(let rowID):
            if let row = session.row(id: rowID) { rowSummaryCard(row) }
        }
    }
}

extension DashboardInspectorPanelView {
    @ViewBuilder
    internal func widgetInspectorBody(
        widgetID: UUID,
        focused: DashboardInspectorFieldTarget?,
        serverDiags: [DashboardInspectorDiagnostic]
    ) -> some View {
        if let widget = session.widget(id: widgetID) {
            if widget.isConfigurable {
                DashboardWidgetInspectorView(
                    session: session,
                    widgetID: widgetID,
                    focusedTarget: focused,
                    serverDiagnostics: serverDiags,
                    onResizeWidget: onResizeWidget,
                    onSessionMutated: schedulePreviewIfNeeded,
                    onUncommittedErrorChanged: { error in
                        uncommittedWidgetError = error
                        onUncommittedErrorChanged?(.widget(widgetID), error)
                        schedulePreviewIfNeeded()
                    }
                )
            } else {
                let resolvedSpan = session.location(forWidgetID: widgetID).flatMap { loc in
                    try? session.resolveEffectiveSpans(forRowID: loc.rowID)[loc.widgetIndex]
                }
                DashboardUnsupportedWidgetInspectorView(
                    summary: DashboardUnsupportedWidgetSummary(widget: widget, resolvedSpan: resolvedSpan),
                    canDelete: session.draft.widgetCount > 1,
                    onMove: onMoveUnsupportedWidget.map { callback in { callback(widgetID) } },
                    onDuplicate: {
                        if let callback = onDuplicateUnsupportedWidget {
                            callback(widgetID)
                        } else {
                            _ = try? session.duplicateWidgetIntoNewRow(id: widgetID)
                        }
                    },
                    onDelete: {
                        if let callback = onDeleteUnsupportedWidget {
                            callback(widgetID)
                        } else {
                            try? session.removeWidget(id: widgetID)
                        }
                    }
                )
            }
        }
    }

    @ViewBuilder
    internal func boardTabBody(
        focused: DashboardInspectorFieldTarget?,
        serverDiags: [DashboardInspectorDiagnostic]
    ) -> some View {
        switch boardTab {
        case .board:
            DashboardBoardInspectorView(
                session: session,
                focusedTarget: focused,
                serverDiagnostics: serverDiags,
                onSessionMutated: schedulePreviewIfNeeded
            )
        case .variables:
            DashboardVariableInspectorView(
                session: session,
                focusedTarget: focused,
                serverDiagnostics: serverDiags,
                onSessionMutated: schedulePreviewIfNeeded
            )
        case .queries:
            DashboardNamedQueryInspectorView(
                session: session,
                focusedTarget: focused,
                serverDiagnostics: serverDiags,
                onSessionMutated: schedulePreviewIfNeeded
            )
        case .formulas:
            DashboardNamedFormulaInspectorView(
                session: session,
                focusedTarget: focused,
                serverDiagnostics: serverDiags,
                onSessionMutated: schedulePreviewIfNeeded
            )
        }
    }

    internal func sectionSummaryCard(_ section: DashboardSectionDraft) -> some View {
        let titleBinding = Binding(
            get: { section.title },
            set: { try? session.updateSection(id: section.id, title: $0) }
        )
        let collapsedBinding = Binding(
            get: { section.collapsed },
            set: { try? session.updateSection(id: section.id, collapsed: $0) }
        )
        return DashboardInspectorSectionCard(title: "Section: \(section.sectionID)") {
            DashboardInspectorFieldRow(label: "Section Title") {
                TextField("Title", text: titleBinding)
                    .textFieldStyle(.roundedBorder)
                    .accessibilityLabel("Section title")
            }
            Toggle("Start collapsed", isOn: collapsedBinding).font(ObserveTypography.body)
            DashboardInspectorUnknownFieldsBanner(keys: section.unknownFields.keys.sorted())
        }
    }

    internal func rowSummaryCard(_ row: DashboardRowDraft) -> some View {
        let heightBinding = Binding(
            get: { row.height },
            set: { try? session.setRowHeight(rowID: row.id, height: $0) }
        )
        return DashboardInspectorSectionCard(title: "Row Layout") {
            Picker("Row Height", selection: heightBinding) {
                ForEach(DashboardRowHeight.allCases, id: \.self) { Text($0.rawValue.capitalized).tag($0) }
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Row height")
            DashboardInspectorUnknownFieldsBanner(keys: row.unknownFields.keys.sorted())
        }
    }

    internal func syncBoardTabFromSelection() {
        switch session.selection {
        case .board: boardTab = .board
        case .variable: boardTab = .variables
        case .namedQuery: boardTab = .queries
        case .namedFormula: boardTab = .formulas
        case .section, .row, .widget: break
        }
    }

    internal func schedulePreviewIfNeeded() {
        previewController?.schedulePreview(
            for: session,
            hasUncommittedLocalInputError: uncommittedWidgetError != nil,
            uncommittedErrorMessage: uncommittedWidgetError
        )
    }
}
