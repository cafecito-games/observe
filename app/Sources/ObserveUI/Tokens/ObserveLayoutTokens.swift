// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics

/// Semantic spacing scale derived from the Observe iOS mockups.
public enum ObserveSpacing: Sendable {
    /// 2 pt — hairline gaps and micro-offsets.
    public static let xxs: CGFloat = 2
    /// 4 pt — tight inline element spacing.
    public static let xs: CGFloat = 4
    /// 8 pt — default control, tile, and badge gaps.
    public static let sm: CGFloat = 8
    /// 12 pt — internal card padding and vertical stack rhythm.
    public static let md: CGFloat = 12
    /// 16 pt — section spacing and larger card padding.
    public static let lg: CGFloat = 16
    /// 20 pt — standard horizontal screen gutter.
    public static let xl: CGFloat = 20
    /// 24 pt — major vertical group separation.
    public static let xxl: CGFloat = 24
}

/// Semantic corner radii derived from the Observe iOS mockups.
public enum ObserveRadius: Sendable {
    /// 3 pt — waterfall span bars and compact histogram bars.
    public static let xs: CGFloat = 3
    /// 6 pt — query builder chips and attribute tags.
    public static let sm: CGFloat = 6
    /// 10 pt — search inputs, segmented controls, code wells, secondary buttons.
    public static let md: CGFloat = 10
    /// 12 pt — primary cards, alert cards, status banners.
    public static let lg: CGFloat = 12
    /// 14 pt — full-width primary call-to-action buttons.
    public static let xl: CGFloat = 14
    /// 999 pt — full capsule/pill controls, filter chips, and status indicators.
    public static let pill: CGFloat = 999
}

/// Unified entry point for Observe design tokens.
public enum ObserveTheme: Sendable {
    public typealias Colors = ObserveColors
    public typealias Typography = ObserveTypography
    public typealias Spacing = ObserveSpacing
    public typealias Radius = ObserveRadius
}
