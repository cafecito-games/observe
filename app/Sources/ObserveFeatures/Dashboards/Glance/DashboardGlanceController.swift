// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import SwiftUI

/// `@MainActor @Observable` Glance session controller owning the explicit Glance state machine
/// (`normal`, `dimmed`, `takeover`, `backgrounded`, `exiting`), brightness capture/restoration,
/// single cancellable `dim_after` evaluation timer, and alert takeover evaluation.
///
/// The shared ``DashboardStore`` remains the single data and polling owner; Glance adjusts only
/// its visibility override, refresh policy, and alert-evidence flag, then restores all three on exit.
@MainActor
@Observable
public final class DashboardGlanceController {
    /// Dimmed Glance refresh policy: `max(normal interval × 4, 60 seconds)`.
    public nonisolated static let dimmedRefreshPolicy: DashboardRefreshPolicy = .glanceDimmed(
        minimumInterval: 60,
        multiplier: 4
    )

    // MARK: - Observable State

    public internal(set) var isPresented: Bool = false
    public internal(set) var phase: DashboardGlanceLifecyclePhase = .inactive
    public internal(set) var activeStore: DashboardStore?
    public internal(set) var activePlan: DashboardGlancePlan?
    public internal(set) var isDimmed: Bool = false
    public internal(set) var isBrightnessDimmed: Bool = false
    public internal(set) var brightnessWriteError: String?
    public internal(set) var alertEvidenceStatus: DashboardGlanceAlertEvidenceStatus = .disabled
    public internal(set) var entryRefusalError: DashboardGlanceValidationError?
    public internal(set) var lastExitReason: DashboardGlanceExitReason?

    // MARK: - Injected Dependencies & Internal Session State

    @ObservationIgnored internal let brightnessController: any DashboardBrightnessControlling
    @ObservationIgnored internal let displaySleepController: any DashboardDisplaySleepControlling
    @ObservationIgnored internal let shouldKeepDisplayAwake: @MainActor () -> Bool
    @ObservationIgnored internal let clock: DashboardGlanceClock
    @ObservationIgnored internal let timeZoneProvider: DashboardGlanceTimeZoneProvider
    @ObservationIgnored internal let sleep: DashboardGlanceSleep
    @ObservationIgnored internal let dimFraction: Double
    @ObservationIgnored internal let readableBrightnessFloor: Double
    @ObservationIgnored internal let teardownCoordinator = GlanceTeardownCoordinator()

    @ObservationIgnored internal var activeBoardID: DashboardCatalogID?
    @ObservationIgnored internal var activeDocument: DashboardDocument?
    @ObservationIgnored internal var previousGlanceVisibleSectionIDs: Set<String>?
    @ObservationIgnored internal var previousRefreshPolicy: DashboardRefreshPolicy = .normal
    @ObservationIgnored internal var previousRequiresAlertsEvidence: Bool = false
    @ObservationIgnored internal var capturedEntryBrightness: Double?
    @ObservationIgnored internal var hasPendingBrightnessRestore: Bool = false
    @ObservationIgnored internal var isPreventingDisplaySleep: Bool = false
    @ObservationIgnored internal var pendingDimThresholdDate: Date?
    @ObservationIgnored internal var dimTimerGeneration: UInt64 = 0
    @ObservationIgnored internal var scheduledDimTimerCount: Int = 0
    @ObservationIgnored internal var activeDimTimerCount: Int = 0

    public init(
        brightnessController: any DashboardBrightnessControlling = SystemDashboardBrightnessController(),
        displaySleepController: any DashboardDisplaySleepControlling = SystemDashboardDisplaySleepController(),
        shouldKeepDisplayAwake: @escaping @MainActor () -> Bool = {
            ObserveShellPreferencesStore().loadKeepDisplayAwakeDuringGlance()
        },
        clock: @escaping DashboardGlanceClock = { Date() },
        timeZoneProvider: @escaping DashboardGlanceTimeZoneProvider = { TimeZone.autoupdatingCurrent },
        sleep: @escaping DashboardGlanceSleep = { duration in
            try await Task.sleep(for: duration)
        },
        dimFraction: Double = DashboardGlanceBrightnessPolicy.defaultDimFraction,
        readableBrightnessFloor: Double = DashboardGlanceBrightnessPolicy.defaultReadableFloor
    ) {
        self.brightnessController = brightnessController
        self.displaySleepController = displaySleepController
        self.shouldKeepDisplayAwake = shouldKeepDisplayAwake
        self.clock = clock
        self.timeZoneProvider = timeZoneProvider
        self.sleep = sleep
        self.dimFraction = dimFraction
        self.readableBrightnessFloor = readableBrightnessFloor
    }

    deinit {
        teardownCoordinator.cancelTimerAndScheduleRestoreIfNeeded()
    }

    // MARK: - Entry & Exit

    /// Attempts to enter chromeless Glance mode for `store` at `widthMode`.
    ///
    /// - Duplicate entry while already presented is an idempotent no-op that does not stack
    ///   brightness captures or full-screen presentations.
    /// - Compact width or invalid `glance` configuration fails closed, populates
    ///   ``entryRefusalError``, and leaves brightness and `store` untouched.
    @discardableResult
    public func enter(
        store: DashboardStore,
        widthMode: DashboardLayoutWidthMode
    ) -> Bool {
        guard !isPresented, phase == .inactive else {
            return false
        }
        guard widthMode == .regular else {
            entryRefusalError = .compactWidthUnsupported
            return false
        }
        guard let document = store.activeDocument else {
            entryRefusalError = .missingDocument
            return false
        }

        switch DashboardGlancePlan.validate(document: document) {
        case .success(let validatedPlan):
            activateSession(store: store, document: document, plan: validatedPlan)
            return true
        case .failure(let validationError):
            entryRefusalError = validationError
            return false
        }
    }

