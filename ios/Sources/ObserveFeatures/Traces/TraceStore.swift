// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store owning the Trace waterfall & span detail screen.
///
/// Loads `GET /v1/traces/{trace_id}` independently from a route's `traceID` value, reconstructs
/// span parentage via ``TraceWaterfallBuilder``, manages interactive linear region zoom and pan
/// over ``TraceTimeViewport``, tracks the selected span, and builds working drill-down routes
/// out to span-scoped Logs and correlated Issue detail while preserving ``timeRange``.
@MainActor
@Observable
public final class TraceStore {
    public let traceID: String
    public let timeRange: TimeRange
    public let projectID: String?
    public let serverURL: URL?

    public internal(set) var state: Loadable<TraceWaterfall> = .idle
    public internal(set) var selectedSpanID: String?
    public internal(set) var viewport: TraceTimeViewport = .full(totalDurationMilliseconds: 0)
    public internal(set) var isRefreshing: Bool = false

    @ObservationIgnored
    private let traceService: any TraceService
    @ObservationIgnored
    private let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored
    private let waterfallBuilder: @Sendable (TraceBundle) async -> TraceWaterfall
    @ObservationIgnored
    private var loadGeneration: UInt64 = 0
    @ObservationIgnored
    private var activeLoadTask: Task<Void, Never>?

    public convenience init(
        traceID: String,
        timeRange: TimeRange,
        projectID: String? = nil,
        traceService: any TraceService,
        serverURL: URL? = nil,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.init(
            traceID: traceID,
            timeRange: timeRange,
            projectID: projectID,
            traceService: traceService,
            serverURL: serverURL,
            onReenrollmentRequired: onReenrollmentRequired,
            waterfallBuilder: { TraceWaterfallBuilder.build(from: $0) }
        )
    }

    internal init(
        traceID: String,
        timeRange: TimeRange,
        projectID: String? = nil,
        traceService: any TraceService,
        serverURL: URL? = nil,
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        waterfallBuilder: @escaping @Sendable (TraceBundle) async -> TraceWaterfall
    ) {
        self.traceID = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        self.timeRange = timeRange
        let trimmedProjectID = projectID?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.projectID = trimmedProjectID?.isEmpty == false ? trimmedProjectID : nil
        self.traceService = traceService
        self.serverURL = serverURL
        self.onReenrollmentRequired = onReenrollmentRequired
        self.waterfallBuilder = waterfallBuilder
    }

    deinit {
        activeLoadTask?.cancel()
    }

    // MARK: - Derived State

    /// Loaded waterfall model when ``state`` is `.loaded`, otherwise `nil`.
    public var waterfall: TraceWaterfall? {
        state.value
    }

    /// Currently selected span row, or `nil` when no span is selected or the trace is not loaded.
    public var selectedSpan: TraceWaterfallRow? {
        guard let waterfall, let selectedSpanID else {
            return nil
        }
        return waterfall.row(for: selectedSpanID)
    }

    /// Adaptive ruler tick marks spanning the active ``viewport``.
    public var rulerTicks: [TraceRulerTick] {
        TraceWaterfallGeometry.rulerTicks(for: viewport)
    }

    /// Active zoom preset when ``viewport/zoomFactor`` closely matches a standard preset.
    public var activeZoomPreset: TraceZoomPreset? {
        guard let waterfall, waterfall.hasSpans else {
            return nil
        }
        if !viewport.isZoomed {
            return .fit
        }
        return TraceZoomPreset.allCases.first(where: { preset in
            preset != .fit && abs(viewport.zoomFactor - preset.factor) / preset.factor < 0.08
        })
    }

    /// Human-readable active zoom badge (for example, `"1×"`, `"10×"`, `"87×"`).
    public var zoomFactorLabel: String {
        let factor = viewport.zoomFactor
        if factor < 1.05 {
            return "1×"
        }
        if factor < 10 {
            let rounded = (factor * 10).rounded() / 10
            if rounded == rounded.rounded() {
                return "\(Int(rounded))×"
            }
            return String(format: "%.1f×", rounded)
        }
        return "\(Int(factor.rounded()))×"
    }

    // MARK: - Loading Lifecycle

    /// Loads the trace bundle if ``state`` is `.idle` or an earlier load was cancelled before completing.
    public func loadIfNeeded() async {
        let hasOrphanedLoadingState = state.isLoading && activeLoadTask == nil
        guard state.isIdle || hasOrphanedLoadingState else {
            return
        }
        await load()
    }

