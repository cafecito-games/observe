// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ImageIO
import SwiftUI
import Testing
import UniformTypeIdentifiers

@testable import ObserveUI

#if canImport(UIKit)
    import UIKit
#elseif canImport(AppKit)
    import AppKit
#endif

/// Sampled 8-bit sRGB pixel components.
internal struct ObserveSampledSRGBPixel: Sendable, Equatable {
    internal let red: UInt8
    internal let green: UInt8
    internal let blue: UInt8
    internal let alpha: UInt8
}

/// Deterministic sRGB Retina PNG renderer and pixel sampler for `ObserveUI` parity tests.
@MainActor
internal enum ObserveTokenParityRenderer {
    internal static let outputDirectoryKey = "OBSERVE_TOKEN_PARITY_OUTPUT_DIR"
    internal static let renderScale: CGFloat = 2.0

    internal static func configuredOutputDirectory() -> URL? {
        guard let rawPath = ProcessInfo.processInfo.environment[outputDirectoryKey] else {
            return nil
        }
        let trimmed = rawPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return nil
        }
        return URL(fileURLWithPath: trimmed, isDirectory: true)
    }

    internal static func renderSRGBImage<Content: View>(
        _ view: Content,
        size: CGSize
    ) throws -> CGImage {
        let renderer = ImageRenderer(content: view)
        renderer.scale = renderScale
        let pixelWidth = Int((size.width * renderScale).rounded())
        let pixelHeight = Int((size.height * renderScale).rounded())
        let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
        let context = try #require(
            CGContext(
                data: nil,
                width: pixelWidth,
                height: pixelHeight,
                bitsPerComponent: 8,
                bytesPerRow: 0,
                space: colorSpace,
                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
            )
        )
        context.scaleBy(x: renderScale, y: renderScale)
        renderer.render { _, draw in
            draw(context)
        }
        return try #require(context.makeImage())
    }

    #if canImport(AppKit) && !canImport(UIKit)
        internal static func renderInLiveNSWindow<Content: View>(
            _ view: Content,
            size: CGSize,
            appearanceName: NSAppearance.Name
        ) throws -> CGImage {
            _ = NSApplication.shared
            let appearance = try #require(NSAppearance(named: appearanceName))
            let rect = CGRect(origin: .zero, size: size)
            let hostingView = NSHostingView(rootView: view)
            hostingView.frame = rect
            hostingView.appearance = appearance

            let window = NSWindow(
                contentRect: rect,
                styleMask: [.borderless],
                backing: .buffered,
                defer: false
            )
            window.appearance = appearance
            window.isOpaque = true
            window.contentView = hostingView
            window.layoutIfNeeded()
            hostingView.layoutSubtreeIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.08))
            hostingView.layoutSubtreeIfNeeded()

            let srgbBitmap = try makeSRGBBitmap(size: size)
            appearance.performAsCurrentDrawingAppearance {
                hostingView.cacheDisplay(in: hostingView.bounds, to: srgbBitmap)
            }
            return try normalizeToSRGBImage(try #require(srgbBitmap.cgImage), size: size)
        }

        private static func makeSRGBBitmap(size: CGSize) throws -> NSBitmapImageRep {
            let pixelWidth = Int((size.width * renderScale).rounded())
            let pixelHeight = Int((size.height * renderScale).rounded())
            let bitmap = try #require(
                NSBitmapImageRep(
                    bitmapDataPlanes: nil,
                    pixelsWide: pixelWidth,
                    pixelsHigh: pixelHeight,
                    bitsPerSample: 8,
                    samplesPerPixel: 4,
                    hasAlpha: true,
                    isPlanar: false,
                    colorSpaceName: .calibratedRGB,
                    bytesPerRow: 0,
                    bitsPerPixel: 0
                )
            )
            bitmap.size = size
            return bitmap.retagging(with: .sRGB) ?? bitmap
        }

        private static func normalizeToSRGBImage(_ image: CGImage, size: CGSize) throws -> CGImage {
            let pixelWidth = Int((size.width * renderScale).rounded())
            let pixelHeight = Int((size.height * renderScale).rounded())
            let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
            let context = try #require(
                CGContext(
                    data: nil,
                    width: pixelWidth,
                    height: pixelHeight,
                    bitsPerComponent: 8,
                    bytesPerRow: 0,
                    space: colorSpace,
                    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                )
            )
            context.draw(image, in: CGRect(x: 0, y: 0, width: pixelWidth, height: pixelHeight))
            return try #require(context.makeImage())
        }
    #elseif canImport(UIKit)
        internal static func renderInUIWindow<Content: View>(
            _ view: Content,
            size: CGSize,
            colorScheme: ColorScheme
        ) throws -> CGImage {
            let style: UIUserInterfaceStyle = colorScheme == .dark ? .dark : .light
            let backgroundColor =
                colorScheme == .dark
                ? ObserveColorPalette.dark.backgroundPrimary.uiColor
                : ObserveColorPalette.light.backgroundPrimary.uiColor
            let traits = UITraitCollection(traitsFrom: [
                UITraitCollection(userInterfaceStyle: style),
                UITraitCollection(horizontalSizeClass: .regular),
                UITraitCollection(displayScale: renderScale),
            ])

            var rendered: CGImage?
            traits.performAsCurrent {
                let controller = UIHostingController(rootView: view)
                controller.overrideUserInterfaceStyle = style
                controller.traitOverrides.horizontalSizeClass = .regular
                controller.traitOverrides.userInterfaceStyle = style
                controller.safeAreaRegions = []
                controller.view.backgroundColor = backgroundColor

                let window = UIWindow(frame: CGRect(origin: .zero, size: size))
                window.overrideUserInterfaceStyle = style
                window.backgroundColor = backgroundColor
                window.rootViewController = controller
                window.isHidden = false

                controller.view.frame = CGRect(origin: .zero, size: size)
                window.setNeedsLayout()
                window.layoutIfNeeded()
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                RunLoop.main.run(until: Date().addingTimeInterval(0.08))
                controller.view.layoutIfNeeded()

                let format = UIGraphicsImageRendererFormat()
                format.scale = renderScale
                format.opaque = true
                format.preferredRange = .standard
                let renderer = UIGraphicsImageRenderer(size: size, format: format)
                let uiImage = renderer.image { context in
                    backgroundColor.setFill()
                    context.fill(CGRect(origin: .zero, size: size))
                    controller.view.layer.render(in: context.cgContext)
                }
                rendered = uiImage.cgImage

                window.isHidden = true
                window.rootViewController = nil
            }
            return try #require(rendered)
        }
    #endif

    internal static func assertSwatchPixel(
        in image: CGImage,
        column: Int,
        row: Int,
        matches expected: ObserveRGBColor,
        label: String
    ) throws {
        // Swatch layout: 24pt padding, 142×40 tile, 12pt column gap, 4pt label gap, 10pt row gap.
        let centerX = Int(((24.0 + CGFloat(column) * (142.0 + 12.0) + 71.0) * renderScale).rounded())
        let rowPitch: CGFloat = {
            #if os(macOS)
                return 40.0 + 4.0 + 13.0 + 10.0
            #else
                return 40.0 + 4.0 + 13.5 + 10.0
            #endif
        }()
        let centerY = Int(((24.0 + CGFloat(row) * rowPitch + 20.0) * renderScale).rounded())

        let pixel = try srgbPixel(in: image, x: centerX, y: centerY)
        let expectedRed = Int((expected.red * 255.0).rounded())
        let expectedGreen = Int((expected.green * 255.0).rounded())
        let expectedBlue = Int((expected.blue * 255.0).rounded())

        #expect(
            abs(Int(pixel.red) - expectedRed) <= 1,
            "\(label) red \(pixel.red) != \(expectedRed) at (\(centerX), \(centerY))"
        )
        #expect(
            abs(Int(pixel.green) - expectedGreen) <= 1,
            "\(label) green \(pixel.green) != \(expectedGreen) at (\(centerX), \(centerY))"
        )
        #expect(
            abs(Int(pixel.blue) - expectedBlue) <= 1,
            "\(label) blue \(pixel.blue) != \(expectedBlue) at (\(centerX), \(centerY))"
        )
    }

    internal static func srgbPixel(in image: CGImage, x: Int, y: Int) throws -> ObserveSampledSRGBPixel {
        let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
        var bytes = [UInt8](repeating: 0, count: 4)
        let context = try #require(
            CGContext(
                data: &bytes,
                width: 1,
                height: 1,
                bitsPerComponent: 8,
                bytesPerRow: 4,
                space: colorSpace,
                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
            )
        )
        context.draw(
            image,
            in: CGRect(x: -x, y: -(image.height - 1 - y), width: image.width, height: image.height)
        )
        return ObserveSampledSRGBPixel(red: bytes[0], green: bytes[1], blue: bytes[2], alpha: bytes[3])
    }

    internal static func writePNG(_ image: CGImage, to directory: URL, filename: String) throws {
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let fileURL = directory.appendingPathComponent(filename)
        let destination = try #require(
            CGImageDestinationCreateWithURL(
                fileURL as CFURL,
                UTType.png.identifier as CFString,
                1,
                nil
            )
        )
        CGImageDestinationAddImage(destination, image, nil)
        #expect(CGImageDestinationFinalize(destination), "Failed to encode \(filename)")
    }
}
