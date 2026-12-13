// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import SwiftUI

/// Safe allowlist color parser for Mermaid `box` and `rect` tint fills.
///
/// Supports `#RGB`, `#RRGGBB`, `rgb(r,g,b)`, `rgba(r,g,b,a)`, and standard CSS color names,
/// clamping opacity so sequence text and severity overlays remain legible in Light and Dark Mode.
public enum SequenceDiagramColorParser: Sendable {
    public struct ParsedRGB: Sendable, Equatable {
        public let red: Double
        public let green: Double
        public let blue: Double
        public let alpha: Double
    }

    public static let maxLightOpacity: Double = 0.14
    public static let maxDarkOpacity: Double = 0.20

    /// Resolves a theme-safe background fill color for `rawColor`, falling back cleanly to
    /// `ObserveColors.surfaceRecessed` for empty, `transparent`, or unrecognized values.
    public static func fillColor(for rawColor: String, colorScheme: ColorScheme) -> Color {
        let trimmed = rawColor.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty || trimmed.lowercased() == "transparent" {
            return ObserveColors.surfaceRecessed.opacity(colorScheme == .dark ? 0.55 : 0.45)
        }
        guard let rgb = parse(trimmed) else {
            return ObserveColors.surfaceRecessed.opacity(colorScheme == .dark ? 0.55 : 0.45)
        }
        let maxOpacity = colorScheme == .dark ? maxDarkOpacity : maxLightOpacity
        let clampedOpacity = min(maxOpacity, max(0.05, rgb.alpha))
        return Color(red: rgb.red, green: rgb.green, blue: rgb.blue).opacity(clampedOpacity)
    }

    /// Parses safe color literals (`#RGB`, `#RRGGBB`, `rgb(...)`, `rgba(...)`, CSS color name).
    public static func parse(_ rawColor: String) -> ParsedRGB? {
        let trimmed = rawColor.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let lower = trimmed.lowercased()

        if lower.hasPrefix("#") {
            return parseHex(lower)
        }
        if lower.hasPrefix("rgba(") && lower.hasSuffix(")") {
            return parseRGBFunction(lower, prefixLength: 5, expectsAlpha: true)
        }
        if lower.hasPrefix("rgb(") && lower.hasSuffix(")") {
            return parseRGBFunction(lower, prefixLength: 4, expectsAlpha: false)
        }
        if let hex = namedCSSColors[lower] {
            return parseHex(hex)
        }
        return nil
    }

    private static func parseHex(_ hex: String) -> ParsedRGB? {
        let digits = String(hex.dropFirst())
        if digits.count == 3 {
            let characters = Array(digits)
            guard let red = UInt8(String([characters[0], characters[0]]), radix: 16),
                let green = UInt8(String([characters[1], characters[1]]), radix: 16),
                let blue = UInt8(String([characters[2], characters[2]]), radix: 16)
            else {
                return nil
            }
            return ParsedRGB(
                red: Double(red) / 255.0,
                green: Double(green) / 255.0,
                blue: Double(blue) / 255.0,
                alpha: 1.0
            )
        }
        if digits.count == 6 {
            guard let value = UInt32(digits, radix: 16) else { return nil }
            let red = Double((value >> 16) & 0xFF) / 255.0
            let green = Double((value >> 8) & 0xFF) / 255.0
            let blue = Double(value & 0xFF) / 255.0
            return ParsedRGB(red: red, green: green, blue: blue, alpha: 1.0)
        }
        return nil
    }

    private static func parseRGBFunction(
        _ lower: String,
        prefixLength: Int,
        expectsAlpha: Bool
    ) -> ParsedRGB? {
        let inner = String(lower.dropFirst(prefixLength).dropLast())
        let parts = inner.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }
        let expectedCount = expectsAlpha ? 4 : 3
        guard parts.count == expectedCount,
            let red = Double(parts[0]), red.isFinite,
            let green = Double(parts[1]), green.isFinite,
            let blue = Double(parts[2]), blue.isFinite
        else {
            return nil
        }
        let alpha: Double
        if expectsAlpha {
            guard let parsedAlpha = Double(parts[3]), parsedAlpha.isFinite else { return nil }
            alpha = min(1.0, max(0.0, parsedAlpha))
        } else {
            alpha = 1.0
        }
        return ParsedRGB(
            red: min(255.0, max(0.0, red)) / 255.0,
            green: min(255.0, max(0.0, green)) / 255.0,
            blue: min(255.0, max(0.0, blue)) / 255.0,
            alpha: alpha
        )
    }

    private static let namedCSSColors: [String: String] = [
        "aqua": "#00ffff", "black": "#000000", "blue": "#0000ff", "coral": "#ff7f50",
        "crimson": "#dc143c", "cyan": "#00ffff", "gold": "#ffd700", "gray": "#808080",
        "green": "#008000", "grey": "#808080", "indigo": "#4b0082", "ivory": "#fffff0",
        "khaki": "#f0e68c", "lavender": "#e6e6fa", "lightblue": "#add8e6", "lightgray": "#d3d3d3",
        "lightgreen": "#90ee90", "lightgrey": "#d3d3d3", "lightpink": "#ffb6c1", "lightyellow": "#ffffe0",
        "lime": "#00ff00", "magenta": "#ff00ff", "maroon": "#800000", "navy": "#000080",
        "olive": "#808000", "orange": "#ffa500", "orchid": "#da70d6", "pink": "#ffc0cb",
        "plum": "#dda0dd", "purple": "#800080", "red": "#ff0000", "salmon": "#fa8072",
        "silver": "#c0c0c0", "skyblue": "#87ceeb", "tan": "#d2b48c", "teal": "#008080",
        "tomato": "#ff6347", "turquoise": "#40e0d0", "violet": "#ee82ee", "wheat": "#f5deb3",
        "white": "#ffffff", "yellow": "#ffff00",
    ]
}
