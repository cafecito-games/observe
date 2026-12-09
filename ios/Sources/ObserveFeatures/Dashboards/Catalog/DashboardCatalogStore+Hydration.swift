// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCatalogStore {
    internal struct PublishedDocumentCacheKey: Hashable, Sendable {
        let name: String
        let revision: Int64
    }

    internal struct PublishedEntryState {
        var summary: DashboardSummary
        var lastGoodRecord: DashboardRecord?
        var isHydrating: Bool
        var hydrationError: ObserveError?
    }

    private struct HydrationOutcome: Sendable {
        let summary: DashboardSummary
        let result: Result<DashboardRecord, ObserveError>
    }

    // MARK: - Two-Phase Refresh

    internal func runCatalogRefresh(invalidateServiceCache: Bool) async {
        cancelAllActiveWork()
        let generation = refreshGeneration

        guard ensureLocalRepositoryOpen() else {
            return
        }

        if catalogState.isIdle {
            catalogState = .loading
        }
        isRefreshing = true

        let task = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            await self.executeRefresh(
                invalidateServiceCache: invalidateServiceCache,
                generation: generation
            )
        }

        activeRefreshTask = task
        await task.value
    }

    private func executeRefresh(
        invalidateServiceCache: Bool,
        generation: UInt64
    ) async {
        defer {
            if refreshGeneration == generation {
                isRefreshing = false
                activeRefreshTask = nil
            }
        }

        guard loadLocalPhase(generation: generation) else {
            return
        }

        if invalidateServiceCache {
            await dashboardService.invalidateCache()
        }

        guard isActiveGeneration(generation) else {
            return
        }

        guard let hydrationTargets = await fetchPublishedSummariesPhase(generation: generation),
            !hydrationTargets.isEmpty
        else {
            return
        }

        await hydratePublishedTargets(hydrationTargets, generation: generation)
    }

    private func loadLocalPhase(generation: UInt64) -> Bool {
        do {
            try loadLocalRecordsFromRepository()
            return isActiveGeneration(generation)
        } catch {
            if isActiveGeneration(generation) {
                failLocalStorage(with: error)
            }
            return false
        }
    }

    private func fetchPublishedSummariesPhase(generation: UInt64) async -> [DashboardSummary]? {
        do {
            let rawSummaries = try await dashboardService.listDashboards()
            guard isActiveGeneration(generation) else {
                return nil
            }
            let targets = applyPublishedSummaries(rawSummaries)
            rebuildAndPublishCatalog()
            return targets
        } catch {
            guard isActiveGeneration(generation) else {
                return nil
            }
            handlePublishedListFailure(error)
            return nil
        }
    }

    private func isActiveGeneration(_ generation: UInt64) -> Bool {
        !Task.isCancelled && refreshGeneration == generation
    }

    internal func loadLocalRecordsFromRepository() throws {
        guard let localRepository else {
            throw LocalDashboardRepositoryError.storageUnavailable(
                message: localStorageError?.localizedDescription ?? "Local dashboard store is not open."
            )
        }
        cachedLocalRecords = try localRepository.fetchDashboards(forServerProfileID: serverProfileID)
        hasLoadedLocalRecords = true
        localStorageError = nil
    }

    // MARK: - Published Summary Merge & Cache Reuse

    private func applyPublishedSummaries(_ rawSummaries: [DashboardSummary]) -> [DashboardSummary] {
        let deduplicatedByName = Self.deduplicateSummaries(rawSummaries)
        let orderedSummaries = deduplicatedByName.values.sorted(by: Self.areSummariesInOrder)

        pruneRemovedPublishedState(activeSummariesByName: deduplicatedByName)
        latestPublishedSummaries = deduplicatedByName
        publishedListState = .loaded(orderedSummaries)
        publishedRefreshError = nil

        return reconcilePublishedEntryStates(for: orderedSummaries)
    }

    private static func deduplicateSummaries(_ rawSummaries: [DashboardSummary]) -> [String: DashboardSummary] {
        var result: [String: DashboardSummary] = [:]
        result.reserveCapacity(rawSummaries.count)
        for summary in rawSummaries {
            if let existing = result[summary.name] {
                let isNewerRevision = summary.revision > existing.revision
                let isNewerTimestamp = summary.revision == existing.revision && summary.updatedAt > existing.updatedAt
                if isNewerRevision || isNewerTimestamp {
                    result[summary.name] = summary
                }
            } else {
                result[summary.name] = summary
            }
        }
        return result
    }

    private static func areSummariesInOrder(_ lhs: DashboardSummary, _ rhs: DashboardSummary) -> Bool {
        let titleOrder = lhs.title.localizedCaseInsensitiveCompare(rhs.title)
        if titleOrder != .orderedSame {
            return titleOrder == .orderedAscending
        }
        let nameOrder = lhs.name.localizedCaseInsensitiveCompare(rhs.name)
        if nameOrder != .orderedSame {
            return nameOrder == .orderedAscending
        }
        return lhs.name < rhs.name
    }

    private func pruneRemovedPublishedState(activeSummariesByName: [String: DashboardSummary]) {
        let activeNames = Set(activeSummariesByName.keys)
        for removedName in publishedEntryStates.keys where !activeNames.contains(removedName) {
            publishedEntryStates.removeValue(forKey: removedName)
            perEntryHydrationGeneration[removedName, default: 0] &+= 1
            activeEntryHydrationTasks.removeValue(forKey: removedName)?.cancel()
        }
        publishedRecordCache = publishedRecordCache.filter { key, _ in
            guard let activeSummary = activeSummariesByName[key.name] else {
                return false
            }
            return key.revision >= activeSummary.revision
        }
    }

    private func reconcilePublishedEntryStates(for orderedSummaries: [DashboardSummary]) -> [DashboardSummary] {
        var targetsToHydrate: [DashboardSummary] = []
        for summary in orderedSummaries {
            let existingRecord = publishedEntryStates[summary.name]?.lastGoodRecord
            let cacheKey = PublishedDocumentCacheKey(name: summary.name, revision: summary.revision)

            if let cachedRecord = publishedRecordCache[cacheKey] {
                publishedEntryStates[summary.name] = PublishedEntryState(
                    summary: summary,
                    lastGoodRecord: cachedRecord,
                    isHydrating: false,
                    hydrationError: nil
                )
            } else if let existingRecord, existingRecord.revision >= summary.revision {
                publishedEntryStates[summary.name] = PublishedEntryState(
                    summary: summary,
                    lastGoodRecord: existingRecord,
                    isHydrating: false,
                    hydrationError: nil
                )
            } else {
                publishedEntryStates[summary.name] = PublishedEntryState(
                    summary: summary,
                    lastGoodRecord: existingRecord,
                    isHydrating: true,
                    hydrationError: nil
                )
                targetsToHydrate.append(summary)
            }
        }
        return targetsToHydrate
    }

    private func handlePublishedListFailure(_ rawError: any Error) {
        if rawError is CancellationError {
            return
        }
        let observeError = Self.classifyObserveError(rawError)
        guard observeError != .cancelled else {
            return
        }
        publishedRefreshError = observeError
        if publishedListState.isLoaded {
            rebuildAndPublishCatalog()
        } else {
            publishedListState = .failed(observeError)
            catalogState = .failed(observeError)
        }
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }

    // MARK: - Bounded Concurrency Hydration

    private func hydratePublishedTargets(
        _ targets: [DashboardSummary],
        generation: UInt64
    ) async {
        let maxConcurrency = Self.maxHydrationConcurrency
        let service = dashboardService
        let limiter = hydrationLimiter

        await withTaskGroup(of: HydrationOutcome.self) { group in
            var nextIndex = 0

            func enqueueNext() {
                guard nextIndex < targets.count else {
                    return
                }
                let summary = targets[nextIndex]
                nextIndex += 1
                group.addTask {
                    await Self.fetchPublishedRecord(
                        summary: summary,
                        using: service,
                        limiter: limiter
                    )
                }
            }

            for _ in 0..<min(maxConcurrency, targets.count) {
                enqueueNext()
            }

            while let outcome = await group.next() {
                guard isActiveGeneration(generation) else {
                    group.cancelAll()
                    break
                }
                applyHydrationOutcome(outcome, expectedGeneration: generation)
                enqueueNext()
            }
        }
    }

    internal func hydrateSinglePublishedEntry(summary: DashboardSummary) async {
        let capturedRefreshGeneration = refreshGeneration
        let entryGeneration = perEntryHydrationGeneration[summary.name, default: 0] &+ 1
        perEntryHydrationGeneration[summary.name] = entryGeneration
        activeEntryHydrationTasks[summary.name]?.cancel()

        if var existing = publishedEntryStates[summary.name] {
            existing.isHydrating = true
            existing.hydrationError = nil
            publishedEntryStates[summary.name] = existing
            rebuildAndPublishCatalog()
        }

        let service = dashboardService
        let limiter = hydrationLimiter
        let task = Task { @MainActor [weak self] in
            let outcome = await Self.fetchPublishedRecord(summary: summary, using: service, limiter: limiter)
            guard let self,
                self.isActiveGeneration(capturedRefreshGeneration),
                self.perEntryHydrationGeneration[summary.name] == entryGeneration
            else {
                return
            }
            self.activeEntryHydrationTasks.removeValue(forKey: summary.name)
            self.applyHydrationOutcome(outcome, expectedGeneration: capturedRefreshGeneration)
        }

        activeEntryHydrationTasks[summary.name] = task
        await task.value
    }

    private nonisolated static func fetchPublishedRecord(
        summary: DashboardSummary,
        using service: any DashboardService,
        limiter: HydrationConcurrencyLimiter
    ) async -> HydrationOutcome {
        do {
            let record = try await limiter.withPermit {
                try await service.getDashboard(name: summary.name, expectedRevision: summary.revision)
            }
            return HydrationOutcome(summary: summary, result: .success(record))
        } catch {
            return HydrationOutcome(summary: summary, result: .failure(Self.classifyObserveError(error)))
        }
    }

    private func applyHydrationOutcome(
        _ outcome: HydrationOutcome,
        expectedGeneration: UInt64
    ) {
        guard refreshGeneration == expectedGeneration else {
            return
        }
        let name = outcome.summary.name
        guard var entryState = publishedEntryStates[name],
            latestPublishedSummaries[name] != nil
        else {
            return
        }

        switch outcome.result {
        case .success(let record):
            applyHydratedRecord(record, for: name, into: &entryState)
        case .failure(let error):
            guard !(error == .cancelled && Task.isCancelled) else {
                return
            }
            entryState.isHydrating = false
            entryState.hydrationError = error
            if error.requiresReenrollment {
                onReenrollmentRequired?(error)
            }
        }

        publishedEntryStates[name] = entryState
        rebuildAndPublishCatalog()
    }

    private func applyHydratedRecord(
        _ record: DashboardRecord,
        for name: String,
        into entryState: inout PublishedEntryState
    ) {
        guard record.name == name, record.document.dashboard == name else {
            entryState.isHydrating = false
            entryState.hydrationError = ObserveError.decodingFailed(
                message:
                    "Hydrated dashboard identity mismatch: expected '\(name)', "
                    + "got record '\(record.name)' / document '\(record.document.dashboard)'."
            )
            return
        }
        if let existing = entryState.lastGoodRecord, existing.revision > record.revision {
            entryState.isHydrating = false
            return
        }
        let recordKey = PublishedDocumentCacheKey(name: record.name, revision: record.revision)
        publishedRecordCache[recordKey] = record
        entryState.lastGoodRecord = record
        entryState.isHydrating = false
        entryState.hydrationError = nil
    }
}
