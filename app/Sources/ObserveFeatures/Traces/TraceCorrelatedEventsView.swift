// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Correlated events screen rendered when a trace contains zero spans but at least one correlated event.
///
/// Omits waterfall-only chrome (time ruler, zoom controls bar, and service legend) while keeping
/// pull-to-refresh, correlated log navigation (when logs exist), and tap-through to Issue detail.
@MainActor
internal struct TraceCorrelatedEventsView: View {
    let waterfall: TraceWaterfall
    let referenceDate: Date
    let onSelectEvent: (TraceCorrelatedEvent) -> Void
    let onOpenLogs: () -> Void
    let onRefresh: () async -> Void

    init(
        waterfall: TraceWaterfall,
        referenceDate: Date = Date(),
        onSelectEvent: @escaping (TraceCorrelatedEvent) -> Void,
        onOpenLogs: @escaping () -> Void,
        onRefresh: @escaping () async -> Void
    ) {
        self.waterfall = waterfall
        self.referenceDate = referenceDate
        self.onSelectEvent = onSelectEvent
        self.onOpenLogs = onOpenLogs
        self.onRefresh = onRefresh
    }

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: ObserveSpacing.md) {
                TraceCorrelatedEventsHeaderView(
                    waterfall: waterfall,
                    onOpenLogs: onOpenLogs
                )

                ForEach(waterfall.correlatedEvents) { event in
                    TraceCorrelatedEventRowView(
                        event: event,
                        formattedTimestamp: TraceWaterfallBuilder.formatEventTimestamp(
                            event.timestamp,
                            relativeTo: referenceDate
                        ),
                        onSelect: { onSelectEvent(event) }
                    )
                }
            }
            .padding(.horizontal, TraceWaterfallLayout.horizontalInset)
            .padding(.top, ObserveSpacing.sm)
            .padding(.bottom, ObserveSpacing.lg)
        }
        .observeRefreshable {
            await onRefresh()
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
    }
}

/// Concise header for an events-only trace displaying trace ID, correlated event count, and an
/// optional action to open correlated trace logs when present.
@MainActor
private struct TraceCorrelatedEventsHeaderView: View {
    let waterfall: TraceWaterfall
    let onOpenLogs: () -> Void

