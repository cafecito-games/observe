// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Top header bar for the iPad dashboard edit-mode shell (`#245` / `#246` / `#247`), showing
/// board title, immutable storage identifier, source badge, Board/YAML tab switcher, changed-item
/// count, global local-issue count, Publish offline/auth status, Save on This iPad, Publish,
/// Discard, and Done.
@MainActor
public struct DashboardEditHeaderView: View {
    private struct PublishStatusBadge {
        let label: String
        let isCritical: Bool
        let error: ObserveError?
    }

    public let sceneController: DashboardEditSceneController
    public let context: DashboardActiveEditContext
    public let catalogPublishError: ObserveError?
    public let onDuplicateOnCall: () -> Void
    public let onReenroll: ((ObserveError) -> Void)?

    public init(
        sceneController: DashboardEditSceneController,
        context: DashboardActiveEditContext,
        catalogPublishError: ObserveError? = nil,
        onDuplicateOnCall: @escaping () -> Void,
        onReenroll: ((ObserveError) -> Void)? = nil
    ) {
        self.sceneController = sceneController
        self.context = context
        self.catalogPublishError = catalogPublishError
        self.onDuplicateOnCall = onDuplicateOnCall
        self.onReenroll = onReenroll
    }

    private var session: DashboardEditSession { context.session }
    private var commitController: DashboardCommitController { context.commitController }
    private var blockingIssueCount: Int { context.blockingLocalIssueCount }

    private var publishStatusBadge: PublishStatusBadge? {
        if let transport = commitController.publishTransportStatus {
            return PublishStatusBadge(
                label: transport.kind == .offline ? "Offline — Save Local only" : transport.title,
                isCritical: transport.requiresReenrollment,
                error: nil
            )
        }
        if let catalogPublishError {
            if catalogPublishError.requiresReenrollment {
                return PublishStatusBadge(
                    label: "Re-enrol required for Publish",
                    isCritical: true,
                    error: catalogPublishError
                )
            }
            if case .unreachable = catalogPublishError {
                return PublishStatusBadge(
                    label: "Offline — Save Local only",
                    isCritical: false,
                    error: catalogPublishError
                )
            }
        }
        return nil
    }

    public var body: some View {
        #if os(macOS)
            macOSStatusStrip
        #else
            iOSHeaderBar
        #endif
    }
}

