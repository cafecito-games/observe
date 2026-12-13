// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func unitField(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let hint =
            widget.effectiveStackMode == .percent
            ? "Formats raw values shown alongside 100% shares (e.g. req/s, ms)."
            : "Optional display unit (e.g. ms, %, req/s)."
        return DashboardInspectorFieldRow(
            label: "Unit",
            hint: hint,
            isHighlighted: isFocused(.unit),
            diagnostics: diagnostics(for: .unit, in: allDiagnostics)
        ) {
            TextField(
                "e.g. ms",
                text: Binding(
                    get: { widget.unit ?? "" },
                    set: { newUnit in mutateWidget { $0.setUnit(newUnit) } }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Display unit")
        }
    }

    internal func stackModeControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Stack Mode",
            hint: "Stack raw values or normalize each bucket to 100% shares.",
            isHighlighted: isFocused(.stackMode),
            diagnostics: diagnostics(for: .stackMode, in: allDiagnostics)
        ) {
            Picker(
                "Stack Mode",
                selection: Binding(
                    get: { widget.effectiveStackMode },
                    set: { newMode in
                        mutateWidget { $0.setStackMode(newMode == .percent ? .percent : nil) }
                    }
                )
            ) {
                Text("Absolute").tag(DashboardStackMode.absolute)
                Text("100% Normalized").tag(DashboardStackMode.percent)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Stack mode")
        }
    }

    internal func histogramModeControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Display Mode",
            hint: "Render frequency bars (default) or a 0%–100% cumulative distribution curve.",
            isHighlighted: isFocused(.histogramMode),
            diagnostics: diagnostics(for: .histogramMode, in: allDiagnostics)
        ) {
            Picker(
                "Display Mode",
                selection: Binding(
                    get: { widget.effectiveHistogramMode },
                    set: { newMode in mutateWidget { $0.setHistogramMode(newMode) } }
                )
            ) {
                Text("Bars").tag(DashboardHistogramMode.bars)
                Text("Cumulative (CDF)").tag(DashboardHistogramMode.cdf)
            }
            .pickerStyle(.segmented)
            .accessibilityLabel("Histogram display mode")
        }
    }

    internal func timeseriesCompareControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let localDiag =
            timeseriesCompareError.map {
                [DashboardInspectorDiagnostic(field: "compare", message: $0)]
            } ?? []
        return DashboardInspectorFieldRow(
            label: "Historical Comparison",
            hint:
                "Overlay a dashed baseline from the previous window or a positive Go duration offset (e.g. 24h, 168h).",
            isHighlighted: isFocused(.compare),
            diagnostics: diagnostics(for: .compare, in: allDiagnostics) + localDiag
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Picker(
                    "Historical Comparison",
                    selection: Binding(
                        get: { comparePickerOption },
                        set: { newOption in selectTimeseriesCompareOption(newOption, currentCompare: widget.compare) }
                    )
                ) {
                    ForEach(TimeseriesComparePickerOption.allCases) { option in
                        Text(option.displayLabel).tag(option)
                    }
                }
                .pickerStyle(.menu)
                .accessibilityLabel("Historical comparison")

                if comparePickerOption == .custom {
                    TextField("e.g. 6h, 48h, 1h30m", text: $timeseriesCompareDraft)
                        .textFieldStyle(.roundedBorder)
                        .font(ObserveTypography.code)
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                        .accessibilityLabel("Custom comparison offset")
                        .onChange(of: timeseriesCompareDraft) { _, newValue in
                            commitCustomCompareOffset(newValue)
                        }
                }
            }
        }
    }

    private func selectTimeseriesCompareOption(
        _ option: TimeseriesComparePickerOption,
        currentCompare: DashboardCompareMode?
    ) {
        comparePickerOption = option
        switch option {
        case .off:
            timeseriesCompareDraft = ""
            timeseriesCompareError = nil
            setUncommittedError(nil, for: "compare")
            mutateWidget { $0.setCompare(nil) }
        case .previousWindow:
            timeseriesCompareDraft = ""
            timeseriesCompareError = nil
            setUncommittedError(nil, for: "compare")
            mutateWidget { $0.setCompare(.previousWindow) }
        case .oneHour:
            timeseriesCompareDraft = ""
            timeseriesCompareError = nil
            setUncommittedError(nil, for: "compare")
            mutateWidget { $0.setCompare(.offset("1h")) }
        case .twentyFourHours:
            timeseriesCompareDraft = ""
            timeseriesCompareError = nil
            setUncommittedError(nil, for: "compare")
            mutateWidget { $0.setCompare(.offset("24h")) }
        case .oneWeek:
            timeseriesCompareDraft = ""
            timeseriesCompareError = nil
            setUncommittedError(nil, for: "compare")
            mutateWidget { $0.setCompare(.offset("168h")) }
        case .custom:
            handleCustomCompareOptionSelection(currentCompare: currentCompare)
        }
    }

    private func handleCustomCompareOptionSelection(currentCompare: DashboardCompareMode?) {
        let existingCustom: String? = {
            guard case .offset(let raw) = currentCompare else { return nil }
            return TimeseriesComparePickerOption.presetDurations.contains(raw) ? nil : raw
        }()
        if let existingCustom {
            timeseriesCompareDraft = existingCustom
            timeseriesCompareError = nil
            setUncommittedError(nil, for: "compare")
        } else if timeseriesCompareDraft.isEmpty {
            let message = "Enter a positive Go duration offset (for example, 6h, 48h, or 1h30m)."
            timeseriesCompareError = message
            setUncommittedError(message, for: "compare")
        } else {
            commitCustomCompareOffset(timeseriesCompareDraft)
        }
    }

    private func commitCustomCompareOffset(_ raw: String) {
        guard !raw.isEmpty else {
            let message = "Enter a positive Go duration offset (for example, 6h, 48h, or 1h30m)."
            timeseriesCompareError = message
            setUncommittedError(message, for: "compare")
            return
        }
        guard let parsed = DashboardCompareMode(rawValue: raw), case .offset = parsed else {
            let message = "Invalid positive Go duration '\(raw)' (use units such as m or h, e.g. 24h, 168h)."
            timeseriesCompareError = message
            setUncommittedError(message, for: "compare")
            return
        }
        timeseriesCompareError = nil
        setUncommittedError(nil, for: "compare")
        mutateWidget { $0.setCompare(parsed) }
    }
}

