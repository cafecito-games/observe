// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for the `log_stream` dashboard widget.
///
/// Consumes only runtime-owned ``DashboardLogStreamPresentation`` values; never opens, retains,
/// or restarts any SSE connection. Supports bounded row expansion, explicit `"limited to N newest"`
/// buffer disclosure, honest connection/reconnecting/failed/paused cues, and scoped Logs drill-down.
@MainActor
public struct DashboardLogStreamWidgetView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let presentation: DashboardLogStreamPresentation
    public let widgetTitle: String
    public let rowHeight: DashboardRowHeight
    public let onOpenScopedLogs: (() -> Void)?
    public let onOpenTrace: ((String) -> Void)?

    @State private var expandedOrder: [String] = []

    public init(
        presentation: DashboardLogStreamPresentation,
        widgetTitle: String = "Live logs",
        rowHeight: DashboardRowHeight = .tall,
        onOpenScopedLogs: (() -> Void)? = nil,
        onOpenTrace: ((String) -> Void)? = nil
    ) {
        self.presentation = presentation
        self.widgetTitle = widgetTitle
        self.rowHeight = rowHeight
        self.onOpenScopedLogs = onOpenScopedLogs
        self.onOpenTrace = onOpenTrace
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            if let bannerText = presentation.status.detailBannerText, !presentation.isEmpty {
                inlineStatusBanner(bannerText)
            }

            if presentation.isEmpty {
                emptyStreamContent
            } else {
                populatedRowsList
            }

            footerBar
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .onChange(of: presentation.rows.map(\.id)) { _, _ in
            let visibleIDs = Set(presentation.rows.map(\.id))
            expandedOrder = expandedOrder.filter { visibleIDs.contains($0) }
        }
    }

    @ViewBuilder
    private var emptyStreamContent: some View {
        switch presentation.status.phase {
        case .connecting:
            DashboardWidgetLoadingView(
                widgetTitle: widgetTitle,
                statusText: "Connecting to live log stream…"
            )
        case .failed(let message, let requiresReenrollment):
            DashboardWidgetFailureView(
                title: requiresReenrollment ? "Authentication required" : "Live stream disconnected",
                message: message,
                severity: .critical
            )
        case .reconnecting(let attempt, let retrySeconds):
            DashboardWidgetFailureView(
                title: "Reconnecting to live stream",
                message: "Attempt \(attempt), retrying in \(retrySeconds)s. No logs have arrived yet.",
                severity: .warning
            )
        case .paused:
            DashboardWidgetEmptyView(
                systemImage: "pause.circle.fill",
                title: "Live stream paused",
                subtitle: "Stream paused while inactive. Buffered logs will appear here when active."
            )
        case .idle:
            DashboardWidgetEmptyView(
                systemImage: "clock",
                title: "Stream idle",
                subtitle: "Waiting for live log stream to start."
            )
        case .connected:
            DashboardWidgetEmptyView(
                systemImage: "dot.radiowaves.left.and.right",
                title: "Listening for live logs",
                subtitle: "Connected. Matching logs will stream here (\(presentation.limitCaption.lowercased()))."
            )
        }
    }

    private var populatedRowsList: some View {
        let maxHeight = resolvedListMaxHeight
        return ScrollView(.vertical) {
            LazyVStack(alignment: .leading, spacing: 0) {
                ForEach(presentation.rows) { row in
                    let isExpanded = expandedOrder.contains(row.id)
                    logRowView(row: row, isExpanded: isExpanded)
                }
            }
        }
        .frame(maxHeight: maxHeight)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private var resolvedListMaxHeight: CGFloat {
        switch rowHeight {
        case .compact:
            return 140
        case .medium:
            return 220
        case .tall:
            return 320
        }
    }

    private func inlineStatusBanner(_ message: String) -> some View {
        let status = presentation.status
        return HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            if status.showsSpinner {
                ProgressView()
                    .controlSize(.mini)
                    .tint(status.severity == .neutral ? ObserveColors.accent : status.severity.color)
                    .accessibilityHidden(true)
            } else {
                Image(systemName: status.systemImage)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(status.severity == .neutral ? ObserveColors.textSecondary : status.severity.color)
                    .accessibilityHidden(true)
            }

            Text(message)
                .font(ObserveTypography.caption)
                .foregroundStyle(status.severity == .neutral ? ObserveColors.textSecondary : status.severity.color)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(status.severity == .neutral ? ObserveColors.surfaceControl : status.severity.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(
                    status.severity == .neutral ? ObserveColors.borderDefault : status.severity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        .accessibilityElement(children: .combine)
    }
}

extension DashboardLogStreamWidgetView {
    private func logRowView(row: DashboardLogStreamRow, isExpanded: Bool) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Button {
                expandedOrder = DashboardLogStreamPresentation.togglingExpanded(
                    rowID: row.id,
                    in: expandedOrder,
                    visibleRows: presentation.rows
                )
            } label: {
                rowSummaryContent(row: row, isExpanded: isExpanded)
                    .frame(
                        maxWidth: .infinity, minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading
                    )
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(row.accessibilityLabel)
            .accessibilityHint(isExpanded ? "Collapses log details" : "Expands full log message and attributes")

            if isExpanded {
                expandedRowDetail(row: row)
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(isExpanded ? ObserveColors.surfaceSelected : Color.clear)
        .overlay(alignment: .leading) {
            if isExpanded {
                Rectangle()
                    .fill(ObserveColors.accent)
                    .frame(width: 2)
            }
        }
        .overlay(alignment: .bottom) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
    }

    @ViewBuilder
    private func rowSummaryContent(row: DashboardLogStreamRow, isExpanded: Bool) -> some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                HStack(spacing: ObserveSpacing.xs) {
                    levelBadge(row: row)
                    Text(row.formattedTimestamp)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textMuted)
                    if let service = row.service {
                        serviceTag(service)
                    }
                }
                Text(row.message)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(isExpanded ? nil : 3)
                    .fixedSize(horizontal: false, vertical: true)
            }
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    Text(row.formattedTimestamp)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textMuted)
                        .fixedSize()

                    levelBadge(row: row)

                    if let service = row.service {
                        serviceTag(service)
                    }

                    Spacer(minLength: 0)

                    Image(systemName: isExpanded ? "chevron.up" : "chevron.down")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .accessibilityHidden(true)
                }

                Text(row.message)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(isExpanded ? nil : 2)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func levelBadge(row: DashboardLogStreamRow) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: row.levelSymbolName)
                .font(ObserveTypography.microLabel)
                .accessibilityHidden(true)
            Text(row.levelCode)
                .font(ObserveTypography.microLabel)
                .tracking(0.5)
        }
        .foregroundStyle(levelForegroundColor(for: row.level))
        .fixedSize()
    }

    private func serviceTag(_ service: String) -> some View {
        Text(service)
            .font(ObserveTypography.codeCompact)
            .foregroundStyle(ObserveColors.textSecondary)
            .lineLimit(1)
            .padding(.horizontal, ObserveSpacing.xs)
            .padding(.vertical, 1)
            .background(ObserveColors.surfaceControl)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous))
    }

    private func expandedRowDetail(row: DashboardLogStreamRow) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if !row.expandedAttributes.isEmpty {
                ObserveFlowLayout(horizontalSpacing: ObserveSpacing.xs, verticalSpacing: ObserveSpacing.xs) {
                    ForEach(row.expandedAttributes) { attribute in
                        Text("\(attribute.key)=\(attribute.value)")
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .padding(.horizontal, ObserveSpacing.xs)
                            .padding(.vertical, ObserveSpacing.xxs)
                            .background(ObserveColors.surfaceElevated)
                            .overlay(
                                RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
                            )
                            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous))
                    }
                }
            }

            if row.hiddenAttributeCount > 0 {
                Text("+\(row.hiddenAttributeCount) more attributes in Logs")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }

            if let traceID = row.traceID, let onOpenTrace {
                Button {
                    onOpenTrace(traceID)
                } label: {
                    HStack(spacing: ObserveSpacing.xs) {
                        Image(systemName: "point.3.connected.trianglepath.dotted")
                            .font(ObserveTypography.captionSemibold)
                            .accessibilityHidden(true)
                        Text("Open trace \(LogRecordDisplayHelper.abbreviatedTraceID(traceID))")
                            .font(ObserveTypography.captionSemibold)
                    }
                    .foregroundStyle(ObserveColors.accentText)
                    .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Open trace \(traceID)")
            }
        }
        .padding(.bottom, ObserveSpacing.xs)
    }

    private var footerBar: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            Text(presentation.limitCaption)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)

            if let onOpenScopedLogs {
                Button(action: onOpenScopedLogs) {
                    HStack(spacing: ObserveSpacing.xs) {
                        Text("Open Logs")
                            .font(ObserveTypography.captionSemibold)
                        Image(systemName: "arrow.up.right")
                            .font(ObserveTypography.microLabel)
                            .accessibilityHidden(true)
                    }
                    .foregroundStyle(ObserveColors.accentText)
                    .padding(.horizontal, ObserveSpacing.sm)
                    .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Open scoped Logs")
                .accessibilityHint("Opens Logs with this stream's active filters and time range.")
            }
        }
    }

    private func levelForegroundColor(for level: LogLevel) -> Color {
        switch level {
        case .fatal, .error:
            return ObserveColors.severityCritical
        case .warn:
            return ObserveColors.severityWarning
        case .info:
            return ObserveColors.accentText
        case .debug, .trace:
            return ObserveColors.textSecondary
        }
    }
}