    /// Fetches `GET /v1/traces/{trace_id}` and builds the parentage-reconstructed waterfall.
    public func load() async {
        await runLoad(preserveLoadedState: false)
    }

    /// Invalidates the trace cache and reloads while keeping existing waterfall content visible.
    public func refresh() async {
        isRefreshing = true
        await traceService.invalidateCache()
        await runLoad(preserveLoadedState: state.isLoaded)
        isRefreshing = false
    }

    /// Retries loading after a failure.
    public func retry() async {
        await load()
    }

    /// Cancels any in-flight trace fetch when the view disappears.
    public func cancelPendingWork() {
        loadGeneration &+= 1
        activeLoadTask?.cancel()
        activeLoadTask = nil
        isRefreshing = false
    }

    // MARK: - Private Loading Helpers

    private func runLoad(preserveLoadedState: Bool) async {
        activeLoadTask?.cancel()
        activeLoadTask = nil

        loadGeneration &+= 1
        let generation = loadGeneration

        guard !traceID.isEmpty else {
            state = .failed(.badRequest(statusCode: 400, message: "Trace ID cannot be empty."))
            return
        }

        if !preserveLoadedState {
            state = .loading
        }

        let targetTraceID = traceID
        let targetProjectID = projectID
        let service = traceService
        let buildWaterfall = waterfallBuilder

        let task = Task { [weak self] in
            do {
                let waterfall = try await Self.fetchAndBuildWaterfall(
                    traceID: targetTraceID,
                    projectID: targetProjectID,
                    service: service,
                    buildWaterfall: buildWaterfall
                )
                guard !Task.isCancelled else {
                    return
                }
                self?.applyLoadedWaterfall(waterfall, generation: generation)
            } catch {
                self?.handleLoadFailure(error, generation: generation)
            }
        }

        activeLoadTask = task
        await task.value
        if generation == loadGeneration {
            activeLoadTask = nil
        }
    }

    private nonisolated static func fetchAndBuildWaterfall(
        traceID: String,
        projectID: String?,
        service: any TraceService,
        buildWaterfall: @Sendable (TraceBundle) async -> TraceWaterfall
    ) async throws -> TraceWaterfall {
        try Task.checkCancellation()
        let bundle = try await service.fetchTrace(traceID: traceID)
        try Task.checkCancellation()
        let scopedBundle: TraceBundle
        if let projectID {
            scopedBundle = TraceBundle(
                traceID: bundle.traceID,
                transactions: bundle.transactions.filter { $0.projectID == projectID },
                logs: bundle.logs.filter { $0.projectID == projectID },
                events: bundle.events.filter { $0.projectID == projectID }
            )
        } else {
            scopedBundle = bundle
        }
        return await buildWaterfall(scopedBundle)
    }

    private func applyLoadedWaterfall(_ waterfall: TraceWaterfall, generation: UInt64) {
        guard !Task.isCancelled, generation == loadGeneration else {
            return
        }

        let previousSelectedID = selectedSpanID
        let wasZoomed = viewport.isZoomed
        let previousStart = viewport.startMilliseconds
        let previousEnd = viewport.endMilliseconds

        state = .loaded(waterfall)

        if let previousSelectedID, waterfall.row(for: previousSelectedID) != nil {
            selectedSpanID = previousSelectedID
        } else {
            selectedSpanID = waterfall.defaultSelectedSpanID
        }

        if wasZoomed, waterfall.totalDurationMilliseconds > 0, previousStart < waterfall.totalDurationMilliseconds {
            viewport = TraceTimeViewport(
                startMilliseconds: previousStart,
                endMilliseconds: min(previousEnd, waterfall.totalDurationMilliseconds),
                totalDurationMilliseconds: waterfall.totalDurationMilliseconds
            )
        } else {
            viewport = .full(totalDurationMilliseconds: waterfall.totalDurationMilliseconds)
        }
    }

    private func handleLoadFailure(_ rawError: any Error, generation: UInt64) {
        guard !Task.isCancelled, generation == loadGeneration else {
            return
        }
        if rawError is CancellationError {
            return
        }
        let observeError: ObserveError
        if let typed = rawError as? ObserveError {
            observeError = typed
        } else {
            observeError = .transport(message: rawError.localizedDescription)
        }
        guard observeError != .cancelled else {
            return
        }
        state = .failed(observeError)
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }
}
