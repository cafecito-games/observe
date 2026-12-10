// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Server-backed wildcard preview section embedded in ``LogFilterComposeView`` when the `matches`
/// operator is selected.
@MainActor
internal struct LogFilterWildcardPreviewSection: View {
    let preview: LogWildcardPreviewState
    let pattern: String
    let onRetry: () -> Void
    let onReenroll: (ObserveError) -> Void

    var body: some View {
        Section {
            if pattern.isEmpty {
                Text("Type a pattern such as uzir-* to preview concrete matching values from this window.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .listRowBackground(ObserveColors.surfaceCard)
            } else if preview.validationError != nil {
                Text("Fix the pattern syntax above to preview concrete matches.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .listRowBackground(ObserveColors.surfaceCard)
            } else {
                previewBody
            }
        } header: {
            HStack {
                Text("Matching Values Preview")
                Spacer()
                if preview.status == .loading {
                    ProgressView().controlSize(.mini)
                }
            }
        }
    }

    @ViewBuilder
    private var previewBody: some View {
        switch preview.status {
        case .idle:
            EmptyView()

        case .loading where preview.matchedField == nil:
            HStack(spacing: ObserveSpacing.sm) {
                ProgressView().controlSize(.small)
                Text("Checking matching values…")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            .listRowBackground(ObserveColors.surfaceCard)

        case .unsupportedServer(let message):
            Text(message)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveSeverity.warning.color)
                .listRowBackground(ObserveSeverity.warning.surfaceColor)

        case .failed(let error):
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text(error.localizedDescription)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveSeverity.critical.color)
                HStack(spacing: ObserveSpacing.md) {
                    Button("Retry preview", action: onRetry)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)

                    if error.requiresReenrollment {
                        Button("Re-enrol") { onReenroll(error) }
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveSeverity.critical.color)
                    }
                }
            }
            .listRowBackground(ObserveSeverity.critical.surfaceColor)

        case .loaded, .loading:
            resolvedMatchesContent
        }
    }

    @ViewBuilder
    private var resolvedMatchesContent: some View {
        if preview.isStale {
            Text("Updating preview matches… Previous counts may be stale.")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .listRowBackground(ObserveColors.surfaceControl)
        }

        if preview.matchedValues.isEmpty {
            let noMatchMessage =
                "No concrete values matched \"\(pattern)\" in this window. "
                + "You can still apply this filter to match incoming logs."
            Text(noMatchMessage)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .listRowBackground(ObserveColors.surfaceCard)
        } else {
            Text(matchSummaryLine)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.accentText)
                .listRowBackground(ObserveColors.surfaceCard)

            ForEach(preview.matchedValues) { item in
                ObserveFilterRow(
                    title: item.value,
                    countText: "\(item.count)",
                    accessory: .none,
                    accessibilityLabel: "Matched value \(item.value), \(item.count) logs"
                )
                .listRowBackground(ObserveColors.surfaceCard)
            }

            if preview.valuesTruncated {
                Text("Additional values matched beyond the preview limit.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .listRowBackground(ObserveColors.surfaceControl)
            }
        }
    }

    private var matchSummaryLine: String {
        let valueCount = preview.matchedValues.count
        let valueWord = valueCount == 1 ? "value" : "values"
        let logWord = preview.totalMatchingLogs == 1 ? "log" : "logs"
        return "\(valueCount) matching \(valueWord) · \(preview.totalMatchingLogs) \(logWord)"
    }
}
