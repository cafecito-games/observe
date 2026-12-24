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
