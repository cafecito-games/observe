// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Renders the three independent correlation rows (matching logs, issue first seen in window,
/// and slowest trace) with independent loading, empty, loaded, and inline retryable error states.
@MainActor
internal struct AlertDetailCorrelationsSection: View {
    let store: AlertDetailStore
    let serverURL: URL?

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("CORRELATED IN THIS WINDOW")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .padding(.top, ObserveSpacing.xl)
                .padding(.bottom, ObserveSpacing.xs)

            VStack(spacing: 0) {
                logsCorrelationRow

                divider

                issueCorrelationRow

                divider

                traceCorrelationRow
            }
            .padding(.horizontal, ObserveSpacing.md)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }
    }

    private var divider: some View {
        Rectangle()
            .fill(ObserveColors.borderSubtle)
            .frame(height: 1)
    }

    @ViewBuilder
    private var logsCorrelationRow: some View {
        switch store.correlatedLogs {
        case .idle,
            .loading:
            loadingRow(title: "Loading matching logs…")
        case .failed(let error):
            failureRow(
                label: "Matching logs",
                error: error,
                onRetry: { store.triggerCorrelatedLogsRetry() }
            )
        case .loaded(let logs):
            interactiveRow(
                title: logs.title,
                subtitle: logs.subtitle,
                action: { store.openCorrelatedLogs() }
            )
        }
    }

    @ViewBuilder
    private var issueCorrelationRow: some View {
        switch store.correlatedIssue {
        case .idle,
            .loading:
            loadingRow(title: "Checking new issues…")
        case .failed(let error):
            failureRow(
                label: "Correlated issue",
                error: error,
                onRetry: { store.triggerCorrelatedIssueRetry() }
            )
        case .loaded(let maybeIssue):
            if let issue = maybeIssue {
                interactiveRow(
                    title: "New issue · \(issue.title)",
                    subtitle: issueSubtitle(for: issue),
                    action: { store.openCorrelatedIssue() }
                )
            } else {
                emptyRow(
                    title: "No new issues",
                    subtitle: "No issues first seen in this \(store.activeTimeRange.shortLabel) window"
                )
            }
        }
    }

    @ViewBuilder
    private var traceCorrelationRow: some View {
        switch store.slowestTrace {
        case .idle,
            .loading:
            loadingRow(title: "Finding slowest trace…")
        case .failed(let error):
            failureRow(
                label: "Slowest trace",
                error: error,
                onRetry: { store.triggerSlowestTraceRetry() }
            )
        case .loaded(let maybeTrace):
            if let trace = maybeTrace {
                interactiveRow(
                    title: trace.title(locale: store.locale),
                    subtitle: trace.subtitle,
                    action: { store.openSlowestTrace() }
                )
            } else {
                emptyRow(
                    title: "No traces recorded",
                    subtitle: "No transactions recorded in this \(store.activeTimeRange.shortLabel) window"
                )
            }
        }
    }

    private func issueSubtitle(for issue: IssueGroup) -> String {
        let formatter = DateFormatter()
        formatter.timeZone = store.timeZone
        formatter.locale = store.locale
        formatter.dateFormat = "HH:mm"
        let firstSeenLabel = formatter.string(from: issue.firstSeen)
        let origin = issue.culprit ?? issue.service ?? issue.projectID
        return "\(origin) · first seen \(firstSeenLabel)"
    }

    private func interactiveRow(
        title: String,
        subtitle: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            HStack(alignment: .center, spacing: ObserveSpacing.md) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(title)
                        .font(ObserveTypography.cardTitle)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                    Text(subtitle)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                }

                Spacer(minLength: ObserveSpacing.sm)

                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textMuted)
                    .accessibilityHidden(true)
            }
            .padding(.vertical, ObserveSpacing.md)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private func emptyRow(title: String, subtitle: String) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(title)
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
                Text(subtitle)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, ObserveSpacing.md)
        .accessibilityElement(children: .combine)
    }

    private func loadingRow(title: String) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            ProgressView()
                .controlSize(.small)
                .tint(ObserveColors.accent)
            Text(title)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
            Spacer(minLength: 0)
        }
        .padding(.vertical, ObserveSpacing.md)
        .accessibilityElement(children: .combine)
    }

    private func failureRow(
        label: String,
        error: ObserveError,
        onRetry: @escaping () -> Void
    ) -> some View {
        let guidance = error.presentationGuidance(serverURL: serverURL, context: .authenticatedRequest)
        return HStack(alignment: .center, spacing: ObserveSpacing.md) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text("\(label) unavailable")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(guidance.title)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(2)
            }

            Spacer(minLength: ObserveSpacing.xs)

            if guidance.isRetryable {
                Button("Retry", action: onRetry)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .buttonStyle(.plain)
            }
        }
        .padding(.vertical, ObserveSpacing.md)
    }
}
