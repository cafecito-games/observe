// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI
import Testing

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

@Suite("ObserveUI Dynamic Color Parity")
struct ObserveDynamicColorParityTests {
    private struct TokenEntry {
        let name: String
        let color: Color
        let dark: ObserveRGBColor
        let light: ObserveRGBColor

        init(
            name: String,
            color: Color,
            keyPath: KeyPath<ObserveColorPalette, ObserveRGBColor>
        ) {
            self.name = name
            self.color = color
            self.dark = ObserveColorPalette.dark[keyPath: keyPath]
            self.light = ObserveColorPalette.light[keyPath: keyPath]
        }

        init(name: String, color: Color, dark: ObserveRGBColor, light: ObserveRGBColor) {
            self.name = name
            self.color = color
            self.dark = dark
            self.light = light
        }
    }

    #if canImport(AppKit) && !canImport(UIKit)
        private struct AppearanceExpectation {
            let name: String
            let appearanceName: NSAppearance.Name
            let isDark: Bool
        }
    #endif

    private static var allDynamicTokenCases: [TokenEntry] {
        var cases: [TokenEntry] = [
            TokenEntry(name: "backgroundPrimary", color: ObserveColors.backgroundPrimary, keyPath: \.backgroundPrimary),
            TokenEntry(
                name: "backgroundSecondary",
                color: ObserveColors.backgroundSecondary,
                keyPath: \.backgroundSecondary
            ),
            TokenEntry(name: "surfaceRecessed", color: ObserveColors.surfaceRecessed, keyPath: \.surfaceRecessed),
            TokenEntry(name: "surfaceCard", color: ObserveColors.surfaceCard, keyPath: \.surfaceCard),
            TokenEntry(name: "surfaceElevated", color: ObserveColors.surfaceElevated, keyPath: \.surfaceElevated),
            TokenEntry(name: "surfaceControl", color: ObserveColors.surfaceControl, keyPath: \.surfaceControl),
            TokenEntry(name: "surfaceSelected", color: ObserveColors.surfaceSelected, keyPath: \.surfaceSelected),
            TokenEntry(name: "surfaceTrack", color: ObserveColors.surfaceTrack, keyPath: \.surfaceTrack),
            TokenEntry(name: "borderSubtle", color: ObserveColors.borderSubtle, keyPath: \.borderSubtle),
            TokenEntry(name: "borderDefault", color: ObserveColors.borderDefault, keyPath: \.borderDefault),
            TokenEntry(name: "borderStrong", color: ObserveColors.borderStrong, keyPath: \.borderStrong),
            TokenEntry(name: "textPrimary", color: ObserveColors.textPrimary, keyPath: \.textPrimary),
            TokenEntry(name: "textSecondary", color: ObserveColors.textSecondary, keyPath: \.textSecondary),
            TokenEntry(name: "textTertiary", color: ObserveColors.textTertiary, keyPath: \.textTertiary),
            TokenEntry(name: "textMuted", color: ObserveColors.textMuted, keyPath: \.textMuted),
            TokenEntry(name: "textOnAccent", color: ObserveColors.textOnAccent, keyPath: \.textOnAccent),
            TokenEntry(name: "accent", color: ObserveColors.accent, keyPath: \.accent),
            TokenEntry(name: "accentText", color: ObserveColors.accentText, keyPath: \.accentText),
            TokenEntry(name: "accentSurface", color: ObserveColors.accentSurface, keyPath: \.accentSurface),
            TokenEntry(name: "accentBorder", color: ObserveColors.accentBorder, keyPath: \.accentBorder),
            TokenEntry(name: "severityCritical", color: ObserveColors.severityCritical, keyPath: \.severityCritical),
            TokenEntry(
                name: "severityCriticalSurface",
                color: ObserveColors.severityCriticalSurface,
                keyPath: \.severityCriticalSurface
            ),
            TokenEntry(
                name: "severityCriticalBorder",
                color: ObserveColors.severityCriticalBorder,
                keyPath: \.severityCriticalBorder
            ),
            TokenEntry(name: "severityWarning", color: ObserveColors.severityWarning, keyPath: \.severityWarning),
            TokenEntry(
                name: "severityWarningSurface",
                color: ObserveColors.severityWarningSurface,
                keyPath: \.severityWarningSurface
            ),
            TokenEntry(
                name: "severityWarningBorder",
                color: ObserveColors.severityWarningBorder,
                keyPath: \.severityWarningBorder
            ),
            TokenEntry(name: "severityHealthy", color: ObserveColors.severityHealthy, keyPath: \.severityHealthy),
            TokenEntry(
                name: "severityHealthySurface",
                color: ObserveColors.severityHealthySurface,
                keyPath: \.severityHealthySurface
            ),
            TokenEntry(
                name: "severityHealthyBorder",
                color: ObserveColors.severityHealthyBorder,
                keyPath: \.severityHealthyBorder
            ),
            TokenEntry(name: "severityNeutral", color: ObserveColors.severityNeutral, keyPath: \.severityNeutral),
            TokenEntry(name: "chartGrid", color: ObserveColors.chartGrid, keyPath: \.chartGrid),
            TokenEntry(
                name: "chartThresholdRule",
                color: ObserveColors.chartThresholdRule,
                keyPath: \.chartThresholdRule
            ),
            TokenEntry(name: "chartNeutralBar", color: ObserveColors.chartNeutralBar, keyPath: \.chartNeutralBar),
        ]

        for index in 0..<ObserveColorPalette.dark.chartSeries.count {
            cases.append(
                TokenEntry(
                    name: "chartSeries.\(index)",
                    color: ObserveColors.chartSeries(at: index),
                    dark: ObserveColorPalette.dark.chartSeriesColor(at: index),
                    light: ObserveColorPalette.light.chartSeriesColor(at: index)
                )
            )
        }

        for tier in ObserveHeatmapIntensityTier.allCases {
            cases.append(
                TokenEntry(
                    name: "heatmap.\(tier.rawValue)",
                    color: tier.color,
                    dark: tier.rgbColor(for: .dark),
                    light: tier.rgbColor(for: .light)
                )
            )
            cases.append(
                TokenEntry(
                    name: "calendarHeatmap.severity.\(tier.rawValue)",
                    color: ObserveCalendarHeatmapColourScale.severity.color(for: tier),
                    dark: ObserveCalendarHeatmapColourScale.severity.rgbColor(for: tier, colorScheme: .dark),
                    light: ObserveCalendarHeatmapColourScale.severity.rgbColor(for: tier, colorScheme: .light)
                )
            )
        }

        return cases
    }

