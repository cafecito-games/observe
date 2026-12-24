// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure copy model for the Trace detail empty states when a trace has no spans and no events.
public struct TraceDetailEmptyStateCopy: Sendable, Hashable {
    public let systemImage: String
    public let title: String
    public let subtitle: String
    public let actionTitle: String

    public init(
        systemImage: String,
        title: String,
        subtitle: String,
        actionTitle: String
    ) {
        self.systemImage = systemImage
        self.title = title
        self.subtitle = subtitle
        self.actionTitle = actionTitle
    }
}

/// Pure presentation helpers for correlated events lists and no-span trace states.
public enum TraceCorrelatedEventPresentation: Sendable {
    /// Maps an ``EventLevel`` to its semantic ``ObserveSeverity`` token.
    public static func severity(for level: EventLevel) -> ObserveSeverity {
        switch level {
        case .fatal,
            .error:
            return .critical
        case .warning:
            return .warning
        case .info,
            .debug:
            return .neutral
        }
    }

    /// Uppercase badge text displayed alongside the level icon on each correlated event row.
    public static func levelBadgeLabel(for level: EventLevel) -> String {
        level.rawValue.uppercased()
    }

    /// Non-color SF Symbol paired with severity tokens so levels remain clear in grayscale.
    public static func levelIconSystemName(for level: EventLevel) -> String {
        switch level {
        case .fatal:
            return "exclamationmark.octagon.fill"
        case .error:
            return "exclamationmark.triangle.fill"
        case .warning:
            return "exclamationmark.circle.fill"
        case .info:
            return "info.circle.fill"
        case .debug:
            return "terminal"
        }
    }

    /// Pluralized correlated event summary pill text (for example, `"1 correlated event"`).
    public static func eventCountLabel(_ count: Int) -> String {
        "\(count) correlated \(count == 1 ? "event" : "events")"
    }

    /// Action label for opening correlated trace logs from the events-only header.
    public static func viewTraceLogsTitle(logCount: Int) -> String {
        "View trace logs (\(logCount))"
    }

    /// Builds honest empty-state copy for traces that contain no spans and no correlated events.
    public static func emptyStateCopy(for waterfall: TraceWaterfall) -> TraceDetailEmptyStateCopy {
        let abbreviatedID = TraceWaterfallBuilder.abbreviatedTraceID(waterfall.traceID)
        if waterfall.totalLogCount > 0 {
            let logClause =
                waterfall.totalLogCount == 1
                ? "1 correlated log exists"
                : "\(waterfall.totalLogCount) correlated logs exist"
            return TraceDetailEmptyStateCopy(
                systemImage: "list.bullet.indent",
                title: "No spans recorded",
                subtitle:
                    "Trace \(abbreviatedID) contains no transactions or spans to render in a waterfall. "
                    + "\(logClause) for this trace.",
                actionTitle: "View trace logs"
            )
        }
        return TraceDetailEmptyStateCopy(
            systemImage: "list.bullet.indent",
            title: "No trace data found",
            subtitle:
                "No spans, events, or logs were found for trace \(abbreviatedID) in the queried window.",
            actionTitle: "Refresh"
        )
    }

    /// Complete VoiceOver accessibility label for a single ``TraceCorrelatedEvent`` row.
    public static func rowAccessibilityLabel(
        for event: TraceCorrelatedEvent,
        formattedTimestamp: String
    ) -> String {
        var parts: [String] = [
            "\(event.level.rawValue) event",
            event.title,
        ]
        if let service = event.service {
            parts.append(service)
        }
        if event.canOpenIssue {
            parts.append("group \(TraceWaterfallBuilder.abbreviatedTraceID(event.groupID))")
        }
        parts.append(formattedTimestamp)
        return parts.joined(separator: ", ")
    }
}
