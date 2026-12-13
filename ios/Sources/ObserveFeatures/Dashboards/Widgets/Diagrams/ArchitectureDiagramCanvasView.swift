// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Pure SwiftUI local architecture diagram canvas rendering nested Mermaid groups, elevated
/// service cards with local SF Symbol/text icons, structural junctions, orthogonal port edges,
/// and live metric/group-health overlays using exclusively semantic `ObserveColors` tokens.
@MainActor
public struct ArchitectureDiagramCanvasView: View {
    public let layout: ArchitectureLayout
    public let overlay: DashboardDiagramOverlayModel
    public let isInteractive: Bool
    public let onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?

    public init(
        layout: ArchitectureLayout,
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool = true,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)? = nil
    ) {
        self.layout = layout
        self.overlay = overlay
        self.isInteractive = isInteractive
        self.onSelectTarget = onSelectTarget
    }

    public var body: some View {
        ZStack(alignment: .topLeading) {
            Canvas { context, _ in
                drawGroupContainers(in: &context)
                drawEdges(in: &context)
                drawServiceCards(in: &context)
                drawJunctions(in: &context)
            }
            .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)

            if let title = layout.title {
                diagramTitleBanner(title)
            }

            groupHeaderLayer
            serviceOverlayLayer
            edgeOverlayLayer
        }
        .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(layout.accTitle ?? layout.title ?? "Architecture diagram")
        .accessibilityHint(layout.accDescr ?? "")
    }

    private func diagramTitleBanner(_ title: String) -> some View {
        Text(title)
            .font(ObserveTypography.sectionHeader)
            .foregroundStyle(ObserveColors.textPrimary)
            .lineLimit(1)
            .position(x: layout.canvasSize.width / 2, y: 20)
            .accessibilityAddTraits(.isHeader)
    }

    private var groupHeaderLayer: some View {
        ForEach(layout.groups) { group in
            let targetOverlay = overlay.overlaysByTarget[group.id]
            groupHeaderView(group: group, targetOverlay: targetOverlay)
        }
    }

    @ViewBuilder
    private func groupHeaderView(
        group: ArchitectureGroupLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let headerContent = HStack(spacing: ObserveSpacing.xs) {
            iconView(
                glyph: ArchitectureDiagramIconCatalog.resolve(icon: group.icon),
                size: 14,
                foreground: ObserveColors.textSecondary
            )
            Text(group.label)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)

            Spacer(minLength: ObserveSpacing.xs)

            if let targetOverlay {
                groupHealthCapsule(for: targetOverlay)
            }
        }
        .padding(.horizontal, 12)
        .frame(width: group.headerFrame.width, height: group.headerFrame.height)
        .position(x: group.headerFrame.midX, y: group.headerFrame.midY)

        if let targetOverlay, isInteractive, let onSelectTarget {
            Button {
                onSelectTarget(targetOverlay)
            } label: {
                headerContent
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(targetOverlay.accessibleStatusText)
            .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
        } else {
            headerContent
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(targetOverlay?.accessibleStatusText ?? "Group \(group.label)")
        }
    }

    private func groupHealthCapsule(for targetOverlay: DashboardDiagramTargetOverlay) -> some View {
        HStack(spacing: 4) {
            if targetOverlay.hasStaleData || targetOverlay.hasPartialData {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 8, weight: .bold))
            } else {
                Circle()
                    .fill(ArchitectureDiagramVisualStyle.statusDotColor(for: targetOverlay))
                    .frame(width: 6, height: 6)
            }
            Text(targetOverlay.primaryPillText)
                .font(ObserveTypography.codeCompact)
                .monospacedDigit()
                .lineLimit(1)
        }
        .foregroundStyle(ArchitectureDiagramVisualStyle.pillForegroundColor(for: targetOverlay))
        .padding(.horizontal, 7)
        .padding(.vertical, 2)
        .background(ArchitectureDiagramVisualStyle.pillBackgroundColor(for: targetOverlay), in: Capsule())
        .overlay(
            Capsule()
                .stroke(ArchitectureDiagramVisualStyle.pillBorderColor(for: targetOverlay), lineWidth: 1)
        )
    }

    private var serviceOverlayLayer: some View {
        ForEach(layout.services) { service in
            let targetOverlay = overlay.overlaysByTarget[service.id]
            serviceCardOverlayView(service: service, targetOverlay: targetOverlay)
        }
    }

    @ViewBuilder
    private func serviceCardOverlayView(
        service: ArchitectureServiceLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let glyph = ArchitectureDiagramIconCatalog.resolve(icon: service.icon, iconText: service.iconText)
        let cardContent = VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                if glyph != .none {
                    serviceIconTile(glyph: glyph)
                }
                Text(service.label)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
                Spacer(minLength: 0)
            }

            HStack {
                if let targetOverlay {
                    metricPill(for: targetOverlay)
                } else {
                    Text(service.id)
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .frame(height: 22)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .frame(width: service.frame.width, height: service.frame.height)
        .position(x: service.frame.midX, y: service.frame.midY)

        if let targetOverlay, isInteractive, let onSelectTarget {
            Button {
                onSelectTarget(targetOverlay)
            } label: {
                cardContent
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(targetOverlay.accessibleStatusText)
            .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
        } else {
            cardContent
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(targetOverlay?.accessibleStatusText ?? "Service \(service.label)")
        }
    }

    private func serviceIconTile(glyph: ArchitectureDiagramIconGlyph) -> some View {
        ZStack {
            RoundedRectangle(cornerRadius: 7, style: .continuous)
                .fill(ObserveColors.surfaceRecessed)
                .frame(width: 28, height: 28)
                .overlay(
                    RoundedRectangle(cornerRadius: 7, style: .continuous)
                        .stroke(ObserveColors.borderSubtle, lineWidth: 1)
                )
            iconView(glyph: glyph, size: 14, foreground: ObserveColors.accentText)
        }
    }

    @ViewBuilder
    private func iconView(
        glyph: ArchitectureDiagramIconGlyph,
        size: CGFloat,
        foreground: Color
    ) -> some View {
        switch glyph {
        case .symbol(let symbolName):
            Image(systemName: symbolName)
                .font(.system(size: size, weight: .semibold))
                .foregroundStyle(foreground)
                .accessibilityHidden(true)
        case .text(let text):
            Text(text)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(foreground)
                .lineLimit(1)
                .minimumScaleFactor(0.65)
                .accessibilityHidden(true)
        case .none:
            EmptyView()
        }
    }
}
