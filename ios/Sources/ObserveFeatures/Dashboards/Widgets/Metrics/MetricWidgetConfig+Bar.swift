// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension MetricWidgetResolvedConfig {
    internal struct ResolvedBarOptions {
        let orientation: ObserveBarOrientation
        let mode: ObserveBarLayoutMode
        let categoryBy: String?
        let seriesBy: String?
    }

    internal static func resolveBarOptions(
        widget: DashboardWidget,
        effectiveGroupBy: [String]
    ) -> ResolvedBarOptions {
        let orientation: ObserveBarOrientation =
            widget.effectiveBarOrientation == .vertical ? .vertical : .horizontal
        let mode = convertBarMode(widget.effectiveBarMode)
        let hasFormula = nonEmptyTrimmed(widget.formula) != nil
        let explicitCategory = nonEmptyTrimmed(widget.categoryBy)
        let explicitSeries = nonEmptyTrimmed(widget.seriesBy)
        let categoryBy: String?
        let seriesBy: String?
        if explicitCategory != nil || explicitSeries != nil {
            categoryBy = widget.categoryBy
            seriesBy = widget.seriesBy
        } else if mode.isMultiSeries, !hasFormula, effectiveGroupBy.count == 2 {
            categoryBy = effectiveGroupBy[0]
            seriesBy = effectiveGroupBy[1]
        } else {
            categoryBy = nil
            seriesBy = nil
        }
        return ResolvedBarOptions(
            orientation: orientation,
            mode: mode,
            categoryBy: categoryBy,
            seriesBy: seriesBy
        )
    }

    private static func convertBarMode(_ mode: DashboardBarMode) -> ObserveBarLayoutMode {
        switch mode {
        case .ranked:
            return .ranked
        case .grouped:
            return .grouped
        case .stacked:
            return .stacked
        case .stackedPercent:
            return .stackedPercent
        }
    }
}
