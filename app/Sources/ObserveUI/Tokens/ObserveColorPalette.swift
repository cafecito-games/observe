// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI
import UIKit

/// Linearized sRGB color components prior to gamma transfer.
public struct ObserveLinearRGB: Sendable, Hashable {
    public let red: Double
    public let green: Double
    public let blue: Double

    public init(red: Double, green: Double, blue: Double) {
        self.red = red
        self.green = green
        self.blue = blue
    }
}

/// CIE 1976 L*a*b* color coordinates (D65 reference white).
public struct ObserveCIELab: Sendable, Hashable {
    public let lightness: Double
    public let greenRed: Double
    public let blueYellow: Double

    public init(lightness: Double, greenRed: Double, blueYellow: Double) {
        self.lightness = lightness
        self.greenRed = greenRed
        self.blueYellow = blueYellow
    }
}

/// An immutable sRGB color value with exact WCAG 2.1 luminance, contrast, and perceptual lightness metrics.
public struct ObserveRGBColor: Sendable, Hashable {
    public let red: Double
    public let green: Double
    public let blue: Double
    public let alpha: Double

    /// Creates an sRGB color from normalized floating-point channels in `0...1`.
    public init(red: Double, green: Double, blue: Double, alpha: Double = 1.0) {
        self.red = min(max(red, 0.0), 1.0)
        self.green = min(max(green, 0.0), 1.0)
        self.blue = min(max(blue, 0.0), 1.0)
        self.alpha = min(max(alpha, 0.0), 1.0)
    }

    /// Creates an sRGB color from 8-bit integer channels (`0...255`).
    public init(redByte: UInt8, greenByte: UInt8, blueByte: UInt8, alpha: Double = 1.0) {
        self.init(
            red: Double(redByte) / 255.0,
            green: Double(greenByte) / 255.0,
            blue: Double(blueByte) / 255.0,
            alpha: alpha
        )
    }

    /// Creates an sRGB color from a 24-bit `0xRRGGBB` integer literal.
    public init(hex: UInt32, alpha: Double = 1.0) {
        let redByte = UInt8((hex >> 16) & 0xFF)
        let greenByte = UInt8((hex >> 8) & 0xFF)
        let blueByte = UInt8(hex & 0xFF)
        self.init(redByte: redByte, greenByte: greenByte, blueByte: blueByte, alpha: alpha)
    }

    /// The resolved SwiftUI `Color` in the sRGB color space.
    public var swiftUIColor: Color {
        Color(.sRGB, red: red, green: green, blue: blue, opacity: alpha)
    }

    /// The resolved `UIColor` in the sRGB color space.
    public var uiColor: UIColor {
        UIColor(red: red, green: green, blue: blue, alpha: alpha)
    }

    /// WCAG 2.1 relative luminance (`Y`) in `0...1`.
    public var relativeLuminance: Double {
        let linearRed = Self.linearizedChannel(red)
        let linearGreen = Self.linearizedChannel(green)
        let linearBlue = Self.linearizedChannel(blue)
        return 0.2126 * linearRed + 0.7152 * linearGreen + 0.0722 * linearBlue
    }

    /// CIE 1976 perceptual lightness (`L*`) in `0...100`, matching desaturated grayscale perception.
    public var perceptualLightness: Double {
        let luminance = relativeLuminance
        if luminance > 0.008856 {
            return 116.0 * pow(luminance, 1.0 / 3.0) - 16.0
        }
        return 903.3 * luminance
    }

    /// WCAG 2.1 contrast ratio against another opaque background color (`1.0...21.0`).
    public func contrastRatio(against background: ObserveRGBColor) -> Double {
        let foregroundLuminance = relativeLuminance
        let backgroundLuminance = background.relativeLuminance
        let lighter = max(foregroundLuminance, backgroundLuminance)
        let darker = min(foregroundLuminance, backgroundLuminance)
        return (lighter + 0.05) / (darker + 0.05)
    }

