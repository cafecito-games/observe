// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

extension DashboardStore {
    // MARK: - Visibility & Scene Lifecycle

    /// Marks the board visible, syncs the latest catalog entry, and starts one immediate refresh
    /// plus periodic cadence and planned SSE streams when active. Repeated calls while already
    /// visible and active are idempotent no-ops.
    public func onAppear() {
        let wasVisible = isVisible
        isVisible = true
        syncFromCatalog(triggerExecutionIfChanged: false)

        guard isExecutionActive else {
            return
        }
        if !wasVisible || !hasActiveSession {
            startActiveSession(triggerImmediateRefresh: true, invalidateCaches: false)
        }
    }

    /// Marks the board hidden and immediately cancels all polling, unary tasks, and SSE streams.
    public func onDisappear() {
        isVisible = false
        suspendAllActiveWork()
    }

    /// Updates app foreground/background activity from SwiftUI's `scenePhase`.
    public func handleScenePhaseChange(_ phase: ScenePhase) {
        setAppActive(phase == .active)
    }

    /// Explicitly updates app active state. Backgrounding cancels all polling, unary work, and SSE
    /// streams immediately; returning to foreground while visible triggers exactly one immediate
    /// refresh before restarting cadence.
    public func setAppActive(_ active: Bool) {
        let wasActive = isAppActive
        isAppActive = active

        if !active {
            suspendAllActiveWork()
            return
        }

        syncFromCatalog(triggerExecutionIfChanged: false)
        guard isExecutionActive else {
            return
        }
        if !wasActive || !hasActiveSession {
            startActiveSession(triggerImmediateRefresh: true, invalidateCaches: false)
        }
    }

    // MARK: - Board Switching & Controls

    /// Switches this store to another board, cancelling all active work and clearing prior state.
    public func switchBoard(
        to newBoardID: DashboardCatalogID,
        initialViewerState: DashboardViewerState = DashboardViewerState()
    ) {
        guard newBoardID != boardID else {
            syncFromCatalog(triggerExecutionIfChanged: true)
            return
        }

        suspendAllActiveWork()
        resetBoardScopedState(for: newBoardID, viewerState: initialViewerState)
        syncFromCatalog(triggerExecutionIfChanged: false)

        if isExecutionActive {
            startActiveSession(triggerImmediateRefresh: true, invalidateCaches: false)
        }
    }

    /// Overrides the board's time range (`nil` restores the document's default range) and replans immediately.
    public func setRangeOverride(_ range: TimeRange?) {
        guard viewerState.rangeOverride != range else {
            return
        }
        viewerState = DashboardViewerState(
            rangeOverride: range,
            selectedVariables: viewerState.selectedVariables,
            sectionExpansionOverrides: viewerState.sectionExpansionOverrides
        )
        replanAndExecuteImmediately()
    }

    /// Selects a value for template variable `name` (`nil` clears the override) and replans immediately.
    public func setSelectedVariable(_ value: String?, for name: String) {
        var updated = viewerState.selectedVariables
        if let value {
            guard updated[name] != value else {
                return
            }
            updated[name] = value
        } else {
            guard updated.removeValue(forKey: name) != nil else {
                return
            }
        }
        viewerState = DashboardViewerState(
            rangeOverride: viewerState.rangeOverride,
            selectedVariables: updated,
            sectionExpansionOverrides: viewerState.sectionExpansionOverrides
        )
        replanAndExecuteImmediately()
    }

    /// Explicitly expands or collapses `sectionID` and replans immediately, cancelling obsolete work.
    public func setSectionExpanded(_ expanded: Bool, for sectionID: String) {
        let matchedSection = activeDocument?.sections.first { $0.id == sectionID }
        if let section = matchedSection {
            guard viewerState.isSectionExpanded(section) != expanded else {
                return
            }
        } else if viewerState.sectionExpansionOverrides[sectionID] == expanded {
            return
        }

        var updated = viewerState.sectionExpansionOverrides
        updated[sectionID] = expanded
        viewerState = DashboardViewerState(
            rangeOverride: viewerState.rangeOverride,
            selectedVariables: viewerState.selectedVariables,
            sectionExpansionOverrides: updated
        )
        replanAndExecuteImmediately()
    }

