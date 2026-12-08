// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import Testing

@Suite("ObserveUI")
struct ObserveUITests {
    @Test("Links against ObserveKit")
    func linksAgainstObserveKit() {
        #expect(ObserveUIModule.name == "ObserveUI")
        #expect(ObserveUIModule.coreModuleName == ObserveKitModule.name)
    }

    @Test("Spacing and corner radius scales are strictly increasing")
    func layoutTokenScalesAreMonotonic() {
        let spacing = [
            ObserveSpacing.xxs,
            ObserveSpacing.xs,
            ObserveSpacing.sm,
            ObserveSpacing.md,
            ObserveSpacing.lg,
            ObserveSpacing.xl,
            ObserveSpacing.xxl,
        ]
        for index in 1..<spacing.count {
            #expect(spacing[index] > spacing[index - 1])
        }

        let radii = [
            ObserveRadius.xs,
            ObserveRadius.sm,
            ObserveRadius.md,
            ObserveRadius.lg,
            ObserveRadius.xl,
            ObserveRadius.pill,
        ]
        for index in 1..<radii.count {
            #expect(radii[index] > radii[index - 1])
        }
    }

    @Test("All severity cases expose distinct accessibility labels")
    func severityAccessibilityLabels() {
        let labels = ObserveSeverity.allCases.map(\.accessibilityLabel)
        #expect(Set(labels).count == ObserveSeverity.allCases.count)
        #expect(labels.allSatisfy { !$0.isEmpty })
    }
}