    /// Absolute CIE `L*` difference against another color, representing separation when desaturated.
    public func perceptualLightnessDifference(to other: ObserveRGBColor) -> Double {
        abs(perceptualLightness - other.perceptualLightness)
    }

    /// Linearized RGB components in sRGB.
    public var linearRGB: ObserveLinearRGB {
        ObserveLinearRGB(
            red: Self.linearizedChannel(red),
            green: Self.linearizedChannel(green),
            blue: Self.linearizedChannel(blue)
        )
    }

    /// Converts an sRGB color into CIE L*a*b* (D65 reference white).
    public var cieLab: ObserveCIELab {
        let linear = linearRGB
        let normalizedX = (linear.red * 0.4124564 + linear.green * 0.3575761 + linear.blue * 0.1804375) / 0.95047
        let normalizedY = (linear.red * 0.2126729 + linear.green * 0.7151522 + linear.blue * 0.0721750) / 1.00000
        let normalizedZ = (linear.red * 0.0193339 + linear.green * 0.1191920 + linear.blue * 0.9503041) / 1.08883

        let fx = Self.labTransform(normalizedX)
        let fy = Self.labTransform(normalizedY)
        let fz = Self.labTransform(normalizedZ)

        return ObserveCIELab(
            lightness: 116.0 * fy - 16.0,
            greenRed: 500.0 * (fx - fy),
            blueYellow: 200.0 * (fy - fz)
        )
    }

    /// Euclidean CIE76 perceptual color distance (`Delta E`) to another color.
    public func perceptualDistance(to other: ObserveRGBColor) -> Double {
        let first = cieLab
        let second = other.cieLab
        let deltaL = first.lightness - second.lightness
        let deltaA = first.greenRed - second.greenRed
        let deltaB = first.blueYellow - second.blueYellow
        return sqrt(deltaL * deltaL + deltaA * deltaA + deltaB * deltaB)
    }

    /// Returns a grayscale equivalent preserving exact WCAG relative luminance.
    public var desaturated: ObserveRGBColor {
        let channel = Self.delinearizedChannel(relativeLuminance)
        return ObserveRGBColor(red: channel, green: channel, blue: channel, alpha: alpha)
    }

    private static func linearizedChannel(_ value: Double) -> Double {
        if value <= 0.04045 {
            return value / 12.92
        }
        return pow((value + 0.055) / 1.055, 2.4)
    }

    private static func delinearizedChannel(_ value: Double) -> Double {
        let clamped = min(max(value, 0.0), 1.0)
        if clamped <= 0.0031308 {
            return 12.92 * clamped
        }
        return 1.055 * pow(clamped, 1.0 / 2.4) - 0.055
    }

    private static func labTransform(_ value: Double) -> Double {
        if value > 0.008856 {
            return pow(value, 1.0 / 3.0)
        }
        return 7.787 * value + 16.0 / 116.0
    }
}

/// Complete resolved color palette for a single appearance (`dark` or `light`).
public struct ObserveColorPalette: Sendable, Hashable {
    // MARK: Surfaces
    public let backgroundPrimary: ObserveRGBColor
    public let backgroundSecondary: ObserveRGBColor
    public let surfaceRecessed: ObserveRGBColor
    public let surfaceCard: ObserveRGBColor
    public let surfaceElevated: ObserveRGBColor
    public let surfaceControl: ObserveRGBColor
    public let surfaceSelected: ObserveRGBColor
    public let surfaceTrack: ObserveRGBColor

    // MARK: Borders and Separators
    public let borderSubtle: ObserveRGBColor
    public let borderDefault: ObserveRGBColor
    public let borderStrong: ObserveRGBColor

    // MARK: Text
    public let textPrimary: ObserveRGBColor
    public let textSecondary: ObserveRGBColor
    public let textTertiary: ObserveRGBColor
    public let textMuted: ObserveRGBColor
    public let textOnAccent: ObserveRGBColor

