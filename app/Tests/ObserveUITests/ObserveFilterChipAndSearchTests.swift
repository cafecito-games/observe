// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI
import Testing

@testable import ObserveUI

@Suite("ObserveUI Telemetry Search Field")
@MainActor
struct ObserveTelemetrySearchFieldTests {
    @Test("Search field exposes deterministic labels, clear visibility, and action execution")
    func searchFieldActionsAndAccessibility() {
        var currentText = "checkout"
        var submitCount = 0
        var clearCount = 0

        let binding = Binding<String>(
            get: { currentText },
            set: { currentText = $0 }
        )

        let field = ObserveTelemetrySearchField(
            text: binding,
            prompt: "Search transaction names…",
            isMonospaced: true,
            accessibilityLabel: "Search transaction names",
            clearAccessibilityLabel: "Clear transaction search",
            onSubmit: { submitCount += 1 },
            onClear: { clearCount += 1 }
        )

        #expect(!field.isInteractionBlocked)
        #expect(field.showsClearButton)
        #expect(field.resolvedAccessibilityLabel == "Search transaction names")
        #expect(field.resolvedClearAccessibilityLabel == "Clear transaction search")
        #expect(field.resolvedAccessibilityStatus == nil)

        field.performSubmit()
        #expect(submitCount == 1)

        field.performClear()
        #expect(currentText.isEmpty)
        #expect(clearCount == 1)
    }

    @Test("Disabled and loading search fields fail closed and announce status")
    func disabledAndLoadingSearchFieldBlockActions() {
        var currentText = "timeout"
        var submitCount = 0
        var clearCount = 0
        let binding = Binding<String>(
            get: { currentText },
            set: { currentText = $0 }
        )

        let disabledField = ObserveTelemetrySearchField(
            text: binding,
            prompt: "Search logs…",
            isDisabled: true,
            accessibilityLabel: "Search logs",
            onSubmit: { submitCount += 1 },
            onClear: { clearCount += 1 }
        )
        #expect(disabledField.isInteractionBlocked)
        #expect(!disabledField.showsClearButton)
        disabledField.performSubmit()
        disabledField.performClear()

        let loadingField = ObserveTelemetrySearchField(
            text: binding,
            prompt: "Search logs…",
            isLoading: true,
            accessibilityLabel: "Search logs",
            onSubmit: { submitCount += 1 },
            onClear: { clearCount += 1 }
        )
        #expect(loadingField.isInteractionBlocked)
        #expect(!loadingField.showsClearButton)
        #expect(loadingField.resolvedAccessibilityStatus == "Loading")
        loadingField.performSubmit()
        loadingField.performClear()

        #expect(submitCount == 0)
        #expect(clearCount == 0)
        #expect(currentText == "timeout")
    }

    @Test("Search field validation, focus, and increased contrast resolve distinct border tokens")
    func validationFocusAndContrastStyles() {
        let emptyField = ObserveTelemetrySearchField(
            text: .constant(""),
            prompt: "Search logs…",
            accessibilityLabel: ""
        )
        #expect(emptyField.resolvedAccessibilityLabel == "Search logs…")

        let standardUnfocused = emptyField.resolveVisualStyle(isFocused: false, contrast: .standard)
        let increasedUnfocused = emptyField.resolveVisualStyle(isFocused: false, contrast: .increased)
        let focused = emptyField.resolveVisualStyle(isFocused: true, contrast: .standard)

        #expect(standardUnfocused.borderWidth == ObserveFilterMetrics.standardBorderWidth)
        #expect(increasedUnfocused.borderWidth == ObserveFilterMetrics.increasedContrastBorderWidth)
        #expect(focused.borderWidth == ObserveFilterMetrics.focusStrokeWidth)
        #expect(focused.border == ObserveColors.accent)

        let invalidField = ObserveTelemetrySearchField(
            text: .constant("min_ms > max_ms"),
            prompt: "Search traces…",
            validation: .invalid(message: "Minimum duration cannot exceed maximum"),
            accessibilityLabel: "Search traces"
        )
        let invalidStyle = invalidField.resolveVisualStyle(isFocused: false, contrast: .standard)
        #expect(invalidStyle.border == ObserveColors.severityCritical)
        #expect(invalidStyle.iconForeground == ObserveColors.severityCritical)
        #expect(invalidField.resolvedAccessibilityStatus == "Invalid: Minimum duration cannot exceed maximum")
    }
}

