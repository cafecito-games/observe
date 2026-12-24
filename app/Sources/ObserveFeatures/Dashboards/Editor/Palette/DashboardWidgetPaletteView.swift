// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Searchable, grouped iPad edit-mode widget palette covering all 16 dashboard widget types with
/// tap-to-add, drag-to-add, and a pinned board-variables footer slot.
@MainActor
public struct DashboardWidgetPaletteView<VariablesFooter: View>: View {
    public let controller: DashboardCanvasEditController
    private let variablesFooter: VariablesFooter

    @State private var searchQuery: String = ""
    @State private var showAllWidgets: Bool = true
    @State private var paletteViewportHeight: CGFloat = 0
    @State private var paletteScrollPosition = ScrollPosition(edge: .top)
    @State private var paletteScrollGeometry: ScrollGeometry?

    public init(
        controller: DashboardCanvasEditController,
        @ViewBuilder variablesFooter: () -> VariablesFooter
    ) {
        self.controller = controller
        self.variablesFooter = variablesFooter()
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            paletteHeader
            searchField
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.bottom, ObserveSpacing.sm)

            ScrollView {
                paletteListContent
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.bottom, ObserveSpacing.md)
            }
            .scrollPosition($paletteScrollPosition)
            .onScrollGeometryChange(for: ScrollGeometry.self) { geometry in
                geometry
            } action: { _, newGeometry in
                paletteScrollGeometry = newGeometry
            }
            .onGeometryChange(for: CGFloat.self) { proxy in
                proxy.size.height
            } action: { newHeight in
                paletteViewportHeight = newHeight
            }
            .onDrop(
                of: [.json],
                delegate: DashboardDragAutoScrollDropDelegate(
                    controller: controller,
                    viewportHeight: paletteViewportHeight
                )
            )
            .task(id: controller.activeAutoScroll) {
                await runPaletteAutoScroll(direction: controller.activeAutoScroll)
            }

            Divider()
                .overlay(ObserveColors.borderSubtle)

            variablesFooter
                .padding(ObserveSpacing.sm)
        }
        .background(ObserveColors.backgroundSecondary)
    }

    private var paletteHeader: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text("ADD WIDGET")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityAddTraits(.isHeader)

            #if os(macOS)
                Text("Drag onto the board, or click to add")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
                    .fixedSize(horizontal: false, vertical: true)
            #else
                Text("Drag onto the board, or tap to add")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
                    .fixedSize(horizontal: false, vertical: true)
            #endif
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.top, ObserveSpacing.md)
        .padding(.bottom, ObserveSpacing.sm)
    }

    private var searchField: some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: "magnifyingglass")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)

            TextField("Filter widgets", text: $searchQuery)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textPrimary)
                .observePlainTextEntry()
                .accessibilityLabel("Search widget palette")

            if !searchQuery.isEmpty {
                Button {
                    searchQuery = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear widget search")
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    @ViewBuilder
    private var paletteListContent: some View {
        let trimmedQuery = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedQuery.isEmpty || showAllWidgets {
            let sections = DashboardWidgetPaletteCatalog.groupedSections(matching: trimmedQuery)
            if sections.isEmpty {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    Text("No matching widgets")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textSecondary)
                    Text("Try searching by widget name or type such as stat, line, logs, or note.")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textMuted)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(ObserveSpacing.sm)
            } else {
                LazyVStack(alignment: .leading, spacing: ObserveSpacing.md) {
                    ForEach(sections) { section in
                        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                            Text(section.group.title.uppercased())
                                .font(ObserveTypography.microLabel)
                                .tracking(ObserveTypography.sectionHeaderTracking)
                                .foregroundStyle(ObserveColors.textTertiary)
                                .padding(.horizontal, ObserveSpacing.xs)
                                .accessibilityAddTraits(.isHeader)

                            ForEach(section.items) { item in
                                paletteTile(item)
                            }
                        }
                    }
                }
            }
        } else {
            LazyVStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                ForEach(DashboardWidgetPaletteCatalog.featuredItems) { item in
                    paletteTile(item)
                }
                Button {
                    showAllWidgets = true
                } label: {
                    Text("Show all \(DashboardWidgetPaletteCatalog.allItems.count) →")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                        .frame(
                            maxWidth: .infinity,
                            minHeight: DashboardLayoutTokens.minimumTouchTarget,
                            alignment: .leading
                        )
                        .padding(.horizontal, ObserveSpacing.xs)
                }
                .buttonStyle(.plain)
            }
        }
    }
}

