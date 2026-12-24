// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

@testable import ObserveFeatures

#if canImport(UIKit)
    import UIKit
#endif

/// Appearance mode captured for each showcase board (`dark` and `light`).
internal enum ShowcaseAppearance: String, Sendable, CaseIterable {
    case dark
    case light

    var colorScheme: ColorScheme {
        switch self {
        case .dark:
            return .dark
        case .light:
            return .light
        }
    }

    #if canImport(UIKit)
        var userInterfaceStyle: UIUserInterfaceStyle {
            switch self {
            case .dark:
                return .dark
            case .light:
                return .light
            }
        }
    #endif
}

/// One widget placed in a showcase board together with its deterministic loaded payload.
internal struct ShowcaseWidgetEntry: Sendable {
    let widget: DashboardWidget
    let data: DashboardWidgetData?
    let annotationResults: [DashboardAnnotationRuntimeResult]
    let issueSparklines: [String: IssueSparklineState]
    let resolvedWindowOverride: DashboardAbsoluteWindow?
    let effectiveTimeRangeOverride: TimeRange?

    init(
        widget: DashboardWidget,
        data: DashboardWidgetData?,
        annotationResults: [DashboardAnnotationRuntimeResult] = [],
        issueSparklines: [String: IssueSparklineState] = [:],
        resolvedWindowOverride: DashboardAbsoluteWindow? = nil,
        effectiveTimeRangeOverride: TimeRange? = nil
    ) {
        self.widget = widget
        self.data = data
        self.annotationResults = annotationResults
        self.issueSparklines = issueSparklines
        self.resolvedWindowOverride = resolvedWindowOverride
        self.effectiveTimeRangeOverride = effectiveTimeRangeOverride
    }
}

/// One 12-column row of widgets inside a showcase board.
internal struct ShowcaseRow: Sendable {
    let height: DashboardRowHeight
    let minimumHeightOverride: CGFloat?
    let entries: [ShowcaseWidgetEntry]

    init(
        height: DashboardRowHeight,
        minimumHeightOverride: CGFloat? = nil,
        entries: [ShowcaseWidgetEntry]
    ) {
        self.height = height
        self.minimumHeightOverride = minimumHeightOverride
        self.entries = entries
    }
}

/// Complete deterministic showcase board rendered to `{slug}-{dark,light}.png`.
internal struct ShowcaseBoard: Sendable {
    let slug: String
    let eyebrow: String
    let title: String
    let subtitle: String
    let badgeText: String
    let canvasWidth: CGFloat
    let document: DashboardDocument
    let rows: [ShowcaseRow]
    let entriesByPosition: [DashboardWidgetPosition: ShowcaseWidgetEntry]

    var allEntries: [ShowcaseWidgetEntry] {
        rows.flatMap(\.entries)
    }

    var coveredWidgetTypes: Set<DashboardWidgetType> {
        Set(allEntries.compactMap(\.widget.kind.knownType))
    }

    init(
        slug: String,
        eyebrow: String,
        title: String,
        subtitle: String,
        badgeText: String,
        canvasWidth: CGFloat = 1_200,
        project: String = "observe-prod",
        range: String = "1h",
        queries: [String: DashboardNamedQuery] = [:],
        rows: [ShowcaseRow]
    ) {
        self.slug = slug
        self.eyebrow = eyebrow
        self.title = title
        self.subtitle = subtitle
        self.badgeText = badgeText
        self.canvasWidth = canvasWidth
        self.rows = rows

        let dashboardRows = rows.map { row in
            DashboardRow(height: row.height, widgets: row.entries.map(\.widget))
        }
        self.document = DashboardDocument(
            version: 1,
            dashboard: slug,
            title: title,
            project: project,
            range: range,
            queries: queries,
            sections: [
                DashboardSection(
                    id: slug,
                    title: title,
                    rows: dashboardRows
                )
            ]
        )

        var lookup: [DashboardWidgetPosition: ShowcaseWidgetEntry] = [:]
        for entry in rows.flatMap(\.entries) {
            lookup[entry.widget.position] = entry
        }
        self.entriesByPosition = lookup
    }

    func compilePlan(now: Date = ShowcaseTelemetryFactory.referenceNow) -> DashboardQueryPlan {
        DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            metricDiscovery: DashboardMetricDiscovery(),
            now: now
        )
    }
}

/// Renders one showcase widget card using the real ``DashboardWidgetCardShell`` and
/// ``DashboardWidgetRendererRegistry/allWidgets()``.
@MainActor
internal struct ShowcaseWidgetCardView: View {
    let entry: ShowcaseWidgetEntry
    let rowHeight: DashboardRowHeight
    let columnSpan: Int
    let document: DashboardDocument
    let plan: DashboardQueryPlan
    let registry: DashboardWidgetRendererRegistry