@Suite("ObserveUI Filter Chips", .serialized)
@MainActor
struct ObserveFilterChipTests {
    @Test("Toggle and removable chip variants expose complete VoiceOver metadata and invoke actions")
    func toggleAndRemovableChips() {
        #if os(macOS)
            #expect(ObserveFilterMetrics.minimumTouchTarget == 28)
            #expect(ObserveFilterMetrics.minimumTouchTarget >= 24)
        #else
            #expect(ObserveFilterMetrics.minimumTouchTarget >= 44)
        #endif

        var toggleCount = 0
        let selectedError = ObserveFilterChip.toggle(
            "error",
            isSelected: true,
            selectedTone: .severity(.critical),
            accessibilityLabel: "error level filter",
            action: { toggleCount += 1 }
        )
        #expect(selectedError.isRenderable)
        #expect(selectedError.isSelectedForAccessibility)
        #expect(selectedError.accessibilityLabel == "error level filter")
        selectedError.performAction()
        #expect(toggleCount == 1)

        let unselectedInfo = ObserveFilterChip.toggle("info", isSelected: false, selectedTone: .accent, action: {})
        #expect(unselectedInfo.isRenderable)
        #expect(!unselectedInfo.isSelectedForAccessibility)
        #expect(unselectedInfo.accessibilityLabel == "info")

        var removeCount = 0
        let removable = ObserveFilterChip.removable(
            "service=checkout-api",
            tone: .neutral,
            isMonospaced: true,
            removeAccessibilityLabel: "Remove filter service equals checkout-api",
            onRemove: { removeCount += 1 }
        )
        #expect(removable.isRenderable)
        #expect(!removable.isSelectedForAccessibility)
        #expect(removable.accessibilityLabel == "Remove filter service equals checkout-api")
        removable.performAction()
        #expect(removeCount == 1)
    }

    @Test("Add-filter and Clear chip variants invoke actions with explicit accessibility labels")
    func addFilterAndClearChips() {
        var addCount = 0
        let addChip = ObserveFilterChip.addFilter(
            "Filter",
            accessibilityLabel: "Add trace filter",
            action: { addCount += 1 }
        )
        #expect(addChip.isRenderable)
        #expect(addChip.accessibilityLabel == "Add trace filter")
        addChip.performAction()
        #expect(addCount == 1)

        var clearCount = 0
        let clearInline = ObserveFilterChip.clear(
            "Clear",
            style: .inlineText,
            accessibilityLabel: "Clear all log filters",
            action: { clearCount += 1 }
        )
        let clearCapsule = ObserveFilterChip.clear(
            "Clear",
            style: .capsule,
            accessibilityLabel: "Clear all issue filters",
            action: { clearCount += 1 }
        )
        #expect(clearInline.isRenderable)
        #expect(clearCapsule.isRenderable)
        clearInline.performAction()
        clearCapsule.performAction()
        #expect(clearCount == 2)
    }

    @Test("Fail-closed invariants reject empty titles and bare remove labels without rendering blank buttons")
    func failClosedEmptyTitleAndBareRemoveLabels() {
        var capturedFailures: [String] = []
        ObserveFilterDiagnostics.onAssertionFailure = { message in
            capturedFailures.append(message)
        }
        defer { ObserveFilterDiagnostics.onAssertionFailure = nil }

        var firedCount = 0
        let invalidChips: [ObserveFilterChip] = [
            ObserveFilterChip.toggle("   ", isSelected: false, action: { firedCount += 1 }),
            ObserveFilterChip.addFilter("", action: { firedCount += 1 }),
            ObserveFilterChip.clear("\n", action: { firedCount += 1 }),
            ObserveFilterChip.removable("service=api", removeAccessibilityLabel: "x", onRemove: { firedCount += 1 }),
            ObserveFilterChip.removable("service=api", removeAccessibilityLabel: "×", onRemove: { firedCount += 1 }),
            ObserveFilterChip.removable(
                "service=api",
                removeAccessibilityLabel: "Remove",
                onRemove: { firedCount += 1 }
            ),
            ObserveFilterChip.removable("service=api", removeAccessibilityLabel: "  ", onRemove: { firedCount += 1 }),
        ]
        let emptyLabel = ObserveFilterChipLabel(title: "  ")

        for chip in invalidChips {
            #expect(!chip.isRenderable)
            chip.performAction()
        }
        #expect(!emptyLabel.isRenderable)
        #expect(capturedFailures.count == 8)
        #expect(firedCount == 0)

        let fitted = ObserveUITestHost.sizeThatFits(invalidChips[0], in: CGSize(width: 200, height: 200))
        #expect(fitted.width == 0)
        #expect(fitted.height == 0)
    }