    /// Toggles expansion for `sectionID` and replans immediately.
    public func toggleSection(_ sectionID: String) {
        let matchedSection = activeDocument?.sections.first { $0.id == sectionID }
        let currentlyExpanded: Bool
        if let section = matchedSection {
            currentlyExpanded = viewerState.isSectionExpanded(section)
        } else {
            currentlyExpanded = viewerState.sectionExpansionOverrides[sectionID] ?? true
        }
        setSectionExpanded(!currentlyExpanded, for: sectionID)
    }

    /// Replaces the viewer state wholesale and replans immediately when changed.
    public func updateViewerState(_ newViewerState: DashboardViewerState) {
        guard viewerState != newViewerState else {
            return
        }
        viewerState = newViewerState
        replanAndExecuteImmediately()
    }

    /// Sets or clears Glance mode's section visibility override without mutating the user's
    /// collapsed-section preferences, then replans immediately.
    public func setGlanceVisibleSectionIDs(_ sectionIDs: Set<String>?) {
        guard glanceVisibleSectionIDs != sectionIDs else {
            return
        }
        glanceVisibleSectionIDs = sectionIDs
        replanAndExecuteImmediately()
    }

    /// Updates the periodic refresh cadence policy (for example, Glance dimmed cadence) without
    /// duplicating the single polling loop.
    public func setRefreshPolicy(_ newPolicy: DashboardRefreshPolicy) {
        guard refreshPolicy != newPolicy else {
            return
        }
        refreshPolicy = newPolicy
        reschedulePollingLoopForPolicyChange()
    }

    /// Optionally narrows automatic issue-sparkline fetching to a specific set of visible issue group
    /// IDs (`nil` fetches sparklines for all bounded projected result rows).
    public func setVisibleIssueGroupFilter(_ groupIDs: Set<String>?) {
        visibleIssueGroupFilter = groupIDs
    }

    // MARK: - Explicit Refresh & Test Synchronization

    /// Runs a single refresh pass of the active board without invalidating service caches.
    public func refresh() async {
        await runExplicitRefresh(invalidateCaches: false, resetReenrollment: false)
    }

    /// Runs a manual refresh: invalidates relevant telemetry service caches, syncs catalog state,
    /// refreshes all active unary queries (and reconnects failed/stopped streams), and resets the
    /// periodic polling cadence if active.
    public func manualRefresh() async {
        await runExplicitRefresh(invalidateCaches: true, resetReenrollment: true)
    }

    /// Retries board loading after failure by invalidating relevant caches and restarting execution.
    public func retry() async {
        refreshError = nil
        documentRefreshError = nil
        await runExplicitRefresh(invalidateCaches: true, resetReenrollment: true)
    }

    /// Retries the request(s) backing a single executable widget without affecting non-executable
    /// placeholder, collapsed, static, or planning-failed widgets.
    public func retryWidget(at position: DashboardWidgetPosition) async {
        await executeWidgetRetry(at: position)
    }

    /// Awaits completion of the currently in-flight refresh generation, if any.
    public func waitForActiveRefresh() async {
        await taskBag.activeRefreshTask?.value
    }

    internal func resetBoardScopedState(
        for newBoardID: DashboardCatalogID,
        viewerState newViewerState: DashboardViewerState
    ) {
        boardID = newBoardID
        catalogEntry = nil
        documentState = .idle
        activeDocument = nil
        documentRefreshError = nil
        isDocumentRefreshing = false
        viewerState = newViewerState
        glanceVisibleSectionIDs = nil
        plan = nil
        requestStates = [:]
        widgetStates = [:]
        issueSparklines = [:]
        metricDiscovery = DashboardMetricDiscovery()
        metricDiscoveryError = nil
        refreshError = nil
        lastRefreshedAt = nil
        isRefreshing = false
        isPollingActive = false
        isReenrollmentBlocked = false
        hasActiveSession = false
        lastGoodWidgets.removeAll()
        cachedDiscoveryUnscoped = nil
        cachedDiscoveryByProject.removeAll()
        activeStreamStates.removeAll()
        excessStreamKeys.removeAll()
        visibleIssueGroupFilter = nil
    }
}
