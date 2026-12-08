// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store backing the **Traces** tab root screen.
///
/// Loads recent performance transactions via `GET /v1/transactions` for the active time range and
/// lets the operator either tap a transaction to open its waterfall or enter any trace ID directly
/// to jump straight to ``TracesRoute/traceDetail(traceID:timeRange:)``.
@MainActor
@Observable
public final class TracesListStore {
    public static let defaultLimit = 50

    public let serverURL: URL?
    public let limit: Int

    public internal(set) var timeRange: TimeRange
    public internal(set) var state: Loadable<[TransactionRecord]> = .idle
    public internal(set) var isRefreshing: Bool = false
    public var traceIDInput: String = ""

    @ObservationIgnored
    private let traceService: any TraceService
    @ObservationIgnored
    private let now: @Sendable () -> Date
    @ObservationIgnored
    private let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored
    private var loadGeneration: UInt64 = 0
    @ObservationIgnored
    private var activeLoadTask: Task<Void, Never>?

    public init(
        traceService: any TraceService,
        timeRange: TimeRange = .last1Hour,
        serverURL: URL? = nil,
        limit: Int = TracesListStore.defaultLimit,
        now: @escaping @Sendable () -> Date = { Date() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.traceService = traceService
        self.timeRange = timeRange
        self.serverURL = serverURL
        self.limit = max(1, limit)
        self.now = now
        self.onReenrollmentRequired = onReenrollmentRequired
    }

    deinit {
        activeLoadTask?.cancel()
    }

    // MARK: - Derived State

    /// Trimmed non-empty trace ID or search string entered in the lookup bar.
    public var normalizedLookupInput: String? {
        let trimmed = traceIDInput.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// `true` when the lookup bar contains a non-empty trace ID that can be opened directly.
    public var canOpenLookupTraceID: Bool {
        normalizedLookupInput != nil
    }

    /// Loaded transactions sorted newest-first and filtered by ``traceIDInput`` when non-empty.
    public var filteredTransactions: [TransactionRecord] {
        guard let transactions = state.value else {
            return []
        }
        guard let needle = normalizedLookupInput?.lowercased() else {
            return transactions
        }
        return transactions.filter { transaction in
            transaction.traceID.lowercased().contains(needle)
                || transaction.name.lowercased().contains(needle)
                || (transaction.operation?.lowercased().contains(needle) ?? false)
                || (transaction.service?.lowercased().contains(needle) ?? false)
        }
    }

    /// Formats a transaction's end timestamp relative to the injectable clock.
    public func relativeTimestamp(for transaction: TransactionRecord) -> String {
        ObserveRelativeTimestampFormatter.format(transaction.timestamp, relativeTo: now())
    }

    // MARK: - Loading Lifecycle

    /// Loads recent transactions when ``state`` is `.idle` or an earlier load was interrupted.
    public func loadIfNeeded() async {
        let hasOrphanedLoadingState = state.isLoading && activeLoadTask == nil
        guard state.isIdle || hasOrphanedLoadingState else {
            return
        }
        await load()
    }

    /// Fetches recent transactions for ``timeRange``.
    public func load() async {
        await runLoad(preserveLoadedState: false)
    }

    /// Invalidates the trace cache and reloads recent transactions.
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

    /// Updates ``timeRange`` and reloads recent transactions if the range changed.
    public func updateTimeRange(_ newTimeRange: TimeRange) async {
        guard newTimeRange != timeRange else {
            return
        }
        timeRange = newTimeRange
        await load()
    }

    /// Cancels any in-flight transaction list fetch.
    public func cancelPendingWork() {
        loadGeneration &+= 1
        activeLoadTask?.cancel()
        activeLoadTask = nil
        isRefreshing = false
    }

    // MARK: - Navigation

    /// Pushes ``TracesRoute/traceDetail(traceID:timeRange:)`` for `traceID`.
    public func openTrace(traceID: String, using router: AppRouter) {
        let trimmed = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return
        }
        router.openTrace(traceID: trimmed, timeRange: timeRange)
    }

    /// Opens the trace ID currently typed in ``traceIDInput`` if non-empty.
    @discardableResult
    public func openLookupTrace(using router: AppRouter) -> Bool {
        guard let target = normalizedLookupInput else {
            return false
        }
        router.openTrace(traceID: target, timeRange: timeRange)
        return true
    }

    // MARK: - Private Helpers

    private func runLoad(preserveLoadedState: Bool) async {
        activeLoadTask?.cancel()
        activeLoadTask = nil

        loadGeneration &+= 1
        let generation = loadGeneration

        if !preserveLoadedState {
            state = .loading
        }

        let query = TransactionQuery(timeRange: timeRange, limit: limit)
        let service = traceService

        let task = Task { [weak self] in
            do {
                let records = try await service.fetchTransactions(query)
                guard !Task.isCancelled else {
                    return
                }
                self?.applyLoadedTransactions(records, generation: generation)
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

    private func applyLoadedTransactions(_ records: [TransactionRecord], generation: UInt64) {
        guard generation == loadGeneration else {
            return
        }
        let sorted = records.sorted { lhs, rhs in
            if lhs.timestamp != rhs.timestamp {
                return lhs.timestamp > rhs.timestamp
            }
            if lhs.durationMilliseconds != rhs.durationMilliseconds {
                return lhs.durationMilliseconds > rhs.durationMilliseconds
            }
            return lhs.eventID < rhs.eventID
        }
        state = .loaded(sorted)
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
