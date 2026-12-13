// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Immutable presentation model rendered by ``FunnelWidgetView``.
public struct FunnelWidgetPresentation: Sendable, Equatable {
    public let stages: [ObserveFunnelStage]
    public let layout: ObserveFunnelLayoutMode
    public let unit: String?
    public let endToEndConversionPercent: Double?
    public let endToEndConversionText: String?
    public let anomalyBanner: String?
    public let subtitle: String
    public let severity: ObserveSeverity
    public let accessibilitySummary: String

    public var hasAnomalies: Bool {
        anomalyBanner != nil
    }

    public init(
        stages: [ObserveFunnelStage],
        layout: ObserveFunnelLayoutMode,
        unit: String?,
        endToEndConversionPercent: Double?,
        endToEndConversionText: String?,
        anomalyBanner: String?,
        subtitle: String,
        severity: ObserveSeverity,
        accessibilitySummary: String
    ) {
        self.stages = stages
        self.layout = layout
        self.unit = unit
        self.endToEndConversionPercent = endToEndConversionPercent
        self.endToEndConversionText = endToEndConversionText
        self.anomalyBanner = anomalyBanner
        self.subtitle = subtitle
        self.severity = severity
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure, deterministic presentation builder computing ordered funnel counts, step conversion,
/// drop-off, overall conversion, bar normalization, and explicit fail-closed/anomaly flags.
public enum FunnelWidgetPresentationBuilder: Sendable {
    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan?,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<FunnelWidgetPresentation> {
        _ = (document, widgetPlan, resolvedWindow)
        guard case .funnel(let funnelData) = data else {
            return .dataError(title: "Invalid funnel data", message: "Unexpected payload for funnel widget.")
        }
        guard funnelData.stages.count >= 2 else {
            return .dataError(title: "Invalid funnel data", message: "Funnel widget requires at least 2 stages.")
        }
        if !widget.steps.isEmpty && funnelData.stages.count != widget.steps.count {
            return .dataError(
                title: "Invalid funnel data",
                message: "Funnel response stage count does not match configured stages."
            )
        }

        let extractedCounts: [Double?]
        switch extractValidatedStageCounts(from: funnelData.stages) {
        case .success(let counts):
            extractedCounts = counts
        case .failure(let message):
            return .dataError(title: "Invalid funnel data", message: message)
        }

        let presentCounts = extractedCounts.compactMap { $0 }
        guard !presentCounts.isEmpty else {
            return .empty(
                title: "No funnel data",
                subtitle: "No matching stage counts in this time range."
            )
        }

        let unit = funnelData.unit ?? widget.unit
        let stages = buildRenderedStages(
            stageResults: funnelData.stages,
            extractedCounts: extractedCounts,
            maxCount: presentCounts.max() ?? 0,
            unit: unit,
            locale: locale
        )
        return .loaded(
            makePresentation(widget: widget, funnelData: funnelData, stages: stages, unit: unit, locale: locale))
    }

    private static func makePresentation(
        widget: DashboardWidget,
        funnelData: DashboardFunnelWidgetData,
        stages: [ObserveFunnelStage],
        unit: String?,
        locale: Locale
    ) -> FunnelWidgetPresentation {
        let endToEndPercent = stages.last?.overallConversionPercent
        let endToEndText = endToEndPercent.map { ObserveFunnelFormatting.formatPercent($0, locale: locale) }
        let anomalyBanner = makeAnomalyBanner(for: stages)
        let severity: ObserveSeverity = anomalyBanner == nil ? .neutral : .warning
        let layout: ObserveFunnelLayoutMode = (funnelData.layout == .horizontal) ? .horizontal : .vertical
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let subtitle = makeSubtitle(stageCount: stages.count, endToEndText: endToEndText)
        let accessibilitySummary = ObserveFunnelAccessibilityModel(
            title: title,
            stages: stages,
            endToEndConversionText: endToEndText,
            anomalyBanner: anomalyBanner
        ).makeSummary()

        return FunnelWidgetPresentation(
            stages: stages,
            layout: layout,
            unit: unit,
            endToEndConversionPercent: endToEndPercent,
            endToEndConversionText: endToEndText,
            anomalyBanner: anomalyBanner,
            subtitle: subtitle,
            severity: severity,
            accessibilitySummary: accessibilitySummary
        )
    }

    private static func makeAnomalyBanner(for stages: [ObserveFunnelStage]) -> String? {
        let increasedCount = stages.filter { $0.anomalies.contains(.nonMonotonicIncrease) }.count
        let missingCount = stages.filter(\.isMissingData).count
        let hasZeroDenominator = stages.contains { $0.anomalies.contains(.zeroDenominator) }

        var parts: [String] = []
        if increasedCount > 0 {
            let word = increasedCount == 1 ? "stage" : "stages"
            parts.append("\(increasedCount) \(word) increased above the prior stage")
        }
        if missingCount > 0 {
            let word = missingCount == 1 ? "stage" : "stages"
            parts.append("\(missingCount) \(word) missing data")
        }
        if hasZeroDenominator {
            parts.append("zero baseline prevents percentage calculation")
        }
        guard !parts.isEmpty else {
            return nil
        }
        return parts.joined(separator: "; ") + "."
    }

    private static func makeSubtitle(stageCount: Int, endToEndText: String?) -> String {
        let stageWord = stageCount == 1 ? "stage" : "stages"
        if let endToEndText {
            return "\(stageCount) \(stageWord) · \(endToEndText) end-to-end"
        }
        return "\(stageCount) \(stageWord)"
    }
}
