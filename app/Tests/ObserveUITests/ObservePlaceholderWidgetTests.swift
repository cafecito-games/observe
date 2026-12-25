// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI
import Testing

@testable import ObserveUI

@Suite("ObservePlaceholderWidget")
@MainActor
struct ObservePlaceholderWidgetTests {
    private static let outputDirectoryKey = "OBSERVE_WIDGET_SCREENS_OUTPUT_DIR"
    private static let systemWidgetContentMargin: CGFloat = 16

    @Test("Descriptor metadata matches binding #512 UX specification")
    func descriptorMetadataAndCopyContract() {
        #expect(ObservePlaceholderWidgetDescriptor.kind == "games.cafecito.observe.placeholder")
        #expect(ObservePlaceholderWidgetDescriptor.displayName == "Observe")
        #expect(
            ObservePlaceholderWidgetDescriptor.description
                == "Pin a live metric from your dashboards. Metric widgets arrive in a future update."
        )
        #expect(ObservePlaceholderWidgetDescriptor.eyebrow == "OBSERVE")
        #expect(ObservePlaceholderWidgetDescriptor.title == "Metric monitoring")
        #expect(ObservePlaceholderWidgetDescriptor.subtitle == "Arrives in a future update")
        #expect(
            ObservePlaceholderWidgetDescriptor.mediumPanelCaption
                == "Your pinned metric will appear here"
        )
        #expect(ObservePlaceholderWidgetDescriptor.symbolName == "chart.line.uptrend.xyaxis")
        #expect(ObservePlaceholderWidgetDescriptor.openURL.absoluteString == "observe://open")

        // Guardrails from §5.3: zero numbers and zero "beta" copy anywhere in the placeholder widget.
        let copyStrings = [
            ObservePlaceholderWidgetDescriptor.displayName,
            ObservePlaceholderWidgetDescriptor.description,
            ObservePlaceholderWidgetDescriptor.eyebrow,
            ObservePlaceholderWidgetDescriptor.title,
            ObservePlaceholderWidgetDescriptor.subtitle,
            ObservePlaceholderWidgetDescriptor.mediumPanelCaption,
        ]
        for text in copyStrings {
            let containsDigits = text.contains(where: \.isNumber)
            #expect(!containsDigits, "Placeholder copy must contain zero numbers: \(text)")
            #expect(
                !text.localizedCaseInsensitiveContains("beta"),
                "Placeholder copy must not include beta labels: \(text)"
            )
        }
    }

    @Test("observe://open URL matcher accepts widget launch route and rejects unrelated links")
    func openURLMatching() throws {
        let validURLs = ["observe://open", "OBSERVE://OPEN/"]
        for raw in validURLs {
            let url = try #require(URL(string: raw))
            #expect(ObservePlaceholderWidgetDescriptor.isOpenURL(url))
        }

        let rejectedURLs = [
            "observe://open?extra=1",
            "observe://open/subpath",
            "observe://enroll?code=abc",
            "https://observe.example.com",
        ]
        for raw in rejectedURLs {
            let url = try #require(URL(string: raw))
            #expect(!ObservePlaceholderWidgetDescriptor.isOpenURL(url))
        }
    }

    @Test("Ghost sparkline shape builds a smooth bounded curve and handles zero-sized rects")
    func ghostSparklinePathBounds() {
        let shape = ObservePlaceholderGhostSparklineShape()
        #expect(shape.path(in: .zero).isEmpty)

        let rect = CGRect(x: 0, y: 0, width: 138, height: 28)
        let path = shape.path(in: rect)
        #expect(!path.isEmpty)
        let bounds = path.boundingRect
        #expect(bounds.minX >= rect.minX - 0.5)
        #expect(bounds.maxX <= rect.maxX + 0.5)
        #expect(bounds.minY >= rect.minY)
        #expect(bounds.maxY <= rect.maxY)
    }

    @Test("Small and medium placeholder widgets render exact Light and Dark ObserveUI tokens")
    func rendersSmallAndMediumWithExactTokens() throws {
        let outputDirectory = configuredOutputDirectory()
        for scheme in [ColorScheme.light, .dark] {
            try verifyAndExportScheme(scheme, outputDirectory: outputDirectory)
        }
    }

    private func verifyAndExportScheme(_ scheme: ColorScheme, outputDirectory: URL?) throws {
        let suffix = scheme == .dark ? "dark" : "light"
        let palette = ObserveColorPalette.resolved(for: scheme)

        let smallImage = try renderWidgetCard(size: .small, scheme: scheme, renderingMode: .fullColor)
        #expect(smallImage.width == 340 && smallImage.height == 340)
        try assertPixel(
            in: smallImage,
            point: CGPoint(x: 6, y: 6),
            matches: palette.surfaceCard,
            label: "small-\(suffix).surfaceCard"
        )
        try assertPixel(
            in: smallImage,
            point: CGPoint(x: Self.systemWidgetContentMargin + 4, y: Self.systemWidgetContentMargin + 4),
            matches: palette.accentSurface,
            label: "small-\(suffix).accentSurface"
        )

        let mediumImage = try renderWidgetCard(size: .medium, scheme: scheme, renderingMode: .fullColor)
        #expect(mediumImage.width == 728 && mediumImage.height == 340)
        try assertPixel(
            in: mediumImage,
            point: CGPoint(x: 6, y: 6),
            matches: palette.surfaceCard,
            label: "medium-\(suffix).surfaceCard"
        )
        try assertPixel(
            in: mediumImage,
            point: CGPoint(x: 16 + 140 + 16 + 10, y: 16 + 10),
            matches: palette.surfaceRecessed,
            label: "medium-\(suffix).surfaceRecessed"
        )

        if let outputDirectory {
            try exportWidgetPNGs(
                small: smallImage,
                medium: mediumImage,
                suffix: suffix,
                directory: outputDirectory
            )
        }
    }

    private func exportWidgetPNGs(
        small: CGImage,
        medium: CGImage,
        suffix: String,
        directory: URL
    ) throws {
        #if os(macOS)
            try ObserveTokenParityRenderer.writePNG(small, to: directory, filename: "S512-03-\(suffix).png")
            try ObserveTokenParityRenderer.writePNG(medium, to: directory, filename: "S512-04-\(suffix).png")
        #else
            try ObserveTokenParityRenderer.writePNG(small, to: directory, filename: "S512-01-\(suffix).png")
            try ObserveTokenParityRenderer.writePNG(medium, to: directory, filename: "S512-02-\(suffix).png")
        #endif
    }

    @Test("Accented and vibrant rendering modes drop the glyph tile fill")
    func accentedAndVibrantDropGlyphTileFill() throws {
        let darkPalette = ObserveColorPalette.dark

        for mode in [ObservePlaceholderWidgetRenderingMode.accented, .vibrant] {
            let image = try renderWidgetCard(size: .small, scheme: .dark, renderingMode: mode)
            #expect(image.width == 340 && image.height == 340)
            // With glyph tile fill dropped, the tile corner resolves to the card background.
            try assertPixel(
                in: image,
                point: CGPoint(x: Self.systemWidgetContentMargin + 3, y: Self.systemWidgetContentMargin + 3),
                matches: darkPalette.surfaceCard,
                label: "\(mode).droppedTileFill"
            )
        }

        if let outputDirectory = configuredOutputDirectory() {
            #if os(macOS)
                let vibrantShowcase = try renderMacVibrantAndAccentedShowcase()
                try ObserveTokenParityRenderer.writePNG(
                    vibrantShowcase,
                    to: outputDirectory,
                    filename: "S512-07-dark.png"
                )
            #else
                let galleryCard = try renderIOSGalleryPreviewCard()
                try ObserveTokenParityRenderer.writePNG(
                    galleryCard,
                    to: outputDirectory,
                    filename: "S512-05-light.png"
                )
            #endif
        }
    }

    private func renderWidgetCard(
        size: ObservePlaceholderWidgetSize,
        scheme: ColorScheme,
        renderingMode: ObservePlaceholderWidgetRenderingMode
    ) throws -> CGImage {
        let cardView = ObservePlaceholderWidgetContentView(
            size: size,
            renderingMode: renderingMode
        )
        .padding(Self.systemWidgetContentMargin)
        .frame(width: size.canvasSize.width, height: size.canvasSize.height)
        .background(ObserveColors.surfaceCard)
        .environment(\.colorScheme, scheme)
        .environment(\.dynamicTypeSize, .large)
        .environment(\.locale, Locale(identifier: "en_US_POSIX"))

        return try ObserveTokenParityRenderer.renderSRGBImage(cardView, size: size.canvasSize)
    }

    private func assertPixel(
        in image: CGImage,
        point: CGPoint,
        matches expected: ObserveRGBColor,
        label: String
    ) throws {
        let scale = ObserveTokenParityRenderer.renderScale
        let pixelX = Int((point.x * scale).rounded())
        let pixelY = Int((point.y * scale).rounded())
        let pixel = try ObserveTokenParityRenderer.srgbPixel(in: image, x: pixelX, y: pixelY)
        let expectedRed = Int((expected.red * 255.0).rounded())
        let expectedGreen = Int((expected.green * 255.0).rounded())
        let expectedBlue = Int((expected.blue * 255.0).rounded())

        #expect(
            abs(Int(pixel.red) - expectedRed) <= 1,
            "\(label) red \(pixel.red) != \(expectedRed) at (\(pixelX), \(pixelY))"
        )
        #expect(
            abs(Int(pixel.green) - expectedGreen) <= 1,
            "\(label) green \(pixel.green) != \(expectedGreen) at (\(pixelX), \(pixelY))"
        )
        #expect(
            abs(Int(pixel.blue) - expectedBlue) <= 1,
            "\(label) blue \(pixel.blue) != \(expectedBlue) at (\(pixelX), \(pixelY))"
        )
    }

    private func configuredOutputDirectory() -> URL? {
        guard let rawPath = ProcessInfo.processInfo.environment[Self.outputDirectoryKey] else {
            return nil
        }
        let trimmed = rawPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return nil
        }
        return URL(fileURLWithPath: trimmed, isDirectory: true)
    }
}

