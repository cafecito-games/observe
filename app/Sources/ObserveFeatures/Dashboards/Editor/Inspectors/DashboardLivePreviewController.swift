// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import SwiftUI

/// Snapshot of the most recent successful live preview rendered for a single widget identity so
/// incomplete or locally invalid edits keep it visible (dimmed) instead of erasing the chart.
public struct DashboardLastGoodPreviewSnapshot: Sendable, Equatable {
    public let widgetID: UUID
    public let widgetRawType: String
    public let widget: DashboardWidget
    public let position: DashboardWidgetPosition
    public let document: DashboardDocument
    public let runtimeState: DashboardWidgetRuntimeState
    public let capturedAt: Date

    public init(
        widgetID: UUID,
        widgetRawType: String,
        widget: DashboardWidget,
        position: DashboardWidgetPosition,
        document: DashboardDocument,
        runtimeState: DashboardWidgetRuntimeState,
        capturedAt: Date
    ) {
        self.widgetID = widgetID
        self.widgetRawType = widgetRawType
        self.widget = widget
        self.position = position
        self.document = document
        self.runtimeState = runtimeState
        self.capturedAt = capturedAt
    }
}

/// Presentation phase of the live widget preview inside the edit-mode inspector/canvas.
public enum DashboardLivePreviewPhase: Sendable, Equatable {
    case idle
    case debouncing
    case live
    case dimmedLastGood(lastGood: DashboardLastGoodPreviewSnapshot, overlayMessage: String)
    case incompletePlaceholder(message: String)
}

/// `@MainActor @Observable` coordinator enforcing the Stage 4 live-preview policy on top of the
/// existing Stage 3 ``DashboardStore`` and ``DashboardQueryPlanner``.
@MainActor
@Observable
public final class DashboardLivePreviewController {
    public nonisolated static let defaultDebounceInterval: Duration = .milliseconds(300)

    public internal(set) var phase: DashboardLivePreviewPhase = .idle
    public internal(set) var activeWidgetID: UUID?
    public internal(set) var activeWidgetRawType: String?
    public internal(set) var activeWidgetPosition: DashboardWidgetPosition?
    public internal(set) var lastPreviewError: ObserveError?
    public internal(set) var isPreviewRunning: Bool = false
    public internal(set) var previewExecutionCount: Int = 0
    public internal(set) var cancelledPreviewCount: Int = 0

    /// Underlying Stage 3 store driving query planning, concurrency caps, and stream bounds.
    public let previewStore: DashboardStore
    public let rendererRegistry: DashboardWidgetRendererRegistry

    @ObservationIgnored internal let previewBoardID: DashboardCatalogID
    @ObservationIgnored internal let debounceInterval: Duration
    @ObservationIgnored internal let debounceSleep: DashboardSleepClosure
    @ObservationIgnored internal let clock: ObserveClock
    @ObservationIgnored internal var previewGeneration: UInt64 = 0
    @ObservationIgnored internal var activeTask: Task<Void, Never>?
    @ObservationIgnored internal var lastGoodByWidgetID: [UUID: DashboardLastGoodPreviewSnapshot] = [:]

    public init(
        dashboardName: String,
        services: ObserveServiceContainer,
        catalogStore: DashboardCatalogStore? = nil,
        rendererRegistry: DashboardWidgetRendererRegistry = .default,
        debounceInterval: Duration = DashboardLivePreviewController.defaultDebounceInterval,
        now: @escaping ObserveClock = { Date() },
        debounceSleep: @escaping DashboardSleepClosure = { duration in
            try await Task.sleep(for: duration)
        },
        storeSleep: @escaping DashboardSleepClosure = { duration in
            try await Task.sleep(for: duration)
        },
        streamReconnectSleep: @escaping DashboardSleepClosure = { duration in
            try await Task.sleep(for: duration)
        },
        planCompiler: @escaping DashboardPlanCompiler = { document, viewerState, metricDiscovery, compileNow in
            DashboardQueryPlanner.compile(
                document: document,
                viewerState: viewerState,
                metricDiscovery: metricDiscovery,
                now: compileNow
            )
        }
    ) {
        let boardID = DashboardCatalogID(source: .local, stableID: "edit-preview-\(dashboardName)")
        self.previewBoardID = boardID
        self.rendererRegistry = rendererRegistry
        self.debounceInterval = debounceInterval
        self.debounceSleep = debounceSleep
        self.clock = now

        let resolvedCatalogStore =
            catalogStore
            ?? DashboardCatalogStore(
                serverProfileID: "edit-preview",
                dashboardService: services.dashboards,
                localRepository: InMemoryLocalDashboardRepository()
            )

        self.previewStore = DashboardStore(
            boardID: boardID,
            catalogStore: resolvedCatalogStore,
            services: services,
            refreshPolicy: .manualOnly,
            now: now,
            sleep: storeSleep,
            streamReconnectSleep: streamReconnectSleep,
            planCompiler: planCompiler
        )
    }

    deinit {
        activeTask?.cancel()
    }

    public var activeLogStreamKeys: [CanonicalLogStreamRequest] {
        previewStore.activeLogStreamKeys
    }

    public func lastGoodPreview(for widgetID: UUID) -> DashboardLastGoodPreviewSnapshot? {
        lastGoodByWidgetID[widgetID]
    }

    public var currentWidgetRuntimeState: DashboardWidgetRuntimeState? {
        guard let position = activeWidgetPosition else { return nil }
        return previewStore.widgetState(at: position)
    }

    /// Cancels all pending preview work and closes every active Stage 3 stream immediately.
    public func stop() {
        cancelPendingPreviewWork()
        previewStore.onDisappear()
        previewStore.stopAllStreams()
        isPreviewRunning = false
        phase = .idle
    }

    /// Awaits completion of the currently scheduled debounced preview task.
    public func waitForPendingPreview() async {
        await activeTask?.value
    }
}
