// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ImageIO
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit

    @MainActor
    private final class VisualTestKeepAliveDelegate: NSObject, NSApplicationDelegate {
        func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
            _ = sender
            return false
        }
    }

    @MainActor
    internal struct Observe511WindowRenderOptions {
        let size: CGSize
        let appearance: MacOSVisualAppearance
        let title: String
        let isFocused: Bool
        let isBorderless: Bool
        let settleSeconds: TimeInterval
        let beforeCapture: (@MainActor () -> Void)?

        init(
            size: CGSize,
            appearance: MacOSVisualAppearance,
            title: String = "Observe",
            isFocused: Bool = true,
            isBorderless: Bool = false,
            settleSeconds: TimeInterval = 0.45,
            beforeCapture: (@MainActor () -> Void)? = nil
        ) {
            self.size = size
            self.appearance = appearance
            self.title = title
            self.isFocused = isFocused
            self.isBorderless = isBorderless
            self.settleSeconds = settleSeconds
            self.beforeCapture = beforeCapture
        }
    }

    @MainActor
    internal enum ObserveMacApp511VisualRenderer {
        static let scale: CGFloat = 2.0
        private static var didPrepareApp = false
        private static let keepAliveDelegate = VisualTestKeepAliveDelegate()

        private static func prepareApp() -> NSApplication {
            let app = NSApplication.shared
            if !didPrepareApp {
                if app.delegate == nil {
                    app.delegate = keepAliveDelegate
                }
                app.setActivationPolicy(.regular)
                if !app.isRunning {
                    app.finishLaunching()
                }
                didPrepareApp = true
            }
            return app
        }

        private static func pumpEvents(app: NSApplication, seconds: TimeInterval) {
            let deadline = Date().addingTimeInterval(seconds)
            while Date() < deadline {
                while let event = app.nextEvent(
                    matching: .any,
                    until: nil,
                    inMode: .default,
                    dequeue: true
                ) {
                    app.sendEvent(event)
                }
                RunLoop.main.run(until: Date().addingTimeInterval(0.015))
            }
        }

        static func renderWindow<Content: View>(
            _ view: Content,
            options: Observe511WindowRenderOptions
        ) async throws -> CGImage {
            let app = prepareApp()
            let nsAppearance = try #require(NSAppearance(named: options.appearance.appearanceName))
            let hostingView = NSHostingView(rootView: view)
            hostingView.sizingOptions = []
            hostingView.frame = CGRect(origin: .zero, size: options.size)
            hostingView.appearance = nsAppearance

            let window = makeWindow(options: options, hostingView: hostingView, nsAppearance: nsAppearance)
            if options.isFocused {
                app.activate(ignoringOtherApps: true)
                window.makeKeyAndOrderFront(nil)
            } else {
                window.orderFront(nil)
                window.resignKey()
            }

            pumpEvents(app: app, seconds: options.settleSeconds)
            if let rootView = window.contentView?.superview {
                propagateAppearanceToGlassSubtrees(in: rootView, appearance: nsAppearance)
            }
            if let beforeCapture = options.beforeCapture {
                beforeCapture()
                pumpEvents(app: app, seconds: 0.08)
            }
            window.layoutIfNeeded()
            hostingView.layoutSubtreeIfNeeded()
            window.displayIfNeeded()
            pumpEvents(app: app, seconds: 0.15)

            let captured = try await captureWindowImage(
                window: window,
                hostingView: hostingView,
                options: options,
                nsAppearance: nsAppearance
            )
            window.orderOut(nil)
            window.contentView = nil
            return captured
        }

        private static func makeWindow(
            options: Observe511WindowRenderOptions,
            hostingView: NSView,
            nsAppearance: NSAppearance
        ) -> NSWindow {
            let rect = CGRect(origin: CGPoint(x: 80, y: 80), size: options.size)
            let styleMask: NSWindow.StyleMask =
                options.isBorderless
                ? [.borderless]
                : [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView]
            let window = NSWindow(contentRect: rect, styleMask: styleMask, backing: .buffered, defer: false)
            window.title = options.title
            if !options.isBorderless {
                window.toolbarStyle = .unified
            }
            window.appearance = nsAppearance
            window.isOpaque = true
            window.contentView = hostingView
            window.setFrame(rect, display: true)
            return window
        }

        private static func captureWindowImage(
            window: NSWindow,
            hostingView: NSView,
            options: Observe511WindowRenderOptions,
            nsAppearance: NSAppearance
        ) async throws -> CGImage {
            if let liveShot = await captureLiveWindowAsync(windowNumber: window.windowNumber) {
                if isNonBlankImage(liveShot) {
                    return try normalize(liveShot, size: options.size)
                }
            }
            let target = window.contentView?.superview ?? hostingView
            return try renderWindowViaAppKitCache(
                target: target,
                options: options,
                nsAppearance: nsAppearance
            )
        }

        private static func captureLiveWindowAsync(windowNumber: Int) async -> CGImage? {
            guard windowNumber > 0 else { return nil }
            let tempURL = FileManager.default.temporaryDirectory
                .appendingPathComponent("observe-511-shot-\(UUID().uuidString).png")
            defer { try? FileManager.default.removeItem(at: tempURL) }

            let task = Task.detached(priority: .userInitiated) { () -> Bool in
                let proc = Process()
                proc.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
                proc.arguments = ["-x", "-o", "-l", String(windowNumber), tempURL.path]
                do {
                    try proc.run()
                    proc.waitUntilExit()
                    return proc.terminationStatus == 0
                } catch {
                    return false
                }
            }
            let ok = await task.value
            guard ok,
                let source = CGImageSourceCreateWithURL(tempURL as CFURL, nil),
                let image = CGImageSourceCreateImageAtIndex(source, 0, nil)
            else {
                return nil
            }
            return image
        }

        private static func isNonBlankImage(_ image: CGImage) -> Bool {
            guard image.width > 8, image.height > 8 else { return false }
            guard let colorSpace = CGColorSpace(name: CGColorSpace.sRGB),
                let context = CGContext(
                    data: nil,
                    width: 16,
                    height: 16,
                    bitsPerComponent: 8,
                    bytesPerRow: 64,
                    space: colorSpace,
                    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                ),
                let data = context.data
            else {
                return false
            }
            context.draw(image, in: CGRect(x: 0, y: 0, width: 16, height: 16))
            let bytes = data.bindMemory(to: UInt8.self, capacity: 16 * 64)
            for idx in stride(from: 3, to: 16 * 64, by: 4) where bytes[idx] > 0 {
                return true
            }
            return false
        }
    }

    extension ObserveMacApp511VisualRenderer {
        static func renderBorderless<Content: View>(
            _ view: Content,
            size: CGSize,
            appearance: MacOSVisualAppearance
        ) throws -> CGImage {
            try MacOSVisualVerificationRenderer.renderMacOSWindow(
                view,
                options: MacWindowRenderOptions(
                    size: size,
                    appearanceName: appearance.appearanceName,
                    windowTitle: "Observe",
                    isBorderlessSheet: true
                )
            )
        }

        static func crop(_ image: CGImage, pointRect: CGRect) throws -> CGImage {
            let pixelRect = CGRect(
                x: (pointRect.origin.x * scale).rounded(),
                y: (pointRect.origin.y * scale).rounded(),
                width: (pointRect.width * scale).rounded(),
                height: (pointRect.height * scale).rounded()
            )
            return try #require(image.cropping(to: pixelRect))
        }

        static func composeSideBySide(
            left: CGImage,
            right: CGImage,
            gapPoints: CGFloat = 20,
            paddingPoints: CGFloat = 24,
            isDark: Bool
        ) throws -> CGImage {
            let gap = Int((gapPoints * scale).rounded())
            let pad = Int((paddingPoints * scale).rounded())
            let width = pad * 2 + left.width + gap + right.width
            let height = pad * 2 + max(left.height, right.height)
            let context = try makeCanvasContext(width: width, height: height, isDark: isDark)

            let leftY = pad + (max(left.height, right.height) - left.height) / 2
            let rightY = pad + (max(left.height, right.height) - right.height) / 2
            context.draw(left, in: CGRect(x: pad, y: leftY, width: left.width, height: left.height))
            context.draw(
                right,
                in: CGRect(x: pad + left.width + gap, y: rightY, width: right.width, height: right.height)
            )
            return try #require(context.makeImage())
        }

        static func composeGrid(
            images: [CGImage],
            columns: Int,
            gapPoints: CGFloat = 20,
            paddingPoints: CGFloat = 24,
            isDark: Bool
        ) throws -> CGImage {
            let gap = Int((gapPoints * scale).rounded())
            let pad = Int((paddingPoints * scale).rounded())
            let rows = (images.count + columns - 1) / columns
            let cellWidth = images.map(\.width).max() ?? 0
            let cellHeight = images.map(\.height).max() ?? 0
            let totalWidth = pad * 2 + columns * cellWidth + max(0, columns - 1) * gap
            let totalHeight = pad * 2 + rows * cellHeight + max(0, rows - 1) * gap
            let context = try makeCanvasContext(width: widthOrZero(totalWidth), height: totalHeight, isDark: isDark)

            for (index, img) in images.enumerated() {
                let col = index % columns
                let row = index / columns
                let x = pad + col * (cellWidth + gap) + (cellWidth - img.width) / 2
                let yFromTop = pad + row * (cellHeight + gap) + (cellHeight - img.height) / 2
                let cgY = totalHeight - yFromTop - img.height
                context.draw(img, in: CGRect(x: x, y: cgY, width: img.width, height: img.height))
            }
            return try #require(context.makeImage())
        }

        private static func widthOrZero(_ value: Int) -> Int {
            max(1, value)
        }

        internal static func makeSRGBBitmap(size: CGSize) throws -> NSBitmapImageRep {
            let pixelWidth = Int((size.width * scale).rounded())
            let pixelHeight = Int((size.height * scale).rounded())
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

        private static func normalize(_ image: CGImage, size: CGSize) throws -> CGImage {
            let pixelWidth = Int((size.width * scale).rounded())
            let pixelHeight = Int((size.height * scale).rounded())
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

        private static func makeCanvasContext(
            width: Int,
            height: Int,
            isDark: Bool
        ) throws -> CGContext {
            let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
            let context = try #require(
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
            let bg: [CGFloat] = isDark ? [0.11, 0.11, 0.12, 1.0] : [0.91, 0.92, 0.94, 1.0]
            context.setFillColor(CGColor(colorSpace: colorSpace, components: bg)!)
            context.fill(CGRect(x: 0, y: 0, width: width, height: height))
            return context
        }
    }
#endif