private struct ObserveAccentProofModifier: ViewModifier {
    let tintColor: Color?

    func body(content: Content) -> some View {
        if let tintColor {
            content.foregroundStyle(tintColor)
        } else {
            content
        }
    }
}

extension ObservePlaceholderWidgetTests {
    #if os(macOS)
        private func renderMacVibrantAndAccentedShowcase() throws -> CGImage {
            let canvasSize = CGSize(width: 612, height: 472)
            let showcase = ZStack {
                LinearGradient(
                    colors: [
                        Color(.sRGB, red: 0.08, green: 0.11, blue: 0.18, opacity: 1.0),
                        Color(.sRGB, red: 0.12, green: 0.13, blue: 0.17, opacity: 1.0),
                        Color(.sRGB, red: 0.07, green: 0.09, blue: 0.13, opacity: 1.0),
                    ],
                    startPoint: .topLeading,
                    endPoint: .bottomTrailing
                )

                VStack(alignment: .leading, spacing: 24) {
                    desktopModeRow(
                        label: "DESKTOP UNFOCUSED · .vibrant (widgetAccentable = primary)",
                        mode: .vibrant,
                        accentTint: nil
                    )
                    desktopModeRow(
                        label: "TINTED · .accented (widgetAccentable = glyph + title)",
                        mode: .accented,
                        accentTint: ObserveColorPalette.dark.accent.swiftUIColor
                    )
                }
                .padding(24)
            }
            .frame(width: canvasSize.width, height: canvasSize.height)
            .environment(\.colorScheme, .dark)
            .environment(\.locale, Locale(identifier: "en_US_POSIX"))

            return try ObserveTokenParityRenderer.renderSRGBImage(showcase, size: canvasSize)
        }