    #if canImport(AppKit) && !canImport(UIKit)
        private static let macOSAppearances = [
            AppearanceExpectation(name: "aqua", appearanceName: .aqua, isDark: false),
            AppearanceExpectation(name: "darkAqua", appearanceName: .darkAqua, isDark: true),
            AppearanceExpectation(name: "vibrantLight", appearanceName: .vibrantLight, isDark: false),
            AppearanceExpectation(name: "vibrantDark", appearanceName: .vibrantDark, isDark: true),
            AppearanceExpectation(
                name: "accessibilityHighContrastAqua",
                appearanceName: .accessibilityHighContrastAqua,
                isDark: false
            ),
            AppearanceExpectation(
                name: "accessibilityHighContrastDarkAqua",
                appearanceName: .accessibilityHighContrastDarkAqua,
                isDark: true
            ),
            AppearanceExpectation(
                name: "accessibilityHighContrastVibrantLight",
                appearanceName: .accessibilityHighContrastVibrantLight,
                isDark: false
            ),
            AppearanceExpectation(
                name: "accessibilityHighContrastVibrantDark",
                appearanceName: .accessibilityHighContrastVibrantDark,
                isDark: true
            ),
        ]
    #endif

    @Test("Every dynamic ObserveUI token resolves within 0.5/255 sRGB across all platform appearances")
    func allDynamicTokensMatchCanonicalPalettes() throws {
        let tolerance = 0.5 / 255.0

        #if canImport(UIKit)
            let darkTraits = UITraitCollection(userInterfaceStyle: .dark)
            let lightTraits = UITraitCollection(userInterfaceStyle: .light)

            for entry in Self.allDynamicTokenCases {
                let uiColor = UIColor(entry.color)
                let resolvedDark = rgbComponents(of: uiColor.resolvedColor(with: darkTraits))
                let resolvedLight = rgbComponents(of: uiColor.resolvedColor(with: lightTraits))

                expectClose(resolvedDark, to: entry.dark, tolerance: tolerance, label: "iOS dark.\(entry.name)")
                expectClose(resolvedLight, to: entry.light, tolerance: tolerance, label: "iOS light.\(entry.name)")
                #expect(resolvedDark != resolvedLight, "\(entry.name) should differ across dark and light")
            }
        #elseif canImport(AppKit)
            for expectation in Self.macOSAppearances {
                let appearance = try #require(NSAppearance(named: expectation.appearanceName))
                for entry in Self.allDynamicTokenCases {
                    let expected = expectation.isDark ? entry.dark : entry.light
                    let resolved = try resolveNSColorInSRGB(entry.color, appearance: appearance)
                    expectClose(
                        resolved,
                        to: expected,
                        tolerance: tolerance,
                        label: "macOS \(expectation.name).\(entry.name)"
                    )
                }
            }
        #endif
    }

    private func expectClose(
        _ actual: ObserveRGBColor,
        to expected: ObserveRGBColor,
        tolerance: Double,
        label: String
    ) {
        #expect(abs(actual.red - expected.red) <= tolerance, "\(label) red \(actual.red) != \(expected.red)")
        #expect(abs(actual.green - expected.green) <= tolerance, "\(label) green \(actual.green) != \(expected.green)")
        #expect(abs(actual.blue - expected.blue) <= tolerance, "\(label) blue \(actual.blue) != \(expected.blue)")
        #expect(abs(actual.alpha - expected.alpha) <= tolerance, "\(label) alpha \(actual.alpha) != \(expected.alpha)")
    }

    #if canImport(UIKit)
        private func rgbComponents(of color: UIColor) -> ObserveRGBColor {
            var red: CGFloat = 0
            var green: CGFloat = 0
            var blue: CGFloat = 0
            var alpha: CGFloat = 0
            color.getRed(&red, green: &green, blue: &blue, alpha: &alpha)
            return ObserveRGBColor(red: Double(red), green: Double(green), blue: Double(blue), alpha: Double(alpha))
        }
    #elseif canImport(AppKit)
        private func resolveNSColorInSRGB(
            _ color: Color,
            appearance: NSAppearance
        ) throws -> ObserveRGBColor {
            var resolvedColor: NSColor?
            appearance.performAsCurrentDrawingAppearance {
                resolvedColor = NSColor(color).usingColorSpace(.sRGB)
            }
            let srgbColor = try #require(resolvedColor)
            return ObserveRGBColor(
                red: Double(srgbColor.redComponent),
                green: Double(srgbColor.greenComponent),
                blue: Double(srgbColor.blueComponent),
                alpha: Double(srgbColor.alphaComponent)
            )
        }
    #endif
}
