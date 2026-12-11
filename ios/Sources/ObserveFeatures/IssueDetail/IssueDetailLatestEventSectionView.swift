// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Wrapping flow layout arranging tag chips across lines without clipping or manual width guessing.
internal struct IssueTagFlowLayout: Layout {
    var horizontalSpacing: CGFloat = ObserveSpacing.xs + 2
    var verticalSpacing: CGFloat = ObserveSpacing.xs + 2

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        let maxWidth = proposal.width ?? .greatestFiniteMagnitude
        let rows = computeRows(maxWidth: maxWidth, subviews: subviews)
        let totalHeight =
            rows.reduce(CGFloat.zero) { partial, row in
                partial + row.height
            } + CGFloat(max(0, rows.count - 1)) * verticalSpacing
        let resolvedWidth = proposal.width ?? rows.map(\.width).max() ?? 0
        return CGSize(width: resolvedWidth, height: totalHeight)
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        let rows = computeRows(maxWidth: bounds.width, subviews: subviews)
        var currentY = bounds.minY
        for row in rows {
            var currentX = bounds.minX
            for item in row.items {
                let size = item.size
                subviews[item.index].place(
                    at: CGPoint(x: currentX, y: currentY),
                    proposal: ProposedViewSize(size)
                )
                currentX += size.width + horizontalSpacing
            }
            currentY += row.height + verticalSpacing
        }
    }

    private func computeRows(maxWidth: CGFloat, subviews: Subviews) -> [FlowRow] {
        var rows: [FlowRow] = []
        var currentRow = FlowRow()

        for index in subviews.indices {
            let measured = subviews[index].sizeThatFits(
                ProposedViewSize(width: maxWidth.isFinite ? maxWidth : nil, height: nil)
            )
            let proposedWidth =
                currentRow.items.isEmpty
                ? measured.width
                : currentRow.width + horizontalSpacing + measured.width

            if !currentRow.items.isEmpty, proposedWidth > maxWidth {
                rows.append(currentRow)
                currentRow = FlowRow()
            }

            currentRow.append(index: index, size: measured, spacing: horizontalSpacing)
        }

        if !currentRow.items.isEmpty {
            rows.append(currentRow)
        }
        return rows
    }

    private struct FlowRow {
        var items: [(index: Int, size: CGSize)] = []
        var width: CGFloat = 0
        var height: CGFloat = 0

        mutating func append(index: Int, size: CGSize, spacing: CGFloat) {
            if !items.isEmpty {
                width += spacing
            }
            items.append((index: index, size: size))
            width += size.width
            height = max(height, size.height)
        }
    }
}

/// Latest-event tags, monospaced horizontally-scrollable exception & stack frames, and links out
/// to the event's trace and trace-scoped logs.
@MainActor
internal struct IssueDetailLatestEventSectionView: View {
    let latestEvent: EventRecord?
    let relativeTimestamp: String?
    let tags: [IssueEventTagChip]
    let exceptions: [IssueExceptionDisplayModel]
    let traceLinks: IssueDetailTraceLinks?
    let onOpenTrace: () -> Void
    let onOpenTraceLogs: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            Text(sectionTitle)
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)

            if latestEvent != nil {
                if !tags.isEmpty {
                    IssueDetailTagsView(tags: tags)
                }

                if !exceptions.isEmpty {
                    IssueDetailExceptionBlockView(exceptions: exceptions)
                }

                if let traceLinks {
                    IssueDetailLinksOutSectionView(
                        traceLinks: traceLinks,
                        onOpenTrace: onOpenTrace,
                        onOpenTraceLogs: onOpenTraceLogs
                    )
                }
            } else {
                ObserveEmptyStateView(
                    systemImage: "doc.text.magnifyingglass",
                    title: "No recent event details",
                    subtitle: "The server did not return an individual event payload for this issue group."
                )
                .frame(minHeight: 160)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var sectionTitle: String {
        if let relativeTimestamp {
            return "LATEST EVENT · \(relativeTimestamp.uppercased())"
        }
        return "LATEST EVENT"
    }
}

/// Wrapping key/value chip grid for the latest event's tags.
@MainActor
internal struct IssueDetailTagsView: View {
    let tags: [IssueEventTagChip]

