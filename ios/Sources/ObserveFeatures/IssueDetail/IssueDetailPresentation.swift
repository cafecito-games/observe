// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure presentation builders transforming ``IssueDetail`` domain models into display values.
public enum IssueDetailPresentation: Sendable {
    /// Selects the most recent ``EventRecord`` from `detail`, preferring the highest timestamp and
    /// breaking ties with `detail.issue.lastEventID`.
    public static func latestEvent(in detail: IssueDetail) -> EventRecord? {
        detail.events.max { lhs, rhs in
            if lhs.timestamp != rhs.timestamp {
                return lhs.timestamp < rhs.timestamp
            }
            return rhs.eventID == detail.issue.lastEventID && lhs.eventID != detail.issue.lastEventID
        }
    }

    /// Returns the trimmed non-empty `traceID` for `event`, or `nil` when absent or blank.
    public static func normalizedTraceID(for event: EventRecord?) -> String? {
        nonEmptyTrimmed(event?.traceID)
    }

    /// Builds header display copy matching the Issue detail layout.
    public static func header(for issue: IssueGroup, latestEvent: EventRecord?) -> IssueDetailHeaderModel {
        let severity = headerSeverity(for: issue)
        let eyebrow = "\(issue.level.rawValue.uppercased()) · \(issue.status.rawValue.uppercased())"
        let (headline, subtitle) = splitHeadlineAndSubtitle(issue: issue, latestEvent: latestEvent)

        let service = nonEmptyTrimmed(issue.service) ?? nonEmptyTrimmed(latestEvent?.service)
        let culprit = nonEmptyTrimmed(issue.culprit) ?? nonEmptyTrimmed(latestEvent?.culprit)
        let environment = nonEmptyTrimmed(issue.lastEnvironment) ?? nonEmptyTrimmed(latestEvent?.environment)
        let metadataParts = [service, culprit, environment].compactMap { $0 }

        return IssueDetailHeaderModel(
            severity: severity,
            eyebrowText: eyebrow,
            headline: headline,
            subtitle: subtitle,
            metadataLine: metadataParts.isEmpty ? nil : metadataParts.joined(separator: " · ")
        )
    }

