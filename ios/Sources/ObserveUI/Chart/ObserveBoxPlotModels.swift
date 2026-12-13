// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI
import UIKit

/// Single grouped distribution rendered as one horizontal box-and-whisker row in ``ObserveBoxPlotChart``.
public struct ObserveBoxPlotGroup: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let sampleCount: Int64
    public let formattedSampleCount: String
    public let minValue: Double
    public let p25: Double
    public let p50: Double
    public let p75: Double
    public let maxValue: Double
    public let formattedMin: String
    public let formattedP25: String
    public let formattedP50: String
    public let formattedP75: String
    public let formattedMax: String
    public let color: Color?

    public init(
        id: String,
        label: String,
        sampleCount: Int64,
        formattedSampleCount: String,
        minValue: Double,
        p25: Double,
        p50: Double,
        p75: Double,
        maxValue: Double,
        formattedMin: String,
        formattedP25: String,
        formattedP50: String,
        formattedP75: String,
        formattedMax: String,
        color: Color? = nil
    ) {
        self.id = id
        self.label = label
        self.sampleCount = sampleCount
        self.formattedSampleCount = formattedSampleCount
        self.minValue = minValue
        self.p25 = p25
        self.p50 = p50
        self.p75 = p75
        self.maxValue = maxValue
        self.formattedMin = formattedMin
        self.formattedP25 = formattedP25
        self.formattedP50 = formattedP50
        self.formattedP75 = formattedP75
        self.formattedMax = formattedMax
        self.color = color
    }

    /// Returns `true` when the interquartile range collapses to a single point (`p25 == p75`).
    public var isCollapsedBox: Bool {
        abs(p75 - p25) < 1e-12
    }

    /// Returns `true` when observed `min` and `max` collapse to a single value.
    public var isCollapsedWhisker: Bool {
        abs(maxValue - minValue) < 1e-12
    }

    /// Spoken VoiceOver description covering group label, sample count, whiskers, and approximate quartiles.
    public var accessibilitySummary: String {
        let sampleWord = sampleCount == 1 ? "sample" : "samples"
        return
            "\(label), \(formattedSampleCount) \(sampleWord), "
            + "observed min \(formattedMin), approximate p25 \(formattedP25), "
            + "approximate median \(formattedP50), approximate p75 \(formattedP75), "
            + "observed max \(formattedMax)"
    }
}

/// Immutable grouped distribution model rendered by ``ObserveBoxPlotChart``.
public struct ObserveBoxPlotModel: Sendable, Hashable {
    public let groups: [ObserveBoxPlotGroup]
    public let unit: ObserveChartUnit
    public let valueDomain: ClosedRange<Double>
    public let totalSampleCount: Int64
    public let formattedTotalSampleCount: String
    public let approximationLabel: String

    public init(
        groups: [ObserveBoxPlotGroup],
        unit: ObserveChartUnit,
        valueDomain: ClosedRange<Double>,
        totalSampleCount: Int64,
        formattedTotalSampleCount: String,
        approximationLabel: String
    ) {
        self.groups = groups
        self.unit = unit
        self.valueDomain = valueDomain
        self.totalSampleCount = totalSampleCount
        self.formattedTotalSampleCount = formattedTotalSampleCount
        self.approximationLabel = approximationLabel
    }
}

/// Pure geometry helpers for ``ObserveBoxPlotChart`` domains, ticks, and minimum visual box widths.
public enum ObserveBoxPlotGeometry: Sendable {
    private static let domainPaddingFraction = 0.04
    private static let minimumBoxWidthFraction = 0.018
    /// Vertical spacing between a group label and its dedicated sample-count caption line.
    public static let groupLabelStackSpacing: CGFloat = 2

    /// Returns `true` when all plotted groups collapse to a single value (`lower == upper`).
    public static func isDegenerate(_ model: ObserveBoxPlotModel) -> Bool {
        let lower = model.valueDomain.lowerBound
        let upper = model.valueDomain.upperBound
        guard lower.isFinite, upper.isFinite else {
            return true
        }
        return upper <= lower
    }

