// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TimeSeriesAnnotationBuilder {
    /// Extracts raw label text for one log record following the exact `label_field` / kind fallback chain.
    public static func extractLabel(
        for record: LogRecord,
        execution: DashboardAnnotationExecution
    ) -> String {
        if let labelField = execution.labelField, !labelField.isEmpty {
            if let explicit = nonEmptyCandidate(readField(labelField, from: record)) {
                return explicit
            }
            if let body = nonEmptyCandidate(record.body) {
                return body
            }
            return execution.kind.singularLabel
        }

        let candidates: [String?]
        switch execution.kind {
        case .deployment:
            candidates = [
                record.release,
                readAttribute("version", from: record),
                readAttribute("release", from: record),
                readAttribute("title", from: record),
                record.body,
            ]
        case .incident:
            candidates = [
                readAttribute("title", from: record),
                readAttribute("incident_id", from: record),
                readAttribute("summary", from: record),
                record.body,
            ]
        }

        for candidate in candidates {
            if let resolved = nonEmptyCandidate(candidate) {
                return resolved
            }
        }
        return execution.kind.singularLabel
    }

    /// Strips Unicode control and BiDi override/isolate scalars, collapses whitespace, and caps length.
    public static func sanitizeLabel(_ raw: String, maxLength: Int = maxLabelLength) -> String? {
        var cleanedScalars: [UnicodeScalar] = []
        cleanedScalars.reserveCapacity(raw.unicodeScalars.count)

        for scalar in raw.unicodeScalars {
            if scalar == "\n" || scalar == "\r" || scalar == "\t" {
                cleanedScalars.append(" ")
                continue
            }
            let isFiltered =
                CharacterSet.controlCharacters.contains(scalar)
                || DashboardAnnotationValidation.isBiDiControlScalar(scalar)
            if isFiltered {
                continue
            }
            cleanedScalars.append(scalar)
        }

        let cleaned = String(String.UnicodeScalarView(cleanedScalars))
        let collapsed =
            cleaned
            .components(separatedBy: .whitespacesAndNewlines)
            .filter { !$0.isEmpty }
            .joined(separator: " ")
        guard !collapsed.isEmpty, maxLength > 0 else {
            return nil
        }

        if collapsed.count <= maxLength {
            return collapsed
        }
        if maxLength == 1 {
            return "…"
        }
        let prefix = String(collapsed.prefix(maxLength - 1))
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return "\(prefix)…"
    }

    /// Constructs a scoped ``LogScope`` tightened around `startTimestamp...endTimestamp` while
    /// preserving the annotation query's resolved project, filters, levels, and inclusive bounds.
    public static func makeLogScope(
        startTimestamp: Date,
        endTimestamp: Date,
        execution: DashboardAnnotationExecution,
        in window: ClosedRange<Date>
    ) -> LogScope {
        let windowDuration = max(window.upperBound.timeIntervalSince(window.lowerBound), 0)
        let padding = max(
            minimumScopePaddingSeconds,
            min(maximumScopePaddingSeconds, windowDuration * scopePaddingFraction)
        )
        let lowerEvent = min(startTimestamp, endTimestamp)
        let upperEvent = max(startTimestamp, endTimestamp)
        let scopedFrom = max(window.lowerBound, lowerEvent.addingTimeInterval(-padding))
        let scopedTo = min(window.upperBound, upperEvent.addingTimeInterval(padding))

        let resolvedFrom: Date
        let resolvedTo: Date
        if scopedTo > scopedFrom {
            resolvedFrom = scopedFrom
            resolvedTo = scopedTo
        } else if window.upperBound > window.lowerBound {
            resolvedFrom = window.lowerBound
            resolvedTo = window.upperBound
        } else {
            resolvedFrom = lowerEvent
            resolvedTo = upperEvent.addingTimeInterval(minimumScopePaddingSeconds)
        }

        var attributes: [String: String] = [:]
        attributes.reserveCapacity(execution.request.attributes.count)
        for filter in execution.request.attributes {
            attributes[filter.key] = filter.value
        }

        return LogScope(
            timeRange: .absolute(from: resolvedFrom, to: resolvedTo),
            project: execution.request.project,
            query: execution.request.search,
            levels: execution.request.levels,
            service: execution.request.service,
            serverID: execution.request.serverID,
            environment: execution.request.environment,
            release: execution.request.release,
            attributes: attributes,
            traceID: execution.request.traceID
        )
    }

    public static func makeLogScope(
        for cluster: ObserveChartAnnotationCluster,
        execution: DashboardAnnotationExecution,
        in window: ClosedRange<Date>
    ) -> LogScope {
        makeLogScope(
            startTimestamp: cluster.startTimestamp,
            endTimestamp: cluster.endTimestamp,
            execution: execution,
            in: window
        )
    }

    private static func readField(_ field: String, from record: LogRecord) -> String? {
        switch field {
        case "body":
            return record.body
        case "release":
            return record.release
        case "service":
            return record.service
        case "environment":
            return record.environment
        case "server_id":
            return record.serverID
        default:
            if field.hasPrefix("attr.") {
                let key = String(field.dropFirst("attr.".count))
                return readAttribute(key, from: record)
            }
            return nil
        }
    }

    private static func readAttribute(_ key: String, from record: LogRecord) -> String? {
        guard let value = record.attributes[key] else {
            return nil
        }
        switch value {
        case .string(let text):
            return text
        case .integer(let intValue):
            return String(intValue)
        case .double(let doubleValue):
            return doubleValue.isFinite ? String(doubleValue) : nil
        case .bool(let boolValue):
            return boolValue ? "true" : "false"
        case .null, .object, .array:
            return nil
        }
    }

    private static func nonEmptyCandidate(_ candidate: String?) -> String? {
        guard let candidate else {
            return nil
        }
        return sanitizeLabel(candidate, maxLength: maxLabelLength)
    }
}
