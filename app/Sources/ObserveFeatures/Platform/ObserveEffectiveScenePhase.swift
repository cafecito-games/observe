// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

private struct ObserveEffectiveScenePhaseOverrideKey: EnvironmentKey {
    static let defaultValue: ScenePhase? = nil
}

extension EnvironmentValues {
    /// Platform-normalized lifecycle activity signal for telemetry polling and SSE streams.
    ///
    /// - On iOS/iPadOS, forwards SwiftUI's `scenePhase` unchanged.
    /// - On macOS, driven by ``ObserveWindowActivityMonitor`` so any visible window remains `.active`
    ///   even when unfocused or when another application is frontmost, transitioning to `.background`
    ///   only when fully occluded, minimized, hidden, screen-locked, or asleep.
    public var observeEffectiveScenePhase: ScenePhase {
        get { self[ObserveEffectiveScenePhaseOverrideKey.self] ?? scenePhase }
        set { self[ObserveEffectiveScenePhaseOverrideKey.self] = newValue }
    }
}
