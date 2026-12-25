// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Detail workspace of the iPad three-pane dashboard edit shell (`#245`):
/// top edit header, center Board/YAML switcher, persistent right inspector with explicit
/// Board commit footer (`DashboardsEdit.html:249-260`), hardware keyboard commands, and
/// non-destructive Paste YAML, Publish/422/409, and Dirty-Exit sheets.
@MainActor
public struct DashboardEditWorkspaceView: View {
    public let sceneController: DashboardEditSceneController
    public let context: DashboardActiveEditContext
    public let shellContext: ObserveShellContext

    public init(
        sceneController: DashboardEditSceneController,
        context: DashboardActiveEditContext,
        shellContext: ObserveShellContext
    ) {
        self.sceneController = sceneController
        self.context = context
        self.shellContext = shellContext
    }

    internal var session: DashboardEditSession { context.session }
    internal var commitController: DashboardCommitController { context.commitController }

    public var body: some View {
        VStack(spacing: 0) {
            DashboardEditHeaderView(
                sceneController: sceneController,
                context: context,
                catalogPublishError: shellContext.dashboardSession.catalogStore.publishedRefreshError,
                onDuplicateOnCall: duplicateOnCallAction,
                onReenroll: { error in
                    shellContext.handleReenrollmentRequired(for: error)
                }
            )

            HStack(spacing: 0) {
                centerSurface
                    .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity)
                    .layoutPriority(1)
                    .clipped()

                Divider().overlay(ObserveColors.borderSubtle)

                persistentInspectorColumn
                    .frame(width: 310)
                    .frame(maxHeight: .infinity)
                    .clipped()
            }
        }
        .background(ObserveColors.backgroundPrimary)
        #if os(macOS)
            .navigationTitle(session.draft.title)
            .navigationSubtitle(macEditSubtitle)
            .toolbar {
                macEditToolbar
            }
        #endif
        .onChange(of: session.draft) { _, _ in
            context.previewController.scheduleBoardCanvasSync(for: session)
            sceneController.announceValidationCountIfChanged(in: context)
        }
        .onChange(of: session.selection) { _, newSelection in
            sceneController.announceSelection(newSelection, in: session)
        }
        #if !os(macOS)
            .background(editShellKeyboardShortcuts)
        #endif
        .modifier(
            DashboardEditWorkspaceSheetsModifier(
                sceneController: sceneController,
                context: context,
                shellContext: shellContext
            )
        )
    }
}

extension DashboardEditWorkspaceView {
    #if os(macOS)
        private var macEditSubtitle: String {
            guard session.isDirty else {
                return "Editing · No changes"
            }
            let count = max(1, session.changedItemCount)
            return count == 1 ? "Editing · 1 unsaved change" : "Editing · \(count) unsaved changes"
        }

