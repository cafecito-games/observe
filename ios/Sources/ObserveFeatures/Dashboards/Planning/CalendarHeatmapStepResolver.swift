// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Derives the coarsest UTC-epoch-aligned query step that never crosses a local midnight boundary
/// across `[window.from, window.to]` in a resolved IANA ``TimeZone``.
public enum CalendarHeatmapStepResolver: Sendable {
    private static let secondsPerDay = 86_400
    private static let candidateSteps: [Int] = [86_400, 3_600, 1_800, 900, 60]
    private static let maxTransitionIterations = 2_048

    /// Returns the coarsest step in `[24h, 1h, 30m, 15m, 1m]` that evenly divides `86_400` and
    /// every UTC offset active in `[window.from, window.to]` (choosing `24h` only when every offset is `0`).
    public static func resolveStep(
        for window: DashboardAbsoluteWindow,
        in timeZone: TimeZone
    ) -> TimeInterval {
        let offsets = collectOffsets(for: window, in: timeZone)
        for step in candidateSteps where secondsPerDay % step == 0 {
            if step == secondsPerDay {
                if offsets.allSatisfy({ $0 == 0 }) {
                    return TimeInterval(step)
                }
                continue
            }
            if offsets.allSatisfy({ abs($0) % step == 0 }) {
                return TimeInterval(step)
            }
        }
        return 60
    }

    /// Enumerates all distinct `secondsFromGMT` offsets active across `[window.from, window.to]`.
    public static func collectOffsets(
        for window: DashboardAbsoluteWindow,
        in timeZone: TimeZone
    ) -> Set<Int> {
        let lowerBound = min(window.from, window.to)
        let upperBound = max(window.from, window.to)

        var offsets: Set<Int> = [
            timeZone.secondsFromGMT(for: lowerBound),
            timeZone.secondsFromGMT(for: upperBound),
        ]

        var cursor = lowerBound
        var iterations = 0
        while iterations < maxTransitionIterations {
            guard let transition = timeZone.nextDaylightSavingTimeTransition(after: cursor),
                transition < upperBound,
                transition > cursor
            else {
                break
            }
            offsets.insert(timeZone.secondsFromGMT(for: transition))
            cursor = transition
            iterations += 1
        }
        return offsets
    }
}