    var body: some View {
        IssueTagFlowLayout {
            ForEach(tags) { chip in
                HStack(spacing: ObserveSpacing.xs) {
                    Text(chip.key)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textMuted)

                    Text(chip.value)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .padding(.horizontal, ObserveSpacing.sm + 1)
                .padding(.vertical, ObserveSpacing.xs + 1)
                .background(ObserveColors.surfaceCard)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(chip.key): \(chip.value)")
            }
        }
    }
}

/// Monospaced, horizontally scrollable exception and stack-frame code well.
///
/// Every exception header and stack frame uses `fixedSize(horizontal: true, vertical: false)`
/// inside a horizontal `ScrollView` so long module paths or function signatures are never
/// truncated into text that reads as a different frame.
@MainActor
internal struct IssueDetailExceptionBlockView: View {
    let exceptions: [IssueExceptionDisplayModel]

    var body: some View {
        ScrollView(.horizontal, showsIndicators: true) {
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                ForEach(exceptions) { exception in
                    VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                        exceptionHeader(for: exception)

                        ForEach(exception.frames) { frame in
                            frameLine(for: frame)
                        }
                    }
                }
            }
            .fixedSize(horizontal: true, vertical: false)
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.md)
            .textSelection(.enabled)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Exception and stack trace")
    }

    @ViewBuilder
    private func exceptionHeader(for exception: IssueExceptionDisplayModel) -> some View {
        switch (exception.typeName, exception.message) {
        case (let typeName?, let message?):
            (Text(typeName).foregroundStyle(ObserveColors.severityCritical)
                + Text(": \(message)").foregroundStyle(ObserveColors.textPrimary))
                .font(ObserveTypography.code)
                .fixedSize(horizontal: true, vertical: false)
        case (let typeName?, nil):
            Text(typeName)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.severityCritical)
                .fixedSize(horizontal: true, vertical: false)
        case (nil, let message?):
            Text(message)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .fixedSize(horizontal: true, vertical: false)
        case (nil, nil):
            EmptyView()
        }
    }

    private func frameLine(for frame: IssueStackFrameDisplayModel) -> some View {
        let baseColor = frame.isInApp ? ObserveColors.textSecondary : ObserveColors.textTertiary
        let locationColor = frame.isInApp ? ObserveColors.textPrimary : ObserveColors.textSecondary

        return Group {
            if let location = frame.locationText {
                Text("at \(frame.functionText) (")
                    .foregroundStyle(baseColor)
                    + Text(location)
                    .foregroundStyle(locationColor)
                    + Text(")")
                    .foregroundStyle(baseColor)
            } else {
                Text("at \(frame.functionText)")
                    .foregroundStyle(baseColor)
            }
        }
        .font(ObserveTypography.code)
        .fixedSize(horizontal: true, vertical: false)
    }
}

/// Trace and trace-scoped log drill-down rows, rendered only for collections confirmed present
/// in the latest event's trace bundle.
@MainActor
internal struct IssueDetailLinksOutSectionView: View {
    let traceLinks: IssueDetailTraceLinks
    let onOpenTrace: () -> Void
    let onOpenTraceLogs: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            if let openTraceRow = traceLinks.openTraceRow {
                linkRow(
                    title: openTraceRow.title,
                    subtitle: openTraceRow.subtitle,
                    action: onOpenTrace
                )
            }

            if traceLinks.openTraceRow != nil, traceLinks.traceLogsRow != nil {
                Rectangle()
                    .fill(ObserveColors.borderSubtle)
                    .frame(height: 1)
            }

            if let traceLogsRow = traceLinks.traceLogsRow {
                linkRow(
                    title: traceLogsRow.title,
                    subtitle: traceLogsRow.subtitle,
                    action: onOpenTraceLogs
                )
            }
        }
        .padding(.top, ObserveSpacing.xs)
    }

    private func linkRow(
        title: String,
        subtitle: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            HStack(spacing: ObserveSpacing.sm) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(title)
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textPrimary)

                    Text(subtitle)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textMuted)
                    .accessibilityHidden(true)
            }
            .padding(.vertical, ObserveSpacing.md)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(title), \(subtitle)")
    }
}
