// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

#if canImport(UIKit)
    import UIKit
#endif

/// Injectable clock closure returning the current timestamp for Glance dim evaluation and durations.
public typealias DashboardGlanceClock = @Sendable () -> Date

/// Injectable time-zone provider returning the active local `TimeZone` for `dim_after` evaluation.
public typealias DashboardGlanceTimeZoneProvider = @Sendable () -> TimeZone

/// Injectable sleep closure used by ``DashboardGlanceController`` for its single dim-threshold timer.
public typealias DashboardGlanceSleep = @Sendable (Duration) async throws -> Void

/// Error thrown when display brightness cannot be read or written by a brightness controller.
public enum DashboardBrightnessError: Error, LocalizedError, Sendable, Equatable {
    case screenUnavailable
    case invalidBrightnessValue(Double)
    case writeFailed(String)

    public var errorDescription: String? {
        switch self {
        case .screenUnavailable:
            return "Active display screen is unavailable for brightness control."
        case .invalidBrightnessValue(let value):
            return "Brightness value '\(value)' is not finite."
        case .writeFailed(let reason):
            return "Failed to update display brightness: \(reason)"
        }
    }
}

/// Injected display brightness controller isolating `UIScreen` access for deterministic testing.
@MainActor
public protocol DashboardBrightnessControlling: AnyObject {
    /// Returns the current display brightness in `0.0...1.0`.
    func currentBrightness() -> Double
    /// Sets the display brightness in `0.0...1.0`. Throws if the brightness write fails.
    func setBrightness(_ value: Double) throws
}

/// Pure, testable brightness dimming policy guaranteeing Glance never raises brightness above
/// the value captured at entry while dimming to a conservative readable fraction/floor.
public enum DashboardGlanceBrightnessPolicy: Sendable {
    /// Fraction of captured entry brightness applied when dimmed (`35%`).
    public static let defaultDimFraction: Double = 0.35
    /// Conservative readable brightness floor (`15%`), never exceeding the captured entry value.
    public static let defaultReadableFloor: Double = 0.15

    /// Computes the dimmed target brightness for `entryBrightness`, or `nil` if non-finite.
    ///
    /// Guarantees `0.0 <= target <= clamp(entryBrightness, 0...1)` so dimming never raises brightness
    /// above the user's entry brightness.
    public static func dimmedTarget(
        forEntryBrightness entryBrightness: Double,
        fraction: Double = defaultDimFraction,
        floor: Double = defaultReadableFloor
    ) -> Double? {
        guard entryBrightness.isFinite else {
            return nil
        }
        let clampedEntry = min(1.0, max(0.0, entryBrightness))
        let safeFraction = (fraction.isFinite && fraction >= 0) ? min(1.0, fraction) : defaultDimFraction
        let safeFloor = (floor.isFinite && floor >= 0) ? min(1.0, floor) : defaultReadableFloor
        let proposed = max(clampedEntry * safeFraction, safeFloor)
        return min(clampedEntry, proposed)
    }
}

/// Injectable display-sleep activity controller isolating `ProcessInfo.beginActivity` on macOS
/// so Glance can keep wall displays awake when enabled in General preferences and balance every
/// assertion on exit, backgrounding, or teardown.
@MainActor
public protocol DashboardDisplaySleepControlling: AnyObject {
    /// Begins an idle-display-sleep prevention assertion for Glance. Idempotent if already active.
    func beginPreventingDisplaySleep(reason: String)
    /// Ends any active idle-display-sleep prevention assertion. Idempotent if not active.
    func endPreventingDisplaySleep()
}

/// Thread-safe teardown helper allowing nonisolated `deinit` to cancel the single dim timer
/// synchronously and dispatch fallback brightness & display-sleep restoration if the controller
/// deallocates without an explicit `@MainActor` exit.
internal final class GlanceTeardownCoordinator: @unchecked Sendable {
    private let lock = NSLock()
    private var dimTimerTask: Task<Void, Never>?
    private var pendingBrightnessRestore: (@MainActor () -> Void)?
    private var pendingDisplaySleepRelease: (@MainActor () -> Void)?

