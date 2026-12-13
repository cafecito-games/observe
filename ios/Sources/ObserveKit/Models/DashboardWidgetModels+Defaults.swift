// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardWidget {
    /// Effective aggregation order, defaulting to `.before` when omitted.
    public var effectiveAggregationOrder: DashboardAggregationOrder {
        aggregationOrder ?? .before
    }

    /// Effective meter presentation style, defaulting to `.linear` when omitted.
    public var effectiveMeterStyle: DashboardMeterStyle {
        style ?? .linear
    }

    /// Effective stacking mode for `stacked_area` widgets, defaulting to `.absolute` when omitted.
    public var effectiveStackMode: DashboardStackMode {
        stackMode ?? .absolute
    }

    /// Effective pie style, defaulting to `.pie` when omitted.
    public var effectivePieStyle: DashboardPieStyle {
        pieStyle ?? .pie
    }

    /// Effective pie slice label display mode, defaulting to `.percent` when omitted.
    public var effectivePieLabels: DashboardPieLabels {
        pieLabels ?? .percent
    }

    /// Effective heatmap mode, defaulting to `.group` when omitted.
    public var effectiveHeatmapMode: DashboardHeatmapMode {
        heatmapMode ?? .group
    }

    /// Effective bar orientation, defaulting to `.horizontal` when omitted.
    public var effectiveBarOrientation: DashboardBarOrientation {
        orientation ?? .horizontal
    }

    /// Effective bar layout mode, defaulting to `.ranked` when omitted.
    public var effectiveBarMode: DashboardBarMode {
        barMode ?? .ranked
    }

    /// Effective plotted point cap for `scatter` widgets, defaulting to ``defaultScatterMaxPoints``.
    public var effectiveMaxPoints: Int {
        maxPoints ?? Self.defaultScatterMaxPoints
    }

    /// Effective funnel stage arrangement, defaulting to `.vertical` when omitted.
    public var effectiveFunnelLayout: DashboardFunnelLayout {
        funnelLayout ?? .vertical
    }
}
