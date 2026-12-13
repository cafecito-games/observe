// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension ObserveDistributionHeatmapInterval {
    /// Formats mathematical interval notation with unit (for example, `"[10 ms, 20 ms)"` or `"[20 ms, 30 ms]"`).
    ///
    /// Preserves fractional precision whenever default rounding would collapse endpoints or discard
    /// meaningful fractional parts on either boundary, keeping adjacent intervals consistent and
    /// non-overlapping (for example, `"[100 ms, 100.25 ms)"`, `"[100.25 ms, 100.75 ms)"`, `"[100.75 ms, 101 ms]"`).
    public static func formatIntervalRange(
        lower: Double,
        upper: Double,
        isUpperInclusive: Bool,
        unit: ObserveChartUnit,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        var lowerText = ObserveChartValueFormatter.formatValue(lower, unit: unit, locale: locale)
        var upperText = ObserveChartValueFormatter.formatValue(upper, unit: unit, locale: locale)
        if lower.isFinite, upper.isFinite {
            let parameters = precisionParameters(lower: lower, upper: upper, unit: unit)
            let endpointsCollapsed = lower != upper && lowerText == upperText
            let losesFractionalPrecision =
                endpointLosesPrecision(parameters.lower, defaultDigits: parameters.defaultLowerDigits)
                || endpointLosesPrecision(parameters.upper, defaultDigits: parameters.defaultUpperDigits)
            if endpointsCollapsed || losesFractionalPrecision {
                let distinct = formatDistinctBounds(
                    parameters: parameters,
                    requireSeparation: lower != upper,
                    locale: locale
                )
                lowerText = distinct.lower
                upperText = distinct.upper
            }
        }
        let closingBracket = isUpperInclusive ? "]" : ")"
        return "[\(lowerText), \(upperText)\(closingBracket)"
    }

    private struct PrecisionBoundParameters {
        let lower: Double
        let upper: Double
        let suffix: String
        let usesGrouping: Bool
        let defaultLowerDigits: Int
        let defaultUpperDigits: Int
    }

    private static func endpointLosesPrecision(_ scaledValue: Double, defaultDigits: Int) -> Bool {
        let factor = pow(10.0, Double(defaultDigits))
        let rounded = (scaledValue * factor).rounded() / factor
        let tolerance = 1e-9 * max(1.0, abs(scaledValue))
        return abs(scaledValue - rounded) > tolerance
    }

    private static func formatDistinctBounds(
        parameters: PrecisionBoundParameters,
        requireSeparation: Bool,
        locale: Locale
    ) -> (lower: String, upper: String) {
        let delta = abs(parameters.upper - parameters.lower)
        let deltaDigits = (requireSeparation && delta > 0) ? min(max(Int(ceil(-log10(delta))) + 1, 1), 9) : 1
        let lowerDigits = max(exactFractionDigits(for: parameters.lower) ?? 2, deltaDigits)
        let upperDigits = max(exactFractionDigits(for: parameters.upper) ?? 2, deltaDigits)
        var digits = min(max(lowerDigits, upperDigits), 9)

        var formattedLower = formatPreciseDecimal(
            parameters.lower,
            maxFractionDigits: digits,
            usesGrouping: parameters.usesGrouping,
            locale: locale
        )
        var formattedUpper = formatPreciseDecimal(
            parameters.upper,
            maxFractionDigits: digits,
            usesGrouping: parameters.usesGrouping,
            locale: locale
        )
        while requireSeparation, formattedLower == formattedUpper, digits < 9 {
            digits += 1
            formattedLower = formatPreciseDecimal(
                parameters.lower,
                maxFractionDigits: digits,
                usesGrouping: parameters.usesGrouping,
                locale: locale
            )
            formattedUpper = formatPreciseDecimal(
                parameters.upper,
                maxFractionDigits: digits,
                usesGrouping: parameters.usesGrouping,
                locale: locale
            )
        }
        return (
            lower: "\(formattedLower)\(parameters.suffix)",
            upper: "\(formattedUpper)\(parameters.suffix)"
        )
    }

    private static func exactFractionDigits(for value: Double) -> Int? {
        let tolerance = 1e-9 * max(1.0, abs(value))
        for digits in 0...6 {
            let factor = pow(10.0, Double(digits))
            let rounded = (value * factor).rounded() / factor
            if abs(value - rounded) <= tolerance {
                return digits
            }
        }
        return nil
    }

    private static func plainNumberDefaultDigits(_ value: Double) -> Int {
        let magnitude = abs(value)
        if magnitude >= 100 {
            return 0
        }
        if magnitude >= 10 {
            return 1
        }
        return 2
    }

    private static func precisionParameters(
        lower: Double,
        upper: Double,
        unit: ObserveChartUnit
    ) -> PrecisionBoundParameters {
        switch unit {
        case .count:
            return unscaledParameters(lower: lower, upper: upper, suffix: "", usesGrouping: true)
        case .milliseconds:
            return unscaledParameters(lower: lower, upper: upper, suffix: " ms", usesGrouping: true)
        case .seconds:
            if lower >= 0, upper >= 0, abs(lower) < 1, abs(upper) < 1 {
                return PrecisionBoundParameters(
                    lower: lower * 1000, upper: upper * 1000, suffix: "ms",
                    usesGrouping: false, defaultLowerDigits: 0, defaultUpperDigits: 0
                )
            }
            return PrecisionBoundParameters(
                lower: lower, upper: upper, suffix: " s", usesGrouping: false,
                defaultLowerDigits: abs(lower) >= 10 ? 0 : 1,
                defaultUpperDigits: abs(upper) >= 10 ? 0 : 1
            )
        case .percent:
            return PrecisionBoundParameters(
                lower: lower, upper: upper, suffix: "%", usesGrouping: false,
                defaultLowerDigits: 2, defaultUpperDigits: 2
            )
        case .bytes:
            return bytePrecisionParameters(lower: lower, upper: upper)
        case .perSecond:
            return ratePrecisionParameters(lower: lower, upper: upper, suffix: "/s")
        case .perMinute:
            return ratePrecisionParameters(lower: lower, upper: upper, suffix: "/min")
        case .custom(let rawSuffix):
            let trimmed = rawSuffix.trimmingCharacters(in: .whitespaces)
            let suffix = trimmed.isEmpty ? "" : " \(trimmed)"
            return unscaledParameters(lower: lower, upper: upper, suffix: suffix, usesGrouping: true)
        }
    }

    private static func unscaledParameters(
        lower: Double,
        upper: Double,
        suffix: String,
        usesGrouping: Bool
    ) -> PrecisionBoundParameters {
        PrecisionBoundParameters(
            lower: lower,
            upper: upper,
            suffix: suffix,
            usesGrouping: usesGrouping,
            defaultLowerDigits: plainNumberDefaultDigits(lower),
            defaultUpperDigits: plainNumberDefaultDigits(upper)
        )
    }

    private static func ratePrecisionParameters(
        lower: Double,
        upper: Double,
        suffix: String
    ) -> PrecisionBoundParameters {
        PrecisionBoundParameters(
            lower: lower,
            upper: upper,
            suffix: suffix,
            usesGrouping: false,
            defaultLowerDigits: abs(lower) >= 10 ? 0 : 1,
            defaultUpperDigits: abs(upper) >= 10 ? 0 : 1
        )
    }

    private static func bytePrecisionParameters(lower: Double, upper: Double) -> PrecisionBoundParameters {
        let byteUnits = ["B", "KB", "MB", "GB", "TB"]
        let peakMagnitude = max(abs(lower), abs(upper))
        var divisor = 1.0
        var unitIndex = 0
        while unitIndex < byteUnits.count - 1, peakMagnitude / divisor >= 1024 {
            divisor *= 1024
            unitIndex += 1
        }
        let scaledLower = lower / divisor
        let scaledUpper = upper / divisor
        let lowerDefault = (unitIndex == 0 || abs(scaledLower) >= 100) ? 0 : 1
        let upperDefault = (unitIndex == 0 || abs(scaledUpper) >= 100) ? 0 : 1
        return PrecisionBoundParameters(
            lower: scaledLower,
            upper: scaledUpper,
            suffix: " \(byteUnits[unitIndex])",
            usesGrouping: false,
            defaultLowerDigits: lowerDefault,
            defaultUpperDigits: upperDefault
        )
    }

    private static func formatPreciseDecimal(
        _ value: Double,
        maxFractionDigits: Int,
        usesGrouping: Bool,
        locale: Locale
    ) -> String {
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = usesGrouping
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = maxFractionDigits
        return formatter.string(from: NSNumber(value: value)) ?? "\(value)"
    }
}