        @ToolbarContentBuilder
        private var macEditToolbar: some ToolbarContent {
            ToolbarItem(placement: .principal) {
                Picker(
                    "Editor Surface",
                    selection: Binding(
                        get: { context.activeTab },
                        set: { sceneController.selectTab($0) }
                    )
                ) {
                    ForEach(DashboardEditTab.allCases) { tab in
                        Text(tab.title).tag(tab)
                    }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .frame(width: 160)
                .accessibilityLabel("Editor view mode")
                .accessibilityIdentifier("dashboard-edit-tab-switcher")
            }

            ToolbarItemGroup(placement: .primaryAction) {
                Button("Discard…") {
                    sceneController.requestDiscard()
                }
                .buttonStyle(.borderless)
                .foregroundStyle(.secondary)
                .disabled(commitController.phase.isBusy)
                .help("Discard Changes… (⌥⌘⌫)")
                .accessibilityIdentifier("dashboard-edit-discard")

                Button("Save on This \(ObserveDeviceNoun.current)") {
                    _ = commitController.saveLocal(
                        uncommittedControlErrors: context.uncommittedControlErrors
                    )
                }
                .buttonStyle(.bordered)
                .disabled(!context.canCommitLocally || commitController.phase.isBusy)
                .help("Save on This \(ObserveDeviceNoun.current) (⌘S)")
                .accessibilityIdentifier("dashboard-edit-save-local")

                if commitController.isPublishSupportedForCurrentSource {
                    Button {
                        Task {
                            await commitController.beginPublish(
                                uncommittedControlErrors: context.uncommittedControlErrors
                            )
                        }
                    } label: {
                        if commitController.phase == .runningDryRun {
                            ProgressView().controlSize(.small)
                        } else {
                            Text("Publish…")
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(ObserveColors.accent)
                    .disabled(!context.canCommitLocally || commitController.phase.isBusy)
                    .help("Publish… (⇧⌘P)")
                    .accessibilityIdentifier("dashboard-edit-publish")
                } else {
                    Menu {
                        Text(DashboardLifecycleValidation.onCallPublishBlockedMessage)
                        Button("Duplicate On call…", action: duplicateOnCallAction)
                    } label: {
                        Label("Publish…", systemImage: "lock")
                    }
                    .help(DashboardLifecycleValidation.onCallPublishBlockedMessage)
                    .accessibilityIdentifier("dashboard-edit-publish-blocked")
                }

                Button("Done") {
                    sceneController.requestDone()
                }
                .buttonStyle(.bordered)
                .disabled(commitController.phase.isBusy)
                .help("Done Editing (⌘⏎)")
                .accessibilityIdentifier("dashboard-edit-done")
            }
        }
    #endif

    @ViewBuilder
    private var centerSurface: some View {
        switch context.activeTab {
        case .board:
            DashboardEditCanvasView(
                controller: context.canvasController,
                preservedScrollOffsetY: Binding(
                    get: { context.canvasScrollOffsetY },
                    set: { context.canvasScrollOffsetY = $0 }
                ),
                onEscapePressed: {
                    _ = sceneController.handleCommand(
                        .escape,
                        widthMode: .regular,
                        selectedEntry: nil,
                        router: shellContext.router
                    )
                },
                widgetPreview: { widget in
                    DashboardEditCanvasWidgetPreviewView(
                        widget: widget,
                        session: session,
                        previewController: context.previewController,
                        serverURL: shellContext.activeServer.baseURL
                    )
                }
            )
        case .yaml:
            DashboardYAMLTabView(
                controller: context.yamlProjectionController,
                onRequestPasteYAML: { sceneController.openPasteYAMLSheet() },
                onReturnToBoard: { sceneController.selectTab(.board) }
            )
        }
    }

    private var persistentInspectorColumn: some View {
        VStack(spacing: 0) {
            DashboardInspectorPanelView(
                session: session,
                findingNavigator: context.findingNavigator,
                previewController: context.previewController,
                serverURL: shellContext.activeServer.baseURL,
                onUncommittedErrorChanged: { selection, message in
                    sceneController.setUncommittedControlError(message, for: selection)
                },
                onCopyYAML: {
                    context.yamlProjectionController.copyYAML()
                }
            )
            .frame(maxWidth: .infinity, maxHeight: .infinity)

            #if !os(macOS)
                Divider().overlay(ObserveColors.borderSubtle)

                inspectorCommitFooter
            #endif
        }
        .background(ObserveColors.backgroundSecondary)
    }

    private var inspectorCommitFooter: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            HStack(spacing: ObserveSpacing.xs) {
                Text("BOARD")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)
                Spacer(minLength: 0)
                DashboardSourceBadge(source: session.origin.source)
            }

            if commitController.isPublishSupportedForCurrentSource {
                Button {
                    Task {
                        await commitController.beginPublish(
                            uncommittedControlErrors: context.uncommittedControlErrors
                        )
                    }
                } label: {
                    Text(publishButtonTitle)
                        .font(ObserveTypography.bodySemibold)
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .tint(ObserveColors.accent)
                .disabled(!context.canCommitLocally || commitController.phase.isBusy)
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text(DashboardLifecycleValidation.onCallPublishBlockedMessage)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                    Button("Duplicate On call…", action: duplicateOnCallAction)
                        .font(ObserveTypography.captionSemibold)
                        .buttonStyle(.bordered)
                        .frame(maxWidth: .infinity)
                }
            }

            Button {
                _ = commitController.saveLocal(uncommittedControlErrors: context.uncommittedControlErrors)
            } label: {
                Text("Save on this \(ObserveDeviceNoun.current) only")
                    .font(ObserveTypography.bodySemibold)
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.bordered)
            .disabled(!context.canCommitLocally || commitController.phase.isBusy)
        }
        .padding(ObserveSpacing.md)
        .background(ObserveColors.backgroundSecondary)
    }

    private var publishButtonTitle: String {
        guard session.isDirty else { return "Publish to Server" }
        let count = max(1, session.changedItemCount)
        return count == 1 ? "Publish 1 change" : "Publish \(count) changes"
    }

    private func duplicateOnCallAction() {
        if let onCallEntry = shellContext.dashboardSession.catalogStore.builtInOnCallEntry {
            sceneController.requestDuplicateBoard(
                entry: onCallEntry,
                widthMode: .regular,
                router: shellContext.router,
                allowDuringActiveEditOfSameBoard: true
            )
        }
    }

    private var editShellKeyboardShortcuts: some View {
        Group {
            shortcutButton(.saveLocal, key: "s", modifiers: [.command])
            shortcutButton(.publish, key: "p", modifiers: [.command, .shift])
            shortcutButton(.done, key: .return, modifiers: [.command])
            shortcutButton(.discard, key: .delete, modifiers: [.command, .option])
            shortcutButton(.selectBoardTab, key: "1", modifiers: [.command])
            shortcutButton(.selectYAMLTab, key: "2", modifiers: [.command])
            shortcutButton(.selectNextEntity, key: .downArrow, modifiers: [.command, .option])
            shortcutButton(.selectPreviousEntity, key: .upArrow, modifiers: [.command, .option])
        }
        .opacity(0)
        .frame(width: 0, height: 0)
        .accessibilityHidden(true)
    }

    private func shortcutButton(
        _ command: DashboardEditShellCommand,
        key: KeyEquivalent,
        modifiers: EventModifiers
    ) -> some View {
        Button("") {
            _ = sceneController.handleCommand(
                command,
                widthMode: .regular,
                selectedEntry: nil,
                router: shellContext.router
            )
        }
        .keyboardShortcut(key, modifiers: modifiers)
    }
}