/// Picker options for configuring historical baseline comparison on `timeseries` widgets.
internal enum TimeseriesComparePickerOption: String, CaseIterable, Identifiable, Sendable {
    case off
    case previousWindow
    case oneHour
    case twentyFourHours
    case oneWeek
    case custom

    static let presetDurations: Set<String> = ["1h", "24h", "168h"]

    var id: String { rawValue }

    var displayLabel: String {
        switch self {
        case .off:
            return "Off"
        case .previousWindow:
            return "Previous window"
        case .oneHour:
            return "1 hour ago (1h)"
        case .twentyFourHours:
            return "24 hours ago (24h)"
        case .oneWeek:
            return "1 week ago (168h)"
        case .custom:
            return "Custom offset"
        }
    }

    static func resolve(
        from compare: DashboardCompareMode?
    ) -> (option: TimeseriesComparePickerOption, customText: String) {
        guard let compare else {
            return (.off, "")
        }
        switch compare {
        case .previousWindow:
            return (.previousWindow, "")
        case .offset("1h"):
            return (.oneHour, "")
        case .offset("24h"):
            return (.twentyFourHours, "")
        case .offset("168h"):
            return (.oneWeek, "")
        case .offset(let custom):
            return (.custom, custom)
        }
    }
}

extension DashboardWidgetInspectorView {
    internal func typeSwitchDisclosureMessage(for plan: DashboardWidgetTypeSwitchPlan) -> String {
        var parts: [String] = []
        if !plan.knownFieldsToRemove.isEmpty {
            let names = plan.knownFieldsToRemove.map(\.displayName).joined(separator: ", ")
            parts.append("Switching to \(plan.toType.rawValue) will remove: \(names).")
        }
        if plan.hasUnknownFields {
            let keys = plan.unknownFieldKeys.joined(separator: ", ")
            parts.append(
                "Unknown fields (\(keys)) will be preserved unless you choose "
                    + "'Replace and discard unknown configuration'."
            )
        }
        return parts.joined(separator: " ")
    }

    internal func resolvedNamedQuerySource(for widget: DashboardWidgetDraft) -> DashboardQuerySource? {
        guard let queryName = widget.query,
            let namedQuery = session.draft.queries.first(where: { $0.name == queryName })
        else {
            return nil
        }
        return namedQuery.source ?? .metrics
    }

    internal func quantileAggregationsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let selected = widget.aggregations
        return DashboardInspectorFieldRow(
            label: "Quantiles (aggs)",
            hint: "Select at least two percentiles (defaults to p50, p90, p99 when empty).",
            isHighlighted: isFocused(.aggregations),
            diagnostics: diagnostics(for: .aggregations, in: allDiagnostics)
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                ForEach(DashboardInspectorValidation.percentileAggregations, id: \.self) { agg in
                    let isSelected = selected.contains(agg)
                    Button(agg.rawValue) {
                        var next = selected
                        if isSelected { next.removeAll { $0 == agg } } else { next.append(agg) }
                        mutateWidget { $0.setAggregations(next) }
                    }
                    .font(ObserveTypography.codeCompact)
                    .padding(.horizontal, ObserveSpacing.sm).padding(.vertical, ObserveSpacing.xs)
                    .background(isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl, in: Capsule())
                    .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                    .buttonStyle(.plain)
                    .accessibilityLabel("Toggle quantile \(agg.rawValue)")
                }
            }
        }
    }
}
