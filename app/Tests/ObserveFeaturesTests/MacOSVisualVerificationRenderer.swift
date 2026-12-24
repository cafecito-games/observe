// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ImageIO
import ObserveUI
import SwiftUI
import Testing
import UniformTypeIdentifiers

#if canImport(AppKit) && !canImport(UIKit)
    import AppKit

    internal struct MacOSVisualAppearance: Sendable {
        let suffix: String
        let appearanceName: NSAppearance.Name
        let colorScheme: ColorScheme

        static let allCases: [MacOSVisualAppearance] = [
            MacOSVisualAppearance(suffix: "light", appearanceName: .aqua, colorScheme: .light),
            MacOSVisualAppearance(suffix: "dark", appearanceName: .darkAqua, colorScheme: .dark),
        ]
    }

    internal struct MacWindowRenderOptions: Sendable {
        let size: CGSize
        let appearanceName: NSAppearance.Name
        let windowTitle: String
        var focusToolbarSearchField: Bool = false
        var isBorderlessSheet: Bool = false
        var hideTrafficLights: Bool = false
    }
#elseif canImport(UIKit)
    import UIKit
#endif

@MainActor
internal enum MacOSVisualVerificationRenderer {
    static let renderScale: CGFloat = 2.0

    #if os(macOS)
        static func renderMacOSWindow<Content: View>(
            _ view: Content,
            options: MacWindowRenderOptions
        ) throws -> CGImage {
            _ = NSApplication.shared
            let appearance = try #require(NSAppearance(named: options.appearanceName))
            let rect = CGRect(origin: .zero, size: options.size)

            let hostingView = NSHostingView(rootView: view)
            hostingView.sizingOptions = []
            hostingView.frame = rect
            hostingView.appearance = appearance

            let window = makeWindow(rect: rect, appearance: appearance, options: options, contentView: hostingView)
            RunLoop.main.run(until: Date().addingTimeInterval(0.22))
            window.layoutIfNeeded()
            hostingView.layoutSubtreeIfNeeded()

            if options.focusToolbarSearchField {
                focusToolbarSearchField(on: window)
            }

            let targetView: NSView =
                options.isBorderlessSheet ? hostingView : (window.contentView?.superview ?? hostingView)
            targetView.layoutSubtreeIfNeeded()
            let bitmap = try makeSRGBBitmap(size: targetView.bounds.size)
            appearance.performAsCurrentDrawingAppearance {
                targetView.cacheDisplay(in: targetView.bounds, to: bitmap)
            }
            let cgImage = try #require(bitmap.cgImage)
            window.orderOut(nil)
            window.contentView = nil
            return try normalizeToSRGBImage(cgImage, size: options.size)
        }

        private static func makeWindow(
            rect: CGRect,
            appearance: NSAppearance,
            options: MacWindowRenderOptions,
            contentView: NSView
        ) -> NSWindow {
            let styleMask: NSWindow.StyleMask =
                options.isBorderlessSheet
                ? [.borderless]
                : [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView]

            let window = NSWindow(
                contentRect: rect,
                styleMask: styleMask,
                backing: .buffered,
                defer: false
            )
            window.title = options.windowTitle
            if !options.isBorderlessSheet {
                window.toolbarStyle = .unified
            }
            if options.hideTrafficLights {
                window.standardWindowButton(.closeButton)?.isHidden = true
                window.standardWindowButton(.miniaturizeButton)?.isHidden = true
                window.standardWindowButton(.zoomButton)?.isHidden = true
            }
            window.appearance = appearance
            window.isOpaque = true
            window.contentView = contentView
            window.setFrame(rect, display: true)
            window.layoutIfNeeded()
            contentView.layoutSubtreeIfNeeded()
            return window
        }

        private static func focusToolbarSearchField(on window: NSWindow) {
            guard let items = window.toolbar?.items else {
                return
            }
            for item in items {
                guard let searchItem = item as? NSSearchToolbarItem else {
                    continue
                }
                searchItem.beginSearchInteraction()
                searchItem.searchField.selectText(nil)
                RunLoop.main.run(until: Date().addingTimeInterval(0.08))
                return
            }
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

        private static func makeSRGBContext(
            width: Int,
            height: Int,
            colorSpace: CGColorSpace
        ) throws -> CGContext {
            try #require(
                CGContext(
                    data: nil,
                    width: width,
                    height: height,
                    bitsPerComponent: 8,
                    bytesPerRow: 0,
                    space: colorSpace,
                    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                )
            )
        }

