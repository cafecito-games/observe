// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: UIKit CALayer showcase PNG renderer targets iOS Simulator.

    import Foundation
    import ImageIO
    import ObserveUI
    import SwiftUI
    import UIKit
    import UniformTypeIdentifiers

    @testable import ObserveFeatures

    /// Captured metadata for one rendered showcase PNG artifact.
    internal struct ShowcaseRenderArtifact: Sendable {
        let fileURL: URL
        let pixelWidth: Int
        let pixelHeight: Int
        let byteCount: Int
        let hasVisualVariance: Bool
    }

    /// Deterministic in-process UIKit/SwiftUI PNG renderer for iOS dashboard showcase boards.
    ///
    /// Hosts each ``ShowcaseCanvasView`` in a ``UIHostingController`` with explicit regular-width and
    /// Dark/Light trait overrides, then renders its backing ``CALayer`` tree directly into an opaque
    /// sRGB ``UIGraphicsImageRenderer`` context in-process. Unlike ``ImageRenderer``, ``CALayer/render(in:)``
    /// faithfully captures ``ScrollView`` contents (`table`, `calendar_heatmap`, `log_stream`),
    /// ``UIViewRepresentable`` widgets (`Textual` Markdown `note`), Swift Charts, and ``Canvas``
    /// without requiring an out-of-process simulator render server.
    @MainActor
    internal enum ShowcaseImageRenderer {
        static let outputDirectoryEnvironmentKey = "OBSERVE_SHOWCASE_OUTPUT_DIR"
        /// 1.5x scale on 1200pt boards yields 1800px wide PNGs — true 2x Retina at GitHub README widths
        /// while keeping committed assets compact (~150-450 KB per PNG).
        static let renderScale: CGFloat = 1.5

        static func configuredOutputDirectory(
            environment: [String: String] = ProcessInfo.processInfo.environment
        ) -> URL? {
            guard let rawPath = environment[outputDirectoryEnvironmentKey] else {
                return nil
            }
            let trimmed = rawPath.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else {
                return nil
            }
            return URL(fileURLWithPath: trimmed, isDirectory: true)
        }

        static func renderBoard(
            _ board: ShowcaseBoard,
            appearance: ShowcaseAppearance,
            registry: DashboardWidgetRendererRegistry,
            outputDirectory: URL
        ) throws -> ShowcaseRenderArtifact {
            // Pin process default time zone to UTC while rendering so helpers that default to
            // TimeZone.current (such as log stream row formatters and chart axes) match TEST_RUNNER_TZ=UTC.
            let utcTimeZone = TimeZone(secondsFromGMT: 0) ?? .gmt
            let previousTimeZone = NSTimeZone.default
            NSTimeZone.default = utcTimeZone
            defer { NSTimeZone.default = previousTimeZone }

            let plan = board.compilePlan()
            let rootView = ShowcaseCanvasView(board: board, plan: plan, registry: registry)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.horizontalSizeClass, .regular)
                .environment(\.dynamicTypeSize, .medium)
                .environment(\.locale, Locale(identifier: "en_US_POSIX"))
                .environment(\.timeZone, utcTimeZone)

            let image = renderView(
                rootView,
                targetWidth: board.canvasWidth,
                appearance: appearance
            )
            let pngData = try encodeOpaquePNG(from: image, label: "\(board.slug)-\(appearance.rawValue)")

            try FileManager.default.createDirectory(at: outputDirectory, withIntermediateDirectories: true)
            let filename = "\(board.slug)-\(appearance.rawValue).png"
            let fileURL = outputDirectory.appendingPathComponent(filename)
            try pngData.write(to: fileURL, options: .atomic)

            let pixelWidth = Int((image.size.width * image.scale).rounded())
            let pixelHeight = Int((image.size.height * image.scale).rounded())
            return ShowcaseRenderArtifact(
                fileURL: fileURL,
                pixelWidth: pixelWidth,
                pixelHeight: pixelHeight,
                byteCount: pngData.count,
                hasVisualVariance: imageHasVisualVariance(image)
            )
        }

        private static func renderView<Content: View>(
            _ content: Content,
            targetWidth: CGFloat,
            appearance: ShowcaseAppearance
        ) -> UIImage {
            let traits = UITraitCollection(traitsFrom: [
                UITraitCollection(userInterfaceStyle: appearance.userInterfaceStyle),
                UITraitCollection(horizontalSizeClass: .regular),
                UITraitCollection(displayScale: renderScale),
            ])
            let backgroundColor =
                appearance == .dark
                ? ObserveColorPalette.dark.backgroundPrimary.uiColor
                : ObserveColorPalette.light.backgroundPrimary.uiColor

            var renderedImage = UIImage()
            traits.performAsCurrent {
                let hostingController = UIHostingController(rootView: content)
                hostingController.overrideUserInterfaceStyle = appearance.userInterfaceStyle
                hostingController.traitOverrides.horizontalSizeClass = .regular
                hostingController.traitOverrides.userInterfaceStyle = appearance.userInterfaceStyle
                hostingController.safeAreaRegions = []
                hostingController.view.backgroundColor = backgroundColor

                let measuredSize = hostingController.sizeThatFits(
                    in: CGSize(width: targetWidth, height: CGFloat.greatestFiniteMagnitude)
                )
                let renderSize = CGSize(
                    width: ceil(targetWidth),
                    height: max(120, ceil(measuredSize.height))
                )

                let window = UIWindow(frame: CGRect(origin: .zero, size: renderSize))
                window.overrideUserInterfaceStyle = appearance.userInterfaceStyle
                window.backgroundColor = backgroundColor
                window.rootViewController = hostingController
                window.isHidden = false

                hostingController.view.frame = CGRect(origin: .zero, size: renderSize)
                window.setNeedsLayout()
                window.layoutIfNeeded()
                hostingController.view.setNeedsLayout()
                hostingController.view.layoutIfNeeded()
                RunLoop.main.run(until: Date().addingTimeInterval(0.08))
                hostingController.view.layoutIfNeeded()

                let format = UIGraphicsImageRendererFormat()
                format.scale = renderScale
                format.opaque = true
                format.preferredRange = .standard

                let renderer = UIGraphicsImageRenderer(size: renderSize, format: format)
                renderedImage = renderer.image { rendererContext in
                    backgroundColor.setFill()
                    rendererContext.fill(CGRect(origin: .zero, size: renderSize))
                    hostingController.view.layer.render(in: rendererContext.cgContext)
                }

                window.isHidden = true
                window.rootViewController = nil
            }

            return renderedImage
        }

        private static func encodeOpaquePNG(from image: UIImage, label: String) throws -> Data {
            guard let cgImage = image.cgImage else {
                throw NSError(
                    domain: "ObserveShowcaseRenderer",
                    code: 1,
                    userInfo: [NSLocalizedDescriptionKey: "Missing CGImage for \(label)"]
                )
            }
            let data = NSMutableData()
            guard
                let destination = CGImageDestinationCreateWithData(
                    data,
                    UTType.png.identifier as CFString,
                    1,
                    nil
                )
            else {
                throw NSError(
                    domain: "ObserveShowcaseRenderer",
                    code: 2,
                    userInfo: [NSLocalizedDescriptionKey: "Failed to create PNG destination for \(label)"]
                )
            }
            let properties: [CFString: Any] = [
                kCGImagePropertyPNGDictionary: [
                    kCGImagePropertyPNGInterlaceType: 0
                ]
            ]
            CGImageDestinationAddImage(destination, cgImage, properties as CFDictionary)
            guard CGImageDestinationFinalize(destination), data.length > 0 else {
                throw NSError(
                    domain: "ObserveShowcaseRenderer",
                    code: 3,
                    userInfo: [NSLocalizedDescriptionKey: "Failed to finalize PNG encoding for \(label)"]
                )
            }
            return data as Data
        }

        private static func imageHasVisualVariance(_ image: UIImage) -> Bool {
            guard let cgImage = image.cgImage else {
                return false
            }
            let sampleWidth = min(64, max(1, cgImage.width))
            let sampleHeight = min(64, max(1, cgImage.height))
            var bytes = [UInt8](repeating: 0, count: sampleWidth * sampleHeight * 4)
            let colorSpace = CGColorSpaceCreateDeviceRGB()
            guard
                let context = CGContext(
                    data: &bytes,
                    width: sampleWidth,
                    height: sampleHeight,
                    bitsPerComponent: 8,
                    bytesPerRow: sampleWidth * 4,
                    space: colorSpace,
                    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                )
            else {
                return false
            }
            context.draw(cgImage, in: CGRect(x: 0, y: 0, width: sampleWidth, height: sampleHeight))
            guard bytes.count >= 4 else {
                return false
            }
            let firstRed = bytes[0]
            let firstGreen = bytes[1]
            let firstBlue = bytes[2]
            for index in stride(from: 4, to: bytes.count, by: 4) {
                if bytes[index] != firstRed || bytes[index + 1] != firstGreen || bytes[index + 2] != firstBlue {
                    return true
                }
            }
            return false
        }
    }
#endif