    /// Formats total events, first-seen, and last-seen counters via ``ObserveFormatters``.
    public static func counts(
        for issue: IssueGroup,
        relativeTo now: Date,
        calendar: Calendar = Calendar(identifier: .gregorian),
        timeZone: TimeZone = .gmt,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> IssueDetailCounts {
        IssueDetailCounts(
            totalEventsText: ObserveMetricValueFormatter.format(Double(issue.eventCount), locale: locale),
            firstSeenText: ObserveRelativeTimestampFormatter.format(
                issue.firstSeen,
                relativeTo: now,
                calendar: calendar,
                timeZone: timeZone,
                locale: locale
            ),
            lastSeenText: ObserveRelativeTimestampFormatter.format(
                issue.lastSeen,
                relativeTo: now,
                calendar: calendar,
                timeZone: timeZone,
                locale: locale
            )
        )
    }

    /// Builds deterministic tag chips for `event`, including release/environment/server metadata when
    /// not already present in `event.tags`, followed by sorted `event.tags` entries.
    public static func tagChips(for event: EventRecord) -> [IssueEventTagChip] {
        var chips: [IssueEventTagChip] = []
        let cleanedTags = sortedCleanTags(from: event.tags)
        let normalizedTagKeys = Set(cleanedTags.map { $0.key.lowercased() })

        if let release = nonEmptyTrimmed(event.release), !normalizedTagKeys.contains("release") {
            chips.append(IssueEventTagChip(key: "release", value: release))
        }

        let hasEnvTag = normalizedTagKeys.contains("env") || normalizedTagKeys.contains("environment")
        if let environment = nonEmptyTrimmed(event.environment), !hasEnvTag {
            chips.append(IssueEventTagChip(key: "env", value: environment))
        }

        let serverTagKeys: Set<String> = ["server", "server_id", "server_name"]
        let hasServerTag = !normalizedTagKeys.isDisjoint(with: serverTagKeys)
        if let serverID = nonEmptyTrimmed(event.serverID), !hasServerTag {
            chips.append(IssueEventTagChip(key: "server", value: serverID))
        }

        for tag in cleanedTags {
            chips.append(IssueEventTagChip(key: tag.key, value: tag.value))
        }

        return chips
    }

    /// Builds non-truncating exception and stack-frame display models in crash-site-first order.
    public static func exceptions(for event: EventRecord) -> [IssueExceptionDisplayModel] {
        if !event.exceptions.isEmpty {
            return event.exceptions.reversed().enumerated().map { index, entry in
                let typeName = nonEmptyTrimmed(entry.type)
                let message = nonEmptyTrimmed(entry.value)
                let frames = entry.stackFrames.reversed().enumerated().map { frameIndex, frame in
                    makeStackFrameDisplay(frame, id: "exc-\(index)-frame-\(frameIndex)")
                }
                return IssueExceptionDisplayModel(
                    id: "exc-\(index)",
                    typeName: typeName,
                    message: message,
                    frames: frames
                )
            }
        }

        let fallbackType = nonEmptyTrimmed(event.exceptionType)
        let fallbackValue = nonEmptyTrimmed(event.exceptionValue)
        if fallbackType != nil || fallbackValue != nil {
            return [
                IssueExceptionDisplayModel(
                    id: "exc-fallback",
                    typeName: fallbackType,
                    message: fallbackValue,
                    frames: []
                )
            ]
        }

        if let title = nonEmptyTrimmed(event.title) {
            return [
                IssueExceptionDisplayModel(
                    id: "exc-title",
                    typeName: nil,
                    message: title,
                    frames: []
                )
            ]
        }

        return []
    }

    /// Builds a plain-text summary suitable for the system share sheet.
    public static func shareSummary(
        for issue: IssueGroup,
        latestEvent: EventRecord?,
        serverURL: URL?
    ) -> String {
        var lines: [String] = [
            "[\(issue.level.rawValue.uppercased()) · \(issue.status.rawValue.uppercased())] \(issue.title)"
        ]
        if let subtitle = IssuePresentation.serviceAndCulpritSubtitle(for: issue) {
            lines.append(subtitle)
        }
        lines.append("Events: \(ObserveMetricValueFormatter.format(Double(issue.eventCount)))")
        if let traceID = normalizedTraceID(for: latestEvent) {
            lines.append("Trace: \(traceID)")
        }
        if let serverURL {
            lines.append("Server: \(ObserveServerURLValidator.hostDisplay(for: serverURL))")
        }
        return lines.joined(separator: "\n")
    }

    private static func sortedCleanTags(from rawTags: [String: String]) -> [(key: String, value: String)] {
        rawTags
            .compactMap { rawKey, rawValue in
                guard let key = nonEmptyTrimmed(rawKey), let value = nonEmptyTrimmed(rawValue) else {
                    return nil
                }
                return (key: key, value: value)
            }
            .sorted { lhs, rhs in
                let order = lhs.key.localizedCaseInsensitiveCompare(rhs.key)
                return order == .orderedSame ? lhs.key < rhs.key : order == .orderedAscending
            }
    }

    private static func headerSeverity(for issue: IssueGroup) -> ObserveSeverity {
        switch issue.status {
        case .unresolved:
            return IssuePresentation.severity(for: issue.level)
        case .resolved:
            return .healthy
        case .ignored:
            return .neutral
        }
    }

    private static func splitHeadlineAndSubtitle(
        issue: IssueGroup,
        latestEvent: EventRecord?
    ) -> (headline: String, subtitle: String?) {
        let eventType =
            nonEmptyTrimmed(latestEvent?.exceptions.last?.type)
            ?? nonEmptyTrimmed(latestEvent?.exceptionType)
        let eventValue =
            nonEmptyTrimmed(latestEvent?.exceptions.last?.value)
            ?? nonEmptyTrimmed(latestEvent?.exceptionValue)

        if let eventType {
            let subtitle = (eventValue != nil && eventValue != eventType) ? eventValue : nil
            return (headline: eventType, subtitle: subtitle)
        }

        let trimmedTitle = issue.title.trimmingCharacters(in: .whitespacesAndNewlines)
        if let separatorRange = trimmedTitle.range(of: ": ") {
            let prefix = String(trimmedTitle[..<separatorRange.lowerBound]).trimmingCharacters(in: .whitespaces)
            let suffix = String(trimmedTitle[separatorRange.upperBound...]).trimmingCharacters(in: .whitespaces)
            if !prefix.isEmpty, !suffix.isEmpty {
                return (headline: prefix, subtitle: suffix)
            }
        }

        return (headline: trimmedTitle.isEmpty ? issue.groupID : trimmedTitle, subtitle: nil)
    }

    private static func makeStackFrameDisplay(
        _ frame: StackFrame,
        id: String
    ) -> IssueStackFrameDisplayModel {
        let functionName = nonEmptyTrimmed(frame.function)
        let moduleName = nonEmptyTrimmed(frame.module)
        let functionText: String
        switch (moduleName, functionName) {
        case (let moduleName?, let functionName?) where !functionName.hasPrefix("\(moduleName)."):
            functionText = "\(moduleName).\(functionName)"
        case (_, let functionName?):
            functionText = functionName
        case (let moduleName?, nil):
            functionText = moduleName
        case (nil, nil):
            functionText = "<anonymous>"
        }

        let filePath = nonEmptyTrimmed(frame.filename) ?? nonEmptyTrimmed(frame.absolutePath)
        let locationText: String?
        if let filePath {
            if let lineNumber = frame.lineNumber, let columnNumber = frame.columnNumber {
                locationText = "\(filePath):\(lineNumber):\(columnNumber)"
            } else if let lineNumber = frame.lineNumber {
                locationText = "\(filePath):\(lineNumber)"
            } else {
                locationText = filePath
            }
        } else {
            locationText = nil
        }

        return IssueStackFrameDisplayModel(
            id: id,
            functionText: functionText,
            locationText: locationText,
            isInApp: frame.isInApp
        )
    }

    private static func nonEmptyTrimmed(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
