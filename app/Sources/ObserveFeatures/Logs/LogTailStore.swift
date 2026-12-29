// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store managing initial paginated history (`GET /v1/logs`), live SSE
/// tailing (`GET /v1/logs/tail`), bounded-buffer oldest-record eviction, exponential backoff
/// reconnection retaining visible rows, pause-without-disconnecting, jump-to-live, and scoped entry.
@MainActor
@Observable
public final class LogTailStore {
    public typealias SleepClosure = @Sendable (Duration) async throws -> Void
    public typealias ClockClosure = @Sendable () -> Date
    public typealias RandomUnitClosure = @Sendable () -> Double

    public static let defaultMaxBufferCount = 1_000
    public static let defaultPageSize = 100
    public static let defaultFacetPreviewDebounce: Duration = .milliseconds(250)
    public static let defaultLiveBatchInterval: Duration = .milliseconds(50)

    public let isScoped: Bool
    public let maxBufferCount: Int
    public let pageSize: Int
    public let reconnectPolicy: LogTailReconnectPolicy
    public let facetPreviewDebounce: Duration
    public let liveBatchInterval: Duration

    public internal(set) var loadState: Loadable<[LogRecord]> = .idle
    public internal(set) var entries: [LogEntry] = []
    public internal(set) var streamState: LogTailStreamState = .idle
    public internal(set) var filter: LogFilterState
    public internal(set) var isPaused: Bool = false
    public internal(set) var isScrolledAwayFromLive: Bool = false
    public internal(set) var pendingBufferedEntries: [LogEntry] = []
    public internal(set) var expandedRecordIDs: Set<String> = []
    public internal(set) var hasMoreHistory: Bool = false
    public internal(set) var isLoadingMoreHistory: Bool = false
    public internal(set) var scrollToLiveToken: Int = 0
    public internal(set) var lastUpdatedAt: Date?
    public internal(set) var isVisible: Bool = false
    public internal(set) var isAppActive: Bool = true
    public internal(set) var facetDiscovery: LogFacetDiscoveryState = LogFacetDiscoveryState()
    public internal(set) var wildcardPreview: LogWildcardPreviewState = LogWildcardPreviewState()
    public internal(set) var activeServerID: String?
    public internal(set) var savedFilterRecords: [SavedLogFilterRecord] = []
    public internal(set) var savedFiltersPersistenceError: String?
    public internal(set) var savedFilterStatusMessage: String?

    @ObservationIgnored
    internal let logService: any LogService
    @ObservationIgnored
    internal let savedFilterStore: (any SavedLogFilterStoring)?
    @ObservationIgnored
    internal let sleep: SleepClosure
    @ObservationIgnored
    internal let liveBatchSleep: SleepClosure
    @ObservationIgnored
    internal let now: ClockClosure
    @ObservationIgnored
    internal let randomUnit: RandomUnitClosure
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    @ObservationIgnored
    internal var entryBuffer: LogEntryBuffer
    @ObservationIgnored
    internal var pausedEntryBuffer: LogEntryBuffer
    @ObservationIgnored
    internal var pendingLiveEntries: [LogEntry] = []
    @ObservationIgnored
    internal var pendingPausedEntries: [LogEntry] = []
    @ObservationIgnored
    internal var nextCursor: String?
    @ObservationIgnored
    internal var activeHistoryTimeRange: TimeRange?
    @ObservationIgnored
    internal var nextArrivalSequence: UInt64 = 0
    @ObservationIgnored
    internal var sessionGeneration: UInt64 = 0
    @ObservationIgnored
    internal var liveBatchFlushToken: UInt64 = 0
    @ObservationIgnored
    internal var livePublishCount: Int = 0
    @ObservationIgnored
    internal var hasUnpublishedLiveChanges: Bool = false
    @ObservationIgnored
    internal var hasUnpublishedPausedChanges: Bool = false
    @ObservationIgnored
    internal var facetGeneration: UInt64 = 0
    @ObservationIgnored
    internal var wildcardPreviewGeneration: UInt64 = 0
    @ObservationIgnored
    internal var isStarted: Bool = false
    @ObservationIgnored
    internal var isLifecycleManaged: Bool = false
    @ObservationIgnored
    internal var isTailSuspendedForLifecycle: Bool = false
    @ObservationIgnored
    internal var loadTask: Task<Void, Never>?
    @ObservationIgnored
    internal var loadMoreTask: Task<Void, Never>?
    @ObservationIgnored
    internal var tailTask: Task<Void, Never>?
    @ObservationIgnored
    internal var liveBatchFlushTask: Task<Void, Never>?
    @ObservationIgnored
    internal var facetDiscoveryTask: Task<Void, Never>?
    @ObservationIgnored
    internal var wildcardPreviewTask: Task<Void, Never>?
    @ObservationIgnored
    internal var lastRequestedFacetQuery: LogFacetQuery?