        private func desktopModeRow(
            label: String,
            mode: ObservePlaceholderWidgetRenderingMode,
            accentTint: Color?
        ) -> some View {
            VStack(alignment: .leading, spacing: 10) {
                Text(label)
                    .font(.system(size: 11, weight: .semibold))
                    .tracking(0.6)
                    .foregroundStyle(Color.white.opacity(0.62))

                HStack(spacing: 16) {
                    vibrantDesktopCard(size: .small, mode: mode, accentTint: accentTint)
                    vibrantDesktopCard(size: .medium, mode: mode, accentTint: accentTint)
                }
            }
        }

        private func vibrantDesktopCard(
            size: ObservePlaceholderWidgetSize,
            mode: ObservePlaceholderWidgetRenderingMode,
            accentTint: Color?
        ) -> some View {
            let cardShape = RoundedRectangle(cornerRadius: 22, style: .continuous)
            return ObservePlaceholderWidgetContentView(
                size: size,
                renderingMode: mode,
                accentModifier: ObserveAccentProofModifier(tintColor: accentTint)
            )
            .padding(Self.systemWidgetContentMargin)
            .frame(width: size.canvasSize.width, height: size.canvasSize.height)
            .background(cardShape.fill(Color.white.opacity(0.10)))
            .overlay(cardShape.strokeBorder(Color.white.opacity(0.16), lineWidth: 1))
        }
    #else
        private func renderIOSGalleryPreviewCard() throws -> CGImage {
            let canvasSize = CGSize(width: 440, height: 560)
            let galleryView = ZStack {
                Color(.sRGB, red: 0.95, green: 0.96, blue: 0.97, opacity: 1.0)
                VStack(spacing: 20) {
                    VStack(spacing: 6) {
                        Text(ObservePlaceholderWidgetDescriptor.displayName)
                            .font(.title2.weight(.bold))
                            .foregroundStyle(ObserveColors.textPrimary)
                        Text(ObservePlaceholderWidgetDescriptor.description)
                            .font(.subheadline)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .multilineTextAlignment(.center)
                            .padding(.horizontal, 24)
                    }

                    galleryWidgetPreview(size: .small)
                    galleryWidgetPreview(size: .medium)
                }
                .padding(.vertical, 28)
                .padding(.horizontal, 24)
            }
            .frame(width: canvasSize.width, height: canvasSize.height)
            .environment(\.colorScheme, .light)
            .environment(\.dynamicTypeSize, .large)
            .environment(\.locale, Locale(identifier: "en_US_POSIX"))

            return try ObserveTokenParityRenderer.renderInUIWindow(
                galleryView,
                size: canvasSize,
                colorScheme: .light
            )
        }

        private func galleryWidgetPreview(size: ObservePlaceholderWidgetSize) -> some View {
            let shape = RoundedRectangle(cornerRadius: 22, style: .continuous)
            return ObservePlaceholderWidgetContentView(size: size, renderingMode: .fullColor)
                .padding(Self.systemWidgetContentMargin)
                .frame(width: size.canvasSize.width, height: size.canvasSize.height)
                .background(shape.fill(ObserveColors.surfaceCard))
                .overlay(shape.strokeBorder(ObserveColors.borderSubtle, lineWidth: 1))
                .shadow(color: Color.black.opacity(0.08), radius: 12, x: 0, y: 6)
        }
    #endif
}
