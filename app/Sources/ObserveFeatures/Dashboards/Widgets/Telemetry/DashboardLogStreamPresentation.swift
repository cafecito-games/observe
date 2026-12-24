// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Non-color connection/lifecycle state projected from ``DashboardLogStreamSnapshot/streamState``.
public enum DashboardLogStreamStatusPhase: Sendable, Equatable {
    case idle
    case connecting
    case connected
    case reconnecting(attempt: Int, retrySeconds: Int)
    case paused
    case failed(message: String, requiresReenrollment: Bool)
}

/// Structured status cue combining label, SF Symbol, severity, and detail copy.
public struct DashboardLogStreamStatusPresentation: Sendable, Equatable {
    public let phase: DashboardLogStreamStatusPhase
    public let badgeLabel: String
    public let systemImage: String
    public let severity: ObserveSeverity
    public let showsSpinner: Bool
    public let detailBannerText: String?
    public let headerStatus: DashboardWidgetHeaderStatus

    public init(
        phase: DashboardLogStreamStatusPhase,
        badgeLabel: String,
        systemImage: String,
        severity: ObserveSeverity,
        showsSpinner: Bool,
        detailBannerText: String?
    ) {
        self.phase = phase
        self.badgeLabel = badgeLabel
        self.systemImage = systemImage
        self.severity = severity
        self.showsSpinner = showsSpinner
        self.detailBannerText = detailBannerText
        self.headerStatus = DashboardWidgetHeaderStatus(
            label: badgeLabel,
            systemImage: showsSpinner ? nil : systemImage,
            severity: severity,
            showsSpinner: showsSpinner
        )
    }
}

/// Single displayable attribute pair shown inside an expanded `log_stream` row.
public struct DashboardLogStreamAttribute: Sendable, Hashable, Identifiable {
    public var id: String {
        key
    }

    public let key: String
    public let value: String

    public init(key: String, value: String) {
        self.key = key
        self.value = value
    }
}

/// Pure row model projected from one runtime-owned ``LogEntry``.
public struct DashboardLogStreamRow: Sendable, Hashable, Identifiable {
    public let id: String
    public let timestamp: Date
    public let formattedTimestamp: String
    public let level: LogLevel
    public let levelCode: String
    public let levelSymbolName: String
    public let levelSeverity: ObserveSeverity
    public let service: String?
    public let message: String
    public let traceID: String?
    public let expandedAttributes: [DashboardLogStreamAttribute]
    public let hiddenAttributeCount: Int
    public let accessibilityLabel: String

    public var hasExpandableDetail: Bool {
        message.count > 80 || message.contains("\n") || !expandedAttributes.isEmpty || traceID != nil
    }
}

/// Pure presentation model for the `log_stream` dashboard widget projected strictly from
/// runtime-owned ``DashboardLogStreamSnapshot`` values without owning any SSE connection.
public struct DashboardLogStreamPresentation: Sendable, Equatable {
    /// Maximum number of structured attribute chips displayed per expanded log row.
    public static let maxExpandedAttributes = 8

    /// Maximum number of simultaneously expanded rows kept inside a card.
    public static let maxExpandedRows = 3

    public let status: DashboardLogStreamStatusPresentation
    public let rows: [DashboardLogStreamRow]
    public let bufferLimit: Int
    public let didEvictRecords: Bool
    public let limitCaption: String
    public let subtitle: String
    public let accessibilitySummary: String

    public var isEmpty: Bool {
        rows.isEmpty
    }

    /// Projects a runtime ``DashboardLogStreamSnapshot`` into deterministic display state.
    public static func make(
        snapshot: DashboardLogStreamSnapshot,
        timeZone: TimeZone = .current
    ) -> DashboardLogStreamPresentation {
        let clampedLimit = max(1, snapshot.bufferLimit)
        let boundedEntries = Array(snapshot.entries.prefix(clampedLimit))
        let status = makeStatus(snapshot.streamState)

        let rows: [DashboardLogStreamRow] = boundedEntries.map { entry in
            makeRow(entry: entry, timeZone: timeZone)
        }

        let formattedLimit = DashboardTelemetryFormatting.formatCount(clampedLimit)
        let limitCaption: String
        if snapshot.didEvictRecords {
            limitCaption = "Limited to \(formattedLimit) newest · older logs evicted"
        } else {
            limitCaption = "Limited to \(formattedLimit) newest"
        }

        let countText =
            rows.count == 1
            ? "1 buffered log"
            : "\(DashboardTelemetryFormatting.formatCount(rows.count)) buffered logs"
        let subtitle = "\(countText) · \(limitCaption.lowercased())"

        let accessibilitySummary = makeAccessibilitySummary(
            status: status,
            rowCount: rows.count,
            bufferLimit: clampedLimit,
            didEvictRecords: snapshot.didEvictRecords
        )

        return DashboardLogStreamPresentation(
            status: status,
            rows: rows,
            bufferLimit: clampedLimit,
            didEvictRecords: snapshot.didEvictRecords,
            limitCaption: limitCaption,
            subtitle: subtitle,
            accessibilitySummary: accessibilitySummary
        )
    }

    /// Prunes a set of expanded row IDs against currently visible rows while enforcing the
    /// bounded maximum expansion cap.
    public static func pruneExpandedIDs(
        _ expandedIDs: Set<String>,
        visibleRows: [DashboardLogStreamRow],
        maxExpanded: Int = maxExpandedRows
    ) -> Set<String> {
        let clampedCap = max(0, maxExpanded)
        guard clampedCap > 0 else {
            return []
        }
        var kept: Set<String> = []
        for row in visibleRows where expandedIDs.contains(row.id) {
            kept.insert(row.id)
            if kept.count >= clampedCap {
                break
            }
        }
        return kept
    }

