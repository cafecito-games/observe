// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    private enum StatComparisonInspectorMode: Hashable {
        case none
        case previousWindow
        case historicalOffset
    }

    private static let comparisonOffsetPresets = ["1h", "24h", "168h"]

    internal func statGoalTargetControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Goal Target",
            hint: "Optional positive finite goal value for stat target progress.",
            isHighlighted: isFocused(.target),
            diagnostics: diagnostics(for: .target, in: allDiagnostics)
        ) {
            DashboardInspectorFiniteDoubleField(
                label: "Goal Target",
                placeholder: "Optional target",
                value: widget.target,
                requirePositive: true,
                onCommit: { newTarget in mutateWidget { try $0.setTarget(newTarget) } },
                onValidationStateChanged: { setUncommittedError($0, for: "target") }
            )
        }
    }

    @ViewBuilder
    internal func statComparisonControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let mode = activeComparisonMode(for: widget)
        let hasActiveComparison = mode != .none
        let showCompareOffset =
            allowedFields.contains(.compareOffset)
            && (mode == .historicalOffset
                || isFocused(.compareOffset)
                || !diagnostics(for: .compareOffset, in: allDiagnostics).isEmpty)
        let showCompareDisplay =
            allowedFields.contains(.compareDisplay)
            && (hasActiveComparison
                || widget.compareDisplay != nil
                || isFocused(.compareDisplay)
                || !diagnostics(for: .compareDisplay, in: allDiagnostics).isEmpty)
        let showTrendPolarity =
            allowedFields.contains(.trendPolarity)
            && (hasActiveComparison
                || widget.trendPolarity != nil
                || isFocused(.trendPolarity)
                || !diagnostics(for: .trendPolarity, in: allDiagnostics).isEmpty)

        comparisonModePicker(widget: widget, mode: mode, allDiagnostics: allDiagnostics)

        if showCompareOffset {
            compareOffsetControl(widget: widget, allDiagnostics: allDiagnostics)
        }

        if showCompareDisplay {
            compareDisplayControl(widget: widget, allDiagnostics: allDiagnostics)
        }

        if showTrendPolarity {
            trendPolarityControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    private func activeComparisonMode(for widget: DashboardWidgetDraft) -> StatComparisonInspectorMode {
        if widget.compareOffset != nil {
            return .historicalOffset
        }
        if widget.compare == .previousWindow {
            return .previousWindow
        }
        return .none
    }

    private func comparisonModePicker(
        widget: DashboardWidgetDraft,
        mode: StatComparisonInspectorMode,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Comparison",
            hint: "Compare against the prior window or a positive historical Go duration offset.",
            isHighlighted: isFocused(.compare),
            diagnostics: diagnostics(for: .compare, in: allDiagnostics)
        ) {
            let picker = Picker(
                "Comparison",
                selection: Binding(
                    get: { mode },
                    set: { newMode in applyComparisonMode(newMode, currentOffset: widget.compareOffset) }
                )
            ) {
                Text("None").tag(StatComparisonInspectorMode.none)
                Text("Previous window").tag(StatComparisonInspectorMode.previousWindow)
                Text("Historical offset").tag(StatComparisonInspectorMode.historicalOffset)
            }
            .accessibilityLabel("Stat comparison mode")
            #if os(macOS)
                picker.pickerStyle(.menu).labelsHidden()
            #else
                picker.pickerStyle(.segmented)
            #endif
        }
    }

    private func applyComparisonMode(_ mode: StatComparisonInspectorMode, currentOffset: String?) {
        switch mode {
        case .none:
            compareOffsetDraft = ""
            compareOffsetError = nil
            setUncommittedError(nil, for: "compare_offset")
            mutateWidget {
                $0.setComparisonConfiguration(compare: nil, compareOffset: nil)
            }
        case .previousWindow:
            compareOffsetDraft = ""
            compareOffsetError = nil
            setUncommittedError(nil, for: "compare_offset")
            mutateWidget {
                $0.setComparisonConfiguration(compare: .previousWindow, compareOffset: nil)
            }
        case .historicalOffset:
            let nextOffset: String
            if let currentOffset, DashboardInspectorValidation.isValidPositiveDuration(currentOffset) {
                nextOffset = currentOffset
            } else {
                nextOffset = "24h"
            }
            compareOffsetDraft = nextOffset
            compareOffsetError = nil
            setUncommittedError(nil, for: "compare_offset")
            mutateWidget {
                $0.setComparisonConfiguration(compare: nil, compareOffset: nextOffset)
            }
        }
    }

    private func compareOffsetControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Comparison Offset",
            hint: "Positive Go duration (for example, 1h, 24h, 168h).",
            isHighlighted: isFocused(.compareOffset),
            diagnostics: diagnostics(for: .compareOffset, in: allDiagnostics)
                + (compareOffsetError.map {
                    [DashboardInspectorDiagnostic(field: "compare_offset", message: $0)]
                } ?? [])
        ) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                HStack(spacing: ObserveSpacing.xs) {
                    ForEach(Self.comparisonOffsetPresets, id: \.self) { preset in
                        let isSelected = widget.compareOffset == preset
                        Button(preset) {
                            compareOffsetDraft = preset
                            compareOffsetError = nil
                            setUncommittedError(nil, for: "compare_offset")
                            mutateWidget {
                                $0.setComparisonConfiguration(compare: nil, compareOffset: preset)
                            }
                        }
                        .font(ObserveTypography.codeCompact)
                        .padding(.horizontal, ObserveSpacing.sm)
                        .padding(.vertical, ObserveSpacing.xs)
                        .background(
                            isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                            in: Capsule()
                        )
                        .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                        .buttonStyle(.plain)
                        .accessibilityLabel("Set comparison offset to \(preset)")
                    }
                }

                TextField("e.g. 24h", text: $compareOffsetDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .observePlainTextEntry()
                    .accessibilityLabel("Comparison offset duration")
                    .onChange(of: compareOffsetDraft) { _, newValue in commitCompareOffset(newValue) }
            }
        }
    }

    private func compareDisplayControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Change Display",
            hint: "Format delta as both absolute and percentage (default), absolute only, or relative only.",
            isHighlighted: isFocused(.compareDisplay),
            diagnostics: diagnostics(for: .compareDisplay, in: allDiagnostics)
        ) {
            Picker(
                "Change Display",
                selection: Binding(
                    get: { widget.compareDisplay ?? .both },
                    set: { newDisplay in mutateWidget { $0.setCompareDisplay(newDisplay) } }
                )
            ) {
                Text("Both").tag(DashboardCompareDisplay.both)
                Text("Absolute").tag(DashboardCompareDisplay.absolute)
                Text("Relative").tag(DashboardCompareDisplay.relative)
            }
            .pickerStyle(.segmented)
            #if os(macOS)
                .labelsHidden()
            #endif
            .accessibilityLabel("Comparison change display")
        }
    }

    private func trendPolarityControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Favorable Direction",
            hint: "Controls delta favorability colour independently of colour_by threshold severity.",
            isHighlighted: isFocused(.trendPolarity),
            diagnostics: diagnostics(for: .trendPolarity, in: allDiagnostics)
        ) {
            let picker = Picker(
                "Favorable Direction",
                selection: Binding(
                    get: { widget.trendPolarity },
                    set: { newPolarity in mutateWidget { $0.setTrendPolarity(newPolarity) } }
                )
            ) {
                Text("Neutral").tag(DashboardTrendPolarity?.none)
                Text("Higher is better").tag(Optional(DashboardTrendPolarity.higherIsBetter))
                Text("Lower is better").tag(Optional(DashboardTrendPolarity.lowerIsBetter))
            }
            .accessibilityLabel("Comparison favorable direction")
            #if os(macOS)
                picker.pickerStyle(.menu).labelsHidden()
            #else
                picker.pickerStyle(.segmented)
            #endif
        }
    }

    internal func commitCompareOffset(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, DashboardInspectorValidation.isValidPositiveDuration(trimmed) else {
            let message = "Comparison offset must be a positive Go duration (for example, 24h)."
            compareOffsetError = message
            setUncommittedError(message, for: "compare_offset")
            return
        }
        compareOffsetError = nil
        setUncommittedError(nil, for: "compare_offset")
        mutateWidget { $0.setComparisonConfiguration(compare: nil, compareOffset: trimmed) }
    }
}
