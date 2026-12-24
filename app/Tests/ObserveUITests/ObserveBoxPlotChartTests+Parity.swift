// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import SwiftUI
import Testing

@testable import ObserveUI

#if canImport(UIKit)
    import UIKit
#endif

extension ObserveBoxPlotChartTests {
    @Test("Measured two-line label stack height matches SwiftUI rendered height within 1 pt")
    @MainActor
    func measuredStackHeightMatchesSwiftUIRenderingWithinOnePoint() throws {
        let group = ObserveBoxPlotGroup(
            id: "payments-canary",
            label: "payments · eu-west-1 · canary",
            sampleCount: 12_480,
            formattedSampleCount: "12,480",
            minValue: 22,
            p25: 65,
            p50: 148,
            p75: 310,
            maxValue: 690,
            formattedMin: "22 ms",
            formattedP25: "65 ms",
            formattedP50: "148 ms",
            formattedP75: "310 ms",
            formattedMax: "690 ms"
        )
        let labelMaxWidth: CGFloat = 156
        let dynamicTypeSize: DynamicTypeSize = .large
        let measured = ObserveBoxPlotGeometry.measuredGroupLabelStackHeight(
            for: group,
            labelMaxWidth: labelMaxWidth,
            dynamicTypeSize: dynamicTypeSize
        )

        let labelStack = makeRenderedLabelStack(for: group, maxWidth: labelMaxWidth, dynamicTypeSize: dynamicTypeSize)
        let fittedSize = ObserveUITestHost.sizeThatFits(
            labelStack,
            in: CGSize(width: labelMaxWidth, height: CGFloat.greatestFiniteMagnitude)
        )
        #expect(measured >= fittedSize.height, "measured=\(measured) fitted=\(fittedSize.height)")
        #expect(abs(measured - ceil(fittedSize.height)) <= 1.0, "measured=\(measured) fitted=\(fittedSize.height)")

        #if canImport(UIKit)
            let labelFont = ObserveFontResolver.monospaced(
                ObserveBoxPlotTypography.labelStyle,
                dynamicTypeSize: dynamicTypeSize
            )
            let formulaLineHeight = labelFont.ascender - labelFont.descender + labelFont.leading
            #expect(abs(formulaLineHeight - labelFont.lineHeight) <= 0.5)
        #elseif canImport(AppKit)
            let renderer = ImageRenderer(content: labelStack)
            renderer.scale = 2.0
            let cgImage = try #require(renderer.cgImage)
            let renderedHeight = CGFloat(cgImage.height) / renderer.scale
            #expect(abs(measured - renderedHeight) <= 1.0, "measured=\(measured) rendered=\(renderedHeight)")
        #endif
    }

    #if DEBUG
        private struct PixelRGB {
            let red: Int
            let green: Int
            let blue: Int

            init(_ color: ObserveRGBColor) {
                self.red = Int((color.red * 255.0).rounded())
                self.green = Int((color.green * 255.0).rounded())
                self.blue = Int((color.blue * 255.0).rounded())
            }
        }

        private struct SRGBBitmap {
            let width: Int
            let height: Int
            let pixels: [UInt8]
            let background: PixelRGB

            init(image: CGImage, background: PixelRGB) throws {
                let width = image.width
                let height = image.height
                let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
                var buffer = [UInt8](repeating: 0, count: width * height * 4)
                let context = try #require(
                    CGContext(
                        data: &buffer,
                        width: width,
                        height: height,
                        bitsPerComponent: 8,
                        bytesPerRow: width * 4,
                        space: colorSpace,
                        bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                    )
                )
                context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
                self.width = width
                self.height = height
                self.pixels = buffer
                self.background = background
            }

            func colorDistance(x: Int, y: Int) -> Int {
                let offset = (y * width + x) * 4
                return abs(Int(pixels[offset]) - background.red)
                    + abs(Int(pixels[offset + 1]) - background.green)
                    + abs(Int(pixels[offset + 2]) - background.blue)
            }

            func contiguousInkRowBands(
                xRange: Range<Int>,
                yRange: Range<Int>,
                threshold: Int,
                minimumGapPixels: Int
            ) -> [ClosedRange<Int>] {
                var activeRows: [Int] = []
                for y in yRange {
                    for x in xRange where colorDistance(x: x, y: y) > threshold {
                        activeRows.append(y)
                        break
                    }
                }
                guard let first = activeRows.first else {
                    return []
                }
                var bands: [ClosedRange<Int>] = []
                var bandStart = first
                var previous = first
                for row in activeRows.dropFirst() {
                    if row - previous > minimumGapPixels {
                        bands.append(bandStart...previous)
                        bandStart = row
                    }
                    previous = row
                }
                bands.append(bandStart...previous)
                return bands
            }