extension ObserveDistributionHeatmapModel {
    /// Formats a slice time interval (`start – end`) with precision matching the slice step and window span.
    ///
    /// Includes seconds whenever `stepSeconds < 60`, either slice endpoint has non-zero seconds, or the
    /// overall window is under 5 minutes. Includes month/day dates whenever the domain or slice crosses
    /// calendar days in `timeZone`.
    public static func formatSliceTimeRange(
        start: Date,
        end: Date,
        in timeDomain: ClosedRange<Date>,
        stepSeconds: Int64? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        calendar.locale = locale

        let effectiveStep = stepSeconds ?? Int64(max(end.timeIntervalSince(start), 0).rounded())
        let domainDuration = max(timeDomain.upperBound.timeIntervalSince(timeDomain.lowerBound), 0)
        let hasNonZeroSeconds =
            calendar.component(.second, from: start) != 0
            || calendar.component(.second, from: end) != 0
        let includeSeconds = effectiveStep < 60 || domainDuration < 5 * 60 || hasNonZeroSeconds

        let domainSpansDays = !calendar.isDate(timeDomain.lowerBound, inSameDayAs: timeDomain.upperBound)
        let sliceSpansDays = !calendar.isDate(start, inSameDayAs: end)
        let includeDate = domainSpansDays || sliceSpansDays

        let timeFormat = includeSeconds ? "HH:mm:ss" : "HH:mm"
        let startFormat = includeDate ? "MMM d \(timeFormat)" : timeFormat
        let endFormat = sliceSpansDays ? "MMM d \(timeFormat)" : timeFormat

        let startFormatter = DateFormatter()
        startFormatter.locale = locale
        startFormatter.timeZone = timeZone
        startFormatter.dateFormat = startFormat

        let endFormatter = DateFormatter()
        endFormatter.locale = locale
        endFormatter.timeZone = timeZone
        endFormatter.dateFormat = endFormat

        return "\(startFormatter.string(from: start)) – \(endFormatter.string(from: end))"
    }

