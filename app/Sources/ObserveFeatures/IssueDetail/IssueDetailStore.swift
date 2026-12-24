// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store owning the Issue detail screen: loading `GET /v1/issues/{group_id}`,
/// deriving 24-hour hourly event-rate buckets with recent-rise highlighting, formatting counts and
/// latest-event context, executing optimistic status mutations with rollback via ``IssueStatusMutator``,
/// persisting SwiftData bookmarks, and routing to trace and trace-scoped logs carrying the issue window.
@MainActor
@Observable
public final class IssueDetailStore {
    public let groupID: String
    public let timeRange: TimeRange
    public let serverID: String
    public let serverURL: URL?

    public internal(set) var state: Loadable<IssueDetail> = .idle
    public internal(set) var eventRateSeries: IssueEventRateSeries?
    public internal(set) var traceCorrelation: IssueDetailTraceCorrelation = .none
    public internal(set) var isRefreshing: Bool = false
    public internal(set) var isMutatingStatus: Bool = false
    public internal(set) var undoBanner: IssueUndoBanner?
    public internal(set) var mutationErrorBanner: IssueMutationErrorBanner?
    public internal(set) var isBookmarked: Bool = false
    public internal(set) var bookmarkErrorMessage: String?
    public internal(set) var gitHubStatus: ObserveGitHubStatus?
    public var isPresentingFileGitHubIssueSheet: Bool = false
    public internal(set) var fileGitHubIssuePresentationID: UUID = UUID()

    @ObservationIgnored
    internal let issueService: any IssueService
    @ObservationIgnored
    internal let traceService: (any TraceService)?
    @ObservationIgnored
    internal let githubService: (any GitHubIntegrationService)?
    @ObservationIgnored
    internal let systemService: (any SystemService)?
    @ObservationIgnored
    internal let authSessionPerformer: (any GitHubWebAuthSessionPerforming)?
    @ObservationIgnored
    internal let statusMutator: any IssueStatusMutator
    @ObservationIgnored
    internal let bookmarkStore: (any IssueBookmarkStoring)?
    @ObservationIgnored
    internal let eventLimit: Int?
    @ObservationIgnored
    internal let now: @Sendable () -> Date
    @ObservationIgnored
    internal let calendar: Calendar
    @ObservationIgnored
    internal let timeZone: TimeZone
    @ObservationIgnored
    internal let locale: Locale
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?
    @ObservationIgnored
    internal let onGitHubLinksUpdated: (@MainActor ([ObserveIssueGitHubLink]) -> Void)?

    @ObservationIgnored
    internal var loadGeneration: UInt64 = 0
    @ObservationIgnored
    internal var traceLoadGeneration: UInt64 = 0
    @ObservationIgnored
    internal var mutationRevision: UInt64 = 0
    @ObservationIgnored
    internal var activeLoadTask: Task<Task<Void, Never>?, Never>?
    @ObservationIgnored
    internal var activeTraceTask: Task<Void, Never>?
    @ObservationIgnored
    internal var activeMutationTask: Task<SerializedMutationOutcome, Never>?
    @ObservationIgnored
    internal var latestMutationToken: UUID?
    @ObservationIgnored
    internal var pendingMutationTargetStatus: IssueStatus?
    @ObservationIgnored
    internal var lastConfirmedIssue: IssueGroup?
    @ObservationIgnored
    internal var activeUndoRecord: DetailUndoRecord?

    public init(
        groupID: String,
        timeRange: TimeRange,
        serverID: String,
        issueService: any IssueService,
        traceService: (any TraceService)? = nil,
        githubService: (any GitHubIntegrationService)? = nil,
        systemService: (any SystemService)? = nil,
        authSessionPerformer: (any GitHubWebAuthSessionPerforming)? = nil,
        statusMutator: (any IssueStatusMutator)? = nil,
        bookmarkStore: (any IssueBookmarkStoring)? = nil,
        serverURL: URL? = nil,
        eventLimit: Int? = IssueEventRateBuilder.defaultEventLimit,
        now: @escaping @Sendable () -> Date = { Date() },
        calendar: Calendar = Calendar(identifier: .gregorian),
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX"),
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil,
        onGitHubLinksUpdated: (@MainActor ([ObserveIssueGitHubLink]) -> Void)? = nil
    ) {
        self.groupID = groupID
        self.timeRange = timeRange
        self.serverID = serverID
        self.serverURL = serverURL
        self.issueService = issueService
        self.traceService = traceService
        self.githubService = githubService
        self.systemService = systemService
        self.authSessionPerformer = authSessionPerformer
        self.statusMutator = statusMutator ?? ServiceIssueStatusMutator(issueService: issueService)
        self.bookmarkStore = bookmarkStore
        self.eventLimit = eventLimit
        self.now = now
        self.calendar = calendar
        self.timeZone = timeZone
        self.locale = locale
        self.onReenrollmentRequired = onReenrollmentRequired
        self.onGitHubLinksUpdated = onGitHubLinksUpdated

        refreshBookmarkState()
    }
}

