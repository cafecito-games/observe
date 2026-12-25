// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Namespaced `UserDefaults` keys used by the Observe app shell.
public enum ObserveShellPreferencesKeys: Sendable {
    public static let lastSelectedTab = "games.cafecito.platform.observe.shell.lastSelectedTab"
    public static let lastTimeRange = "games.cafecito.platform.observe.shell.lastTimeRange"
    public static let keepDisplayAwakeDuringGlance =
        "games.cafecito.platform.observe.shell.keepDisplayAwakeDuringGlance"
}

/// Persists non-secret shell preferences (last-used tab, global ``TimeRange``, and Glance display
/// sleep preference) in an injectable `UserDefaults` suite so state restores cleanly across
/// launches and tests stay isolated.
@MainActor
public final class ObserveShellPreferencesStore {
    public static let defaultTab: ObserveTab = .dashboards
    public static let defaultTimeRange: TimeRange = .last1Hour
    public static let defaultKeepDisplayAwakeDuringGlance: Bool = true
    /// Legacy raw tab identifier persisted before the `Now` tab was folded into Dashboards.
    public static let legacyNowTabRawValue = "now"

    private let userDefaults: UserDefaults
    private let encoder: JSONEncoder
    private let decoder: JSONDecoder

    public init(userDefaults: UserDefaults = .standard) {
        self.userDefaults = userDefaults
        self.encoder = JSONEncoder()
        self.decoder = JSONDecoder()
    }

    /// Loads the last-used tab from `UserDefaults`, migrating legacy `"now"` to `.dashboards` and
    /// falling back to ``defaultTab`` if unset or invalid. Safe to replay idempotently.
    public func loadLastSelectedTab() -> ObserveTab {
        guard let rawValue = userDefaults.string(forKey: ObserveShellPreferencesKeys.lastSelectedTab) else {
            return Self.defaultTab
        }
        if rawValue == Self.legacyNowTabRawValue {
            saveLastSelectedTab(.dashboards)
            return .dashboards
        }
        guard let tab = ObserveTab(rawValue: rawValue) else {
            return Self.defaultTab
        }
        return tab
    }

    /// Saves `tab` as the last-used tab in `UserDefaults`.
    public func saveLastSelectedTab(_ tab: ObserveTab) {
        userDefaults.set(tab.rawValue, forKey: ObserveShellPreferencesKeys.lastSelectedTab)
    }

    /// Loads the last-used ``TimeRange`` from `UserDefaults`, falling back to ``defaultTimeRange``
    /// if unset, corrupted, or non-finite.
    public func loadLastTimeRange() -> TimeRange {
        guard
            let data = userDefaults.data(forKey: ObserveShellPreferencesKeys.lastTimeRange),
            let decoded = try? decoder.decode(TimeRange.self, from: data),
            Self.isValid(decoded)
        else {
            return Self.defaultTimeRange
        }
        return decoded
    }

    /// Saves `timeRange` as the last-used query window in `UserDefaults`.
    public func saveLastTimeRange(_ timeRange: TimeRange) {
        guard Self.isValid(timeRange), let data = try? encoder.encode(timeRange) else {
            return
        }
        userDefaults.set(data, forKey: ObserveShellPreferencesKeys.lastTimeRange)
    }

    /// Loads whether Glance mode should hold an idle-display-sleep assertion on macOS (default `true`).
    public func loadKeepDisplayAwakeDuringGlance() -> Bool {
        if userDefaults.object(forKey: ObserveShellPreferencesKeys.keepDisplayAwakeDuringGlance) == nil {
            return Self.defaultKeepDisplayAwakeDuringGlance
        }
        return userDefaults.bool(forKey: ObserveShellPreferencesKeys.keepDisplayAwakeDuringGlance)
    }

    /// Saves whether Glance mode should prevent display sleep on macOS.
    public func saveKeepDisplayAwakeDuringGlance(_ keepAwake: Bool) {
        userDefaults.set(keepAwake, forKey: ObserveShellPreferencesKeys.keepDisplayAwakeDuringGlance)
    }

    private static func isValid(_ timeRange: TimeRange) -> Bool {
        switch timeRange {
        case .relative(let duration):
            return duration.isFinite && duration > 0
        case .absolute(let from, let to):
            return from.timeIntervalSinceReferenceDate.isFinite
                && to.timeIntervalSinceReferenceDate.isFinite
        }
    }
}
