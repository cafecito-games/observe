// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension GeoMapWidgetPresentationBuilder {
    internal struct JoinFailure: Error, Sendable {
        let title: String
        let message: String
    }

    internal struct JoinedRegions: Sendable {
        let matches: [(boundary: ObserveGeoMapBoundaryRegion, candidate: RegionCandidate)]
        let unmapped: [ObserveGeoMapUnmappedEntry]
    }

    internal static func joinCandidates(
        input: FinalizeInput,
        catalog: ObserveGeoMapBoundaryCatalog,
        scopeCatalog: ObserveGeoMapScopeCatalog,
        scope: DashboardGeoMapScope
    ) -> Result<JoinedRegions, JoinFailure> {
        var matchedByCode: [String: (boundary: ObserveGeoMapBoundaryRegion, candidate: RegionCandidate)] = [:]
        var unmappedEntries: [ObserveGeoMapUnmappedEntry] = []

        for candidate in input.candidates {
            let normalized = normalizeRegionCode(candidate.rawLabelValue, for: scope)
            if let boundary = scopeCatalog.region(forCode: normalized) {
                if let existing = matchedByCode[boundary.code] {
                    let message =
                        "Multiple series normalized to '\(boundary.code)' "
                        + "('\(existing.candidate.rawLabelValue)' and '\(candidate.rawLabelValue)')."
                    return .failure(JoinFailure(title: "Ambiguous region codes", message: message))
                }
                matchedByCode[boundary.code] = (boundary, candidate)
            } else {
                let reason = classifyUnmappedReason(normalized: normalized, scope: scope, catalog: catalog)
                let formatted = MetricWidgetDataExtractor.formatMetricValue(
                    candidate.value,
                    unit: input.formatterUnit,
                    locale: input.context.locale
                )
                unmappedEntries.append(
                    ObserveGeoMapUnmappedEntry(
                        id: "\(candidate.id):\(normalized)",
                        rawLabel: candidate.rawLabelValue,
                        normalizedCode: normalized,
                        value: candidate.value,
                        formattedValue: formatted,
                        reason: reason
                    )
                )
            }
        }

        let sortedMatches = matchedByCode.values.sorted { lhs, rhs in
            if lhs.candidate.value != rhs.candidate.value { return lhs.candidate.value > rhs.candidate.value }
            if lhs.boundary.name != rhs.boundary.name { return lhs.boundary.name < rhs.boundary.name }
            return lhs.boundary.code < rhs.boundary.code
        }
        let sortedUnmapped = unmappedEntries.sorted { lhs, rhs in
            if lhs.value != rhs.value { return lhs.value > rhs.value }
            if lhs.rawLabel != rhs.rawLabel { return lhs.rawLabel < rhs.rawLabel }
            return lhs.id < rhs.id
        }
        return .success(JoinedRegions(matches: sortedMatches, unmapped: sortedUnmapped))
    }

    internal static func assembleLoadedPresentation(
        input: FinalizeInput,
        joined: JoinedRegions,
        scope: DashboardGeoMapScope,
        scopeCatalog: ObserveGeoMapScopeCatalog
    ) -> MetricWidgetOutcome<GeoMapWidgetPresentation> {
        let styled = buildStyledRegionsAndLegend(
            matches: joined.matches,
            colourBy: input.context.config.colourBy,
            formatterUnit: input.formatterUnit,
            locale: input.context.locale
        )
        let rowLimit = input.context.config.top ?? Self.defaultVisibleRankedRowLimit
        let mapModel = ObserveGeoMapModel(
            title: DashboardWidgetDisplayTitle.resolve(for: input.context.widget),
            scope: scope,
            scopeCatalog: scopeCatalog,
            regionDimension: input.context.regionDimension,
            mappedRegions: styled.regions,
            visibleRankedRegions: Array(styled.regions.prefix(rowLimit)),
            unmappedEntries: joined.unmapped,
            legend: styled.legend,
            unit: input.chartUnit,
            canDrillDown: input.supportsRegionDrilldown
        )
        let summary = ObserveGeoMapAccessibilityModel(model: mapModel).makeSummary()
        let subtitle = MetricWidgetDataExtractor.metadataSubtitle(
            aggregation: input.context.config.aggregation,
            groupBy: input.context.config.groupBy,
            top: nil
        )
        return .loaded(
            GeoMapWidgetPresentation(
                mapModel: mapModel,
                subtitle: subtitle,
                severity: styled.severity,
                accessibilitySummary: summary,
                supportsRegionDrilldown: input.supportsRegionDrilldown
            )
        )
    }

    internal static func buildStyledRegionsAndLegend(
        matches: [(boundary: ObserveGeoMapBoundaryRegion, candidate: RegionCandidate)],
        colourBy: DashboardColourThresholds?,
        formatterUnit: String?,
        locale: Locale
    ) -> StyledMapResult {
        if let colourBy {
            return buildSeverityStyledRegions(
                matches: matches, colourBy: colourBy, formatterUnit: formatterUnit, locale: locale
            )
        }
        return buildSequentialStyledRegions(matches: matches, formatterUnit: formatterUnit, locale: locale)
    }

    private static func buildSeverityStyledRegions(
        matches: [(boundary: ObserveGeoMapBoundaryRegion, candidate: RegionCandidate)],
        colourBy: DashboardColourThresholds,
        formatterUnit: String?,
        locale: Locale
    ) -> StyledMapResult {
        var highestSeverity: ObserveSeverity = .neutral
        let totalMapped = matches.count
        let mappedRegions = matches.enumerated().map { index, item in
            let severity = MetricWidgetResolvedConfig.evaluateSeverity(
                item.candidate.value, thresholds: colourBy
            )
            highestSeverity = MetricWidgetResolvedConfig.highestSeverity(highestSeverity, severity)
            let formatted = MetricWidgetDataExtractor.formatMetricValue(
                item.candidate.value, unit: formatterUnit, locale: locale)
            return ObserveGeoMapMappedRegion(
                code: item.boundary.code, name: item.boundary.name, rawLabelValue: item.candidate.rawLabelValue,
                value: item.candidate.value, formattedValue: formatted, rank: index + 1,
                totalMappedCount: totalMapped, fillStyle: .severity(severity)
            )
        }
        let legend = makeSeverityLegend(colourBy: colourBy, formatterUnit: formatterUnit, locale: locale)
        return StyledMapResult(regions: mappedRegions, legend: legend, severity: highestSeverity)
    }

    private static func buildSequentialStyledRegions(
        matches: [(boundary: ObserveGeoMapBoundaryRegion, candidate: RegionCandidate)],
        formatterUnit: String?,
        locale: Locale
    ) -> StyledMapResult {
        let totalMapped = matches.count
        let values = matches.map(\.candidate.value)
        let minValue = values.min() ?? 0
        let maxValue = values.max() ?? 0
        let span = maxValue - minValue

        let mappedRegions = matches.enumerated().map { index, item in
            let intensity =
                span > 0 ? (item.candidate.value - minValue) / span : (item.candidate.value == 0 ? 0.0 : 0.5)
            let tier = ObserveHeatmapIntensityTier.from(normalizedIntensity: intensity)
            let formatted = MetricWidgetDataExtractor.formatMetricValue(
                item.candidate.value, unit: formatterUnit, locale: locale)
            return ObserveGeoMapMappedRegion(
                code: item.boundary.code, name: item.boundary.name, rawLabelValue: item.candidate.rawLabelValue,
                value: item.candidate.value, formattedValue: formatted, rank: index + 1,
                totalMappedCount: totalMapped, fillStyle: .sequential(tier)
            )
        }

        let legend: ObserveGeoMapLegend
        if matches.isEmpty {
            legend = ObserveGeoMapLegend(
                mode: .sequential(minLabel: "—", maxLabel: "—"),
                accessibilitySummary: "Legend: no mapped values; shaded grey indicates no data"
            )
        } else {
            let minLabel = MetricWidgetDataExtractor.formatMetricValue(minValue, unit: formatterUnit, locale: locale)
            let maxLabel = MetricWidgetDataExtractor.formatMetricValue(maxValue, unit: formatterUnit, locale: locale)
            legend = ObserveGeoMapLegend(
                mode: .sequential(minLabel: minLabel, maxLabel: maxLabel),
                accessibilitySummary: "Scale from \(minLabel) to \(maxLabel); neutral fill indicates no data"
            )
        }
        return StyledMapResult(regions: mappedRegions, legend: legend, severity: .neutral)
    }

    private static func makeSeverityLegend(
        colourBy: DashboardColourThresholds,
        formatterUnit: String?,
        locale: Locale
    ) -> ObserveGeoMapLegend {
        var bands: [ObserveGeoMapLegendBand] = [
            ObserveGeoMapLegendBand(
                id: "healthy",
                label: "Healthy",
                severity: .healthy,
                indicatorGlyph: ObserveGeoMapFillStyle.severity(.healthy).indicatorGlyph
            )
        ]

        let warnLabel = thresholdBandLabel(
            above: colourBy.warnAbove, below: colourBy.warnBelow, prefix: "Warn",
            formatterUnit: formatterUnit, locale: locale
        )
        if let warnLabel {
            bands.append(
                ObserveGeoMapLegendBand(
                    id: "warning", label: warnLabel, severity: .warning,
                    indicatorGlyph: ObserveGeoMapFillStyle.severity(.warning).indicatorGlyph
                )
            )
        }

        let criticalLabel = thresholdBandLabel(
            above: colourBy.criticalAbove, below: colourBy.criticalBelow, prefix: "Critical",
            formatterUnit: formatterUnit, locale: locale
        )
        if let criticalLabel {
            bands.append(
                ObserveGeoMapLegendBand(
                    id: "critical", label: criticalLabel, severity: .critical,
                    indicatorGlyph: ObserveGeoMapFillStyle.severity(.critical).indicatorGlyph
                )
            )
        }

        let summary = bands.map(\.label).joined(separator: ", ") + "; neutral fill indicates no data"
        return ObserveGeoMapLegend(mode: .severity(bands: bands), accessibilitySummary: summary)
    }

    private static func thresholdBandLabel(
        above: Double?,
        below: Double?,
        prefix: String,
        formatterUnit: String?,
        locale: Locale
    ) -> String? {
        var parts: [String] = []
        if let above, above.isFinite {
            parts.append("≥ \(MetricWidgetDataExtractor.formatMetricValue(above, unit: formatterUnit, locale: locale))")
        }
        if let below, below.isFinite {
            parts.append("≤ \(MetricWidgetDataExtractor.formatMetricValue(below, unit: formatterUnit, locale: locale))")
        }
        return parts.isEmpty ? nil : "\(prefix) \(parts.joined(separator: " / "))"
    }

    internal static func classifyUnmappedReason(
        normalized: String,
        scope: DashboardGeoMapScope,
        catalog: ObserveGeoMapBoundaryCatalog
    ) -> ObserveGeoMapUnmappedReason {
        if normalized.isEmpty { return .blankLabel }
        switch scope {
        case .world:
            return isTwoASCIIUpperLetters(normalized) ? .unknownCode : .invalidFormat
        case .europe:
            if catalog.containsWorldCountryCode(normalized) { return .outsideScope }
            return isTwoASCIIUpperLetters(normalized) ? .unknownCode : .invalidFormat
        case .usStates:
            let hasUSPrefix = normalized.hasPrefix("US-") && normalized.count == 5
            if hasUSPrefix && isTwoASCIIUpperLetters(String(normalized.dropFirst(3))) {
                return .unknownCode
            }
            return .invalidFormat
        }
    }

    private static func isTwoASCIIUpperLetters(_ value: String) -> Bool {
        let bytes = Array(value.utf8)
        return bytes.count == 2 && bytes.allSatisfy { $0 >= 65 && $0 <= 90 }
    }

    internal static func trimASCIIWhitespace(_ value: String) -> String {
        let bytes = Array(value.utf8)
        var start = 0
        var end = bytes.count
        while start < end && isASCIIWhitespace(bytes[start]) { start += 1 }
        while end > start && isASCIIWhitespace(bytes[end - 1]) { end -= 1 }
        return String(bytes: bytes[start..<end], encoding: .utf8) ?? ""
    }

    private static func isASCIIWhitespace(_ byte: UInt8) -> Bool {
        byte == 0x20 || byte == 0x09 || byte == 0x0A || byte == 0x0D
    }

    internal static func uppercaseASCII(_ value: String) -> String {
        let mapped = value.utf8.map { byte -> UInt8 in
            (byte >= 97 && byte <= 122) ? (byte - 32) : byte
        }
        return String(bytes: mapped, encoding: .utf8) ?? value
    }
}