    // MARK: Accent and Interactive
    public let accent: ObserveRGBColor
    public let accentText: ObserveRGBColor
    public let accentSurface: ObserveRGBColor
    public let accentBorder: ObserveRGBColor

    // MARK: Severity (Lightness-ordered: critical < warning < healthy, no red/green pairing)
    public let severityCritical: ObserveRGBColor
    public let severityCriticalSurface: ObserveRGBColor
    public let severityCriticalBorder: ObserveRGBColor

    public let severityWarning: ObserveRGBColor
    public let severityWarningSurface: ObserveRGBColor
    public let severityWarningBorder: ObserveRGBColor

    public let severityHealthy: ObserveRGBColor
    public let severityHealthySurface: ObserveRGBColor
    public let severityHealthyBorder: ObserveRGBColor

    public let severityNeutral: ObserveRGBColor

    // MARK: Charts
    public let chartGrid: ObserveRGBColor
    public let chartThresholdRule: ObserveRGBColor
    public let chartNeutralBar: ObserveRGBColor
    public let chartSeries: [ObserveRGBColor]

    /// Dark-first primary appearance matching the Observe mockups with WCAG AA verified contrast.
    public static let dark = ObserveColorPalette(
        backgroundPrimary: ObserveRGBColor(hex: 0x0A0B0D),
        backgroundSecondary: ObserveRGBColor(hex: 0x0D0F12),
        surfaceRecessed: ObserveRGBColor(hex: 0x101216),
        surfaceCard: ObserveRGBColor(hex: 0x14161A),
        surfaceElevated: ObserveRGBColor(hex: 0x1B1E24),
        surfaceControl: ObserveRGBColor(hex: 0x1F232A),
        surfaceSelected: ObserveRGBColor(hex: 0x2A2F37),
        surfaceTrack: ObserveRGBColor(hex: 0x2E3238),
        borderSubtle: ObserveRGBColor(hex: 0x1E2127),
        borderDefault: ObserveRGBColor(hex: 0x262A31),
        borderStrong: ObserveRGBColor(hex: 0x2E333B),
        textPrimary: ObserveRGBColor(hex: 0xF2F4F7),
        textSecondary: ObserveRGBColor(hex: 0xC3CAD3),
        textTertiary: ObserveRGBColor(hex: 0xA2AAB5),
        textMuted: ObserveRGBColor(hex: 0x858E99),
        textOnAccent: ObserveRGBColor(hex: 0x0A0B0D),
        accent: ObserveRGBColor(hex: 0x5B8CFF),
        accentText: ObserveRGBColor(hex: 0x9FB7FF),
        accentSurface: ObserveRGBColor(hex: 0x191D2C),
        accentBorder: ObserveRGBColor(hex: 0x2B3450),
        severityCritical: ObserveRGBColor(hex: 0xF26552),
        severityCriticalSurface: ObserveRGBColor(hex: 0x231417),
        severityCriticalBorder: ObserveRGBColor(hex: 0x4A262B),
        severityWarning: ObserveRGBColor(hex: 0xEBB049),
        severityWarningSurface: ObserveRGBColor(hex: 0x231C11),
        severityWarningBorder: ObserveRGBColor(hex: 0x47371D),
        severityHealthy: ObserveRGBColor(hex: 0x9AECE0),
        severityHealthySurface: ObserveRGBColor(hex: 0x122624),
        severityHealthyBorder: ObserveRGBColor(hex: 0x254B47),
        severityNeutral: ObserveRGBColor(hex: 0x858E99),
        chartGrid: ObserveRGBColor(hex: 0x1E2127),
        chartThresholdRule: ObserveRGBColor(hex: 0x858E99),
        chartNeutralBar: ObserveRGBColor(hex: 0x5C6675),
        chartSeries: [
            ObserveRGBColor(hex: 0x5B8CFF),
            ObserveRGBColor(hex: 0xEBB049),
            ObserveRGBColor(hex: 0x9AECE0),
            ObserveRGBColor(hex: 0xF26552),
            ObserveRGBColor(hex: 0xB996FF),
            ObserveRGBColor(hex: 0x6CD4FF),
        ]
    )