extension DashboardEditHeaderView {
    #if os(macOS)
        @ViewBuilder
        private var macOSStatusStrip: some View {
            let hasBanners =
                blockingIssueCount > 0
                || publishStatusBadge != nil
                || commitController.lastSuccessBanner != nil
                || {
                    if case .failure = commitController.phase { return true }
                    return false
                }()
            if hasBanners {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    if blockingIssueCount > 0 {
                        HStack(spacing: ObserveSpacing.sm) {
                            localIssuePill
                            Spacer(minLength: 0)
                        }
                    }
                    if let status = publishStatusBadge {
                        publishTransportStatusBanner(status)
                    }
                    if let success = commitController.lastSuccessBanner {
                        successBanner(success)
                    }
                    if case .failure(let failure) = commitController.phase {
                        failureBanner(failure)
                    }
                }
                .padding(.horizontal, ObserveSpacing.lg)
                .padding(.vertical, ObserveSpacing.xs)
                .background(ObserveColors.surfaceCard)
                .overlay(alignment: .bottom) {
                    Divider().overlay(ObserveColors.borderSubtle)
                }
            }
        }
    #endif

    private var iOSHeaderBar: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .center, spacing: ObserveSpacing.sm) {
                titleCluster
                Spacer(minLength: ObserveSpacing.sm)
                controlsCluster
            }

            if let status = publishStatusBadge {
                publishTransportStatusBanner(status)
            }
            if let success = commitController.lastSuccessBanner {
                successBanner(success)
            }
            if case .failure(let failure) = commitController.phase {
                failureBanner(failure)
            }
        }
        .padding(.horizontal, ObserveSpacing.lg)
        .padding(.vertical, ObserveSpacing.sm)
        .background(ObserveColors.surfaceCard)
        .overlay(alignment: .bottom) {
            Divider().overlay(ObserveColors.borderSubtle)
        }
    }

    private var titleCluster: some View {
        let sourceLabel = session.origin.source.accessibilityLabel
        let revisionSuffix = session.baselineRevision.map { " · rev \($0)" } ?? ""
        return Button {
            sceneController.selectEntity(.board)
        } label: {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                HStack(spacing: ObserveSpacing.xs) {
                    Text(session.draft.title)
                        .font(ObserveTypography.detailTitle)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)

                    DashboardSourceBadge(source: session.origin.source)
                }

                Text("\(session.dashboardName) · v\(session.draft.version)\(revisionSuffix)")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Board \(session.draft.title), storage name \(session.dashboardName), \(sourceLabel)")
        .accessibilityHint("Selects board settings in the inspector")
    }

    private var controlsCluster: some View {
        HStack(spacing: ObserveSpacing.sm) {
            tabSwitcher
            changedCountPill
            if blockingIssueCount > 0 {
                localIssuePill
            }
            saveLocalButton
            publishButton
            discardButton
            doneButton
        }
    }

    private var tabSwitcher: some View {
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
        .frame(width: 148)
        .accessibilityLabel("Editor view mode")
        .accessibilityIdentifier("dashboard-edit-tab-switcher")
    }

    private var changedCountPill: some View {
        let dirty = session.isDirty
        let count = max(1, session.changedItemCount)
        return Text(dirty ? "\(count) UNSAVED" : "SAVED")
            .font(ObserveTypography.microLabel)
            .tracking(ObserveTypography.sectionHeaderTracking)
            .foregroundStyle(dirty ? ObserveColors.severityWarning : ObserveColors.textSecondary)
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(dirty ? ObserveColors.severityWarningSurface : ObserveColors.surfaceControl)
            .overlay(
                Capsule()
                    .stroke(
                        dirty ? ObserveColors.severityWarningBorder : ObserveColors.borderDefault,
                        lineWidth: 1
                    )
            )
            .clipShape(Capsule())
            .accessibilityLabel(dirty ? "\(count) unsaved changes" : "No unsaved changes")
            .accessibilityIdentifier("dashboard-edit-changed-count")
    }

    private var localIssuePill: some View {
        Button {
            sceneController.navigateToFirstIssue()
        } label: {
            Label(
                blockingIssueCount == 1 ? "1 Issue" : "\(blockingIssueCount) Issues",
                systemImage: "exclamationmark.octagon.fill"
            )
            .font(ObserveTypography.captionSemibold)
            .foregroundStyle(ObserveColors.severityCritical)
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(ObserveColors.severityCriticalSurface)
            .overlay(Capsule().stroke(ObserveColors.severityCriticalBorder, lineWidth: 1))
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(blockingIssueCount) local validation issues. Jump to first issue.")
        .accessibilityIdentifier("dashboard-edit-local-issue-count")
    }

    private var saveLocalButton: some View {
        Button("Save on This \(ObserveDeviceNoun.current)") {
            _ = commitController.saveLocal(uncommittedControlErrors: context.uncommittedControlErrors)
        }
        .font(ObserveTypography.captionSemibold)
        .buttonStyle(.bordered)
        .disabled(!context.canCommitLocally || commitController.phase.isBusy)
        .accessibilityIdentifier("dashboard-edit-save-local")
    }

    @ViewBuilder
    private var publishButton: some View {
        if commitController.isPublishSupportedForCurrentSource {
            Button {
                Task {
                    await commitController.beginPublish(
                        uncommittedControlErrors: context.uncommittedControlErrors
                    )
                }
            } label: {
                if commitController.phase == .runningDryRun {
                    ProgressView().controlSize(.mini)
                } else {
                    Text("Publish").font(ObserveTypography.captionSemibold)
                }
            }
            .buttonStyle(.bordered)
            .tint(ObserveColors.accent)
            .disabled(!context.canCommitLocally || commitController.phase.isBusy)
            .accessibilityIdentifier("dashboard-edit-publish")
        } else {
            Menu {
                Text(DashboardLifecycleValidation.onCallPublishBlockedMessage)
                Button("Duplicate On call…", action: onDuplicateOnCall)
            } label: {
                Label("Publish", systemImage: "lock")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textMuted)
            }
            .accessibilityLabel("Publish unavailable. \(DashboardLifecycleValidation.onCallPublishBlockedMessage)")
            .accessibilityIdentifier("dashboard-edit-publish-blocked")
        }
    }

    private var discardButton: some View {
        Button("Discard") { sceneController.requestDiscard() }
            .font(ObserveTypography.captionSemibold)
            .buttonStyle(.bordered)
            .disabled(commitController.phase.isBusy)
            .accessibilityIdentifier("dashboard-edit-discard")
    }

    private var doneButton: some View {
        Button("Done") { sceneController.requestDone() }
            .font(ObserveTypography.captionSemibold)
            .buttonStyle(.borderedProminent)
            .tint(ObserveColors.accent)
            .disabled(commitController.phase.isBusy)
            .accessibilityIdentifier("dashboard-edit-done")
    }
}

extension DashboardEditHeaderView {
    private func publishTransportStatusBanner(_ status: PublishStatusBadge) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: status.isCritical ? "exclamationmark.shield.fill" : "wifi.slash")
                .foregroundStyle(
                    status.isCritical ? ObserveColors.severityCritical : ObserveColors.severityWarning
                )
                .accessibilityHidden(true)
            Text(status.label)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
            Spacer(minLength: 0)
            if status.isCritical, let error = status.error, let onReenroll {
                Button("Re-enrol") { onReenroll(error) }
                    .font(ObserveTypography.captionSemibold)
                    .buttonStyle(.plain)
                    .foregroundStyle(ObserveColors.accentText)
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(
            status.isCritical ? ObserveColors.severityCriticalSurface : ObserveColors.severityWarningSurface
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm))
    }

    private func successBanner(_ success: DashboardCommitSuccess) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "checkmark.circle.fill")
                .foregroundStyle(ObserveColors.severityHealthy)
                .accessibilityHidden(true)
            Text(success.message)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
            Spacer(minLength: 0)
            Button("Dismiss") { commitController.clearSuccessBanner() }
                .font(ObserveTypography.caption)
                .buttonStyle(.plain)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.severityHealthySurface)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm))
    }

    private func failureBanner(_ failure: DashboardCommitFailure) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(ObserveColors.severityCritical)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(failure.title)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(failure.message)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            Spacer(minLength: 0)
            if failure.kind == .builtInPublishBlocked {
                Button("Duplicate…", action: onDuplicateOnCall)
                    .font(ObserveTypography.captionSemibold)
                    .buttonStyle(.bordered)
                    .controlSize(.mini)
            } else if failure.canSaveLocal && context.canCommitLocally {
                Button("Save on This \(ObserveDeviceNoun.current)") {
                    _ = commitController.saveLocal(uncommittedControlErrors: context.uncommittedControlErrors)
                }
                .font(ObserveTypography.captionSemibold)
                .buttonStyle(.bordered)
                .controlSize(.mini)
            }
            Button("Dismiss") { commitController.dismissModalOrBanner() }
                .font(ObserveTypography.caption)
                .buttonStyle(.plain)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.severityCriticalSurface)
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm))
    }
}
