// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI
import Testing

@testable import ObserveUI

@Suite("ObserveUI Token Parity & macOS Typography")
@MainActor
struct ObserveTokenParityTests {
    @Test("Typography tracking and resolved box-plot fonts satisfy platform floor")
    func typographyTrackingAndFloor() {
        #if os(macOS)
            #expect(ObserveTypography.sectionHeaderTracking == 0.6)
        #else
            #expect(ObserveTypography.sectionHeaderTracking == 0.9)
        #endif

        let labelFont = ObserveFontResolver.monospaced(
            ObserveBoxPlotTypography.labelStyle,
            dynamicTypeSize: .large
        )
        let countFont = ObserveFontResolver.semibold(
            ObserveBoxPlotTypography.countStyle,
            dynamicTypeSize: .large
        )
        #expect(labelFont.pointSize >= 10.0)
        #expect(countFont.pointSize >= 10.0)
        #expect(ObserveFontResolver.lineHeight(labelFont) >= 10.0)
        #expect(ObserveFontResolver.lineHeight(countFont) >= 10.0)
    }

    #if DEBUG
        @Test("Token parity gallery renders pixel-exact sRGB swatches and verification bands")
        func tokenParityGalleryRenderingAndPixelVerification() throws {
            let outputDirectory = ObserveTokenParityRenderer.configuredOutputDirectory()
            for scheme in [ColorScheme.light, .dark] {
                try verifyGallery(for: scheme, outputDirectory: outputDirectory)
            }
        }

        private func verifyGallery(for scheme: ColorScheme, outputDirectory: URL?) throws {
            let suffix = scheme == .dark ? "dark" : "light"
            let palette = ObserveColorPalette.resolved(for: scheme)
            let expectedWidth = Int(ObserveTokenParityGallery.canvasSize.width * ObserveTokenParityRenderer.renderScale)
            let expectedHeight = Int(
                ObserveTokenParityGallery.canvasSize.height * ObserveTokenParityRenderer.renderScale
            )

            #if os(macOS)
                try verifyMacOSGallery(
                    for: scheme,
                    suffix: suffix,
                    palette: palette,
                    expectedSize: (expectedWidth, expectedHeight),
                    outputDirectory: outputDirectory
                )
            #elseif canImport(UIKit)
                let simulatorImage = try ObserveTokenParityRenderer.renderInUIWindow(
                    ObserveTokenParityGallery()
                        .environment(\.colorScheme, scheme)
                        .environment(\.horizontalSizeClass, .regular)
                        .environment(\.dynamicTypeSize, .large)
                        .environment(\.locale, Locale(identifier: "en_US_POSIX")),
                    size: ObserveTokenParityGallery.canvasSize,
                    colorScheme: scheme
                )
                #expect(simulatorImage.width == expectedWidth && simulatorImage.height == expectedHeight)
                try assertKeySwatches(in: simulatorImage, palette: palette, prefix: "S509-05-\(suffix)")

                if let outputDirectory {
                    try ObserveTokenParityRenderer.writePNG(
                        simulatorImage,
                        to: outputDirectory,
                        filename: "S509-05-\(suffix).png"
                    )
                }
            #endif
        }

        #if os(macOS)
            private func verifyMacOSGallery(
                for scheme: ColorScheme,
                suffix: String,
                palette: ObserveColorPalette,
                expectedSize: (width: Int, height: Int),
                outputDirectory: URL?
            ) throws {
                let galleryImage = try ObserveTokenParityRenderer.renderSRGBImage(
                    ObserveTokenParityGallery()
                        .environment(\.colorScheme, scheme)
                        .environment(\.locale, Locale(identifier: "en_US_POSIX")),
                    size: ObserveTokenParityGallery.canvasSize
                )
                #expect(galleryImage.width == expectedSize.width && galleryImage.height == expectedSize.height)
                try assertKeySwatches(in: galleryImage, palette: palette, prefix: "S509-01-\(suffix)")

                let liveWindowImage = try ObserveTokenParityRenderer.renderInLiveNSWindow(
                    ObserveTokenParityGallery()
                        .environment(\.locale, Locale(identifier: "en_US_POSIX")),
                    size: ObserveTokenParityGallery.canvasSize,
                    appearanceName: scheme == .dark ? .darkAqua : .aqua
                )
                #expect(liveWindowImage.width == expectedSize.width && liveWindowImage.height == expectedSize.height)
                try assertKeySwatches(in: liveWindowImage, palette: palette, prefix: "S509-02-\(suffix)")

                let (boxPlotImage, severityImage) = try renderCloseUpBands(for: scheme)
                #expect(boxPlotImage.width == 1_280 && boxPlotImage.height == 480)
                #expect(severityImage.width == 1_280 && severityImage.height == 320)

                if let outputDirectory {
                    let exports = [
                        ("S509-01-\(suffix).png", galleryImage),
                        ("S509-02-\(suffix).png", liveWindowImage),
                        ("S509-03-\(suffix).png", boxPlotImage),
                        ("S509-04-\(suffix).png", severityImage),
                    ]
                    for (filename, image) in exports {
                        try ObserveTokenParityRenderer.writePNG(image, to: outputDirectory, filename: filename)
                    }
                }
            }
        #endif

        private func assertKeySwatches(
            in image: CGImage,
            palette: ObserveColorPalette,
            prefix: String
        ) throws {
            try ObserveTokenParityRenderer.assertSwatchPixel(
                in: image,
                column: 0,
                row: 0,
                matches: palette.backgroundPrimary,
                label: "\(prefix).backgroundPrimary"
            )
            try ObserveTokenParityRenderer.assertSwatchPixel(
                in: image,
                column: 3,
                row: 1,
                matches: palette.accent,
                label: "\(prefix).accent"
            )
            try ObserveTokenParityRenderer.assertSwatchPixel(
                in: image,
                column: 5,
                row: 1,
                matches: palette.severityCritical,
                label: "\(prefix).severityCritical"
            )
        }

        #if os(macOS)
            private func renderCloseUpBands(for scheme: ColorScheme) throws -> (CGImage, CGImage) {
                let boxPlotCloseUp = ObserveTokenParityBoxPlotBand()
                    .padding(
                        EdgeInsets(
                            top: ObserveSpacing.sm,
                            leading: ObserveSpacing.md,
                            bottom: ObserveSpacing.sm,
                            trailing: ObserveSpacing.md
                        )
                    )
                    .frame(width: 640, height: 240, alignment: .topLeading)
                    .background(ObserveColors.backgroundPrimary)
                    .environment(\.colorScheme, scheme)
                    .environment(\.locale, Locale(identifier: "en_US_POSIX"))
                let boxPlotImage = try ObserveTokenParityRenderer.renderSRGBImage(
                    boxPlotCloseUp,
                    size: CGSize(width: 640, height: 240)
                )

                let severityCloseUp = ObserveTokenParitySeverityBand()
                    .padding(.horizontal, ObserveSpacing.xs)
                    .padding(.vertical, ObserveSpacing.xs)
                    .frame(width: 640, height: 160, alignment: .topLeading)
                    .background(ObserveColors.backgroundPrimary)
                    .environment(\.colorScheme, scheme)
                    .environment(\.locale, Locale(identifier: "en_US_POSIX"))
                let severityImage = try ObserveTokenParityRenderer.renderSRGBImage(
                    severityCloseUp,
                    size: CGSize(width: 640, height: 160)
                )
                return (boxPlotImage, severityImage)
            }
        #endif
    #endif
}
