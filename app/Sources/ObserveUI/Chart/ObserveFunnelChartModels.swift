// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Visual arrangement mode for ``ObserveFunnelChart`` on regular-width cards.
public enum ObserveFunnelLayoutMode: String, Sendable, Hashable, CaseIterable {
    case vertical
    case horizontal
}

/// Explicit non-silent data anomaly flag surfaced on an ordered funnel stage.
public enum ObserveFunnelAnomalyFlag: String, Sendable, Hashable, CaseIterable {
    case missingDataGap = "missing_data_gap"
    case zeroDenominator = "zero_denominator"
    case nonMonotonicIncrease = "non_monotonic_increase"

    /// Concise icon + text badge label displayed alongside the stage (never color-only).
    public var badgeText: String {
        switch self {
        case .missingDataGap:
            return "Missing data"
        case .zeroDenominator:
            return "Zero baseline"
        case .nonMonotonicIncrease:
            return "Increased vs prior"
        }
    }

    /// SF Symbol name paired with ``badgeText``.
    public var systemImageName: String {
        switch self {
        case .missingDataGap:
            return "questionmark.circle.fill"
        case .zeroDenominator:
            return "exclamationmark.circle.fill"
        case .nonMonotonicIncrease:
            return "arrow.up.right.circle.fill"
        }
    }

    /// Spoken accessibility explanation for VoiceOver announcements.
    public var accessibilityDescription: String {
        switch self {
        case .missingDataGap:
            return "warning: missing stage data"
        case .zeroDenominator:
            return "warning: zero denominator baseline"
        case .nonMonotonicIncrease:
            return "warning: stage count increased above previous stage"
        }
    }
}

/// Single ordered stage rendered inside ``ObserveFunnelChart``.
public struct ObserveFunnelStage: Sendable, Hashable, Identifiable {
    public let id: String
    public let ordinal: Int
    public let label: String
    public let count: Double?
    public let formattedCount: String
    /// Normalized bar ratio in `0...1` scaled against `max(present stage counts)` to avoid overflow.
    public let barFraction: Double
    public let stepConversionPercent: Double?
    public let formattedStepConversion: String
    public let stepDropOffCount: Double?
    public let stepDropOffPercent: Double?
    public let formattedStepDelta: String?
    public let overallConversionPercent: Double?
    public let formattedOverallConversion: String
    public let anomalies: [ObserveFunnelAnomalyFlag]

    public var isMissingData: Bool {
        count == nil
    }

    public var hasAnomalies: Bool {
        !anomalies.isEmpty
    }

    public init(
        id: String,
        ordinal: Int,
        label: String,
        count: Double?,
        formattedCount: String,
        barFraction: Double,
        stepConversionPercent: Double?,
        formattedStepConversion: String,
        stepDropOffCount: Double?,
        stepDropOffPercent: Double?,
        formattedStepDelta: String?,
        overallConversionPercent: Double?,
        formattedOverallConversion: String,
        anomalies: [ObserveFunnelAnomalyFlag] = []
    ) {
        self.id = id
        self.ordinal = ordinal
        self.label = label
        self.count = count
        self.formattedCount = formattedCount
        self.barFraction = min(max(barFraction.isFinite ? barFraction : 0, 0), 1)
        self.stepConversionPercent = stepConversionPercent
        self.formattedStepConversion = formattedStepConversion
        self.stepDropOffCount = stepDropOffCount
        self.stepDropOffPercent = stepDropOffPercent
        self.formattedStepDelta = formattedStepDelta
        self.overallConversionPercent = overallConversionPercent
        self.formattedOverallConversion = formattedOverallConversion
        self.anomalies = anomalies
    }

    /// VoiceOver label announcing ordinal and stage name.
    public var accessibilityLabel: String {
        "Stage \(ordinal): \(label)"
    }

    /// VoiceOver value announcing count (or no data), step conversion, drop-off/gain, overall conversion,
    /// and any anomaly warnings.
    public var accessibilityValue: String {
        var parts: [String] = []
        if isMissingData {
            parts.append("no data")
        } else {
            parts.append(formattedCount)
        }
        if ordinal > 1 {
            if stepConversionPercent != nil {
                parts.append("\(formattedStepConversion) from previous stage")
            } else {
                parts.append("step conversion unavailable")
            }
            if let formattedStepDelta {
                parts.append(formattedStepDelta)
            }
        }
        if overallConversionPercent != nil {
            parts.append("\(formattedOverallConversion) overall")
        } else {
            parts.append("overall conversion unavailable")
        }
        for anomaly in anomalies {
            parts.append(anomaly.accessibilityDescription)
        }
        return parts.joined(separator: ", ")
    }
}

/// Pure formatting helpers for funnel percentages and counts.
public enum ObserveFunnelFormatting: Sendable {
    /// Formats an unclamped conversion or drop-off percentage (for example `"100%"`, `"60%"`, `"33.3%"`, `"120%"`).
    public static func formatPercent(
        _ percent: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard percent.isFinite else {
            return "—"
        }
        let rounded = percent.rounded()
        if abs(percent - rounded) < 0.05 {
            let whole = rounded == 0 ? 0 : rounded
            return String(format: "%.0f%%", locale: locale, whole)
        }
        return String(format: "%.1f%%", locale: locale, percent)
    }

    /// Formats a funnel count or count delta alongside an optional display unit.
    public static func formatCount(
        _ value: Double,
        unit: String? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return "—"
        }
        let numberText = formatNumber(value, locale: locale)
        guard let trimmedUnit = unit?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmedUnit.isEmpty else {
            return numberText
        }
        if trimmedUnit == "%" {
            return "\(numberText)%"
        }
        return "\(numberText) \(trimmedUnit)"
    }

    /// Formats a finite numeric count without a unit using compact grouping for large numbers.
    public static func formatNumber(
        _ value: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return "—"
        }
        let magnitude = abs(value)
        if magnitude >= 1_000_000 {
            return String(format: "%.1fM", locale: locale, value / 1_000_000)
        }
        if magnitude >= 10_000 {
            return String(format: "%.1fK", locale: locale, value / 1_000)
        }
        let rounded = value.rounded()
        if abs(value - rounded) < 0.005 {
            let whole = rounded == 0 ? 0 : rounded
            return String(format: "%.0f", locale: locale, whole)
        }
        return String(format: "%.1f", locale: locale, value)
    }
}
