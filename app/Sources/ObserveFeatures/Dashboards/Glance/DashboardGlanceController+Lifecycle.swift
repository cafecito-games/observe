// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

extension DashboardGlanceController {
    // MARK: - Scene, Width, Clock & Store Synchronization

    /// Coordinates normalized `@Environment(\.observeEffectiveScenePhase)` transitions for Glance:
    /// - Inactive / background: cancels dim timer, restores brightness & display-sleep assertion
    ///   once, suspends store work.
    /// - Active (returning from background while Glance stays presented): recaptures brightness,
    ///   re-acquires display-sleep assertion if enabled, re-evaluates dim decision, and resumes
    ///   the store with one immediate refresh.
    public func handleScenePhaseChange(_ scenePhase: ScenePhase) {
        guard isPresented, let store = activeStore, phase != .exiting else {
            return
        }

        if scenePhase != .active {
            handleSceneDeactivated(store: store)
            return
        }

        guard phase == .backgrounded else {
            store.setAppActive(true)
            return
        }

        resumeFromBackground(store: store)
    }

    /// Exits Glance mode cleanly if the window transitions to compact width (for example, iPad Slide Over).
    public func handleWidthModeChange(_ widthMode: DashboardLayoutWidthMode) {
        guard isPresented, widthMode == .compact else {
            return
        }
        exit(reason: .compactWidthTransition)
    }

    /// Re-evaluates `dim_after` after a system clock or time-zone change without duplicating timers.
    public func handleClockOrTimeZoneChange(isTimeZoneChange: Bool) {
        guard isPresented, phase != .backgrounded, phase != .exiting, let plan = activePlan else {
            return
        }

        let now = clock()
        let timeZone = timeZoneProvider()
        if isDimmed {
            cancelDimTimer()
            return
        }

        let reachedThreshold = evaluateDimDecision(
            plan: plan,
            now: now,
            timeZone: timeZone,
            recomputeForTimeZoneChange: isTimeZoneChange
        )
        if reachedThreshold {
            transitionToDimmedState()
        } else {
            scheduleDimTimerIfNeeded(for: plan, now: now, timeZone: timeZone)
        }
    }

    /// Reconciles active Glance state with the shared ``DashboardStore``'s board identity,
    /// document revisions, reenrollment state, and shared alert evidence.
    public func syncWithStoreState() {
        guard isPresented, let store = activeStore, phase != .exiting else {
            return
        }

        if store.boardID != activeBoardID {
            exit(reason: .boardSwitch)
            return
        }

        if store.isReenrollmentBlocked {
            exit(reason: .error)
            return
        }

        if store.activeDocument != activeDocument {
            handleActiveDocumentChanged(store: store)
            guard isPresented else {
                return
            }
        }

        evaluateAlertsAndUpdatePhase()
    }

    internal func evaluateAlertsAndUpdatePhase() {
        guard isPresented, let store = activeStore, let plan = activePlan, phase != .exiting else {
            return
        }

        let alertsKey = DashboardRequestKey.alerts(CanonicalAlertRequest())
        let status = DashboardGlanceAlertTakeoverEvaluator.evaluate(
            level: plan.alertTakeover,
            requestEntry: store.requestState(for: alertsKey),
            alertsState: store.alertsRequestState
        )
        alertEvidenceStatus = status

        guard phase != .backgrounded else {
            return
        }

        if case .takeover(let snapshot) = status {
            phase = .takeover(snapshot)
        } else {
            phase = isDimmed ? .dimmed : .normal
        }
    }

    // MARK: - Private Lifecycle Helpers

    private func handleSceneDeactivated(store: DashboardStore) {
        if phase == .backgrounded {
            restoreBrightnessOnce()
            endDisplaySleepAssertionOnce()
            store.setAppActive(false)
            return
        }

        cancelDimTimer()
        restoreBrightnessOnce()
        endDisplaySleepAssertionOnce()
        capturedEntryBrightness = nil
        phase = .backgrounded
        store.setAppActive(false)
    }

    private func resumeFromBackground(store: DashboardStore) {
        capturedEntryBrightness = brightnessController.currentBrightness()
        hasPendingBrightnessRestore = false
        teardownCoordinator.clearPendingBrightnessRestore()
        beginDisplaySleepAssertionIfEnabled()

        let now = clock()
        let timeZone = timeZoneProvider()
        if let plan = activePlan {
            let crossedWhileBackgrounded =
                !isDimmed
                && evaluateDimDecision(
                    plan: plan,
                    now: now,
                    timeZone: timeZone,
                    recomputeForTimeZoneChange: false
                )
            if crossedWhileBackgrounded {
                isDimmed = true
                pendingDimThresholdDate = nil
            }

            phase = isDimmed ? .dimmed : .normal

            if isDimmed {
                applyDimmedBrightnessIfNeeded()
                store.setRefreshPolicy(Self.dimmedRefreshPolicy)
            } else {
                store.setRefreshPolicy(.normal)
                scheduleDimTimerIfNeeded(for: plan, now: now, timeZone: timeZone)
            }
        } else {
            phase = isDimmed ? .dimmed : .normal
        }

        store.setAppActive(true)
        evaluateAlertsAndUpdatePhase()
    }

    private func handleActiveDocumentChanged(store: DashboardStore) {
        guard let nextDocument = store.activeDocument else {
            entryRefusalError = .missingDocument
            exit(reason: .error)
            return
        }

        switch DashboardGlancePlan.validate(document: nextDocument) {
        case .failure(let validationError):
            entryRefusalError = validationError
            exit(reason: .documentInvalidated)
        case .success(let updatedPlan):
            applyUpdatedPlan(updatedPlan, document: nextDocument, to: store)
        }
    }

    private func applyUpdatedPlan(
        _ updatedPlan: DashboardGlancePlan,
        document: DashboardDocument,
        to store: DashboardStore
    ) {
        activeDocument = document
        activePlan = updatedPlan

        let now = clock()
        let timeZone = timeZoneProvider()
        let shouldDimNow =
            !isDimmed
            && evaluateDimDecision(
                plan: updatedPlan,
                now: now,
                timeZone: timeZone,
                recomputeForTimeZoneChange: true
            )
        if shouldDimNow {
            isDimmed = true
            pendingDimThresholdDate = nil
            if phase != .backgrounded {
                applyDimmedBrightnessIfNeeded()
            }
        }

        let targetPolicy: DashboardRefreshPolicy = isDimmed ? Self.dimmedRefreshPolicy : .normal
        store.applyGlanceOverrides(
            visibleSectionIDs: updatedPlan.visibleSectionIDs,
            refreshPolicy: targetPolicy,
            requiresAlertsEvidence: updatedPlan.requiresAlertsEvidence
        )

        if phase != .backgrounded {
            if isDimmed {
                cancelDimTimer()
            } else {
                scheduleDimTimerIfNeeded(for: updatedPlan, now: now, timeZone: timeZone)
            }
        }
    }
}