    /// Reconciles an open selection against this refreshed model.
    ///
    /// Returns an updated selection with fresh counts and totals only when the exact
    /// `(groupID, sliceStart, sliceEnd, binIndex, lowerBound, upperBound)` cell still exists;
    /// otherwise returns `nil` so stale tooltips are cleared.
    public func reconciledSelection(
        _ existing: ObserveDistributionHeatmapCellSelection?,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveDistributionHeatmapCellSelection? {
        guard let existing,
            let matchedGroup = groups.first(where: { $0.id == existing.groupID }),
            let matchedSlice = matchedGroup.slices.first(where: {
                $0.start == existing.sliceStart && $0.end == existing.sliceEnd
            }),
            intervals.indices.contains(existing.binIndex)
        else {
            return nil
        }
        let interval = intervals[existing.binIndex]
        guard interval.lower == existing.lowerBound && interval.upper == existing.upperBound else {
            return nil
        }
        return selection(
            groupID: matchedGroup.id,
            sliceIndex: matchedSlice.sliceIndex,
            binIndex: existing.binIndex,
            timeZone: timeZone,
            locale: locale
        )
    }
}

/// Pure gesture interaction state machine handling tap-to-select, tap-same-to-dismiss, and drag scrubbing.
public struct ObserveDistributionHeatmapGestureState: Sendable, Hashable {
    public private(set) var activeSelection: ObserveDistributionHeatmapCellSelection?
    private var selectionAtGestureStart: ObserveDistributionHeatmapCellSelection?
    private var isGestureActive: Bool = false

    public init(activeSelection: ObserveDistributionHeatmapCellSelection? = nil) {
        self.activeSelection = activeSelection
    }

    /// Updates live selection during pointer contact while preserving the pre-gesture selection snapshot.
    public mutating func handleChanged(nextSelection: ObserveDistributionHeatmapCellSelection?) {
        if !isGestureActive {
            isGestureActive = true
            selectionAtGestureStart = activeSelection
        }
        guard let nextSelection else {
            return
        }
        activeSelection = nextSelection
    }

    /// Finalizes a pointer gesture, toggling selection off only when a tap lands on the cell already
    /// selected before the gesture began.
    public mutating func handleEnded(
        nextSelection: ObserveDistributionHeatmapCellSelection?,
        isTap: Bool
    ) {
        let startSelection = isGestureActive ? selectionAtGestureStart : activeSelection
        isGestureActive = false
        selectionAtGestureStart = nil

        guard let nextSelection else {
            return
        }
        if isTap, let startSelection, startSelection.matchesCell(of: nextSelection) {
            activeSelection = nil
            return
        }
        activeSelection = nextSelection
    }

    /// Sets selection directly (for example, from VoiceOver actions or callout dismissal).
    public mutating func select(_ selection: ObserveDistributionHeatmapCellSelection?) {
        isGestureActive = false
        selectionAtGestureStart = nil
        activeSelection = selection
    }

    /// Reconciles any open selection against a refreshed model, clearing stale selections while
    /// preserving in-flight gesture tracking so a refresh mid-tap does not dismiss a new selection.
    public mutating func reconcile(
        with model: ObserveDistributionHeatmapModel,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        if isGestureActive {
            selectionAtGestureStart = model.reconciledSelection(
                selectionAtGestureStart,
                timeZone: timeZone,
                locale: locale
            )
        } else {
            selectionAtGestureStart = nil
        }
        activeSelection = model.reconciledSelection(activeSelection, timeZone: timeZone, locale: locale)
    }
}
