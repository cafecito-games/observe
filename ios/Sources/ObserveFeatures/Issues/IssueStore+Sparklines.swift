// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueStore {
    /// Records that a row became visible and fetches its 24-hour event-rate sparkline if uncached.
    public func rowDidAppear(groupID: String) {
        visibleGroupIDs.insert(groupID)
        loadSparklineIfNeeded(for: groupID)
    }

    /// Records that a row scrolled off-screen and cancels any still-in-flight sparkline fetch for it.
    public func rowDidDisappear(groupID: String) {
        visibleGroupIDs.remove(groupID)
        cancelSparklineLoad(for: groupID)
    }

    /// Fetches and caches the 24-hour event-rate sparkline for a single visible issue group.
    ///
    /// Cached or currently loading sparklines are never fetched twice.
    public func loadSparklineIfNeeded(for groupID: String) {
        guard canStartSparklineLoad(for: groupID) else {
            return
        }

        sparklines[groupID] = .loading
        let eventLimit = sparklineEventLimit
        let task = Task { [weak self] in
            guard let self else {
                return
            }
            await self.executeSparklineFetch(groupID: groupID, eventLimit: eventLimit)
        }
        sparklineTasks[groupID] = task
    }

    /// Cancels an in-flight sparkline fetch for `groupID` and clears its `.loading` placeholder
    /// so it will load cleanly if the row becomes visible again.
    public func cancelSparklineLoad(for groupID: String) {
        sparklineTasks.removeValue(forKey: groupID)?.cancel()
        clearLoadingSparklinePlaceholder(for: groupID)
    }

    /// Awaits completion of an in-flight sparkline fetch for `groupID`, if any.
    public func waitForSparklineLoad(for groupID: String) async {
        await sparklineTasks[groupID]?.value
    }

    internal func cancelAllSparklineTasks() {
        for (groupID, task) in sparklineTasks {
            task.cancel()
            clearLoadingSparklinePlaceholder(for: groupID)
        }
        sparklineTasks.removeAll()
    }

    internal func reloadSparklinesForVisibleRows() {
        guard case .loaded(let loadedIssues) = state else {
            return
        }
        let loadedIDs = Set(loadedIssues.map(\.groupID))
        for groupID in visibleGroupIDs where loadedIDs.contains(groupID) {
            loadSparklineIfNeeded(for: groupID)
        }
    }

    private func canStartSparklineLoad(for groupID: String) -> Bool {
        if case .loaded = sparklines[groupID] {
            return false
        }
        if case .loading = sparklines[groupID] {
            return false
        }
        return sparklineTasks[groupID] == nil
    }

    private func executeSparklineFetch(groupID: String, eventLimit: Int) async {
        defer {
            sparklineTasks.removeValue(forKey: groupID)
        }
        do {
            let detail = try await issueService.fetchIssueDetail(
                groupID: groupID,
                eventLimit: eventLimit
            )
            guard !Task.isCancelled else {
                clearLoadingSparklinePlaceholder(for: groupID)
                return
            }
            let series = IssueSparklineBuilder.build24HourSeries(
                from: detail.events,
                referenceDate: now()
            )
            sparklines[groupID] = .loaded(series)
        } catch {
            handleSparklineError(error, groupID: groupID)
        }
    }

    private func handleSparklineError(_ error: any Error, groupID: String) {
        if Task.isCancelled {
            clearLoadingSparklinePlaceholder(for: groupID)
            return
        }
        let observeError = ServiceIssueStatusMutator.classifyError(error)
        if observeError == .cancelled {
            clearLoadingSparklinePlaceholder(for: groupID)
            return
        }
        sparklines[groupID] = .failed
    }

    private func clearLoadingSparklinePlaceholder(for groupID: String) {
        if sparklines[groupID] == .loading {
            sparklines.removeValue(forKey: groupID)
        }
    }
}