        private static func normalizeToSRGBImage(_ image: CGImage, size: CGSize) throws -> CGImage {
            let pixelWidth = Int((size.width * renderScale).rounded())
            let pixelHeight = Int((size.height * renderScale).rounded())
            let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
            let context = try makeSRGBContext(width: pixelWidth, height: pixelHeight, colorSpace: colorSpace)
            context.draw(image, in: CGRect(x: 0, y: 0, width: pixelWidth, height: pixelHeight))
            return try #require(context.makeImage())
        }
    #elseif os(iOS)
        static func renderInIPadWindow<Content: View>(
            _ view: Content,
            size: CGSize
        ) throws -> CGImage {
            let backgroundColor = ObserveColorPalette.light.backgroundPrimary.uiColor
            let traits = UITraitCollection(traitsFrom: [
                UITraitCollection(userInterfaceStyle: .light),
                UITraitCollection(horizontalSizeClass: .regular),
                UITraitCollection(displayScale: renderScale),
            ])

            var rendered: CGImage?
            traits.performAsCurrent {
                let controller = UIHostingController(rootView: view)
                controller.overrideUserInterfaceStyle = .light
                controller.traitOverrides.horizontalSizeClass = .regular
                controller.traitOverrides.userInterfaceStyle = .light
                controller.view.backgroundColor = backgroundColor

                let window = UIWindow(frame: CGRect(origin: .zero, size: size))
                window.overrideUserInterfaceStyle = .light
                window.traitOverrides.horizontalSizeClass = .regular
                window.backgroundColor = backgroundColor
                window.rootViewController = controller
                window.isHidden = false

                controller.view.frame = CGRect(origin: .zero, size: size)
                window.setNeedsLayout()
                window.layoutIfNeeded()
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                RunLoop.main.run(until: Date().addingTimeInterval(0.25))
                revealSplitViewSidebar(in: controller)
                RunLoop.main.run(until: Date().addingTimeInterval(0.25))
                window.layoutIfNeeded()
                controller.view.layoutIfNeeded()

                let format = UIGraphicsImageRendererFormat()
                format.scale = renderScale
                format.opaque = true
                format.preferredRange = .standard
                let renderer = UIGraphicsImageRenderer(size: size, format: format)
                let uiImage = renderer.image { context in
                    backgroundColor.setFill()
                    context.fill(CGRect(origin: .zero, size: size))
                    window.layer.render(in: context.cgContext)
                }
                rendered = uiImage.cgImage

                window.isHidden = true
                window.rootViewController = nil
            }
            return try #require(rendered)
        }

        private static func revealSplitViewSidebar(in viewController: UIViewController) {
            if let splitController = viewController as? UISplitViewController {
                splitController.preferredSplitBehavior = .tile
                splitController.preferredDisplayMode = .oneBesideSecondary
                splitController.show(.primary)
            }
            for child in viewController.children {
                revealSplitViewSidebar(in: child)
            }
        }
    #endif

    static func writePNG(_ image: CGImage, to url: URL) throws {
        let destination = try #require(
            CGImageDestinationCreateWithURL(
                url as CFURL,
                UTType.png.identifier as CFString,
                1,
                nil
            )
        )
        CGImageDestinationAddImage(destination, image, nil)
        #expect(CGImageDestinationFinalize(destination), "Failed to write PNG to \(url.path)")
    }
}

#if os(macOS)
    extension MacOSVisualVerificationRenderer {
        static func compositeSheet(
            _ sheetImage: CGImage,
            sheetSize: CGSize,
            over parentImage: CGImage,
            windowSize: CGSize,
            isDark: Bool
        ) throws -> CGImage {
            let pixelWidth = Int((windowSize.width * renderScale).rounded())
            let pixelHeight = Int((windowSize.height * renderScale).rounded())
            let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
            let context = try makeSRGBContext(width: pixelWidth, height: pixelHeight, colorSpace: colorSpace)

            let fullRect = CGRect(x: 0, y: 0, width: pixelWidth, height: pixelHeight)
            context.draw(parentImage, in: fullRect)
            context.setFillColor(
                CGColor(colorSpace: colorSpace, components: [0, 0, 0, isDark ? 0.50 : 0.28])!
            )
            context.fill(fullRect)

            let sheetRect = centeredSheetRect(sheetSize: sheetSize, pixelWidth: pixelWidth, pixelHeight: pixelHeight)
            let roundedPath = CGPath(
                roundedRect: sheetRect,
                cornerWidth: 16.0 * renderScale,
                cornerHeight: 16.0 * renderScale,
                transform: nil
            )
            drawSheetSurface(
                sheetImage,
                in: sheetRect,
                path: roundedPath,
                context: context,
                colorSpace: colorSpace,
                isDark: isDark
            )
            return try #require(context.makeImage())
        }

        private static func centeredSheetRect(
            sheetSize: CGSize,
            pixelWidth: Int,
            pixelHeight: Int
        ) -> CGRect {
            let width = sheetSize.width * renderScale
            let height = sheetSize.height * renderScale
            return CGRect(
                x: (CGFloat(pixelWidth) - width) / 2,
                y: (CGFloat(pixelHeight) - height) / 2,
                width: width,
                height: height
            )
        }

        // swiftlint:disable:next function_parameter_count
        private static func drawSheetSurface(
            _ sheetImage: CGImage,
            in sheetRect: CGRect,
            path roundedPath: CGPath,
            context: CGContext,
            colorSpace: CGColorSpace,
            isDark: Bool
        ) {
            context.saveGState()
            context.setShadow(
                offset: CGSize(width: 0, height: -10 * renderScale),
                blur: 28 * renderScale,
                color: CGColor(colorSpace: colorSpace, components: [0, 0, 0, 0.35])
            )
            context.setFillColor(
                CGColor(
                    colorSpace: colorSpace,
                    components: isDark ? [0.04, 0.04, 0.05, 1] : [0.96, 0.97, 0.98, 1]
                )!
            )
            context.addPath(roundedPath)
            context.fillPath()
            context.restoreGState()

            context.saveGState()
            context.addPath(roundedPath)
            context.clip()
            context.draw(sheetImage, in: sheetRect)
            context.restoreGState()

            let border = isDark ? ObserveColorPalette.dark.borderDefault : ObserveColorPalette.light.borderDefault
            context.setStrokeColor(
                CGColor(colorSpace: colorSpace, components: [border.red, border.green, border.blue, border.alpha])!
            )
            context.setLineWidth(renderScale)
            context.addPath(roundedPath)
            context.strokePath()
        }
    }
#endif
