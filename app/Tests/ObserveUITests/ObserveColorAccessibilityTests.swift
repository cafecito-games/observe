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

@Suite("ObserveUI Color Contrast & CVD Accessibility")
struct ObserveColorAccessibilityTests {
    private struct SeveritySample {
        let name: String
        let foreground: ObserveRGBColor
        let surface: ObserveRGBColor
    }

    private static let palettes: [(name: String, palette: ObserveColorPalette)] = [
        ("dark", .dark),
        ("light", .light),
    ]

    @Test("All text tokens meet WCAG 2.1 AA (4.5:1) against every surface in dark and light modes")
    func textTokensPassWCAGAA() {
        for (mode, palette) in Self.palettes {
            let surfaces: [(String, ObserveRGBColor)] = [
                ("backgroundPrimary", palette.backgroundPrimary),
                ("backgroundSecondary", palette.backgroundSecondary),
                ("surfaceRecessed", palette.surfaceRecessed),
                ("surfaceCard", palette.surfaceCard),
                ("surfaceElevated", palette.surfaceElevated),
                ("surfaceControl", palette.surfaceControl),
            ]
            let textTokens: [(String, ObserveRGBColor)] = [
                ("textPrimary", palette.textPrimary),
                ("textSecondary", palette.textSecondary),
                ("textTertiary", palette.textTertiary),
                ("textMuted", palette.textMuted),
            ]

            for (textName, textColor) in textTokens {
                for (surfaceName, surfaceColor) in surfaces {
                    let ratio = textColor.contrastRatio(against: surfaceColor)
                    #expect(
                        ratio >= 4.5,
                        "\(mode).\(textName) on \(surfaceName) contrast \(ratio) is below 4.5:1"
                    )
                }
            }
        }
    }

    @Test("Accent and button foreground tokens meet WCAG 2.1 AA in dark and light modes")
    func accentTokensPassWCAGAA() {
        for (mode, palette) in Self.palettes {
            let surfaces: [(String, ObserveRGBColor)] = [
                ("backgroundPrimary", palette.backgroundPrimary),
                ("surfaceCard", palette.surfaceCard),
                ("surfaceElevated", palette.surfaceElevated),
                ("surfaceControl", palette.surfaceControl),
                ("accentSurface", palette.accentSurface),
            ]
            for (surfaceName, surfaceColor) in surfaces {
                let ratio = palette.accent.contrastRatio(against: surfaceColor)
                #expect(
                    ratio >= 4.5,
                    "\(mode).accent on \(surfaceName) contrast \(ratio) is below 4.5:1"
                )
            }

            let chipRatio = palette.accentText.contrastRatio(against: palette.accentSurface)
            #expect(chipRatio >= 4.5, "\(mode).accentText on accentSurface contrast \(chipRatio) is below 4.5:1")

            let buttonRatio = palette.textOnAccent.contrastRatio(against: palette.accent)
            #expect(buttonRatio >= 4.5, "\(mode).textOnAccent on accent contrast \(buttonRatio) is below 4.5:1")
        }
    }

    @Test("Severity colors pass WCAG 2.1 AA on all primary surfaces and their tinted surfaces")
    func severityTokensPassWCAGAA() {
        for (mode, palette) in Self.palettes {
            let severities = [
                SeveritySample(
                    name: "critical",
                    foreground: palette.severityCritical,
                    surface: palette.severityCriticalSurface
                ),
                SeveritySample(
                    name: "warning",
                    foreground: palette.severityWarning,
                    surface: palette.severityWarningSurface
                ),
                SeveritySample(
                    name: "healthy",
                    foreground: palette.severityHealthy,
                    surface: palette.severityHealthySurface
                ),
            ]
            let sharedSurfaces: [(String, ObserveRGBColor)] = [
                ("backgroundPrimary", palette.backgroundPrimary),
                ("surfaceCard", palette.surfaceCard),
                ("surfaceElevated", palette.surfaceElevated),
                ("surfaceControl", palette.surfaceControl),
            ]

            for entry in severities {
                for (surfaceName, surfaceColor) in sharedSurfaces {
                    let ratio = entry.foreground.contrastRatio(against: surfaceColor)
                    #expect(
                        ratio >= 4.5,
                        "\(mode).severity.\(entry.name) on \(surfaceName) contrast \(ratio) is below 4.5:1"
                    )
                }

                let tintRatio = entry.foreground.contrastRatio(against: entry.surface)
                #expect(
                    tintRatio >= 4.5,
                    "\(mode).severity.\(entry.name) on its tinted surface contrast \(tintRatio) is below 4.5:1"
                )
            }
        }
    }

    @Test("Severity states remain clearly distinguishable when desaturated (grayscale lightness ladder)")
    func severityGrayscaleLuminanceSeparation() {
        for (mode, palette) in Self.palettes {
            let critical = palette.severityCritical
            let warning = palette.severityWarning
            let healthy = palette.severityHealthy

            #expect(
                critical.perceptualLightness < warning.perceptualLightness,
                "\(mode): expected critical L* < warning L*"
            )
            #expect(
                warning.perceptualLightness < healthy.perceptualLightness,
                "\(mode): expected warning L* < healthy L*"
            )

            let desaturatedCritical = critical.desaturated
            let desaturatedWarning = warning.desaturated
            let desaturatedHealthy = healthy.desaturated

            let criticalToWarning = desaturatedCritical.perceptualLightnessDifference(to: desaturatedWarning)
            let warningToHealthy = desaturatedWarning.perceptualLightnessDifference(to: desaturatedHealthy)
            let criticalToHealthy = desaturatedCritical.perceptualLightnessDifference(to: desaturatedHealthy)

            #expect(criticalToWarning >= 10.0, "\(mode) grayscale dL*(critical, warning) = \(criticalToWarning) < 10")
            #expect(warningToHealthy >= 10.0, "\(mode) grayscale dL*(warning, healthy) = \(warningToHealthy) < 10")
            #expect(criticalToHealthy >= 20.0, "\(mode) grayscale dL*(critical, healthy) = \(criticalToHealthy) < 20")
        }
    }
}