extension IssueDetailStore {
    // MARK: - Loading Lifecycle

    /// Loads issue details when ``state`` is `.idle` or was interrupted by view disappearance.
    public func loadIfNeeded() async {
        let hasOrphanedLoadingState = state.isLoading && activeLoadTask == nil
        if state.isIdle || hasOrphanedLoadingState {
            await load()
            return
        }
        let hasOrphanedTraceLoading = traceCorrelation.isLoading && activeTraceTask == nil
        if hasOrphanedTraceLoading, let traceID = latestEventTraceID {
            let traceTask = startTraceCorrelationIfNeeded(
                traceID: traceID,
                preserveExistingForSameTrace: false
            )
            await traceTask?.value
        }
    }

    /// Fetches `GET /v1/issues/{group_id}` and computes the 24-hour event-rate series.
    public func load() async {
        await runLoad(preserveLoadedState: false)
    }

    /// Invalidates the issue and trace caches and reloads while keeping existing detail content visible.
    public func refresh() async {
        isRefreshing = true
        await issueService.invalidateCache()
        await traceService?.invalidateCache()
        await runLoad(preserveLoadedState: state.isLoaded)
        isRefreshing = false
    }

    /// Retries loading after a failure.
    public func retry() async {
        await load()
    }

    /// Cancels any in-flight detail or trace fetch when the screen disappears.
    public func cancelPendingWork() {
        loadGeneration &+= 1
        activeLoadTask?.cancel()
        activeLoadTask = nil
        cancelTraceCorrelationTask(resetState: false)
        isRefreshing = false
    }

    internal func invalidateInFlightLoadsForMutation() {
        loadGeneration &+= 1
        mutationRevision &+= 1
        activeLoadTask?.cancel()
        activeLoadTask = nil
        isRefreshing = false
    }

    private func runLoad(preserveLoadedState: Bool) async {
        activeLoadTask?.cancel()
        activeLoadTask = nil
        if !preserveLoadedState {
            cancelTraceCorrelationTask(resetState: true)
        }

        loadGeneration &+= 1
        let generation = loadGeneration
        let startedMutationRevision = mutationRevision

        if !preserveLoadedState {
            state = .loading
        }

        let task = makeDetailFetchTask(
            preserveTraceCorrelation: preserveLoadedState,
            generation: generation,
            startedMutationRevision: startedMutationRevision
        )
        activeLoadTask = task
        let startedTraceTask = await task.value
        if generation == loadGeneration {
            activeLoadTask = nil
        }
        if let startedTraceTask {
            await startedTraceTask.value
        }
    }

    private func makeDetailFetchTask(
        preserveTraceCorrelation: Bool,
        generation: UInt64,
        startedMutationRevision: UInt64
    ) -> Task<Task<Void, Never>?, Never> {
        let targetGroupID = groupID
        let limit = eventLimit
        let service = issueService
        let optionalGitHubService = githubService

        return Task<Task<Void, Never>?, Never> { [weak self] in
            do {
                let fetched = try await service.fetchIssueDetail(groupID: targetGroupID, eventLimit: limit)
                guard !Task.isCancelled else {
                    return nil
                }
                let fetchedGitHubStatus =
                    if let optionalGitHubService {
                        try? await optionalGitHubService.fetchGitHubStatus()
                    } else {
                        nil as ObserveGitHubStatus?
                    }
                guard !Task.isCancelled else {
                    return nil
                }
                return self?.applyLoadedDetail(
                    fetched,
                    gitHubStatus: fetchedGitHubStatus,
                    preserveTraceCorrelation: preserveTraceCorrelation,
                    generation: generation,
                    startedMutationRevision: startedMutationRevision
                )
            } catch {
                self?.handleLoadFailure(
                    error,
                    generation: generation,
                    startedMutationRevision: startedMutationRevision
                )
                return nil
            }
        }
    }

