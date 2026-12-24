// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Single expandable log row matching the Observe Logs mockup, revealing structured attribute pills
/// and working trace/issue navigation links when expanded.
@MainActor
internal struct LogRowView: View {
    private let record: LogRecord
    private let isExpanded: Bool
    private let fallbackScopeIssueGroupID: String?
    private let onToggleExpanded: () -> Void
    private let onTapAttribute: (String, String) -> Void
    private let onOpenTrace: (String) -> Void
    private let onOpenIssue: (String) -> Void

    internal init(
        record: LogRecord,
        isExpanded: Bool,
        fallbackScopeIssueGroupID: String?,
        onToggleExpanded: @escaping () -> Void,
        onTapAttribute: @escaping (String, String) -> Void,
        onOpenTrace: @escaping (String) -> Void,
        onOpenIssue: @escaping (String) -> Void
    ) {
        self.record = record
        self.isExpanded = isExpanded
        self.fallbackScopeIssueGroupID = fallbackScopeIssueGroupID
        self.onToggleExpanded = onToggleExpanded
        self.onTapAttribute = onTapAttribute
        self.onOpenTrace = onOpenTrace
        self.onOpenIssue = onOpenIssue
    }

    internal var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button(action: onToggleExpanded) {
                summaryRow
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint(isExpanded ? "Collapse log attributes" : "Expand log attributes")

            if isExpanded {
                expandedDetail
            }
        }
        .padding(.vertical, ObserveSpacing.sm)
        .padding(.horizontal, ObserveSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(isExpanded ? ObserveColors.surfaceSelected : Color.clear)
        .overlay(alignment: .leading) {
            if isExpanded {
                Rectangle()
                    .fill(ObserveColors.accent)
                    .frame(width: 2)
            }
        }
        .overlay(alignment: .top) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
    }

    private var summaryRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm + 1) {
            Text(LogRecordDisplayHelper.compactTimestamp(record.timestamp))
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textMuted)
                .fixedSize()

            Text(LogRecordDisplayHelper.shortLevelCode(for: record.level))
                .font(ObserveTypography.microLabel)
                .tracking(0.6)
                .foregroundStyle(levelColor)
                .fixedSize()

            bodyLine
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder
    private var bodyLine: some View {
        if let preview = LogRecordDisplayHelper.primaryInlineAttribute(for: record), !isExpanded {
            (Text(record.body)
                .foregroundStyle(ObserveColors.textPrimary)
                + Text(" \(preview.key)=\(preview.value)")
                .foregroundStyle(ObserveColors.textMuted))
                .font(ObserveTypography.code)
                .lineLimit(2)
        } else {
            Text(record.body)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var expandedDetail: some View {
        let attributes = LogRecordDisplayHelper.structuredAttributes(for: record)
        let resolvedIssueID = LogRecordDisplayHelper.resolvedIssueGroupID(
            for: record,
            fallbackScopeIssueGroupID: fallbackScopeIssueGroupID
        )

        return VStack(alignment: .leading, spacing: ObserveSpacing.sm + 1) {
            if !attributes.isEmpty {
                ObserveFlowLayout(horizontalSpacing: 5, verticalSpacing: 5) {
                    ForEach(attributes, id: \.key) { pair in
                        Button {
                            onTapAttribute(pair.key, pair.value)
                        } label: {
                            Text("\(pair.key)=\(pair.value)")
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textSecondary)
                                .padding(.horizontal, ObserveSpacing.sm - 1)
                                .padding(.vertical, ObserveSpacing.xs - 1)
                                .background(ObserveColors.surfaceElevated)
                                .overlay(
                                    RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                                )
                                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Filter by \(pair.key) equals \(pair.value)")
                    }
                }
            }

            if record.traceID != nil || resolvedIssueID != nil {
                HStack(spacing: ObserveSpacing.lg) {
                    if let traceID = record.traceID, !traceID.isEmpty {
                        Button {
                            onOpenTrace(traceID)
                        } label: {
                            Text("Open trace \(LogRecordDisplayHelper.abbreviatedTraceID(traceID))")
                                .font(ObserveTypography.captionSemibold)
                                .foregroundStyle(ObserveColors.accentText)
                        }
                        .buttonStyle(.plain)
                    }

                    if let issueID = resolvedIssueID {
                        Button {
                            onOpenIssue(issueID)
                        } label: {
                            Text("Open issue")
                                .font(ObserveTypography.captionSemibold)
                                .foregroundStyle(ObserveColors.accentText)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
        .padding(.top, ObserveSpacing.sm + 1)
        .padding(.leading, 44)
    }

    private var levelColor: Color {
        switch record.level {
        case .fatal,
            .error:
            return ObserveColors.severityCritical
        case .warn:
            return ObserveColors.severityWarning
        case .info:
            return ObserveColors.accentText
        case .debug,
            .trace:
            return ObserveColors.textSecondary
        }
    }
}
