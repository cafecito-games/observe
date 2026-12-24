// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI

/// Dedicated wall-readable typography, spacing, and burn-in-conscious drift tokens for
/// chromeless Glance mode (~1.75–2x viewer scale with Dynamic Type support).
public enum DashboardGlanceTokens: Sendable {
    /// Target visual scale ratio relative to standard interactive viewer typography.
    public static let viewerTypographyScaleFactor: CGFloat = 1.85

    /// Base viewer reference point sizes used to validate ~1.75–2x Glance scaling in tests.
    public static let viewerCardTitleBasePoints: CGFloat = 15
    public static let viewerMetricHeroBasePoints: CGFloat = 22
    public static let viewerSectionHeaderBasePoints: CGFloat = 11

    /// Glance base point sizes (scaled via Dynamic Type text styles in views).
    public static let glanceCardTitleBasePoints: CGFloat = 28
    public static let glanceMetricHeroBasePoints: CGFloat = 44
    public static let glanceSectionHeaderBasePoints: CGFloat = 20

    /// Horizontal gutter between adjacent widget cards in Glance mode.
    public static let columnSpacing: CGFloat = ObserveSpacing.xl

    /// Vertical spacing between adjacent rows inside a section in Glance mode.
    public static let rowSpacing: CGFloat = ObserveSpacing.xl

    /// Vertical spacing between consecutive sections in Glance mode.
    public static let sectionSpacing: CGFloat = 32

    /// Internal card padding for wall-readable Glance cards.
    public static let cardPadding: CGFloat = ObserveSpacing.xl

    /// Outer horizontal margin for chromeless Glance presentation.
    public static let screenHorizontalPadding: CGFloat = 28

    /// Outer vertical margin for chromeless Glance presentation.
    public static let screenVerticalPadding: CGFloat = ObserveSpacing.xxl

    /// Wall-readable uppercase section header font (~1.82x viewer `caption2`).
    public static let sectionHeader: Font = .title3.weight(.semibold)

    /// Wall-readable widget card title font (~1.87x viewer `subheadline`).
    public static let cardTitle: Font = .title.weight(.semibold)

    /// Wall-readable primary stat / hero KPI font (~1.8–2x viewer `title2`).
    public static let metricHero: Font = .largeTitle.weight(.bold).monospacedDigit()

    /// Wall-readable secondary stat / metric value font (~1.75x viewer `headline`).
    public static let statValue: Font = .title.weight(.semibold).monospacedDigit()

    /// Wall-readable primary body copy font (~1.75x viewer `subheadline`).
    public static let body: Font = .title3

    /// Wall-readable emphasized body font.
    public static let bodySemibold: Font = .title3.weight(.semibold)

    /// Wall-readable metadata / caption font (~1.7x viewer `caption`).
    public static let caption: Font = .headline

    /// Full-screen alert takeover severity badge font.
    public static let takeoverBadge: Font = .headline.weight(.bold)

    /// Full-screen alert takeover primary rule headline font.
    public static let takeoverRuleTitle: Font = .largeTitle.weight(.bold)

    /// Full-screen alert takeover numeric value font.
    public static let takeoverValue: Font = .largeTitle.weight(.bold).monospacedDigit()

    /// Full-screen alert takeover message / summary font.
    public static let takeoverMessage: Font = .title2.weight(.medium)

    /// Full-screen alert takeover duration and secondary metadata font.
    public static let takeoverMetadata: Font = .title3.weight(.semibold)
}

/// Deterministic, burn-in-conscious subtle pixel drift schedule for mounted iPad Glance displays.
///
/// Strictly honors `accessibilityReduceMotion`: when Reduce Motion is enabled, drift is always
/// `.zero` so zero unsolicited motion occurs.
public enum DashboardGlancePixelDrift: Sendable {
    /// Maximum horizontal or vertical pixel offset in points.
    public static let maxOffsetPoints: CGFloat = 3

    /// Interval in seconds between subtle drift step transitions when motion is allowed.
    public static let stepIntervalSeconds: TimeInterval = 60

    /// Closed 8-point orbital pattern within `±3 pt` that avoids parking static borders on one pixel.
    public static let pattern: [CGSize] = [
        CGSize(width: 0, height: 0),
        CGSize(width: 2, height: -2),
        CGSize(width: 3, height: 0),
        CGSize(width: 2, height: 2),
        CGSize(width: 0, height: 3),
        CGSize(width: -2, height: 2),
        CGSize(width: -3, height: 0),
        CGSize(width: -2, height: -2),
    ]

    /// Returns the subtle pixel offset for `step`, or `.zero` whenever `reduceMotion` is `true`.
    public static func offset(forStep step: Int, reduceMotion: Bool) -> CGSize {
        guard !reduceMotion, !pattern.isEmpty else {
            return .zero
        }
        let count = pattern.count
        let normalizedIndex = ((step % count) + count) % count
        return pattern[normalizedIndex]
    }

    /// Computes the drift step index for a timestamp relative to `origin` using `stepIntervalSeconds`.
    public static func stepIndex(at date: Date, relativeTo origin: Date) -> Int {
        let elapsed = date.timeIntervalSince(origin)
        guard elapsed.isFinite, elapsed > 0, stepIntervalSeconds > 0 else {
            return 0
        }
        return Int(floor(elapsed / stepIntervalSeconds))
    }

    /// Returns the subtle pixel offset for `date` relative to `origin`, or `.zero` when `reduceMotion` is `true`.
    public static func offset(at date: Date, relativeTo origin: Date, reduceMotion: Bool) -> CGSize {
        guard !reduceMotion else {
            return .zero
        }
        return offset(forStep: stepIndex(at: date, relativeTo: origin), reduceMotion: false)
    }
}
