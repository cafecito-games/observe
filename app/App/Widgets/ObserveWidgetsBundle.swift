// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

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
        return ObservePlaceholderEntry(date: Date())
    }

    func getSnapshot(
        in context: Context,
        completion: @escaping (ObservePlaceholderEntry) -> Void
    ) {
        _ = context
        completion(ObservePlaceholderEntry(date: Date()))
    }

    func getTimeline(
        in context: Context,
        completion: @escaping (Timeline<ObservePlaceholderEntry>) -> Void
    ) {
        _ = context
        let entry = ObservePlaceholderEntry(date: Date())
        completion(Timeline(entries: [entry], policy: .never))
    }
}

struct ObservePlaceholderWidget: Widget {
    let kind = "ObservePlaceholderWidget"

    var body: some WidgetConfiguration {
        StaticConfiguration(kind: kind, provider: ObservePlaceholderProvider()) { _ in
            Text("Observe")
                .containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("Observe")
        .description("Observe telemetry widgets.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}
