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

            Text("Drag onto the board, or tap to add")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textMuted)
                .fixedSize(horizontal: false, vertical: true)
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
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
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

    private func paletteTile(_ item: DashboardWidgetPaletteItem) -> some View {
        Button {
            _ = controller.tapAddPaletteWidget(item.widgetType)
        } label: {
            HStack(spacing: ObserveSpacing.sm) {
                Image(systemName: item.systemImage)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .frame(width: 20, alignment: .center)
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(item.title)
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .fixedSize(horizontal: false, vertical: true)

                    Text(item.subtitle)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textMuted)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: ObserveSpacing.xs)

                Image(systemName: "line.3.horizontal")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
                    .accessibilityHidden(true)
            }
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .frame(maxWidth: .infinity, minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        }
        .buttonStyle(.plain)
        .draggable(DashboardEditDragPayload.paletteWidget(item.widgetType)) {
            paletteDragPreview(item)
                .onAppear {
                    _ = controller.beginDrag(.paletteWidget(item.widgetType))
                }
        }
        .accessibilityLabel("Add \(item.title) widget")
        .accessibilityHint("Double tap to insert, or drag onto a row line target.")
        .accessibilityIdentifier("dashboard-palette-\(item.widgetType.rawValue)")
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

/// Default pinned board-variables footer displayed at the bottom of the widget palette, providing
/// a clean handoff slot for the board-variables inspector (#243).
@MainActor
public struct DashboardPaletteVariablesFooterView: View {
    public let session: DashboardEditSession
    public let onSelectVariable: ((UUID) -> Void)?
    public let onAddVariable: (() -> Void)?

    public init(
        session: DashboardEditSession,
        onSelectVariable: ((UUID) -> Void)? = nil,
        onAddVariable: (() -> Void)? = nil
    ) {
        self.session = session
        self.onSelectVariable = onSelectVariable
        self.onAddVariable = onAddVariable
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("VARIABLES")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityAddTraits(.isHeader)

            if session.draft.variables.isEmpty {
                Text("No board variables")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
            } else {
                ForEach(session.draft.variables) { variable in
                    Button {
                        if let onSelectVariable {
                            onSelectVariable(variable.id)
                        } else {
                            try? session.select(.variable(variable.id))
                        }
                    } label: {
                        HStack(spacing: ObserveSpacing.xs) {
                            Text("$\(variable.name)")
                                .font(ObserveTypography.code)
                                .foregroundStyle(ObserveColors.severityHealthy)
                                .lineLimit(1)
                            Spacer(minLength: ObserveSpacing.xs)
                            Text(variableSummary(variable))
                                .font(ObserveTypography.caption)
                                .foregroundStyle(ObserveColors.textMuted)
                        }
                        .padding(.vertical, ObserveSpacing.xxs)
                        .frame(
                            maxWidth: .infinity,
                            minHeight: 32,
                            alignment: .leading
                        )
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Variable \(variable.name), \(variableSummary(variable))")
                }
            }

            if let onAddVariable {
                Button(action: onAddVariable) {
                    Text("+ Add variable")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                        .frame(
                            maxWidth: .infinity,
                            minHeight: DashboardLayoutTokens.minimumTouchTarget,
                            alignment: .leading
                        )
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Add board variable")
            }
        }
        .padding(.horizontal, ObserveSpacing.xs)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("dashboard-palette-variables-footer")
    }

    private func variableSummary(_ variable: DashboardVariableDraft) -> String {
        if let from = variable.from {
            return from.rawValue
        }
        let count = variable.values.count
        return count == 1 ? "1 value" : "\(count) values"
    }
}