            func verticalInkSpan(
                xRange: ClosedRange<Int>,
                yRange: Range<Int>,
                threshold: Int
            ) -> ClosedRange<Int>? {
                var minY: Int?
                var maxY: Int?
                for y in yRange {
                    for x in xRange where colorDistance(x: x, y: y) > threshold {
                        minY = minY ?? y
                        maxY = y
                        break
                    }
                }
                guard let minY, let maxY else {
                    return nil
                }
                return minY...maxY
            }
        }

        @Test("Rendered box plot aligns IQR fill with outline and separates leading row labels without overlap")
        @MainActor
        func renderedBoxPlotAlignsBoxesAndSeparatesLeadingRowLabels() throws {
            let bitmap = try renderDarkBoxPlotBitmap()
            let scale = ObserveTokenParityRenderer.renderScale
            let plotRowsY = Int(22 * scale)..<Int(192 * scale)

            // Label column sits inside [24pt, 180pt]; plot area starts at x >= 188pt (8pt spacing).
            assertLeadingGutterClean(in: bitmap, yRange: plotRowsY, scale: scale)

            let labelBands = bitmap.contiguousInkRowBands(
                xRange: Int(24 * scale)..<Int(180 * scale),
                yRange: plotRowsY,
                threshold: 45,
                minimumGapPixels: Int(12 * scale)
            )
            #expect(labelBands.count == 3, "Expected 3 separated row label bands, got \(labelBands)")
            guard labelBands.count == 3 else {
                return
            }

            try assertRowMarksAligned(in: bitmap, labelBands: labelBands, plotRowsY: plotRowsY, scale: scale)
        }

        @MainActor
        private func renderDarkBoxPlotBitmap() throws -> SRGBBitmap {
            let size = CGSize(width: 640, height: 240)
            let boxPlotView = ObserveTokenParityBoxPlotBand()
                .padding(
                    EdgeInsets(
                        top: ObserveSpacing.sm,
                        leading: ObserveSpacing.md,
                        bottom: ObserveSpacing.sm,
                        trailing: ObserveSpacing.md
                    )
                )
                .frame(width: size.width, height: size.height, alignment: .topLeading)
                .background(ObserveColors.backgroundPrimary)
                .environment(\.colorScheme, .dark)
                .environment(\.locale, Locale(identifier: "en_US_POSIX"))

            let image: CGImage
            #if os(macOS)
                image = try ObserveTokenParityRenderer.renderSRGBImage(boxPlotView, size: size)
            #elseif canImport(UIKit)
                image = try ObserveTokenParityRenderer.renderInUIWindow(
                    boxPlotView
                        .environment(\.horizontalSizeClass, .regular)
                        .environment(\.dynamicTypeSize, .large),
                    size: size,
                    colorScheme: .dark
                )
            #endif
            return try SRGBBitmap(image: image, background: PixelRGB(ObserveColorPalette.dark.surfaceCard))
        }

        private func assertLeadingGutterClean(in bitmap: SRGBBitmap, yRange: Range<Int>, scale: CGFloat) {
            let gutterXRange = Int(181 * scale)..<Int(186 * scale)
            var gutterInkPixels = 0
            for y in yRange {
                for x in gutterXRange where bitmap.colorDistance(x: x, y: y) > 30 {
                    gutterInkPixels += 1
                }
            }
            #expect(gutterInkPixels == 0, "Expected clean leading-column gutter, found \(gutterInkPixels) ink pixels")
        }

        private func assertRowMarksAligned(
            in bitmap: SRGBBitmap,
            labelBands: [ClosedRange<Int>],
            plotRowsY: Range<Int>,
            scale: CGFloat
        ) throws {
            let plotMarksXRange = Int(192 * scale)...Int(610 * scale)
            for rowIndex in 0..<labelBands.count {
                let band = labelBands[rowIndex]
                let labelCenterPt = CGFloat(band.lowerBound + band.upperBound) / (2.0 * scale)
                let rowTop =
                    rowIndex == 0
                    ? plotRowsY.lowerBound
                    : (labelBands[rowIndex - 1].upperBound + band.lowerBound) / 2
                let rowBottom =
                    rowIndex == labelBands.count - 1
                    ? plotRowsY.upperBound
                    : (band.upperBound + labelBands[rowIndex + 1].lowerBound) / 2
                let markSpan = bitmap.verticalInkSpan(
                    xRange: plotMarksXRange,
                    yRange: rowTop..<rowBottom,
                    threshold: 35
                )
                let resolvedSpan = try #require(markSpan, "Missing box plot marks in row \(rowIndex)")
                let markHeightPt = CGFloat(resolvedSpan.upperBound - resolvedSpan.lowerBound + 1) / scale
                let markCenterPt = CGFloat(resolvedSpan.lowerBound + resolvedSpan.upperBound) / (2.0 * scale)

                #expect(
                    markHeightPt >= 16.0 && markHeightPt <= 21.0,
                    "Row \(rowIndex) mark height \(markHeightPt)pt indicates misaligned fill/outline"
                )
                #expect(
                    abs(labelCenterPt - markCenterPt) <= 3.5,
                    "Row \(rowIndex) label center \(labelCenterPt)pt drifted from mark center \(markCenterPt)pt"
                )
            }
        }
    #endif

    @MainActor
    private func makeRenderedLabelStack(
        for group: ObserveBoxPlotGroup,
        maxWidth: CGFloat,
        dynamicTypeSize: DynamicTypeSize
    ) -> some View {
        VStack(alignment: .trailing, spacing: ObserveBoxPlotGeometry.groupLabelStackSpacing) {
            Text(group.label)
                .font(ObserveBoxPlotTypography.labelFont)
                .multilineTextAlignment(.trailing)
                .fixedSize(horizontal: false, vertical: true)

            Text(ObserveBoxPlotGeometry.sampleCountCaption(for: group))
                .font(ObserveBoxPlotTypography.countFont)
                .multilineTextAlignment(.trailing)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(width: maxWidth, alignment: .trailing)
        .environment(\.dynamicTypeSize, dynamicTypeSize)
    }
}
