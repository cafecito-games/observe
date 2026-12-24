// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardGlanceController {
    // MARK: - Dim Threshold Evaluation & Single Cancellable Timer

    internal func evaluateDimDecision(
        plan: DashboardGlancePlan,
        now: Date,
        timeZone: TimeZone,
        recomputeForTimeZoneChange: Bool
    ) -> Bool {
        if isDimmed {
            return true
        }
        guard let dimAfter = plan.dimAfter else {
            pendingDimThresholdDate = nil
            return false
        }

        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone

        let components = calendar.dateComponents([.hour, .minute], from: now)
        let currentMinutes = (components.hour ?? 0) * 60 + (components.minute ?? 0)
        if currentMinutes >= dimAfter.minutesSinceMidnight {
            return true
        }

        if !recomputeForTimeZoneChange, let pendingThreshold = pendingDimThresholdDate, now >= pendingThreshold {
            return true
        }

        return false
    }

    internal func nextThresholdDate(
        for dimAfter: DashboardLocalClockTime,
        after now: Date,
        in timeZone: TimeZone
    ) -> Date? {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone

        let targetComponents = DateComponents(
            hour: dimAfter.hour,
            minute: dimAfter.minute,
            second: 0,
            nanosecond: 0
        )
        return calendar.nextDate(
            after: now,
            matching: targetComponents,
            matchingPolicy: .nextTime,
            repeatedTimePolicy: .first,
            direction: .forward
        )
    }

    internal func scheduleDimTimerIfNeeded(
        for plan: DashboardGlancePlan,
        now: Date,
        timeZone: TimeZone
    ) {
        cancelDimTimer()

        guard isPresented, !isDimmed, phase != .backgrounded, phase != .exiting,
            let dimAfter = plan.dimAfter,
            let targetDate = nextThresholdDate(for: dimAfter, after: now, in: timeZone)
        else {
            pendingDimThresholdDate = nil
            return
        }

        pendingDimThresholdDate = targetDate
        let delaySeconds = max(0, targetDate.timeIntervalSince(now))
        dimTimerGeneration &+= 1
        let generation = dimTimerGeneration
        scheduledDimTimerCount += 1
        activeDimTimerCount += 1

        let task = Task { @MainActor [weak self] in
            defer {
                if let self {
                    self.activeDimTimerCount = max(0, self.activeDimTimerCount - 1)
                }
            }
            do {
                try await self?.sleep(.seconds(delaySeconds))
            } catch {
                return
            }

            guard let self, !Task.isCancelled, self.dimTimerGeneration == generation else {
                return
            }
            self.handleDimTimerFired(generation: generation)
        }

        teardownCoordinator.replaceDimTimer(task)
    }

    internal func cancelDimTimer() {
        dimTimerGeneration &+= 1
        teardownCoordinator.replaceDimTimer(nil)
    }

    private func handleDimTimerFired(generation: UInt64) {
        guard isPresented, phase != .backgrounded, phase != .exiting,
            dimTimerGeneration == generation,
            let plan = activePlan
        else {
            return
        }

        let now = clock()
        let timeZone = timeZoneProvider()
        if evaluateDimDecision(
            plan: plan,
            now: now,
            timeZone: timeZone,
            recomputeForTimeZoneChange: false
        ) {
            transitionToDimmedState()
        } else {
            scheduleDimTimerIfNeeded(for: plan, now: now, timeZone: timeZone)
        }
    }

    internal func transitionToDimmedState() {
        guard isPresented, phase != .backgrounded, phase != .exiting else {
            return
        }

        isDimmed = true
        pendingDimThresholdDate = nil
        cancelDimTimer()
        applyDimmedBrightnessIfNeeded()
        activeStore?.setRefreshPolicy(Self.dimmedRefreshPolicy)
        evaluateAlertsAndUpdatePhase()
    }

    // MARK: - Centralized Brightness Capture & Exactly-Once Restoration

    internal func applyDimmedBrightnessIfNeeded() {
        guard let entryBrightness = capturedEntryBrightness else {
            isBrightnessDimmed = false
            return
        }

        guard
            let target = DashboardGlanceBrightnessPolicy.dimmedTarget(
                forEntryBrightness: entryBrightness,
                fraction: dimFraction,
                floor: readableBrightnessFloor
            )
        else {
            isBrightnessDimmed = false
            brightnessWriteError = DashboardBrightnessError.invalidBrightnessValue(entryBrightness).localizedDescription
            return
        }

        let clampedEntry = min(1.0, max(0.0, entryBrightness))
        guard target < clampedEntry else {
            // Entry brightness is already at or below the conservative dimmed floor; never raise brightness.
            isBrightnessDimmed = true
            brightnessWriteError = nil
            return
        }

        do {
            try brightnessController.setBrightness(target)
            isBrightnessDimmed = true
            brightnessWriteError = nil
            hasPendingBrightnessRestore = true
            let controller = brightnessController
            teardownCoordinator.setPendingBrightnessRestore {
                try? controller.setBrightness(clampedEntry)
            }
        } catch {
            isBrightnessDimmed = false
            hasPendingBrightnessRestore = false
            teardownCoordinator.clearPendingBrightnessRestore()
            brightnessWriteError = error.localizedDescription
        }
    }

    internal func restoreBrightnessOnce() {
        teardownCoordinator.clearPendingBrightnessRestore()

        guard hasPendingBrightnessRestore, let entryBrightness = capturedEntryBrightness else {
            hasPendingBrightnessRestore = false
            isBrightnessDimmed = false
            return
        }

        hasPendingBrightnessRestore = false
        isBrightnessDimmed = false

        let clampedEntry = min(1.0, max(0.0, entryBrightness))
        do {
            try brightnessController.setBrightness(clampedEntry)
        } catch {
            brightnessWriteError = error.localizedDescription
        }
    }
}