    var body: some View {
        let context = makeRenderContext()
        let registration = registry.registration(for: entry.widget.kind)
        let chrome = registration?.chrome?(context)
        let title = DashboardWidgetDisplayTitle.resolve(for: entry.widget)

        DashboardWidgetCardShell(
            title: title,
            subtitle: chrome?.subtitle,
            severity: chrome?.severity ?? .neutral,
            headerStatus: chrome?.headerStatus,
            accessibilityValueText: chrome?.accessibilityValue,
            accessibilityHintText: chrome?.accessibilityHint
        ) {
            if let registration {
                registration.makeBody(context)
            } else {
                DashboardWidgetEmptyView()
            }
        }
    }

    private func makeRenderContext() -> DashboardWidgetRenderContext {
        let widget = entry.widget
        let sparklines = entry.issueSparklines
        let window = entry.resolvedWindowOverride ?? plan.resolvedBoardWindow
        let timeRange = entry.effectiveTimeRangeOverride ?? plan.resolvedRange ?? .last1Hour

        return DashboardWidgetRenderContext(
            widget: widget,
            position: widget.position,
            rowHeight: rowHeight,
            columnSpan: columnSpan,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: plan,
            widgetPlan: plan.widgetPlan(at: widget.position),
            data: entry.data,
            annotationResults: entry.annotationResults,
            isRefreshing: false,
            lastSucceededAt: ShowcaseTelemetryFactory.referenceNow,
            effectiveTimeRange: timeRange,
            resolvedWindow: window,
            issueSparkline: { groupID in sparklines[groupID] },
            navigation: DashboardNavigationActions(),
            now: { ShowcaseTelemetryFactory.referenceNow }
        )
    }
}

/// Full-canvas SwiftUI composition rendering a showcase header and 12-column widget rows
/// over Observe's real semantic theme surface.
@MainActor
internal struct ShowcaseCanvasView: View {
    let board: ShowcaseBoard
    let plan: DashboardQueryPlan
    let registry: DashboardWidgetRendererRegistry

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
            headerBar

            VStack(alignment: .leading, spacing: DashboardLayoutTokens.rowSpacing) {
                ForEach(Array(board.rows.enumerated()), id: \.offset) { _, row in
                    rowView(row)
                }
            }
        }
        .padding(ObserveSpacing.xl)
        .frame(width: board.canvasWidth, alignment: .topLeading)
        .background(ObserveColors.backgroundPrimary)
    }

    private var headerBar: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(board.eyebrow.uppercased())
                    .font(ObserveTypography.microLabel)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.accentText)

                Text(board.title)
                    .font(ObserveTypography.screenTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Text(board.subtitle)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            Spacer(minLength: ObserveSpacing.md)

            HStack(spacing: ObserveSpacing.sm) {
                metaPill(text: "observe-prod", systemImage: "server.rack")
                metaPill(text: board.badgeText, systemImage: "clock")
            }
        }
        .padding(.bottom, ObserveSpacing.xs)
    }

    private func metaPill(text: String, systemImage: String) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: systemImage)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)
            Text(text)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textSecondary)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceCard)
        .overlay(
            Capsule()
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(Capsule())
    }

    private func rowView(_ row: ShowcaseRow) -> some View {
        let minimumHeight =
            row.minimumHeightOverride
            ?? DashboardLayoutTokens.minimumHeight(for: row.height, mode: .viewer)
        let placements = computePlacements(for: row.entries)

        return DashboardRowGridLayout(
            columnCount: DashboardLayoutTokens.columnCount,
            columnSpacing: DashboardLayoutTokens.columnSpacing,
            minimumRowHeight: minimumHeight
        ) {
            ForEach(Array(zip(row.entries, placements).enumerated()), id: \.offset) { _, pair in
                let (entry, placement) = pair
                ShowcaseWidgetCardView(
                    entry: entry,
                    rowHeight: row.height,
                    columnSpan: placement.columnSpan,
                    document: board.document,
                    plan: plan,
                    registry: registry
                )
                .dashboardSlotPlacement(
                    columnStart: placement.columnStart,
                    columnSpan: placement.columnSpan
                )
            }
        }
    }

    private func computePlacements(for entries: [ShowcaseWidgetEntry]) -> [DashboardSlotPlacement] {
        guard !entries.isEmpty else {
            return []
        }
        let fallbackSpan = max(1, DashboardLayoutTokens.columnCount / entries.count)
        var cursor = 0
        return entries.map { entry in
            let span = entry.widget.span ?? fallbackSpan
            let placement = DashboardSlotPlacement(columnStart: cursor, columnSpan: span)
            cursor += span
            return placement
        }
    }
}
