// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Presents the source-aware board lifecycle modal sheets (New Board, Duplicate, Delete Local,
/// Reset On call, and Published Delete) from the adaptive iPad shell (`#247`).
@MainActor
internal struct ObserveDashboardLifecycleModalsModifier: ViewModifier {
    let context: ObserveShellContext
    let router: AppRouter
    let splitViewVisibility: NavigationSplitViewVisibility

    private var editSceneController: DashboardEditSceneController {
        context.dashboardSession.editSceneController
    }

    func body(content: Content) -> some View {
        content
            .sheet(
                item: Binding(
                    get: { editSceneController.activeModal },
                    set: { next in
                        if next == nil {
                            editSceneController.dismissActiveModal()
                        }
                    }
                )
            ) { modal in
                modalView(for: modal)
            }
            .sheet(
                isPresented: Binding(
                    get: { editSceneController.lifecycleController.publishedDeletePhase != .idle },
                    set: { presented in
                        if !presented {
                            editSceneController.lifecycleController.cancelPendingDelete()
                        }
                    }
                )
            ) {
                DashboardPublishedDeleteSheet(
                    phase: editSceneController.lifecycleController.publishedDeletePhase,
                    onConfirmDelete: { confirmation in
                        let initialResetGeneration = router.resetGeneration
                        Task {
                            let deleted = await editSceneController.lifecycleController
                                .confirmPublishedDelete(confirmation)
                            if deleted, router.resetGeneration == initialResetGeneration {
                                router.reconcileSelectedDashboard(
                                    against: context.dashboardSession.catalogStore
                                )
                            }
                        }
                    },
                    onDismiss: {
                        editSceneController.lifecycleController.cancelPendingDelete()
                    }
                )
            }
    }

    @ViewBuilder
    private func modalView(for modal: DashboardEditSceneModal) -> some View {
        switch modal {
        case .createNewBoard:
            DashboardIdentityFormSheet(
                mode: .createNew,
                catalogEntries: context.dashboardSession.catalogStore.entries,
                onCancel: { editSceneController.dismissActiveModal() },
                onSubmit: { title, storageName, acknowledgedCollision in
                    try editSceneController.submitCreateNewBoard(
                        title: title,
                        storageName: storageName,
                        acknowledgedPublishedCollision: acknowledgedCollision,
                        router: router,
                        sidebarVisibility: splitViewVisibility
                    )
                }
            )
        case .duplicateBoard(let sourceEntry):
            DashboardIdentityFormSheet(
                mode: .duplicate(sourceEntry: sourceEntry),
                catalogEntries: context.dashboardSession.catalogStore.entries,
                onCancel: { editSceneController.dismissActiveModal() },
                onSubmit: { title, storageName, acknowledgedCollision in
                    try editSceneController.submitDuplicateBoard(
                        sourceEntry: sourceEntry,
                        newTitle: title,
                        newStorageName: storageName,
                        acknowledgedPublishedCollision: acknowledgedCollision,
                        router: router,
                        sidebarVisibility: splitViewVisibility
                    )
                }
            )
        case .deleteLocalBoard(let entry):
            deleteLocalConfirmationView(for: entry)
        case .resetOnCall(let entry):
            resetOnCallConfirmationView(for: entry)
        }
    }

    private func deleteLocalConfirmationView(for entry: DashboardCatalogEntry) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Label("Delete Local Dashboard?", systemImage: "trash")
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.severityCritical)
            Text(
                "Deletes '\(entry.title)' (\(entry.dashboardName)) from this \(ObserveDeviceNoun.current) only. "
                    + "Any published or built-in dashboard with the same name is untouched."
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textPrimary)
            Spacer(minLength: 0)
            #if !os(macOS)
                Button("Delete from This \(ObserveDeviceNoun.current)", role: .destructive) {
                    try? editSceneController.confirmDeleteLocalBoard(entry: entry, router: router)
                }
                .buttonStyle(.borderedProminent)
                .tint(ObserveColors.severityCritical)
                .frame(maxWidth: .infinity)
            #endif
        }
        .padding(.horizontal, 20)
        .padding(.bottom, ObserveSpacing.md)
        .observeSheetChrome(
            title: "Delete Local Board",
            cancellation: ObserveSheetAction("Cancel") { editSceneController.dismissActiveModal() },
            confirmation: macOSDestructiveAction("Delete from This \(ObserveDeviceNoun.current)") {
                try? editSceneController.confirmDeleteLocalBoard(entry: entry, router: router)
            }
        )
    }

    private func resetOnCallConfirmationView(for entry: DashboardCatalogEntry) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Label("Reset On call to Default?", systemImage: "arrow.counterclockwise")
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.severityWarning)
            Text(
                "Removes your device-only customization of built-in On call and restores "
                    + "the shipped layout. Published and ordinary local boards named 'on-call' "
                    + "will not be touched."
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textPrimary)
            Spacer(minLength: 0)
            #if !os(macOS)
                Button("Reset to Shipped Default", role: .destructive) {
                    try? editSceneController.confirmResetOnCallOverride(entry: entry)
                }
                .buttonStyle(.borderedProminent)
                .tint(ObserveColors.severityCritical)
                .frame(maxWidth: .infinity)
            #endif
        }
        .padding(.horizontal, 20)
        .padding(.bottom, ObserveSpacing.md)
        .observeSheetChrome(
            title: "Reset On call",
            cancellation: ObserveSheetAction("Cancel") { editSceneController.dismissActiveModal() },
            confirmation: macOSDestructiveAction("Reset to Shipped Default") {
                try? editSceneController.confirmResetOnCallOverride(entry: entry)
            }
        )
    }

    private func macOSDestructiveAction(
        _ title: String,
        action: @escaping @MainActor () -> Void
    ) -> ObserveSheetAction? {
        #if os(macOS)
            return ObserveSheetAction(title, role: .destructive, action: action)
        #else
            return nil
        #endif
    }
}

extension ObserveAdaptiveShellContentView {
    internal func dashboardsDestination(for route: DashboardRoute) -> AnyView {
        switch route {
        case .board(let boardID):
            return screenRegistry.makeDashboardViewer(boardID, context)
        case .alertDetail(let ruleID, let timeRange):
            return screenRegistry.makeAlertDetail(ruleID, timeRange, context)
        case .metricQuery(let scope):
            return screenRegistry.makeMetricsQuery(scope, context)
        }
    }

    internal func issuesDestination(for route: IssuesRoute) -> AnyView {
        switch route {
        case .issueDetail(let groupID, let timeRange):
            return screenRegistry.makeIssueDetail(groupID, timeRange, context)
        }
    }

    internal func logsDestination(for route: LogsRoute) -> AnyView {
        switch route {
        case .scoped(let scope):
            return screenRegistry.makeScopedLogs(scope, context)
        }
    }

    internal func metricsDestination(for route: MetricsRoute) -> AnyView {
        switch route {
        case .query(let scope):
            return screenRegistry.makeMetricsQuery(scope, context)
        }
    }

    internal func tracesDestination(for route: TracesRoute) -> AnyView {
        switch route {
        case .traceDetail(let traceID, let timeRange):
            return screenRegistry.makeTraceDetail(traceID, timeRange, context)
        case .scopedTraceDetail(let scope):
            return screenRegistry.makeScopedTraceDetail(scope, context)
        }
    }
}