    /// Toggles expansion for `rowID`, evicting the oldest expanded row if needed to stay within
    /// `maxExpanded`.
    public static func togglingExpanded(
        rowID: String,
        in expandedOrder: [String],
        visibleRows: [DashboardLogStreamRow],
        maxExpanded: Int = maxExpandedRows
    ) -> [String] {
        let visibleSet = Set(visibleRows.map(\.id))
        var next = expandedOrder.filter { visibleSet.contains($0) }
        if let existingIndex = next.firstIndex(of: rowID) {
            next.remove(at: existingIndex)
            return next
        }
        guard visibleSet.contains(rowID), maxExpanded > 0 else {
            return next
        }
        next.append(rowID)
        if next.count > maxExpanded {
            next.removeFirst(next.count - maxExpanded)
        }
        return next
    }

    private static func makeStatus(_ streamState: LogTailStreamState) -> DashboardLogStreamStatusPresentation {
        switch streamState {
        case .idle:
            return status(.idle, "Idle", "clock", .neutral, detail: "Waiting for live log stream to start.")
        case .connecting:
            return status(
                .connecting,
                "Connecting",
                "antenna.radiowaves.left.and.right",
                .neutral,
                showsSpinner: true,
                detail: "Connecting to live log stream…"
            )
        case .connected:
            return status(.connected, "Live", "dot.radiowaves.left.and.right", .healthy, detail: nil)
        case .reconnecting(let attempt, let nextRetryDelay):
            let clampedAttempt = max(1, attempt)
            let safeDelay = (nextRetryDelay.isFinite && nextRetryDelay > 0) ? Int(nextRetryDelay.rounded(.up)) : 1
            return status(
                .reconnecting(attempt: clampedAttempt, retrySeconds: safeDelay),
                "Reconnecting",
                "arrow.trianglehead.2.clockwise",
                .warning,
                showsSpinner: true,
                detail: "Reconnecting (attempt \(clampedAttempt), retrying in \(safeDelay)s) · buffered logs preserved"
            )
        case .stopped:
            return status(
                .paused,
                "Paused",
                "pause.circle.fill",
                .neutral,
                detail: "Live stream paused · buffered logs preserved"
            )
        case .failed(let error):
            let message = error.errorDescription ?? "Live log stream disconnected."
            return status(
                .failed(message: message, requiresReenrollment: error.requiresReenrollment),
                "Failed",
                "exclamationmark.triangle.fill",
                .critical,
                detail: message
            )
        }
    }

    private static func status(
        _ phase: DashboardLogStreamStatusPhase,
        _ badgeLabel: String,
        _ systemImage: String,
        _ severity: ObserveSeverity,
        showsSpinner: Bool = false,
        detail: String?
    ) -> DashboardLogStreamStatusPresentation {
        DashboardLogStreamStatusPresentation(
            phase: phase,
            badgeLabel: badgeLabel,
            systemImage: systemImage,
            severity: severity,
            showsSpinner: showsSpinner,
            detailBannerText: detail
        )
    }

    private static func makeRow(entry: LogEntry, timeZone: TimeZone) -> DashboardLogStreamRow {
        let record = entry.record
        let timestampText = LogRecordDisplayHelper.compactTimestamp(
            record.timestamp,
            timeZone: timeZone,
            includeHours: true
        )
        let levelCode = LogRecordDisplayHelper.shortLevelCode(for: record.level)
        let levelSymbol = DashboardLogVolumeBuilder.symbolName(for: record.level)
        let levelSeverity = DashboardLogVolumeBuilder.severity(for: record.level)
        let service = record.service?.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedService = (service?.isEmpty == false) ? service : nil
        let traceID = record.traceID?.trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedTraceID = (traceID?.isEmpty == false) ? traceID : nil

        let allAttributes = LogRecordDisplayHelper.structuredAttributes(for: record)
        let visibleAttributes = Array(allAttributes.prefix(maxExpandedAttributes)).map {
            DashboardLogStreamAttribute(key: $0.key, value: $0.value)
        }
        let hiddenAttributeCount = max(0, allAttributes.count - visibleAttributes.count)

        let bodyText = record.body.isEmpty ? "(empty log message)" : record.body
        var spokenParts: [String] = [timestampText, record.level.rawValue]
        if let normalizedService {
            spokenParts.append("service \(normalizedService)")
        }
        spokenParts.append(bodyText)

        return DashboardLogStreamRow(
            id: entry.id,
            timestamp: record.timestamp,
            formattedTimestamp: timestampText,
            level: record.level,
            levelCode: levelCode,
            levelSymbolName: levelSymbol,
            levelSeverity: levelSeverity,
            service: normalizedService,
            message: bodyText,
            traceID: normalizedTraceID,
            expandedAttributes: visibleAttributes,
            hiddenAttributeCount: hiddenAttributeCount,
            accessibilityLabel: spokenParts.joined(separator: ", ")
        )
    }

    private static func makeAccessibilitySummary(
        status: DashboardLogStreamStatusPresentation,
        rowCount: Int,
        bufferLimit: Int,
        didEvictRecords: Bool
    ) -> String {
        var parts: [String] = ["Live log stream \(status.badgeLabel.lowercased())"]
        parts.append("\(rowCount) buffered \(rowCount == 1 ? "log" : "logs")")
        if didEvictRecords {
            parts.append("limited to \(bufferLimit) newest, older logs evicted")
        } else {
            parts.append("limited to \(bufferLimit) newest")
        }
        if let detail = status.detailBannerText {
            parts.append(detail)
        }
        return parts.joined(separator: ". ") + "."
    }
}
