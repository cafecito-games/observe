// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Comparison operator for horizontal threshold rules plotted on metric charts.
public enum ObserveChartThresholdOperator: String, Sendable, Hashable, CaseIterable {
    case greaterThan = ">"
    case greaterThanOrEqual = ">="
    case lessThan = "<"
    case lessThanOrEqual = "<="
    case equal = "=="

    /// Spoken phrasing used in VoiceOver summaries.
    public var accessibilityDescription: String {
        switch self {
        case .greaterThan:
            return "above"
        case .greaterThanOrEqual:
            return "at or above"
        case .lessThan:
            return "below"
        case .lessThanOrEqual:
            return "at or below"
        case .equal:
            return "equal to"
        }
    }
}

/// Horizontal threshold reference rule supporting all five dashboard comparison operators.
public struct ObserveChartThresholdRule: Sendable, Hashable {
    public let op: ObserveChartThresholdOperator
    public let value: Double
    public let label: String?
    public let severity: ObserveSeverity

    public init(
        op: ObserveChartThresholdOperator,
        value: Double,
        label: String? = nil,
        severity: ObserveSeverity = .critical
    ) {
        self.op = op
        self.value = value
        self.label = label
        self.severity = severity
    }

    /// Evaluates whether `sampleValue` satisfies the threshold condition with exact boundary semantics.
    public func isTriggered(by sampleValue: Double, tolerance: Double = 1e-9) -> Bool {
        guard sampleValue.isFinite, value.isFinite else {
            return false
        }
        switch op {
        case .greaterThan:
            return sampleValue > value
        case .greaterThanOrEqual:
            return sampleValue >= value
        case .lessThan:
            return sampleValue < value
        case .lessThanOrEqual:
            return sampleValue <= value
        case .equal:
            return abs(sampleValue - value) <= tolerance
        }
    }

    /// Converts directional operators to ``ObserveChartThreshold`` for domain and band helpers.
    public var directionalThreshold: ObserveChartThreshold? {
        guard value.isFinite else {
            return nil
        }
        switch op {
        case .greaterThan, .greaterThanOrEqual:
            return ObserveChartThreshold(value: value, direction: .above, label: label, severity: severity)
        case .lessThan, .lessThanOrEqual:
            return ObserveChartThreshold(value: value, direction: .below, label: label, severity: severity)
        case .equal:
            return nil
        }
    }

    /// Display annotation rendered alongside the horizontal rule line.
    public func formattedLabel(
        unit: ObserveChartUnit,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        if let label, !label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return label
        }
        let formattedValue = ObserveChartValueFormatter.formatValue(value, unit: unit, locale: locale)
        return "\(op.rawValue) \(formattedValue)"
    }
}

/// One contiguous gap-free segment of finite samples belonging to a metric line series.
public struct ObserveChartLineSegment: Sendable, Hashable, Identifiable {
    public let id: String
    public let points: [ObserveChartPoint]

    public init(id: String, points: [ObserveChartPoint]) {
        self.id = id
        self.points = points
    }
}

/// Gap-preserving time series pairing deterministic color, dash pattern, and contiguous segments.
public struct ObserveSegmentedChartSeries: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let segments: [ObserveChartLineSegment]
    public let color: Color?
    public let strokePattern: ObserveChartStrokePattern?
    public let summaryValue: Double?
    public let formattedSummaryValue: String?

    /// All finite points across every segment in ascending timestamp order.
    public var allPoints: [ObserveChartPoint] {
        segments.flatMap(\.points).sorted { $0.timestamp < $1.timestamp }
    }

    public init(
        id: String,
        name: String,
        segments: [ObserveChartLineSegment],
        color: Color? = nil,
        strokePattern: ObserveChartStrokePattern? = nil,
        summaryValue: Double? = nil,
        formattedSummaryValue: String? = nil
    ) {
        self.id = id
        self.name = name
        self.segments = segments.filter { !$0.points.isEmpty }
        self.color = color
        self.strokePattern = strokePattern
        self.summaryValue = summaryValue
        self.formattedSummaryValue = formattedSummaryValue
    }
}

/// Reusable non-color line pattern swatch shared by multi-series, quantile-band, and stacked-area legends.
@MainActor
public struct ObserveChartPatternSwatch: View {
    public let color: Color
    public let pattern: ObserveChartStrokePattern

    public init(color: Color, pattern: ObserveChartStrokePattern) {
        self.color = color
        self.pattern = pattern
    }

    public var body: some View {
        ObservePatternLineShape()
            .stroke(color, style: pattern.strokeStyle(lineWidth: 2.2))
            .frame(width: 20, height: 8)
            .accessibilityHidden(true)
    }
}

private struct ObservePatternLineShape: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: rect.minX, y: rect.midY))
        path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
        return path
    }
}