    internal func replaceDimTimer(_ task: Task<Void, Never>?) {
        let previous: Task<Void, Never>?
        lock.lock()
        previous = dimTimerTask
        dimTimerTask = task
        lock.unlock()
        previous?.cancel()
    }

    internal func setPendingBrightnessRestore(_ restore: (@MainActor () -> Void)?) {
        lock.lock()
        pendingBrightnessRestore = restore
        lock.unlock()
    }

    internal func clearPendingBrightnessRestore() {
        lock.lock()
        pendingBrightnessRestore = nil
        lock.unlock()
    }

    internal func setPendingDisplaySleepRelease(_ release: (@MainActor () -> Void)?) {
        lock.lock()
        pendingDisplaySleepRelease = release
        lock.unlock()
    }

    internal func clearPendingDisplaySleepRelease() {
        lock.lock()
        pendingDisplaySleepRelease = nil
        lock.unlock()
    }

    internal func cancelTimerAndScheduleRestoreIfNeeded() {
        let taskToCancel: Task<Void, Never>?
        let restoreToRun: (@MainActor () -> Void)?
        let sleepReleaseToRun: (@MainActor () -> Void)?
        lock.lock()
        taskToCancel = dimTimerTask
        dimTimerTask = nil
        restoreToRun = pendingBrightnessRestore
        pendingBrightnessRestore = nil
        sleepReleaseToRun = pendingDisplaySleepRelease
        pendingDisplaySleepRelease = nil
        lock.unlock()

        taskToCancel?.cancel()
        if restoreToRun != nil || sleepReleaseToRun != nil {
            Task { @MainActor in
                restoreToRun?()
                sleepReleaseToRun?()
            }
        }
    }
}

/// Production display-sleep controller holding a balanced `ProcessInfo.beginActivity` token on
/// macOS (`.idleDisplaySleepDisabled`, `.userInitiated`) and acting as a no-op on iOS.
@MainActor
public final class SystemDashboardDisplaySleepController: DashboardDisplaySleepControlling {
    #if os(macOS)
        private var activityToken: (any NSObjectProtocol)?
    #endif

    public init() {}

    public func beginPreventingDisplaySleep(reason: String) {
        #if os(macOS)
            guard activityToken == nil else {
                return
            }
            activityToken = ProcessInfo.processInfo.beginActivity(
                options: [.idleDisplaySleepDisabled, .userInitiated],
                reason: reason
            )
        #else
            _ = reason
        #endif
    }

    public func endPreventingDisplaySleep() {
        #if os(macOS)
            guard let token = activityToken else {
                return
            }
            activityToken = nil
            ProcessInfo.processInfo.endActivity(token)
        #endif
    }
}

/// Production iOS brightness controller backed by the active foreground `UIWindowScene`'s `UIScreen`.
@MainActor
public final class SystemDashboardBrightnessController: DashboardBrightnessControlling {
    public init() {}

    public func currentBrightness() -> Double {
        #if canImport(UIKit) && !os(watchOS)
            if let screen = activeWindowSceneScreen() {
                return Double(screen.brightness)
            }
            return 0.5
        #else
            // Reviewed omission: macOS has no public display brightness API; Glance dims via an overlay.
            return 0.5
        #endif
    }

    public func setBrightness(_ value: Double) throws {
        guard value.isFinite else {
            throw DashboardBrightnessError.invalidBrightnessValue(value)
        }
        let clamped = min(1.0, max(0.0, value))
        #if canImport(UIKit) && !os(watchOS)
            guard let screen = activeWindowSceneScreen() else {
                throw DashboardBrightnessError.screenUnavailable
            }
            screen.brightness = CGFloat(clamped)
        #else
            // Reviewed omission: macOS dims Glance via a 45% black overlay in DashboardGlanceView.
            _ = clamped
        #endif
    }

    #if canImport(UIKit) && !os(watchOS)
        private func activeWindowSceneScreen() -> UIScreen? {
            let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
            if let active = scenes.first(where: { $0.activationState == .foregroundActive }) {
                return active.screen
            }
            if let inactive = scenes.first(where: { $0.activationState == .foregroundInactive }) {
                return inactive.screen
            }
            return scenes.first?.screen
        }
    #endif
}
