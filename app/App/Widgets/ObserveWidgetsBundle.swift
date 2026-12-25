// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI
import WidgetKit

@main
struct ObserveWidgetsBundle: WidgetBundle {
    var body: some Widget {
        ObservePlaceholderWidget()
    }
}

struct ObservePlaceholderEntry: TimelineEntry {
    let date: Date
}

struct ObservePlaceholderProvider: TimelineProvider {
    func placeholder(in context: Context) -> ObservePlaceholderEntry {
        _ = context
        return ObservePlaceholderEntry(date: .now)
    }

    func getSnapshot(
        in context: Context,
        completion: @escaping (ObservePlaceholderEntry) -> Void
    ) {
        _ = context
        completion(ObservePlaceholderEntry(date: .now))
    }

    func getTimeline(
        in context: Context,
        completion: @escaping (Timeline<ObservePlaceholderEntry>) -> Void
    ) {
        _ = context
        let entry = ObservePlaceholderEntry(date: .now)
        completion(Timeline(entries: [entry], policy: .never))
    }
}

private struct ObserveWidgetAccentableModifier: ViewModifier {
    let isEnabled: Bool

    func body(content: Content) -> some View {
        content.widgetAccentable(isEnabled)
    }
}

struct ObservePlaceholderWidgetEntryView: View {
    @Environment(\.widgetFamily) private var widgetFamily
    @Environment(\.widgetRenderingMode) private var widgetRenderingMode

    var body: some View {
        let mode = resolvedRenderingMode
        ObservePlaceholderWidgetContentView(
            size: widgetFamily == .systemMedium ? .medium : .small,
            renderingMode: mode,
            accentModifier: ObserveWidgetAccentableModifier(isEnabled: mode.isDesaturated)
        )
        .widgetURL(ObservePlaceholderWidgetDescriptor.openURL)
        .containerBackground(for: .widget) {
            ObserveColors.surfaceCard
        }
    }

    private var resolvedRenderingMode: ObservePlaceholderWidgetRenderingMode {
        if widgetRenderingMode == .accented {
            return .accented
        }
        if widgetRenderingMode == .vibrant {
            return .vibrant
        }
        return .fullColor
    }
}

struct ObservePlaceholderWidget: Widget {
    let kind = ObservePlaceholderWidgetDescriptor.kind

    var body: some WidgetConfiguration {
        StaticConfiguration(kind: kind, provider: ObservePlaceholderProvider()) { _ in
            ObservePlaceholderWidgetEntryView()
        }
        .configurationDisplayName(ObservePlaceholderWidgetDescriptor.displayName)
        .description(ObservePlaceholderWidgetDescriptor.description)
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}