    /// Full light appearance preserving the same semantic hierarchy and severity lightness ordering.
    public static let light = ObserveColorPalette(
        backgroundPrimary: ObserveRGBColor(hex: 0xF6F7F9),
        backgroundSecondary: ObserveRGBColor(hex: 0xECEFF4),
        surfaceRecessed: ObserveRGBColor(hex: 0xEEF1F5),
        surfaceCard: ObserveRGBColor(hex: 0xFFFFFF),
        surfaceElevated: ObserveRGBColor(hex: 0xFFFFFF),
        surfaceControl: ObserveRGBColor(hex: 0xEEF1F6),
        surfaceSelected: ObserveRGBColor(hex: 0xFFFFFF),
        surfaceTrack: ObserveRGBColor(hex: 0xDDE2EA),
        borderSubtle: ObserveRGBColor(hex: 0xE3E7EE),
        borderDefault: ObserveRGBColor(hex: 0xD2D8E2),
        borderStrong: ObserveRGBColor(hex: 0xB8C1CE),
        textPrimary: ObserveRGBColor(hex: 0x0F141A),
        textSecondary: ObserveRGBColor(hex: 0x2C3440),
        textTertiary: ObserveRGBColor(hex: 0x46505E),
        textMuted: ObserveRGBColor(hex: 0x576272),
        textOnAccent: ObserveRGBColor(hex: 0xFFFFFF),
        accent: ObserveRGBColor(hex: 0x2257D6),
        accentText: ObserveRGBColor(hex: 0x1C49B8),
        accentSurface: ObserveRGBColor(hex: 0xEBF1FF),
        accentBorder: ObserveRGBColor(hex: 0xBED1FF),
        severityCritical: ObserveRGBColor(hex: 0x78110B),
        severityCriticalSurface: ObserveRGBColor(hex: 0xFDF0EE),
        severityCriticalBorder: ObserveRGBColor(hex: 0xF0B8B0),
        severityWarning: ObserveRGBColor(hex: 0x764B00),
        severityWarningSurface: ObserveRGBColor(hex: 0xFCF5E6),
        severityWarningBorder: ObserveRGBColor(hex: 0xE5C687),
        severityHealthy: ObserveRGBColor(hex: 0x0A7A75),
        severityHealthySurface: ObserveRGBColor(hex: 0xEBF8F7),
        severityHealthyBorder: ObserveRGBColor(hex: 0x9FD9D5),
        severityNeutral: ObserveRGBColor(hex: 0x576272),
        chartGrid: ObserveRGBColor(hex: 0xE3E7EE),
        chartThresholdRule: ObserveRGBColor(hex: 0x576272),
        chartNeutralBar: ObserveRGBColor(hex: 0x768294),
        chartSeries: [
            ObserveRGBColor(hex: 0x2257D6),
            ObserveRGBColor(hex: 0x8B5700),
            ObserveRGBColor(hex: 0x0A7A75),
            ObserveRGBColor(hex: 0xB32818),
            ObserveRGBColor(hex: 0x673BC9),
            ObserveRGBColor(hex: 0x006B9E),
        ]
    )

    /// Returns the resolved palette for the given SwiftUI `ColorScheme`.
    public static func resolved(for colorScheme: ColorScheme) -> ObserveColorPalette {
        switch colorScheme {
        case .light:
            return .light
        case .dark:
            return .dark
        @unknown default:
            return .dark
        }
    }

    /// Returns a chart series color for any non-negative index, cycling smoothly through the palette.
    public func chartSeriesColor(at index: Int) -> ObserveRGBColor {
        let count = chartSeries.count
        let safeIndex = ((index % count) + count) % count
        return chartSeries[safeIndex]
    }
}