    /// Resolves the plotted X-axis domain with symmetrical padding so whiskers, end-caps, and
    /// collapsed boxes at `lower` or `upper` are never clipped by the plot area.
    public static func xDomain(for model: ObserveBoxPlotModel) -> ClosedRange<Double> {
        let lower = model.valueDomain.lowerBound
        let upper = model.valueDomain.upperBound
        guard lower.isFinite, upper.isFinite else {
            return 0...1
        }
        if upper <= lower {
            let halfSpan = degenerateHalfSpan(around: lower)
            return (lower - halfSpan)...(lower + halfSpan)
        }
        let padding = (upper - lower) * domainPaddingFraction
        return (lower - padding)...(upper + padding)
    }

    /// Generates clean, non-crowded X-axis tick positions across `xDomain(for:)`.
    public static func xTicks(
        for model: ObserveBoxPlotModel,
        maxTicks: Int = 4
    ) -> [Double] {
        if isDegenerate(model) {
            return [model.valueDomain.lowerBound]
        }
        let domain = xDomain(for: model)
        let clampedTicks = max(maxTicks, 2)
        let span = domain.upperBound - domain.lowerBound
        guard span > 0 else {
            return [domain.lowerBound]
        }
        let step = span / Double(clampedTicks - 1)
        return (0..<clampedTicks).map { index in
            index == clampedTicks - 1 ? domain.upperBound : domain.lowerBound + step * Double(index)
        }
    }

    /// Resolves visible IQR box bounds, enforcing a minimum visual width centered on `p50` when
    /// `p75 - p25` is collapsed or narrower than the visual threshold while keeping whiskers anchored
    /// to exact observed `minValue` and `maxValue`.
    public static func visualBoxBounds(
        for group: ObserveBoxPlotGroup,
        in domain: ClosedRange<Double>
    ) -> ClosedRange<Double> {
        let domainSpan = max(domain.upperBound - domain.lowerBound, 1e-9)
        let minimumWidth = domainSpan * minimumBoxWidthFraction
        if (group.p75 - group.p25) >= minimumWidth {
            return group.p25...group.p75
        }
        let halfWidth = minimumWidth * 0.5
        let clampedLower = max(domain.lowerBound, min(group.p50 - halfWidth, domain.upperBound - minimumWidth))
        let clampedUpper = min(domain.upperBound, clampedLower + minimumWidth)
        return clampedUpper > clampedLower ? clampedLower...clampedUpper : domain
    }

    /// Formats the dedicated non-truncating sample-count caption rendered beneath each group label.
    public static func sampleCountCaption(for group: ObserveBoxPlotGroup) -> String {
        let sampleWord = group.sampleCount == 1 ? "sample" : "samples"
        return "\(group.formattedSampleCount) \(sampleWord)"
    }

    /// Measures the exact wrapped vertical height of a group's label and sample-count caption stack
    /// using the scaled UIKit fonts matching ``ObserveTypography/codeCompact`` and
    /// ``ObserveTypography/microLabel`` for `dynamicTypeSize`.
    public static func measuredGroupLabelStackHeight(
        for group: ObserveBoxPlotGroup,
        labelMaxWidth: CGFloat,
        dynamicTypeSize: DynamicTypeSize
    ) -> CGFloat {
        let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
        let labelFont = resolvedLabelFont(compatibleWith: traits)
        let captionFont = resolvedCaptionFont(compatibleWith: traits)
        let constrainedSize = CGSize(width: max(labelMaxWidth, 1), height: .greatestFiniteMagnitude)
        let options: NSStringDrawingOptions = [.usesLineFragmentOrigin, .usesFontLeading]

        let labelRect = NSAttributedString(
            string: group.label,
            attributes: [.font: labelFont]
        ).boundingRect(with: constrainedSize, options: options, context: nil)
        let captionRect = NSAttributedString(
            string: sampleCountCaption(for: group),
            attributes: [.font: captionFont]
        ).boundingRect(with: constrainedSize, options: options, context: nil)

        let labelHeight = ceil(max(labelRect.height, labelFont.lineHeight))
        let captionHeight = ceil(max(captionRect.height, captionFont.lineHeight))
        return labelHeight + groupLabelStackSpacing + captionHeight
    }

