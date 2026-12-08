// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Presentation model for the Issue detail header block.
public struct IssueDetailHeaderModel: Sendable, Hashable {
    public let severity: ObserveSeverity
    public let eyebrowText: String
    public let headline: String
    public let subtitle: String?
    public let metadataLine: String?

    public init(
        severity: ObserveSeverity,
        eyebrowText: String,
        headline: String,
        subtitle: String?,
        metadataLine: String?
    ) {
        self.severity = severity
        self.eyebrowText = eyebrowText
        self.headline = headline
        self.subtitle = subtitle
        self.metadataLine = metadataLine
    }
}

/// Formatted total event count and first/last-seen timestamps displayed in the counts strip.
public struct IssueDetailCounts: Sendable, Hashable {
    public let totalEventsText: String
    public let firstSeenText: String
    public let lastSeenText: String

    public init(
        totalEventsText: String,
        firstSeenText: String,
        lastSeenText: String
    ) {
        self.totalEventsText = totalEventsText
        self.firstSeenText = firstSeenText
        self.lastSeenText = lastSeenText
    }
}

/// Key/value tag chip rendered for the latest event.
public struct IssueEventTagChip: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(key)=\(value)"
    }

    public let key: String
    public let value: String

    public init(key: String, value: String) {
        self.key = key
        self.value = value
    }
}

/// Non-truncating display model for a single stack frame line.
public struct IssueStackFrameDisplayModel: Sendable, Hashable, Identifiable {
    public let id: String
    public let functionText: String
    public let locationText: String?
    public let isInApp: Bool

    /// Full monospaced line rendered without truncation (`"at pg.query (db/pool.go:212)"`).
    public var renderedLine: String {
        if let locationText {
            return "at \(functionText) (\(locationText))"
        }
        return "at \(functionText)"
    }

    public init(
        id: String,
        functionText: String,
        locationText: String?,
        isInApp: Bool
    ) {
        self.id = id
        self.functionText = functionText
        self.locationText = locationText
        self.isInApp = isInApp
    }
}

/// Display model for an exception entry and its crash-site-first stack frames.
public struct IssueExceptionDisplayModel: Sendable, Hashable, Identifiable {
    public let id: String
    public let typeName: String?
    public let message: String?
    public let frames: [IssueStackFrameDisplayModel]

    /// Combined single-line exception header (`"TimeoutError: query exceeded 5s"`).
    public var headerLine: String {
        switch (typeName, message) {
        case (let typeName?, let message?):
            return "\(typeName): \(message)"
        case (let typeName?, nil):
            return typeName
        case (nil, let message?):
            return message
        case (nil, nil):
            return ""
        }
    }

    public init(
        id: String,
        typeName: String?,
        message: String?,
        frames: [IssueStackFrameDisplayModel]
    ) {
        self.id = id
        self.typeName = typeName
        self.message = message
        self.frames = frames
    }
}

/// Active drill-down targets derived from the latest event's trace identifier and issue time window.
public struct IssueDetailTraceLinks: Sendable, Hashable {
    public let traceID: String
    public let timeRange: TimeRange
    public let logScope: LogScope

    public init(traceID: String, timeRange: TimeRange, groupID: String) {
        self.traceID = traceID
        self.timeRange = timeRange
        self.logScope = LogScope(
            timeRange: timeRange,
            traceID: traceID,
            issueGroupID: groupID
        )
    }
}
