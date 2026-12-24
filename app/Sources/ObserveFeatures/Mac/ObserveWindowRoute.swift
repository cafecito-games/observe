// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Notification posted whenever an enrolled server profile is added, removed, or marked default
/// so every open macOS window refreshes its server list without bleeding per-window active state.
extension Notification.Name {
    public static let observeProfilesDidChange = Notification.Name(
        "games.cafecito.platform.observe.profilesDidChange"
    )
}

/// Top-level destination stored inside a macOS window's codable route for restoration and
/// `openWindow(value:)` deduplication (§4.1.1).
public enum ObserveWindowDestination: Codable, Hashable, Sendable {
    case dashboard(DashboardCatalogID)
    case explore(ObserveTab)

    /// Converts a regular-width sidebar selection into a codable window destination.
    public init(sidebarSelection: ObserveSidebarSelection) {
        switch sidebarSelection {
        case .dashboard(let boardID):
            self = .dashboard(boardID)
        case .explore(let tab):
            self = .explore(tab)
        }
    }

    /// Converts this window destination back to a sidebar selection.
    public var sidebarSelection: ObserveSidebarSelection {
        switch self {
        case .dashboard(let boardID):
            return .dashboard(boardID)
        case .explore(let tab):
            return .explore(tab)
        }
    }
}

/// Per-window route value driving `WindowGroup("Observe", id: "main", for: ObserveWindowRoute.self)`.
///
/// Each window writes back its active server ID and sidebar destination so macOS window restoration
/// reopens the window in place and `openWindow(value:)` focuses an existing window already displaying
/// the requested board instead of opening a duplicate.
public struct ObserveWindowRoute: Codable, Hashable, Sendable {
    public var serverID: String?
    public var destination: ObserveWindowDestination

    public static let `default` = ObserveWindowRoute(
        serverID: nil,
        destination: .dashboard(.builtInOnCall)
    )

    public init(
        serverID: String? = nil,
        destination: ObserveWindowDestination = .dashboard(.builtInOnCall)
    ) {
        self.serverID = serverID
        self.destination = destination
    }
}

/// Conflict surfaced when a second window attempts to edit a dashboard already open for editing
/// in another macOS window (§4.1.4).
public struct ObserveEditLockConflict: Equatable, Sendable, Identifiable {
    public var id: UUID { ownerWindowID }
    public let boardTitle: String
    public let ownerWindowID: UUID

    public init(boardTitle: String, ownerWindowID: UUID) {
        self.boardTitle = boardTitle
        self.ownerWindowID = ownerWindowID
    }
}

/// Formats ``TimeRange`` values into the macOS window subtitle and toolbar menu copy (§4.1.3).
public enum ObserveRangeSubtitleFormatter: Sendable {
    /// Returns the human-readable range subtitle (e.g. `"Last hour"`, `"Last 15 minutes"`,
    /// `"Dec 24, 09:00 – 10:30"`).
    public static func subtitle(
        for range: TimeRange,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        switch range {
        case .relative(let duration):
            return relativeLabel(for: duration)
        case .absolute(let from, let to):
            return absoluteLabel(from: from, to: to, timeZone: timeZone, locale: locale)
        }
    }

    /// Formats a dashboard document's default range string (e.g. `"1h"` → `"Last hour"`).
    public static func subtitle(forDocumentRange rawRange: String) -> String {
        if let seconds = DashboardDurationParser.parsePositiveDuration(rawRange) {
            return relativeLabel(for: seconds)
        }
        let trimmed = rawRange.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "Last hour" : trimmed
    }

    private static func relativeLabel(for duration: TimeInterval) -> String {
        let roundedSeconds = Int(duration.rounded())
        switch roundedSeconds {
        case 15 * 60:
            return "Last 15 minutes"
        case 60 * 60:
            return "Last hour"
        case 6 * 60 * 60:
            return "Last 6 hours"
        case 24 * 60 * 60:
            return "Last 24 hours"
        case 7 * 24 * 60 * 60:
            return "Last 7 days"
        default:
            return "Last \(ObserveDurationFormatter.format(seconds: duration))"
        }
    }

    private static func absoluteLabel(
        from: Date,
        to: Date,
        timeZone: TimeZone,
        locale: Locale
    ) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone

        let dateTimeFormatter = DateFormatter()
        dateTimeFormatter.calendar = calendar
        dateTimeFormatter.timeZone = timeZone
        dateTimeFormatter.locale = locale
        dateTimeFormatter.dateFormat = "MMM d, HH:mm"

        if calendar.isDate(from, inSameDayAs: to) {
            let timeFormatter = DateFormatter()
            timeFormatter.calendar = calendar
            timeFormatter.timeZone = timeZone
            timeFormatter.locale = locale
            timeFormatter.dateFormat = "HH:mm"
            return "\(dateTimeFormatter.string(from: from)) – \(timeFormatter.string(from: to))"
        }
        return "\(dateTimeFormatter.string(from: from)) – \(dateTimeFormatter.string(from: to))"
    }
}