    public init(
        logService: any LogService,
        initialFilter: LogFilterState = LogFilterState(),
        isScoped: Bool = false,
        serverID: String? = nil,
        savedFilterStore: (any SavedLogFilterStoring)? = nil,
        maxBufferCount: Int = LogTailStore.defaultMaxBufferCount,
        pageSize: Int = LogTailStore.defaultPageSize,
        reconnectPolicy: LogTailReconnectPolicy = .default,
        facetPreviewDebounce: Duration = LogTailStore.defaultFacetPreviewDebounce,
        liveBatchInterval: Duration = LogTailStore.defaultLiveBatchInterval,
        sleep: @escaping SleepClosure = { duration in try await Task.sleep(for: duration) },
        liveBatchSleep: @escaping SleepClosure = { duration in try await Task.sleep(for: duration) },
        now: @escaping ClockClosure = { Date() },
        randomUnit: @escaping RandomUnitClosure = { Double.random(in: 0...1) },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        let clampedBufferCount = max(1, maxBufferCount)
        self.logService = logService
        self.filter = initialFilter.normalized()
        self.isScoped = isScoped
        self.activeServerID = isScoped ? nil : serverID
        self.savedFilterStore = isScoped ? nil : savedFilterStore
        self.maxBufferCount = clampedBufferCount
        self.pageSize = max(1, pageSize)
        self.reconnectPolicy = reconnectPolicy
        self.facetPreviewDebounce = facetPreviewDebounce
        self.liveBatchInterval = liveBatchInterval
        self.sleep = sleep
        self.liveBatchSleep = liveBatchSleep
        self.now = now
        self.randomUnit = randomUnit
        self.onReenrollmentRequired = onReenrollmentRequired
        self.entryBuffer = LogEntryBuffer(maxCount: clampedBufferCount)
        self.pausedEntryBuffer = LogEntryBuffer(maxCount: clampedBufferCount)

        if !isScoped, savedFilterStore != nil, serverID != nil {
            loadSavedFilters()
        }
    }

    /// Creates a scoped store initialized strictly from `scope` without reading or modifying any
    /// tab-level log filter state. Scoped stores never enable saved-filter persistence or recall.
    public convenience init(
        logService: any LogService,
        scope: LogScope,
        maxBufferCount: Int = LogTailStore.defaultMaxBufferCount,
        pageSize: Int = LogTailStore.defaultPageSize,
        reconnectPolicy: LogTailReconnectPolicy = .default,
        facetPreviewDebounce: Duration = LogTailStore.defaultFacetPreviewDebounce,
        liveBatchInterval: Duration = LogTailStore.defaultLiveBatchInterval,
        sleep: @escaping SleepClosure = { duration in try await Task.sleep(for: duration) },
        liveBatchSleep: @escaping SleepClosure = { duration in try await Task.sleep(for: duration) },
        now: @escaping ClockClosure = { Date() },
        randomUnit: @escaping RandomUnitClosure = { Double.random(in: 0...1) },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.init(
            logService: logService,
            initialFilter: LogFilterState(scope: scope),
            isScoped: true,
            serverID: nil,
            savedFilterStore: nil,
            maxBufferCount: maxBufferCount,
            pageSize: pageSize,
            reconnectPolicy: reconnectPolicy,
            facetPreviewDebounce: facetPreviewDebounce,
            liveBatchInterval: liveBatchInterval,
            sleep: sleep,
            liveBatchSleep: liveBatchSleep,
            now: now,
            randomUnit: randomUnit,
            onReenrollmentRequired: onReenrollmentRequired
        )
    }