@Suite("ObserveUI CVD & Dynamic Color Resolution")
struct ObserveColorDynamicAndCVDTests {
    private struct DynamicColorCase {
        let color: Color
        let dark: ObserveRGBColor
        let light: ObserveRGBColor
    }

    private static let palettes: [(name: String, palette: ObserveColorPalette)] = [
        ("dark", .dark),
        ("light", .light),
    ]

    @Test("Severity states remain distinguishable under deuteranopia, protanopia, and tritanopia")
    func severityColorVisionDeficiencySeparation() {
        let matrices: [(name: String, rows: [[Double]])] = [
            (
                "deuteranopia",
                [
                    [0.367322, 0.860646, -0.227968],
                    [0.280085, 0.672501, 0.047413],
                    [-0.011820, 0.042940, 0.968881],
                ]
            ),
            (
                "protanopia",
                [
                    [0.152286, 1.052583, -0.204868],
                    [0.114503, 0.786281, 0.099216],
                    [-0.003882, -0.048116, 1.051998],
                ]
            ),
            (
                "tritanopia",
                [
                    [1.255528, -0.076749, -0.178779],
                    [-0.078411, 0.930809, 0.147602],
                    [0.004733, 0.691367, 0.303900],
                ]
            ),
        ]

        for (mode, palette) in Self.palettes {
            let severities: [(String, ObserveRGBColor)] = [
                ("critical", palette.severityCritical),
                ("warning", palette.severityWarning),
                ("healthy", palette.severityHealthy),
            ]

            for (deficiency, matrix) in matrices {
                for firstIndex in severities.indices {
                    for secondIndex in (firstIndex + 1)..<severities.count {
                        let firstName = severities[firstIndex].0
                        let secondName = severities[secondIndex].0
                        let first = simulateCVD(severities[firstIndex].1, matrix: matrix)
                        let second = simulateCVD(severities[secondIndex].1, matrix: matrix)
                        let distance = first.perceptualDistance(to: second)
                        #expect(
                            distance >= 12.0,
                            "\(mode) \(deficiency) Delta E(\(firstName), \(secondName)) = \(distance) < 12"
                        )
                    }
                }
            }
        }
    }

    @Test("Chart series palette and neutral bars meet WCAG non-text contrast (>= 3.0:1)")
    func chartPaletteContrast() {
        for (mode, palette) in Self.palettes {
            #expect(palette.chartSeries.count >= 6)
            #expect(Set(palette.chartSeries).count == palette.chartSeries.count)

            for (index, seriesColor) in palette.chartSeries.enumerated() {
                let bgRatio = seriesColor.contrastRatio(against: palette.backgroundPrimary)
                let cardRatio = seriesColor.contrastRatio(against: palette.surfaceCard)
                #expect(bgRatio >= 4.5, "\(mode) series[\(index)] on background contrast \(bgRatio) < 4.5")
                #expect(cardRatio >= 4.5, "\(mode) series[\(index)] on card contrast \(cardRatio) < 4.5")
            }

            let neutralBg = palette.chartNeutralBar.contrastRatio(against: palette.backgroundPrimary)
            let neutralCard = palette.chartNeutralBar.contrastRatio(against: palette.surfaceCard)
            #expect(neutralBg >= 3.0, "\(mode) chartNeutralBar on background contrast \(neutralBg) < 3.0")
            #expect(neutralCard >= 3.0, "\(mode) chartNeutralBar on card contrast \(neutralCard) < 3.0")
        }
    }

    @Test("Dynamic SwiftUI Color tokens resolve distinctly for dark and light appearances")
    func dynamicColorResolution() throws {
        let cases = [
            DynamicColorCase(
                color: .severityCritical,
                dark: ObserveColorPalette.dark.severityCritical,
                light: ObserveColorPalette.light.severityCritical
            ),
            DynamicColorCase(
                color: .severityWarning,
                dark: ObserveColorPalette.dark.severityWarning,
                light: ObserveColorPalette.light.severityWarning
            ),
            DynamicColorCase(
                color: .severityHealthy,
                dark: ObserveColorPalette.dark.severityHealthy,
                light: ObserveColorPalette.light.severityHealthy
            ),
            DynamicColorCase(
                color: .observeBackground,
                dark: ObserveColorPalette.dark.backgroundPrimary,
                light: ObserveColorPalette.light.backgroundPrimary
            ),
            DynamicColorCase(
                color: .observeTextMuted,
                dark: ObserveColorPalette.dark.textMuted,
                light: ObserveColorPalette.light.textMuted
            ),
        ]

        for entry in cases {
            let resolvedDark = try resolveColor(entry.color, isDark: true)
            let resolvedLight = try resolveColor(entry.color, isDark: false)

            expectClose(resolvedDark, to: entry.dark, tolerance: 0.01, label: "dark")
            expectClose(resolvedLight, to: entry.light, tolerance: 0.01, label: "light")
            #expect(resolvedDark != resolvedLight)
        }
    }

    @Test("Palette resolves cleanly from SwiftUI ColorScheme")
    func paletteForColorScheme() {
        #expect(ObserveColorPalette.resolved(for: .dark) == .dark)
        #expect(ObserveColorPalette.resolved(for: .light) == .light)
    }

    // MARK: - Helpers

    private func expectClose(
        _ actual: ObserveRGBColor,
        to expected: ObserveRGBColor,
        tolerance: Double,
        label: String
    ) {
        #expect(
            abs(actual.red - expected.red) <= tolerance,
            "\(label) red \(actual.red) != \(expected.red)"
        )
        #expect(
            abs(actual.green - expected.green) <= tolerance,
            "\(label) green \(actual.green) != \(expected.green)"
        )
        #expect(
            abs(actual.blue - expected.blue) <= tolerance,
            "\(label) blue \(actual.blue) != \(expected.blue)"
        )
        #expect(
            abs(actual.alpha - expected.alpha) <= tolerance,
            "\(label) alpha \(actual.alpha) != \(expected.alpha)"
        )
    }

    private func simulateCVD(_ color: ObserveRGBColor, matrix: [[Double]]) -> ObserveRGBColor {
        let linear = color.linearRGB
        let outRed = matrix[0][0] * linear.red + matrix[0][1] * linear.green + matrix[0][2] * linear.blue
        let outGreen = matrix[1][0] * linear.red + matrix[1][1] * linear.green + matrix[1][2] * linear.blue
        let outBlue = matrix[2][0] * linear.red + matrix[2][1] * linear.green + matrix[2][2] * linear.blue
        return ObserveRGBColor(
            red: delinearize(outRed),
            green: delinearize(outGreen),
            blue: delinearize(outBlue)
        )
    }

    private func delinearize(_ value: Double) -> Double {
        let clamped = min(max(value, 0.0), 1.0)
        if clamped <= 0.0031308 {
            return 12.92 * clamped
        }
        return 1.055 * pow(clamped, 1.0 / 2.4) - 0.055
    }

    private func resolveColor(_ color: Color, isDark: Bool) throws -> ObserveRGBColor {
        #if canImport(UIKit)
            let traits = UITraitCollection(userInterfaceStyle: isDark ? .dark : .light)
            let resolved = UIColor(color).resolvedColor(with: traits)
            var red: CGFloat = 0
            var green: CGFloat = 0
            var blue: CGFloat = 0
            var alpha: CGFloat = 0
            resolved.getRed(&red, green: &green, blue: &blue, alpha: &alpha)
            return ObserveRGBColor(red: Double(red), green: Double(green), blue: Double(blue), alpha: Double(alpha))
        #elseif canImport(AppKit)
            let appearance = try #require(NSAppearance(named: isDark ? .darkAqua : .aqua))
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
        #endif
    }
}