    /// Resolves vertical padding added around the measured label stack for one group row.
    public static func rowVerticalPadding(
        for rowHeight: DashboardRowHeight,
        dynamicTypeSize: DynamicTypeSize
    ) -> CGFloat {
        if dynamicTypeSize.isAccessibilitySize {
            return rowHeight == .compact ? 10 : 14
        }
        return rowHeight == .compact ? 8 : 12
    }

    /// Resolves the X-axis tick chrome height scaled for `dynamicTypeSize`.
    public static func axisChromeHeight(
        showAxes: Bool,
        dynamicTypeSize: DynamicTypeSize
    ) -> CGFloat {
        guard showAxes else {
            return 8
        }
        let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
        let tickFont = resolvedLabelFont(compatibleWith: traits)
        return ceil(tickFont.lineHeight) + ObserveSpacing.md
    }

    /// Resolves per-group row height accommodating wrapped multi-dimensional labels and the
    /// dedicated sample-count caption across compact, regular, and Dynamic Type accessibility sizes.
    public static func perGroupRowHeight(
        for groups: [ObserveBoxPlotGroup],
        rowHeight: DashboardRowHeight,
        labelMaxWidth: CGFloat,
        dynamicTypeSize: DynamicTypeSize
    ) -> CGFloat {
        let baseRowHeight: CGFloat
        switch rowHeight {
        case .compact:
            baseRowHeight = dynamicTypeSize.isAccessibilitySize ? 54 : 36
        case .medium:
            baseRowHeight = dynamicTypeSize.isAccessibilitySize ? 64 : 44
        case .tall:
            baseRowHeight = dynamicTypeSize.isAccessibilitySize ? 72 : 52
        }
        let padding = rowVerticalPadding(for: rowHeight, dynamicTypeSize: dynamicTypeSize)
        let maxStackHeight =
            groups
            .map {
                measuredGroupLabelStackHeight(
                    for: $0,
                    labelMaxWidth: labelMaxWidth,
                    dynamicTypeSize: dynamicTypeSize
                )
            }
            .max() ?? 0
        return max(baseRowHeight, maxStackHeight + padding)
    }

    private static func resolvedLabelFont(compatibleWith traits: UITraitCollection) -> UIFont {
        let descriptor = UIFontDescriptor.preferredFontDescriptor(
            withTextStyle: .caption2,
            compatibleWith: traits
        )
        if let monospaced = descriptor.withDesign(.monospaced) {
            return UIFont(descriptor: monospaced, size: 0)
        }
        let fallback = UIFont.preferredFont(forTextStyle: .caption2, compatibleWith: traits)
        return UIFont.monospacedSystemFont(ofSize: fallback.pointSize, weight: .regular)
    }

    private static func resolvedCaptionFont(compatibleWith traits: UITraitCollection) -> UIFont {
        let baseDescriptor = UIFontDescriptor.preferredFontDescriptor(
            withTextStyle: .caption2,
            compatibleWith: traits
        )
        let semiboldDescriptor = baseDescriptor.addingAttributes([
            .traits: [UIFontDescriptor.TraitKey.weight: UIFont.Weight.semibold]
        ])
        return UIFont(descriptor: semiboldDescriptor, size: 0)
    }

    private static func degenerateHalfSpan(around value: Double) -> Double {
        value == 0 ? 1.0 : max(abs(value) * 0.25, 0.5)
    }
}
