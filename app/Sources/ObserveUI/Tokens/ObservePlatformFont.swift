// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI

#if canImport(UIKit)
    import UIKit

    internal typealias ObservePlatformFont = UIFont
#elseif canImport(AppKit)
    import AppKit

    internal typealias ObservePlatformFont = NSFont
#endif

/// Platform-neutral semantic text styles resolved consistently across UIKit, AppKit, and SwiftUI.
internal enum ObserveTextStyle: Sendable, Hashable {
    case caption
    case caption2

    internal var swiftUIFont: Font {
        switch self {
        case .caption:
            return .caption
        case .caption2:
            return .caption2
        }
    }

    #if canImport(UIKit)
        internal var platformTextStyle: UIFont.TextStyle {
            switch self {
            case .caption:
                return .caption1
            case .caption2:
                return .caption2
            }
        }
    #elseif canImport(AppKit)
        internal var platformTextStyle: NSFont.TextStyle {
            switch self {
            case .caption:
                return .caption1
            case .caption2:
                return .caption2
            }
        }
    #endif
}

/// Shared box-plot typography constants used by both SwiftUI rendering and text-height measurement.
internal enum ObserveBoxPlotTypography: Sendable {
    #if os(macOS)
        internal static let labelStyle: ObserveTextStyle = .caption
        internal static let countStyle: ObserveTextStyle = .caption
    #else
        internal static let labelStyle: ObserveTextStyle = .caption2
        internal static let countStyle: ObserveTextStyle = .caption2
    #endif

    internal static var labelFont: Font {
        labelStyle.swiftUIFont.monospaced()
    }

    internal static var countFont: Font {
        countStyle.swiftUIFont.weight(.semibold).monospacedDigit()
    }
}

/// Platform font resolution and wrapped-text measurement seam for `ObserveUI`.
internal enum ObserveFontResolver {
    /// Monospaced variant of a preferred text style.
    internal static func monospaced(
        _ style: ObserveTextStyle,
        dynamicTypeSize: DynamicTypeSize
    ) -> ObservePlatformFont {
        #if canImport(UIKit)
            let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
            let descriptor = UIFontDescriptor.preferredFontDescriptor(
                withTextStyle: style.platformTextStyle,
                compatibleWith: traits
            )
            if let monospaced = descriptor.withDesign(.monospaced) {
                return UIFont(descriptor: monospaced, size: 0)
            }
            let fallback = UIFont.preferredFont(forTextStyle: style.platformTextStyle, compatibleWith: traits)
            return UIFont.monospacedSystemFont(ofSize: fallback.pointSize, weight: .regular)
        #elseif canImport(AppKit)
            _ = dynamicTypeSize
            let descriptor = NSFontDescriptor.preferredFontDescriptor(
                forTextStyle: style.platformTextStyle,
                options: [:]
            )
            if let monospaced = descriptor.withDesign(.monospaced) {
                if let font = NSFont(descriptor: monospaced, size: 0) {
                    return font
                }
            }
            let fallback = NSFont.preferredFont(forTextStyle: style.platformTextStyle, options: [:])
            return NSFont.monospacedSystemFont(ofSize: fallback.pointSize, weight: .regular)
        #endif
    }

    /// Semibold variant of a preferred text style.
    internal static func semibold(
        _ style: ObserveTextStyle,
        dynamicTypeSize: DynamicTypeSize
    ) -> ObservePlatformFont {
        #if canImport(UIKit)
            let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
            let baseDescriptor = UIFontDescriptor.preferredFontDescriptor(
                withTextStyle: style.platformTextStyle,
                compatibleWith: traits
            )
            let semiboldDescriptor = baseDescriptor.addingAttributes([
                .traits: [UIFontDescriptor.TraitKey.weight: UIFont.Weight.semibold]
            ])
            return UIFont(descriptor: semiboldDescriptor, size: 0)
        #elseif canImport(AppKit)
            _ = dynamicTypeSize
            let baseDescriptor = NSFontDescriptor.preferredFontDescriptor(
                forTextStyle: style.platformTextStyle,
                options: [:]
            )
            let semiboldDescriptor = baseDescriptor.addingAttributes([
                .traits: [NSFontDescriptor.TraitKey.weight: NSFont.Weight.semibold]
            ])
            if let font = NSFont(descriptor: semiboldDescriptor, size: 0) {
                return font
            }
            let fallback = NSFont.preferredFont(forTextStyle: style.platformTextStyle, options: [:])
            return NSFont.systemFont(ofSize: fallback.pointSize, weight: .semibold)
        #endif
    }

    /// Line height matching UIKit's `lineHeight` on iOS and `ceil(ascender - descender + leading)` on macOS.
    internal static func lineHeight(_ font: ObservePlatformFont) -> CGFloat {
        #if canImport(UIKit)
            return font.lineHeight
        #elseif canImport(AppKit)
            return ceil(font.ascender - font.descender + font.leading)
        #endif
    }

    /// Measures the wrapped bounding height for `text` constrained to `maxWidth`.
    internal static func measuredHeight(
        of text: String,
        font: ObservePlatformFont,
        maxWidth: CGFloat
    ) -> CGFloat {
        let constrainedSize = CGSize(width: max(maxWidth, 1), height: .greatestFiniteMagnitude)
        let rect = NSAttributedString(
            string: text,
            attributes: [.font: font]
        ).boundingRect(with: constrainedSize, options: [.usesLineFragmentOrigin, .usesFontLeading], context: nil)
        return ceil(max(rect.height, lineHeight(font)))
    }
}
