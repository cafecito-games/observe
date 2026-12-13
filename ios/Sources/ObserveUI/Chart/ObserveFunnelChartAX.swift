// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveFunnelChart`` for VoiceOver and Audio Graphs.
public struct ObserveFunnelAccessibilityModel: Sendable, Hashable {
    public let title: String
    public let stages: [ObserveFunnelStage]
    public let endToEndConversionText: String?
    public let anomalyBanner: String?

    public init(
        title: String,
        stages: [ObserveFunnelStage],
        endToEndConversionText: String? = nil,
        anomalyBanner: String? = nil
    ) {
        self.title = title
        self.stages = stages
        self.endToEndConversionText = endToEndConversionText
        self.anomalyBanner = anomalyBanner
    }

    /// Card-level VoiceOver summary announcing stage count, end-to-end conversion, and any anomaly summary.
    public func makeSummary() -> String {
        guard !stages.isEmpty else {
            return "\(title), no funnel stage data available."
        }
        let stageWord = stages.count == 1 ? "stage" : "stages"
        var parts = ["\(title), \(stages.count) \(stageWord)"]
        if let endToEndConversionText {
            parts.append("end-to-end conversion \(endToEndConversionText)")
        } else {
            parts.append("end-to-end conversion unavailable")
        }
        if let anomalyBanner, !anomalyBanner.isEmpty {
            parts.append("warning: \(anomalyBanner)")
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Builds an ``AXChartDescriptor`` exposing ordered funnel stages to iOS Audio Graphs.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let categories = stages.map(\.label)
        let xAxis = AXCategoricalDataAxisDescriptor(
            title: "Stage",
            categoryOrder: categories.isEmpty ? ["Stage"] : categories
        )
        let presentCounts = stages.compactMap(\.count).filter(\.isFinite)
        let maxCount = max(presentCounts.max() ?? 1.0, 1.0)
        let yAxis = AXNumericDataAxisDescriptor(
            title: "Count",
            range: 0...maxCount,
            gridlinePositions: []
        ) { value in
            ObserveFunnelFormatting.formatNumber(value)
        }

        let dataPoints = stages.compactMap { stage -> AXDataPoint? in
            guard let count = stage.count, count.isFinite else {
                return nil
            }
            return AXDataPoint(
                x: stage.label,
                y: count,
                label: "\(stage.accessibilityLabel): \(stage.accessibilityValue)"
            )
        }
        let series = AXDataSeriesDescriptor(
            name: title,
            isContinuous: false,
            dataPoints: dataPoints
        )

        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: [series]
        )
    }
}

internal struct ObserveFunnelAXBridge: AXChartDescriptorRepresentable {
    let model: ObserveFunnelAccessibilityModel

    func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