    deinit {
        loadTask?.cancel()
        loadMoreTask?.cancel()
        tailTask?.cancel()
        liveBatchFlushTask?.cancel()
        facetDiscoveryTask?.cancel()
        wildcardPreviewTask?.cancel()
    }
}

extension LogTailStore {
    // MARK: - Derived State

    /// Visible buffered log records in newest-first display order.
    public var records: [LogRecord] {
        entries.map(\.record)
    }

    /// Incoming SSE log records buffered while paused and awaiting delivery on resume.
    public var pendingBufferedRecords: [LogRecord] {
        pendingBufferedEntries.map(\.record)
    }

    /// Active query window carried forward when navigating to correlated traces or issues.
    public var activeTimeRange: TimeRange {
        filter.timeRange
    }

    /// Count of incoming SSE records buffered while paused and awaiting delivery on resume.
    public var pendingBufferedCount: Int {
        pendingBufferedEntries.count
    }

    /// Count of live SSE records currently staged in the short-window coalescing batch.
    internal var pendingLiveBatchCount: Int {
        pendingLiveEntries.count + pendingPausedEntries.count
    }

    /// `true` when the SSE tail is waiting to reconnect after a transient drop.
    public var isReconnecting: Bool {
        if case .reconnecting = streamState {
            return true
        }
        return false
    }

    /// `true` when the Jump-to-live affordance should be shown.
    public var shouldShowJumpToLive: Bool {
        isScrolledAwayFromLive || isPaused
    }

    /// Severity-colored volume histogram derived from the currently visible records.
    public var volumeSummary: LogVolumeSummary {
        LogVolumeHistogramBuilder.build(
            entries: entries,
            timeRange: filter.timeRange,
            now: lastUpdatedAt ?? now()
        )
    }

    // MARK: - Pause, Resume, Jump-to-Live, and Expansion

    /// Pauses appending incoming SSE records to the visible list without dropping the SSE connection.
    public func pause() {
        guard !isPaused else {
            return
        }
        cancelLiveBatchFlushTask()
        flushPendingLiveBatch(generation: sessionGeneration)
        isPaused = true
    }

    /// Resumes live appending, flushing buffered records received while paused and jumping to live.
    public func resume() {
        guard isPaused else {
            return
        }
        isPaused = false
        flushPendingBufferedRecords()
        isScrolledAwayFromLive = false
        scrollToLiveToken &+= 1
    }

    /// Toggles between paused and live-appending states without disconnecting the SSE stream.
    public func togglePause() {
        if isPaused {
            resume()
        } else {
            pause()
        }
    }

    /// Updates whether the user has scrolled away from the top live edge.
    public func setScrolledAwayFromLive(_ scrolledAway: Bool) {
        isScrolledAwayFromLive = scrolledAway
    }

    /// Returns the view to the live top edge, resuming if paused and delivering buffered records.
    public func jumpToLive() {
        if isPaused {
            isPaused = false
            flushPendingBufferedRecords()
        } else {
            cancelLiveBatchFlushTask()
            flushPendingLiveBatch(generation: sessionGeneration)
        }
        isScrolledAwayFromLive = false
        scrollToLiveToken &+= 1
        if case .failed(let error) = streamState, error.isRetryable {
            reconnectNow()
        }
    }

    public func toggleExpanded(recordID: String) {
        if expandedRecordIDs.contains(recordID) {
            expandedRecordIDs.remove(recordID)
        } else {
            expandedRecordIDs.insert(recordID)
        }
    }

    public func isExpanded(recordID: String) -> Bool {
        expandedRecordIDs.contains(recordID)
    }
}
