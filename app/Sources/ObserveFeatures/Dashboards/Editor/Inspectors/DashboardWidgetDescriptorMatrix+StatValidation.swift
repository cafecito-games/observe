// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func validateStatTargetAndComparisonRules(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let isStat = descriptor.widgetType == .stat
        validateStatCompareFields(widget, isStat: isStat, into: &diagnostics)
        validateStatCompareModifierFields(widget, isStat: isStat, into: &diagnostics)
        validateStatTargetField(widget, isStat: isStat, into: &diagnostics)
    }

    private static func validateStatCompareFields(
        _ widget: DashboardWidgetDraft,
        isStat: Bool,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let rawOffset = widget.compareOffset else {
            return
        }
        if !isStat {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "compare_offset",
                    message: "Comparison offset is only supported on stat widgets."
                )
            )
            return
        }
        if !DashboardInspectorValidation.isValidPositiveDuration(rawOffset) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "compare_offset",
                    message: "Comparison offset '\(rawOffset)' must be a positive duration."
                )
            )
        }
        if widget.compare != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "compare_offset",
                    message:
                        "Cannot combine compare and compare_offset; choose either compare: previous_window "
                        + "or compare_offset."
                )
            )
        }
    }

    private static func validateStatCompareModifierFields(
        _ widget: DashboardWidgetDraft,
        isStat: Bool,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasActiveComparison = widget.compare != nil || !(widget.compareOffset?.isEmpty ?? true)
        if widget.compareDisplay != nil {
            if !isStat {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "compare_display",
                        message: "Change display is only supported on stat widgets."
                    )
                )
            } else if !hasActiveComparison {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "compare_display",
                        message: "Change display requires compare or compare_offset."
                    )
                )
            }
        }
        if widget.trendPolarity != nil {
            if !isStat {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "trend_polarity",
                        message: "Favorable direction is only supported on stat widgets."
                    )
                )
            } else if !hasActiveComparison {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "trend_polarity",
                        message: "Favorable direction requires compare or compare_offset."
                    )
                )
            }
        }
    }

    private static func validateStatTargetField(
        _ widget: DashboardWidgetDraft,
        isStat: Bool,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let target = widget.target else {
            return
        }
        if !isStat {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "target",
                    message: "Goal target is only supported on stat widgets."
                )
            )
        } else if !target.isFinite || target <= 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "target",
                    message: "Goal target must be a finite positive number."
                )
            )
        }
    }

    internal static func validateCompare(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let compare = widget.compare else { return }
        switch descriptor.widgetType {
        case .stat:
            if compare != .previousWindow {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "compare",
                        message: "Stat widgets only support compare: previous_window."
                    )
                )
            }
        case .timeseries:
            if case .offset(let raw) = compare, DashboardDurationParser.parsePositiveDuration(raw) == nil {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "compare",
                        message:
                            "Compare offset '\(raw)' must be a positive Go duration (for example, 1h, 24h, or 168h)."
                    )
                )
            }
        default:
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "compare",
                    message: "Compare is only supported on stat and timeseries widgets."
                )
            )
        }
    }
}