    @Test("Disabled and loading chips suppress actions and announce loading status")
    func disabledAndLoadingChipsBlockActions() {
        var firedCount = 0
        let disabledChip = ObserveFilterChip.toggle(
            "error",
            isSelected: true,
            selectedTone: .severity(.critical),
            isDisabled: true,
            action: { firedCount += 1 }
        )
        let loadingRemovable = ObserveFilterChip.removable(
            "service=checkout-api",
            isLoading: true,
            removeAccessibilityLabel: "Remove filter service equals checkout-api",
            onRemove: { firedCount += 1 }
        )
        let loadingClear = ObserveFilterChip.clear(isLoading: true, action: { firedCount += 1 })

        #expect(disabledChip.isInteractionBlocked)
        #expect(loadingRemovable.isInteractionBlocked)
        #expect(loadingClear.isInteractionBlocked)
        #expect(disabledChip.resolvedAccessibilityValue == nil)
        #expect(loadingRemovable.resolvedAccessibilityValue == "Loading")
        #expect(loadingClear.resolvedAccessibilityValue == "Loading")

        disabledChip.performAction()
        loadingRemovable.performAction()
        loadingClear.performAction()
        #expect(firedCount == 0)
    }

    @Test("Chip styles resolve cleanly for neutral, accent, severity, and increased contrast")
    func chipStylesForTonesAndContrast() {
        let neutralLabel = ObserveFilterChipLabel(title: "level: any", tone: .neutral, isSelected: false)
        let accentLabel = ObserveFilterChipLabel(title: "level: error", tone: .accent, isSelected: true)
        let criticalLabel = ObserveFilterChipLabel(title: "errors", tone: .severity(.critical), isSelected: true)
        let warningLabel = ObserveFilterChipLabel(title: "≥ 500 ms", tone: .severity(.warning), isSelected: true)

        let neutralStandard = neutralLabel.resolveStyle(contrast: .standard)
        let neutralIncreased = neutralLabel.resolveStyle(contrast: .increased)
        #expect(neutralStandard.border == ObserveColors.borderDefault)
        #expect(neutralIncreased.border == ObserveColors.borderStrong)
        #expect(neutralIncreased.foreground == ObserveColors.textPrimary)
        #expect(neutralIncreased.borderWidth == ObserveFilterMetrics.increasedContrastBorderWidth)

        let accentStandard = accentLabel.resolveStyle(contrast: .standard)
        let accentIncreased = accentLabel.resolveStyle(contrast: .increased)
        #expect(accentStandard.foreground == ObserveColors.accentText)
        #expect(accentStandard.background == ObserveColors.accentSurface)
        #expect(accentStandard.usesSemiboldText)
        #expect(accentIncreased.border == ObserveColors.accent)

        let criticalStyle = criticalLabel.resolveStyle(contrast: .standard)
        #expect(criticalStyle.foreground == ObserveColors.severityCritical)
        #expect(criticalStyle.background == ObserveColors.severityCriticalSurface)
        #expect(criticalStyle.usesSemiboldText)

        let warningStyle = warningLabel.resolveStyle(contrast: .standard)
        #expect(warningStyle.foreground == ObserveColors.severityWarning)
        #expect(warningStyle.background == ObserveColors.severityWarningSurface)
        #expect(warningStyle.usesSemiboldText)
    }
}
