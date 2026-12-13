// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetPaletteCatalog {
    /// Featured items surfaced in collapsed palette mode before expanding all widget types.
    public static var featuredItems: [DashboardWidgetPaletteItem] {
        allItems.filter(\.isFeatured)
    }

    /// Returns the palette metadata entry for a recognized version-1 widget type.
    public static func item(for widgetType: DashboardWidgetType) -> DashboardWidgetPaletteItem {
        allItems.first { $0.widgetType == widgetType }
            ?? DashboardWidgetPaletteItem(
                widgetType: widgetType,
                title: widgetType.rawValue,
                subtitle: "",
                systemImage: "square.grid.2x2",
                group: .operationalAndStreams,
                keywords: [],
                requiresQueryConfiguration: false,
                isFeatured: false
            )
    }

    /// Returns matching palette items grouped in canonical category order.
    public static func groupedSections(matching searchQuery: String = "") -> [DashboardWidgetPaletteSection] {
        DashboardWidgetPaletteGroup.allCases.compactMap { group in
            let matches = allItems.filter { $0.group == group && $0.matches(searchQuery: searchQuery) }
            return matches.isEmpty ? nil : DashboardWidgetPaletteSection(group: group, items: matches)
        }
    }

    /// Resolves a concise display title for a mutable ``DashboardWidgetDraft``, matching
    /// ``DashboardWidgetDisplayTitle`` conventions.
    public static func displayTitle(for widget: DashboardWidgetDraft) -> String {
        let explicit = widget.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !explicit.isEmpty {
            return explicit
        }
        switch widget.kind {
        case .unsupported(let rawType):
            let trimmed = rawType.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? "Unknown widget" : trimmed
        case .known(let widgetType):
            let metric = widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if !metric.isEmpty {
                return metric
            }
            return item(for: widgetType).title
        }
    }
}