    private func applyLoadedDetail(
        _ fetched: IssueDetail,
        gitHubStatus: ObserveGitHubStatus?,
        preserveTraceCorrelation: Bool,
        generation: UInt64,
        startedMutationRevision: UInt64
    ) -> Task<Void, Never>? {
        guard generation == loadGeneration, startedMutationRevision == mutationRevision else {
            return nil
        }

        if let gitHubStatus {
            self.gitHubStatus = gitHubStatus
        }
        lastConfirmedIssue = fetched.issue
        let reconciledDetail: IssueDetail
        if let pendingStatus = pendingMutationTargetStatus {
            reconciledDetail = IssueDetail(
                issue: Self.issueWithStatus(fetched.issue, status: pendingStatus),
                events: fetched.events
            )
        } else {
            reconciledDetail = fetched
        }

        state = .loaded(reconciledDetail)
        eventRateSeries = IssueEventRateBuilder.build24HourSeries(
            from: reconciledDetail.events,
            level: reconciledDetail.issue.level,
            referenceDate: now(),
            calendar: calendar
        )
        refreshBookmarkState()

        return startTraceCorrelationIfNeeded(
            traceID: latestEventTraceID,
            preserveExistingForSameTrace: preserveTraceCorrelation
        )
    }

    private func handleLoadFailure(
        _ error: any Error,
        generation: UInt64,
        startedMutationRevision: UInt64
    ) {
        guard !Task.isCancelled, generation == loadGeneration, startedMutationRevision == mutationRevision else {
            return
        }
        let observeError = ServiceIssueStatusMutator.classifyError(error)
        guard observeError != .cancelled else {
            return
        }
        cancelTraceCorrelationTask(resetState: true)
        state = .failed(observeError)
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }
}

extension IssueDetailStore {
    // MARK: - Bookmarks

    /// Refreshes ``isBookmarked`` from the injected SwiftData bookmark store.
    public func refreshBookmarkState() {
        guard let bookmarkStore else {
            isBookmarked = false
            return
        }
        do {
            isBookmarked = try bookmarkStore.isBookmarked(serverID: serverID, groupID: groupID)
        } catch {
            bookmarkErrorMessage = "Could not read bookmark state. \(error.localizedDescription)"
        }
    }

    /// Toggles the SwiftData bookmark for this issue and updates ``isBookmarked``.
    public func toggleBookmark() {
        guard let bookmarkStore else {
            return
        }
        bookmarkErrorMessage = nil
        do {
            if isBookmarked {
                try bookmarkStore.removeBookmark(serverID: serverID, groupID: groupID)
                isBookmarked = false
            } else {
                let title = issue?.title ?? groupID
                _ = try bookmarkStore.bookmark(
                    serverID: serverID,
                    groupID: groupID,
                    title: title,
                    bookmarkedAt: now()
                )
                isBookmarked = true
            }
        } catch {
            bookmarkErrorMessage = "Could not update bookmark. \(error.localizedDescription)"
        }
    }

    /// Dismisses any surfaced bookmark persistence error message.
    public func dismissBookmarkError() {
        bookmarkErrorMessage = nil
    }

    // MARK: - Links Out

    /// Opens the latest event's trace on the Traces stack carrying this screen's ``timeRange``.
    /// No-op when the trace has not resolved to any spans or correlated events.
    public func openTrace(using router: AppRouter) {
        guard let destination = traceLinkDestination, destination.hasOpenTraceLink else {
            return
        }
        router.openTrace(traceID: destination.traceID, timeRange: destination.timeRange)
    }

    /// Opens trace-scoped logs on the Logs stack carrying this screen's ``timeRange``.
    /// No-op when the trace has not resolved to any correlated logs.
    public func openTraceLogs(using router: AppRouter) {
        guard let destination = traceLinkDestination, destination.hasTraceLogsLink else {
            return
        }
        router.openScopedLogs(destination.logScope)
    }
}

internal struct DetailUndoRecord: Sendable {
    let id: UUID
    let originalIssue: IssueGroup
    let previousStatus: IssueStatus
    let appliedStatus: IssueStatus
}

internal struct SerializedMutationOutcome: Sendable {
    let result: Result<IssueGroup, ObserveError>
    let baselineIssue: IssueGroup
}
