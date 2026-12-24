// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// One stacked severity segment inside a ``DashboardLogVolumeBucket``, ordered deterministically
/// from lowest severity at the bottom (`.trace`) to highest severity on top (`.error`, `.fatal`).
public struct DashboardLogVolumeSegment: Sendable, Hashable, Identifiable {
    public let id: String
    public let bucketIndex: Int
    public let start: Date
    public let end: Date
    public let level: LogLevel
    public let count: Int
    public let yStart: Int
    public let yEnd: Int

    public init(
        id: String,
        bucketIndex: Int,
        start: Date,
        end: Date,
        level: LogLevel,
        count: Int,
        yStart: Int,
        yEnd: Int
    ) {
        self.id = id
        self.bucketIndex = bucketIndex
        self.start = start
        self.end = end
        self.level = level
        self.count = count
        self.yStart = yStart
        self.yEnd = yEnd
    }
}

/// Time bucket aggregating returned logs by ``LogLevel`` with deterministic stacked coordinates.
public struct DashboardLogVolumeBucket: Sendable, Hashable, Identifiable {
    public let id: String
    public let index: Int
    public let start: Date
    public let end: Date
    public let countsByLevel: [LogLevel: Int]
    public let segments: [DashboardLogVolumeSegment]
    public let totalCount: Int
    public let highestLevel: LogLevel?

    public init(
        id: String,
        index: Int,
        start: Date,
        end: Date,
        countsByLevel: [LogLevel: Int],
        segments: [DashboardLogVolumeSegment],
        totalCount: Int,
        highestLevel: LogLevel?
    ) {
        self.id = id
        self.index = index
        self.start = start
        self.end = end
        self.countsByLevel = countsByLevel
        self.segments = segments
        self.totalCount = totalCount
        self.highestLevel = highestLevel
    }
}

/// Summary count for a single severity level rendered as a non-color cue badge in `log_volume`.
public struct DashboardLogVolumeLevelSummary: Sendable, Hashable, Identifiable {
    public var id: LogLevel {
        level
    }

    public let level: LogLevel
    public let code: String
    public let count: Int
    public let severity: ObserveSeverity
    public let symbolName: String

    public init(
        level: LogLevel,
        code: String,
        count: Int,
        severity: ObserveSeverity,
        symbolName: String
    ) {
        self.level = level
        self.code = code
        self.count = count
        self.severity = severity
        self.symbolName = symbolName
    }
}

/// Pure presentation model for the `log_volume` dashboard widget derived over a bounded ``LogPage``.
public struct DashboardLogVolumePresentation: Sendable, Hashable {
    public let histogramSummary: LogVolumeSummary
    public let buckets: [DashboardLogVolumeBucket]
    public let segments: [DashboardLogVolumeSegment]
    public let levelSummaries: [DashboardLogVolumeLevelSummary]
    public let windowStart: Date
    public let windowEnd: Date
    public let returnedRecordCount: Int
    public let inWindowRecordCount: Int
    public let peakBucketCount: Int
    public let requestedLimit: Int?
    public let isTruncated: Bool
    public let subtitle: String
    public let sampleCaption: String?
    public let accessibilitySummary: String

    public var isEmpty: Bool {
        returnedRecordCount == 0
    }

    public var errorAndFatalCount: Int {
        levelSummaries
            .filter { $0.level == .error || $0.level == .fatal }
            .reduce(0) { $0 + $1.count }
    }
}
