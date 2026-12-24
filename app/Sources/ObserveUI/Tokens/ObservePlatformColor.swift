// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

#if canImport(UIKit)
    import UIKit

    internal typealias ObservePlatformColor = UIColor
#elseif canImport(AppKit)
    import AppKit

    internal typealias ObservePlatformColor = NSColor
#endif

extension ObserveRGBColor {
    /// Exact sRGB platform color (internal; ``swiftUIColor`` stays the preferred public surface).
    internal var platformColor: ObservePlatformColor {
        #if canImport(UIKit)
            UIColor(red: red, green: green, blue: blue, alpha: alpha)
        #elseif canImport(AppKit)
            NSColor(srgbRed: red, green: green, blue: blue, alpha: alpha)
        #endif
    }

    /// Uppercase `#RRGGBB` sRGB hexadecimal label for token inspection and parity diagnostics.
    internal var hexString: String {
        let redByte = Int((red * 255.0).rounded())
        let greenByte = Int((green * 255.0).rounded())
        let blueByte = Int((blue * 255.0).rounded())
        return String(format: "#%02X%02X%02X", redByte, greenByte, blueByte)
    }

    #if canImport(UIKit)
        /// The resolved `UIColor` in the sRGB color space.
        public var uiColor: UIColor {
            platformColor
        }
    #endif
}

internal enum ObserveDynamicColor {
    internal static func make(name: String, light: ObserveRGBColor, dark: ObserveRGBColor) -> Color {
        let lightColor = light.platformColor
        let darkColor = dark.platformColor
        #if canImport(UIKit)
            return Color(
                uiColor: UIColor { traitCollection in
                    traitCollection.userInterfaceStyle == .dark ? darkColor : lightColor
                }
            )
        #elseif canImport(AppKit)
            return Color(
                nsColor: NSColor(name: NSColor.Name("observe.\(name)")) { appearance in
                    appearance.isObserveDark ? darkColor : lightColor
                }
            )
        #endif
    }
}

#if canImport(AppKit) && !canImport(UIKit)
    extension NSAppearance {
        internal var isObserveDark: Bool {
            let match = bestMatch(from: [
                .aqua,
                .darkAqua,
                .vibrantLight,
                .vibrantDark,
                .accessibilityHighContrastAqua,
                .accessibilityHighContrastDarkAqua,
                .accessibilityHighContrastVibrantLight,
                .accessibilityHighContrastVibrantDark,
            ])
            return match == .darkAqua
                || match == .vibrantDark
                || match == .accessibilityHighContrastDarkAqua
                || match == .accessibilityHighContrastVibrantDark
        }
    }
#endif
