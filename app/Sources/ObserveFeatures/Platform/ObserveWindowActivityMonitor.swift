// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import SwiftUI

#if canImport(AppKit) && !canImport(UIKit)
    import AppKit
#endif

/// Pure visibility and power state tracked for a macOS window.
///
/// Any visible, unminimized, unhidden window on an awake unlocked display is considered live
/// (`.active`), regardless of whether the window is key or Observe is the frontmost application.
public struct ObserveWindowActivityState: Sendable, Equatable {
    public var isWindowVisible: Bool
    public var isMiniaturized: Bool
    public var isAppHidden: Bool
    public var areScreensAsleep: Bool
    public var isSessionInactive: Bool
    public var isSystemAsleep: Bool

    public init(
        isWindowVisible: Bool = true,
        isMiniaturized: Bool = false,
        isAppHidden: Bool = false,
        areScreensAsleep: Bool = false,
        isSessionInactive: Bool = false,
        isSystemAsleep: Bool = false
    ) {
        self.isWindowVisible = isWindowVisible
        self.isMiniaturized = isMiniaturized
        self.isAppHidden = isAppHidden
        self.areScreensAsleep = areScreensAsleep
        self.isSessionInactive = isSessionInactive
        self.isSystemAsleep = isSystemAsleep
    }

    /// `true` when telemetry polling and live SSE streams should run for this window.
    public var isLive: Bool {
        isWindowVisible
            && !isMiniaturized
            && !isAppHidden
            && !areScreensAsleep
            && !isSessionInactive
            && !isSystemAsleep
    }

    /// Normalized `ScenePhase` derived from window visibility (`active` or `background`, never `inactive`).
    public var targetPhase: ScenePhase {
        isLive ? .active : .background
    }
}

/// Injectable debounce sleeper used by ``ObserveWindowActivityMonitor`` for deterministic tests.
public typealias ObserveActivityDebounceSleep = @Sendable (Duration) async throws -> Void

#if os(macOS)
    /// Thread-safe bag holding `NotificationCenter` observer tokens so `nonisolated deinit`
    /// can deregister observers cleanly under Swift 6 strict concurrency.
    internal final class ObserveNotificationTokenBag: @unchecked Sendable {
        private let lock = NSLock()
        private var entries: [(center: NotificationCenter, token: NSObjectProtocol)] = []

        func append(_ token: NSObjectProtocol, in center: NotificationCenter) {
            lock.withLock {
                entries.append((center: center, token: token))
            }
        }

        func removeAll() {
            let drained = lock.withLock { () -> [(center: NotificationCenter, token: NSObjectProtocol)] in
                let copy = entries
                entries.removeAll()
                return copy
            }
            for entry in drained {
                entry.center.removeObserver(entry.token)
            }
        }

        deinit {
            removeAll()
        }
    }
#endif

/// `@MainActor @Observable` per-window activity monitor normalizing macOS window occlusion,
/// miniaturization, app hiding, screen sleep, session lock, and system sleep into
/// `@Environment(\.observeEffectiveScenePhase)` with 250 ms transition debouncing.
@MainActor
@Observable
public final class ObserveWindowActivityMonitor {
    public static let defaultDebounceDuration: Duration = .milliseconds(250)

    public internal(set) var state: ObserveWindowActivityState
    public internal(set) var effectiveScenePhase: ScenePhase

    @ObservationIgnored private let debounceDuration: Duration
    @ObservationIgnored private let sleep: ObserveActivityDebounceSleep
    @ObservationIgnored internal var pendingTransitionTask: Task<Void, Never>?
    @ObservationIgnored private var transitionGeneration: UInt64 = 0

    #if os(macOS)
        @ObservationIgnored internal weak var observedWindow: NSWindow?
        @ObservationIgnored internal let windowTokenBag = ObserveNotificationTokenBag()
        @ObservationIgnored internal let globalTokenBag = ObserveNotificationTokenBag()
    #endif

    public init(
        initialState: ObserveWindowActivityState = ObserveWindowActivityState(),
        debounceDuration: Duration = ObserveWindowActivityMonitor.defaultDebounceDuration,
        sleep: @escaping ObserveActivityDebounceSleep = { duration in
            try await Task.sleep(for: duration)
        }
    ) {
        self.state = initialState
        self.effectiveScenePhase = initialState.targetPhase
        self.debounceDuration = debounceDuration
        self.sleep = sleep
        #if os(macOS)
            installGlobalObservers()
        #endif
    }

    deinit {
        pendingTransitionTask?.cancel()
        #if os(macOS)
            windowTokenBag.removeAll()
            globalTokenBag.removeAll()
        #endif
    }

    /// Mutates the underlying visibility state and schedules a debounced phase transition.
    public func updateState(_ mutate: (inout ObserveWindowActivityState) -> Void) {
        var next = state
        mutate(&next)
        guard next != state else {
            return
        }
        state = next
        schedulePhaseTransition(to: next.targetPhase)
    }

    /// Applies an occlusion-visibility change (true when any pixel of the window is visible).
    public func handleWindowOcclusionChanged(isVisible: Bool) {
        updateState { $0.isWindowVisible = isVisible }
    }

    /// Applies a miniaturize / deminiaturize transition.
    public func handleWindowMiniaturizedChanged(_ isMiniaturized: Bool) {
        updateState { $0.isMiniaturized = isMiniaturized }
    }

    /// Applies an application hide (`⌘H`) / unhide transition.
    public func handleApplicationHiddenChanged(_ isHidden: Bool) {
        updateState { $0.isAppHidden = isHidden }
    }

    /// Applies display sleep / wake state.
    public func handleScreensAsleepChanged(_ isAsleep: Bool) {
        updateState { $0.areScreensAsleep = isAsleep }
    }

    /// Applies fast-user-switch / screen-lock session state.
    public func handleSessionActiveChanged(_ isActive: Bool) {
        updateState { $0.isSessionInactive = !isActive }
    }

    /// Applies system sleep / wake state.
    public func handleSystemAsleepChanged(_ isAsleep: Bool) {
        updateState { $0.isSystemAsleep = isAsleep }
    }

    /// Awaits any currently pending debounced transition (for deterministic testing).
    public func flushPendingTransitionForTesting() async {
        await pendingTransitionTask?.value
    }

    private func schedulePhaseTransition(to target: ScenePhase) {
        pendingTransitionTask?.cancel()
        transitionGeneration &+= 1
        let generation = transitionGeneration

        if target == effectiveScenePhase {
            pendingTransitionTask = nil
            return
        }

        if debounceDuration == .zero {
            effectiveScenePhase = target
            pendingTransitionTask = nil
            return
        }

        pendingTransitionTask = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            do {
                try await self.sleep(self.debounceDuration)
            } catch {
                return
            }
            guard !Task.isCancelled, self.transitionGeneration == generation else {
                return
            }
            self.effectiveScenePhase = self.state.targetPhase
            self.pendingTransitionTask = nil
        }
    }
}
