// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import SwiftUI
import Testing

@testable import ObserveUI

extension ObserveBoxPlotChartTests {
    private struct Quartiles {
        let p25: Double
        let p50: Double
        let p75: Double
    }

    @Test("Non-negative domains clamp floor at zero across latency and non-negative units")
    func nonNegativeDomainClampsFloorAtZero() {
        let posix = Locale(identifier: "en_US_POSIX")
        let latencyModel = makeDomainTestModel(
            id: "checkout-api",
            label: "checkout-api",
            range: 14...812,
            quartiles: Quartiles(p25: 48, p50: 112, p75: 245),
            unit: .milliseconds
        )
        let latencyDomain = ObserveBoxPlotGeometry.xDomain(for: latencyModel)
        #expect(latencyDomain.lowerBound == 0)
        #expect(abs(latencyDomain.upperBound - 843.92) < 1e-6)

        let latencyTicks = ObserveBoxPlotGeometry.xTicks(for: latencyModel, maxTicks: 4)
        #expect(latencyTicks.allSatisfy { $0 >= 0 })
        #expect(latencyTicks.first == 0)
        #expect(
            ObserveDistributionHistogramGeometry.formatValueAxisTick(
                latencyTicks[0], unit: .milliseconds, locale: posix
            ) == "0 ms"
        )

        let elevatedModel = makeDomainTestModel(
            id: "auth",
            label: "POST /auth",
            range: 18...312,
            quartiles: Quartiles(p25: 34, p50: 48, p75: 66),
            unit: .milliseconds
        )
        #expect(abs(ObserveBoxPlotGeometry.xDomain(for: elevatedModel).lowerBound - 6.24) < 1e-6)

        for unit in [
            ObserveChartUnit.milliseconds, .seconds, .count, .bytes, .percent, .perSecond, .perMinute,
        ] {
            let model = makeDomainTestModel(
                id: "group",
                label: "group",
                range: 1...100,
                quartiles: Quartiles(p25: 10, p50: 25, p75: 60),
                unit: unit
            )
            #expect(ObserveBoxPlotGeometry.xDomain(for: model).lowerBound == 0)
            #expect(ObserveBoxPlotGeometry.xTicks(for: model, maxTicks: 4).allSatisfy { $0 >= 0 })
        }
    }

    @Test("Genuinely negative data preserves negative domain bounds and negative ticks")
    func negativeDataPreservesNegativeDomainBounds() {
        let negativeModel = makeDomainTestModel(
            id: "delta",
            label: "delta",
            range: -10...40,
            quartiles: Quartiles(p25: -2, p50: 5, p75: 18),
            unit: .custom("°C")
        )
        #expect(!ObserveBoxPlotGeometry.isNonNegative(negativeModel))
        let negativeDomain = ObserveBoxPlotGeometry.xDomain(for: negativeModel)
        #expect(abs(negativeDomain.lowerBound - (-12)) < 1e-6)
        #expect(abs(negativeDomain.upperBound - 42) < 1e-6)
        #expect((ObserveBoxPlotGeometry.xTicks(for: negativeModel, maxTicks: 4).first ?? 0) < 0)

        let negativeSingleton = makeDomainTestModel(
            id: "neg",
            label: "neg",
            range: -5...(-5),
            quartiles: Quartiles(p25: -5, p50: -5, p75: -5),
            unit: .custom("°C")
        )
        #expect(!ObserveBoxPlotGeometry.isNonNegative(negativeSingleton))
        let singletonDomain = ObserveBoxPlotGeometry.xDomain(for: negativeSingleton)
        #expect(singletonDomain.lowerBound == -6.25 && singletonDomain.upperBound == -3.75)

        let negativeGroupWithZeroDomain = ObserveBoxPlotModel(
            groups: negativeModel.groups,
            unit: .custom("°C"),
            valueDomain: 0...40,
            totalSampleCount: 100,
            formattedTotalSampleCount: "100",
            approximationLabel: "Approx. quartiles"
        )
        #expect(!ObserveBoxPlotGeometry.isNonNegative(negativeGroupWithZeroDomain))
        #expect(ObserveBoxPlotGeometry.xDomain(for: negativeGroupWithZeroDomain).lowerBound < 0)
    }

    @Test("Label column width fits short single-line labels tightly and matches labelMaxWidth when wrapping")
    func labelColumnWidthMatchesWrappingContract() {
        #expect(ObserveBoxPlotGeometry.labelColumnWidth(for: [], labelMaxWidth: 156, dynamicTypeSize: .large) == 0)

        let shortModel = makeDomainTestModel(
            id: "cart",
            label: "GET /cart",
            range: 36...158,
            quartiles: Quartiles(p25: 62, p50: 84, p75: 112),
            unit: .milliseconds
        )
        let shortWidth = ObserveBoxPlotGeometry.labelColumnWidth(
            for: shortModel.groups,
            labelMaxWidth: 156,
            dynamicTypeSize: .large
        )
        #expect(shortWidth > 40 && shortWidth < 156)

        let wrappedModel = makeDomainTestModel(
            id: "long",
            label: "payments · eu-west-1 · canary",
            range: 22...690,
            quartiles: Quartiles(p25: 65, p50: 148, p75: 310),
            unit: .milliseconds
        )
        let wrappedWidth = ObserveBoxPlotGeometry.labelColumnWidth(
            for: wrappedModel.groups,
            labelMaxWidth: 156,
            dynamicTypeSize: .large
        )
        #expect(wrappedWidth == 156)
    }

    private func makeDomainTestModel(
        id: String,
        label: String,
        range: ClosedRange<Double>,
        quartiles: Quartiles,
        unit: ObserveChartUnit
    ) -> ObserveBoxPlotModel {
        let group = ObserveBoxPlotGroup(
            id: id,
            label: label,
            sampleCount: 100,
            formattedSampleCount: "100",
            minValue: range.lowerBound,
            p25: quartiles.p25,
            p50: quartiles.p50,
            p75: quartiles.p75,
            maxValue: range.upperBound,
            formattedMin: "\(range.lowerBound)",
            formattedP25: "\(quartiles.p25)",
            formattedP50: "\(quartiles.p50)",
            formattedP75: "\(quartiles.p75)",
            formattedMax: "\(range.upperBound)"
        )
        return ObserveBoxPlotModel(
            groups: [group],
            unit: unit,
            valueDomain: range,
            totalSampleCount: 100,
            formattedTotalSampleCount: "100",
            approximationLabel: "Approx. quartiles (DDSketch ±1%)"
        )
    }
}
