// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Effective filter criteria derived from the compiled ``CanonicalSessionRequest`` and applied
/// defensively when aggregating ``SessionRollup`` rows.
public struct DashboardSessionHealthFilter: Sendable, Hashable {
    public let project: String?
    public let release: String?
    public let environment: String?
    public let window: DashboardAbsoluteWindow?

    public init(
        project: String? = nil,
        release: String? = nil,
        environment: String? = nil,
        window: DashboardAbsoluteWindow? = nil
    ) {
        self.project = Self.normalizedOptional(project)
        self.release = Self.normalizedOptional(release)
        self.environment = Self.normalizedOptional(environment)
        self.window = window
    }

    /// Returns `true` when `rollup` satisfies every active project, release, environment, and
    /// UTC-hour-aligned time-window constraint matching `server/internal/storage/query_sessions.go`.
    public func matches(_ rollup: SessionRollup) -> Bool {
        if let project, rollup.projectID != project {
            return false
        }
        if let release, rollup.release != release {
            return false
        }
        if let environment, rollup.environment != environment {
            return false
        }
        if let window {
            let fromUnix = window.from.timeIntervalSince1970
            let toUnix = window.to.timeIntervalSince1970
            guard fromUnix.isFinite, toUnix.isFinite, toUnix >= fromUnix else {
                return false
            }
            let flooredFromHour = floor(fromUnix / 3_600) * 3_600
            let bucketUnix = rollup.bucketHour.timeIntervalSince1970
            guard bucketUnix.isFinite else {
                return false
            }
            if bucketUnix < flooredFromHour || bucketUnix > toUnix {
                return false
            }
        }
        return true
    }

    private static func normalizedOptional(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}

/// Aggregated release-level session health derived strictly from session counts (never unique users).
public struct DashboardSessionHealthReleaseRow: Sendable, Hashable, Identifiable {
    public var id: String {
        release
    }

    public let release: String
    public let environments: [String]
    public let totalSessions: Int64
    public let okSessions: Int64
    public let erroredSessions: Int64
    public let crashedSessions: Int64
    public let abnormalSessions: Int64
    /// Crash-free session ratio `(total - crashed) / total`, or `nil` when `totalSessions == 0`.
    public let crashFreeSessionRate: Double?
    /// Session adoption share `releaseTotal / allReturnedTotals`, or `nil` when `allReturnedTotals == 0`.
    public let sessionAdoptionRate: Double?
    public let healthSeverity: ObserveSeverity
    public let healthStatusLabel: String
    public let healthSymbolName: String
    public let formattedCrashFreeRate: String
    public let formattedSessionAdoption: String
    public let accessibilityLabel: String
}

/// Pure presentation model for the `session_health` dashboard widget.
public struct DashboardSessionHealthPresentation: Sendable, Hashable {
    public let releases: [DashboardSessionHealthReleaseRow]
    public let totalReleaseCount: Int
    public let totalSessions: Int64
    public let okSessions: Int64
    public let erroredSessions: Int64
    public let crashedSessions: Int64
    public let abnormalSessions: Int64
    /// Overall crash-free session ratio `(total - crashed) / total`, or `nil` when `totalSessions == 0`.
    public let overallCrashFreeSessionRate: Double?
    public let overallSeverity: ObserveSeverity
    public let overallStatusLabel: String
    public let overallSymbolName: String
    public let formattedOverallCrashFreeRate: String
    public let skippedInvalidCount: Int
    public let subtitle: String
    public let footerCaption: String?
    public let accessibilitySummary: String

    public var isEmpty: Bool {
        releases.isEmpty && skippedInvalidCount == 0
    }

    /// `true` when rollups matched the filter but every one carried invalid negative or non-finite values.
    public var hasOnlyInvalidRollups: Bool {
        releases.isEmpty && skippedInvalidCount > 0
    }
}
