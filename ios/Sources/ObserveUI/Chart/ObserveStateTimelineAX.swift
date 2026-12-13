// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveStateTimelineChart`` for VoiceOver and Audio Graphs.
public struct ObserveStateTimelineAccessibilityModel: Sendable {
    public let title: String
    public let timeline: ObserveStateTimelineModel
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        timeline: ObserveStateTimelineModel,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.timeline = timeline
        self.timeZone = timeZone
        self.locale = locale
    }

    /// Spoken VoiceOver summary describing row counts, interval counts, window bounds, and truncation.
    public func makeSummary() -> String {
        guard !timeline.rows.isEmpty else {
            return "\(title), no state timeline data available."
        }
        let intervalCount = timeline.renderedIntervalCount
        let intervalWord = intervalCount == 1 ? "interval" : "intervals"
        var parts = [
            "\(title), \(timeline.rows.count) series, \(intervalCount) \(intervalWord)"
        ]
        let startText = ObserveStateTimelineGeometry.formatBoundaryTimestamp(
            timeline.timeDomain.lowerBound,
            in: timeline.timeDomain,
            timeZone: timeZone,
            locale: locale
        )
        let endText = ObserveStateTimelineGeometry.formatBoundaryTimestamp(
            timeline.timeDomain.upperBound,
            in: timeline.timeDomain,
            timeZone: timeZone,
            locale: locale
        )
        parts.append("window \(startText) to \(endText)")
        if timeline.wasTruncated, let notice = timeline.truncationNotice {
            parts.append(notice)
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Builds an ``AXChartDescriptor`` exposing series tracks and discrete state intervals to Audio Graphs.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let origin = timeline.timeDomain.lowerBound
        let totalDuration = max(timeline.timeDomain.upperBound.timeIntervalSince(origin), 1.0)
        let capturedDomain = timeline.timeDomain
        let capturedTimeZone = timeZone
        let capturedLocale = locale

        let xAxis = AXNumericDataAxisDescriptor(
            title: "Time",
            range: 0...totalDuration,
            gridlinePositions: []
        ) { offset in
            ObserveStateTimelineGeometry.formatBoundaryTimestamp(
                origin.addingTimeInterval(offset),
                in: capturedDomain,
                timeZone: capturedTimeZone,
                locale: capturedLocale
            )
        }

        let yAxis = AXNumericDataAxisDescriptor(
            title: "Duration",
            range: 0...totalDuration,
            gridlinePositions: []
        ) { duration in
            ObserveStateTimelineGeometry.formatDuration(duration)
        }

        let categories = timeline.rows.map(\.label)
        let seriesAxis = AXCategoricalDataAxisDescriptor(
            title: "Series",
            categoryOrder: categories.isEmpty ? ["Series"] : categories
        )

        let seriesDescriptors = timeline.rows.map { row in
            makeSeriesDescriptor(for: row, origin: origin)
        }

        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [seriesAxis],
            series: seriesDescriptors
        )
    }

    private func makeSeriesDescriptor(
        for row: ObserveStateTimelineRow,
        origin: Date
    ) -> AXDataSeriesDescriptor {
        let dataPoints = row.intervals.map { interval in
            let midpointOffset = interval.start.timeIntervalSince(origin) + interval.duration / 2
            let spoken = interval.accessibilityLabel(
                in: timeline.timeDomain,
                timeZone: timeZone,
                locale: locale
            )
            return AXDataPoint(
                x: midpointOffset,
                y: interval.duration,
                additionalValues: [.category(row.label)],
                label: spoken
            )
        }
        return AXDataSeriesDescriptor(
            name: row.label,
            isContinuous: false,
            dataPoints: dataPoints
        )
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveStateTimelineChart``.
public struct ObserveStateTimelineAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveStateTimelineAccessibilityModel

    public init(model: ObserveStateTimelineAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