extension DashboardWidgetPaletteView {
    @ViewBuilder
    private func paletteTile(_ item: DashboardWidgetPaletteItem) -> some View {
        let availability = controller.session.addPaletteWidgetAvailability(item.widgetType)
        let tileButton = Button {
            _ = controller.tapAddPaletteWidget(item.widgetType)
        } label: {
            paletteTileContent(item: item, availability: availability)
        }
        .buttonStyle(.plain)
        .disabled(!availability.isEnabled)
        .id(item.id)
        .accessibilityLabel("Add \(item.title) widget")
        .accessibilityHint(
            availability.disabledReason ?? "Double tap to insert, or drag onto a row line target."
        )
        .accessibilityIdentifier("dashboard-palette-\(item.widgetType.rawValue)")

        if availability.isEnabled {
            tileButton.draggable(DashboardEditDragPayload.paletteWidget(item.widgetType)) {
                paletteDragPreview(item)
                    .onAppear {
                        _ = controller.beginDrag(.paletteWidget(item.widgetType))
                    }
            }
        } else {
            tileButton
        }
    }

    private func paletteTileContent(
        item: DashboardWidgetPaletteItem,
        availability: DashboardStructuralActionAvailability
    ) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: item.systemImage)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(
                    availability.isEnabled ? ObserveColors.accentText : ObserveColors.textMuted
                )
                .frame(width: 20, alignment: .center)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(item.title)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(
                        availability.isEnabled
                            ? ObserveColors.textPrimary : ObserveColors.textMuted
                    )
                    .fixedSize(horizontal: false, vertical: true)

                Text(availability.disabledReason ?? item.subtitle)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            }

            Spacer(minLength: ObserveSpacing.xs)

            if availability.isEnabled {
                Image(systemName: "line.3.horizontal")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
                    .accessibilityHidden(true)
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .frame(
            maxWidth: .infinity,
            minHeight: DashboardLayoutTokens.minimumTouchTarget,
            alignment: .leading
        )
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private func runPaletteAutoScroll(
        direction: DashboardDragAutoScrollDirection
    ) async {
        guard direction != .none else { return }
        while !Task.isCancelled && controller.activeAutoScroll == direction {
            guard let geometry = paletteScrollGeometry else { break }
            let liveOffsetY = max(0, geometry.contentOffset.y + geometry.contentInsets.top)
            guard
                let nextY = DashboardDragAutoScrollCalculator.nextScrollOffset(
                    currentOffsetY: liveOffsetY,
                    contentHeight: geometry.contentSize.height,
                    visibleHeight: geometry.visibleRect.height,
                    direction: direction
                )
            else {
                break
            }
            withAnimation(.linear(duration: 0.05)) {
                paletteScrollPosition.scrollTo(y: nextY)
            }
            try? await Task.sleep(for: .milliseconds(50))
        }
    }

    private func paletteDragPreview(_ item: DashboardWidgetPaletteItem) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: item.systemImage)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.accentText)
            Text(item.title)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.accentBorder, lineWidth: 1.5)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }
}

extension DashboardWidgetPaletteView where VariablesFooter == DashboardPaletteVariablesFooterView {
    /// Creates a widget palette with the default pinned board-variables footer slot wired to
    /// `controller.session.draft.variables`.
    public init(
        controller: DashboardCanvasEditController,
        onSelectVariable: ((UUID) -> Void)? = nil,
        onAddVariable: (() -> Void)? = nil
    ) {
        self.init(controller: controller) {
            DashboardPaletteVariablesFooterView(
                session: controller.session,
                onSelectVariable: onSelectVariable,
                onAddVariable: onAddVariable
            )
        }
    }
}