    /// Terminates Glance mode idempotently, cancelling the dim timer, restoring captured brightness
    /// exactly once, and restoring the shared ``DashboardStore``'s prior visibility and refresh policy.
    public func exit(reason: DashboardGlanceExitReason) {
        guard isPresented || phase != .inactive || activeStore != nil else {
            restoreBrightnessOnce()
            endDisplaySleepAssertionOnce()
            cancelDimTimer()
            return
        }

        phase = .exiting
        lastExitReason = reason

        cancelDimTimer()
        restoreBrightnessOnce()
        endDisplaySleepAssertionOnce()
        capturedEntryBrightness = nil

        let storeToRestore = activeStore
        let restoredSections = previousGlanceVisibleSectionIDs
        let restoredPolicy = previousRefreshPolicy
        let restoredAlerts = previousRequiresAlertsEvidence

        detachStoreObservers(from: storeToRestore)
        clearSessionState()

        storeToRestore?.restoreFromGlance(
            visibleSectionIDs: restoredSections,
            refreshPolicy: restoredPolicy,
            requiresAlertsEvidence: restoredAlerts
        )
    }

    /// Clears a surfaced ``entryRefusalError`` after the user dismisses the refusal notice.
    public func clearEntryRefusalError() {
        entryRefusalError = nil
    }

    /// Exits Glance mode cleanly (restoring brightness and store state) BEFORE invoking Alert Detail routing.
    public func openAlertDetail(
        ruleID: String,
        timeRange: TimeRange,
        route: @MainActor (String, TimeRange) -> Void
    ) {
        exit(reason: .openAlertDetail)
        route(ruleID, timeRange)
    }

    /// Exits Glance mode cleanly before routing from an interactive widget link into another shell screen.
    public func performWidgetNavigation(_ route: @MainActor () -> Void) {
        exit(reason: .widgetNavigation)
        route()
    }

    // MARK: - Private Session Setup & Cleanup

    private func activateSession(
        store: DashboardStore,
        document: DashboardDocument,
        plan: DashboardGlancePlan
    ) {
        entryRefusalError = nil
        lastExitReason = nil
        previousGlanceVisibleSectionIDs = store.glanceVisibleSectionIDs
        previousRefreshPolicy = store.refreshPolicy
        previousRequiresAlertsEvidence = store.requiresAlertsEvidence

        capturedEntryBrightness = brightnessController.currentBrightness()
        hasPendingBrightnessRestore = false
        teardownCoordinator.clearPendingBrightnessRestore()
        beginDisplaySleepAssertionIfEnabled()

        isDimmed = false
        isBrightnessDimmed = false
        brightnessWriteError = nil
        pendingDimThresholdDate = nil

        activeStore = store
        activeBoardID = store.boardID
        activeDocument = document
        activePlan = plan
        isPresented = true
        attachStoreObservers(to: store)

        let now = clock()
        let timeZone = timeZoneProvider()
        let startsDimmed = evaluateDimDecision(
            plan: plan,
            now: now,
            timeZone: timeZone,
            recomputeForTimeZoneChange: false
        )

        let initialRefreshPolicy: DashboardRefreshPolicy
        if startsDimmed {
            isDimmed = true
            pendingDimThresholdDate = nil
            applyDimmedBrightnessIfNeeded()
            initialRefreshPolicy = Self.dimmedRefreshPolicy
        } else {
            initialRefreshPolicy = .normal
        }

        store.applyGlanceOverrides(
            visibleSectionIDs: plan.visibleSectionIDs,
            refreshPolicy: initialRefreshPolicy,
            requiresAlertsEvidence: plan.requiresAlertsEvidence
        )

        if !isDimmed {
            scheduleDimTimerIfNeeded(for: plan, now: now, timeZone: timeZone)
        }
        evaluateAlertsAndUpdatePhase()
    }

    private func clearSessionState() {
        activeStore = nil
        activeBoardID = nil
        activeDocument = nil
        activePlan = nil
        previousGlanceVisibleSectionIDs = nil
        previousRefreshPolicy = .normal
        previousRequiresAlertsEvidence = false
        isDimmed = false
        isBrightnessDimmed = false
        brightnessWriteError = nil
        pendingDimThresholdDate = nil
        alertEvidenceStatus = .disabled
        isPresented = false
        phase = .inactive
    }

    private func attachStoreObservers(to store: DashboardStore) {
        store.onBoardSwitchObserver = { [weak self] in
            self?.exit(reason: .boardSwitch)
        }
        store.onReenrollmentObserver = { [weak self] _ in
            self?.exit(reason: .error)
        }
    }

    private func detachStoreObservers(from store: DashboardStore?) {
        store?.onBoardSwitchObserver = nil
        store?.onReenrollmentObserver = nil
    }

    internal func beginDisplaySleepAssertionIfEnabled() {
        guard !isPreventingDisplaySleep, shouldKeepDisplayAwake() else {
            return
        }
        isPreventingDisplaySleep = true
        let controller = displaySleepController
        controller.beginPreventingDisplaySleep(reason: "Observe Glance")
        teardownCoordinator.setPendingDisplaySleepRelease {
            controller.endPreventingDisplaySleep()
        }
    }

    internal func endDisplaySleepAssertionOnce() {
        guard isPreventingDisplaySleep else {
            return
        }
        isPreventingDisplaySleep = false
        teardownCoordinator.clearPendingDisplaySleepRelease()
        displaySleepController.endPreventingDisplaySleep()
    }
}