    private var hasCriticalEvent: Bool {
        waterfall.correlatedEvents.contains { event in
            event.level == .error || event.level == .fatal
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text("Correlated events")
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            Text(TraceWaterfallBuilder.abbreviatedTraceID(waterfall.traceID))
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textMuted)

            ObserveFlowLayout(horizontalSpacing: ObserveSpacing.xs, verticalSpacing: ObserveSpacing.xs) {
                summaryPill(
                    text: TraceCorrelatedEventPresentation.eventCountLabel(waterfall.totalEventCount),
                    systemImage: hasCriticalEvent ? "exclamationmark.triangle.fill" : "bolt.fill",
                    isCritical: hasCriticalEvent
                )

                summaryPill(
                    text: "No spans",
                    systemImage: nil,
                    isCritical: false
                )
            }

            if waterfall.totalLogCount > 0 {
                Button(action: onOpenLogs) {
                    HStack(spacing: ObserveSpacing.sm) {
                        Image(systemName: "text.alignleft")
                            .font(ObserveTypography.captionSemibold)
                            .accessibilityHidden(true)

                        Text(TraceCorrelatedEventPresentation.viewTraceLogsTitle(logCount: waterfall.totalLogCount))
                            .font(ObserveTypography.bodySemibold)

                        Spacer(minLength: ObserveSpacing.xs)

                        Image(systemName: "chevron.right")
                            .font(ObserveTypography.captionSemibold)
                            .accessibilityHidden(true)
                    }
                    .foregroundStyle(ObserveColors.accentText)
                    .padding(.horizontal, ObserveSpacing.md)
                    .padding(.vertical, ObserveSpacing.sm)
                    .frame(minHeight: ObserveFilterMetrics.minimumTouchTarget)
                    .background(ObserveColors.accentSurface)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(ObserveColors.accentBorder, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(
                    "View trace logs, \(waterfall.totalLogCount) \(waterfall.totalLogCount == 1 ? "log" : "logs")"
                )
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func summaryPill(
        text: String,
        systemImage: String?,
        isCritical: Bool
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            if let systemImage {
                Image(systemName: systemImage)
                    .font(ObserveTypography.microLabel)
                    .accessibilityHidden(true)
            }
            Text(text)
                .font(ObserveTypography.captionSemibold)
        }
        .foregroundStyle(isCritical ? ObserveSeverity.critical.color : ObserveColors.textSecondary)
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(isCritical ? ObserveSeverity.critical.surfaceColor : ObserveColors.surfaceCard)
        .overlay(
            Capsule()
                .stroke(
                    isCritical ? ObserveSeverity.critical.borderColor : ObserveColors.borderDefault,
                    lineWidth: 1
                )
        )
        .clipShape(Capsule())
    }
}

/// Single correlated event card displaying level, timestamp, title, optional culprit/service, and
/// group identifier, tapping through to the correlated issue when a group ID is present.
@MainActor
private struct TraceCorrelatedEventRowView: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    let event: TraceCorrelatedEvent
    let formattedTimestamp: String
    let onSelect: () -> Void

    private var severity: ObserveSeverity {
        TraceCorrelatedEventPresentation.severity(for: event.level)
    }

    private var borderColor: Color {
        if severity == .critical {
            return colorSchemeContrast == .increased
                ? ObserveSeverity.critical.color
                : ObserveSeverity.critical.borderColor
        }
        return colorSchemeContrast == .increased ? ObserveColors.borderStrong : ObserveColors.borderDefault
    }

    private var secondaryMutedColor: Color {
        colorSchemeContrast == .increased ? ObserveColors.textSecondary : ObserveColors.textMuted
    }

    var body: some View {
        if event.canOpenIssue {
            Button(action: onSelect) {
                cardContent
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .combine)
            .accessibilityLabel(
                TraceCorrelatedEventPresentation.rowAccessibilityLabel(
                    for: event,
                    formattedTimestamp: formattedTimestamp
                )
            )
            .accessibilityHint("Opens correlated issue details")
            .accessibilityIdentifier("trace-correlated-event-row-\(event.eventID)")
        } else {
            cardContent
                .accessibilityElement(children: .combine)
                .accessibilityLabel(
                    TraceCorrelatedEventPresentation.rowAccessibilityLabel(
                        for: event,
                        formattedTimestamp: formattedTimestamp
                    )
                )
                .accessibilityIdentifier("trace-correlated-event-row-\(event.eventID)")
        }
    }

    private var cardContent: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            topMetadataRow

            Text(event.title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(dynamicTypeSize.isAccessibilitySize ? 5 : 3)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)

            if let culprit = event.culprit {
                Text(culprit)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }

            footerRow
        }
        .padding(ObserveSpacing.md)
        .frame(maxWidth: .infinity, minHeight: ObserveFilterMetrics.minimumTouchTarget, alignment: .leading)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(borderColor, lineWidth: ObserveFilterMetrics.borderWidth(for: colorSchemeContrast))
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .contentShape(Rectangle())
    }

    @ViewBuilder
    private var topMetadataRow: some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                levelBadge
                timestampLabel
            }
        } else {
            HStack(alignment: .center, spacing: ObserveSpacing.sm) {
                levelBadge
                Spacer(minLength: ObserveSpacing.xs)
                timestampLabel
            }
        }
    }

    private var levelBadge: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: TraceCorrelatedEventPresentation.levelIconSystemName(for: event.level))
                .font(ObserveTypography.microLabel)
                .accessibilityHidden(true)

            Text(TraceCorrelatedEventPresentation.levelBadgeLabel(for: event.level))
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
        }
        .foregroundStyle(severity.color)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(severity.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                .stroke(severity.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous))
    }

    private var timestampLabel: some View {
        Text(formattedTimestamp)
            .font(ObserveTypography.codeCompact)
            .monospacedDigit()
            .foregroundStyle(secondaryMutedColor)
            .lineLimit(1)
    }

    private var footerRow: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            if let service = event.service {
                Text(service)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }

            if event.canOpenIssue {
                Text("group \(TraceWaterfallBuilder.abbreviatedTraceID(event.groupID))")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(secondaryMutedColor)
                    .lineLimit(1)
            } else {
                Text("event \(TraceWaterfallBuilder.abbreviatedTraceID(event.eventID))")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(secondaryMutedColor)
                    .lineLimit(1)
            }

            Spacer(minLength: ObserveSpacing.xs)

            if event.canOpenIssue {
                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(secondaryMutedColor)
                    .accessibilityHidden(true)
            }
        }
    }
}
