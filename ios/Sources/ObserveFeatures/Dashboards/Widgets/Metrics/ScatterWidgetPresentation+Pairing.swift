// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension ScatterWidgetPresentationBuilder {
    private struct MatchedPair: Sendable {
        let key: PairKey
        let groupID: String
        let groupLabel: String
        let dimensions: [String: String]
        let timestamp: Date
        let xValue: Double
        let yValue: Double
    }

    private struct JoinResult: Sendable {
        let matchedPairs: [MatchedPair]
        let unpairedXCount: Int
        let unpairedYCount: Int
    }

    internal static func assembleScatterOutcome(
        widget: DashboardWidget,
        indexedX: [PairKey: IndexedAxisSample],
        indexedY: [PairKey: IndexedAxisSample],
        axesMeta: ResolvedAxesMeta
    ) -> MetricWidgetOutcome<ScatterWidgetPresentationModel> {
        let join = innerJoin(indexedX: indexedX, indexedY: indexedY)
        guard !join.matchedPairs.isEmpty else {
            return makeEmptyOutcome(join: join, axesMeta: axesMeta)
        }

        let retained = capAndSortPairs(join.matchedPairs, maxPoints: axesMeta.effectiveMaxPoints)
        let cappedCount = max(0, join.matchedPairs.count - retained.count)
        let groups = buildGroups(from: retained)
        let plottedPoints = retained.map { pair in
            ObserveScatterPoint(
                id: "\(pair.groupID)#\(pair.key.timestampMillis)",
                groupID: pair.groupID,
                groupLabel: pair.groupLabel,
                dimensions: pair.dimensions,
                timestamp: pair.timestamp,
                xValue: pair.xValue,
                yValue: pair.yValue
            )
        }

        let notice = formatDroppedPairsNotice(
            retainedCount: plottedPoints.count,
            totalMatched: join.matchedPairs.count,
            cappedCount: cappedCount,
            unpairedXCount: join.unpairedXCount,
            unpairedYCount: join.unpairedYCount
        )

        let chartModel = ObserveScatterModel(
            points: plottedPoints,
            groups: groups,
            xAxisTitle: axesMeta.xAxisTitle,
            yAxisTitle: axesMeta.yAxisTitle,
            xUnit: axesMeta.xUnit,
            yUnit: axesMeta.yUnit,
            totalMatchedPairCount: join.matchedPairs.count,
            cappedPairCount: cappedCount,
            unpairedXCount: join.unpairedXCount,
            unpairedYCount: join.unpairedYCount,
            droppedPairsNotice: notice,
            effectiveMaxPoints: axesMeta.effectiveMaxPoints
        )

        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let accessibilitySummary = ObserveScatterAccessibilityModel(title: title, scatter: chartModel).makeSummary()
        let subtitle = "\(axesMeta.xAxisTitle) vs \(axesMeta.yAxisTitle) · \(plottedPoints.count) pts"

        return .loaded(
            ScatterWidgetPresentationModel(
                chartModel: chartModel,
                subtitle: subtitle,
                accessibilitySummary: accessibilitySummary
            )
        )
    }

    private static func innerJoin(
        indexedX: [PairKey: IndexedAxisSample],
        indexedY: [PairKey: IndexedAxisSample]
    ) -> JoinResult {
        var matchedPairs: [MatchedPair] = []
        matchedPairs.reserveCapacity(min(indexedX.count, indexedY.count))

        var unpairedXCount = 0
        for (key, xSample) in indexedX {
            guard let ySample = indexedY[key] else {
                unpairedXCount += 1
                continue
            }
            matchedPairs.append(
                MatchedPair(
                    key: key,
                    groupID: canonicalGroupID(from: key.groupKey),
                    groupLabel: displayGroupLabel(from: key.groupKey),
                    dimensions: xSample.labels,
                    timestamp: xSample.timestamp,
                    xValue: xSample.value,
                    yValue: ySample.value
                )
            )
        }

        return JoinResult(
            matchedPairs: matchedPairs,
            unpairedXCount: unpairedXCount,
            unpairedYCount: indexedY.count - matchedPairs.count
        )
    }

    private static func makeEmptyOutcome(
        join: JoinResult,
        axesMeta: ResolvedAxesMeta
    ) -> MetricWidgetOutcome<ScatterWidgetPresentationModel> {
        let subtitle: String
        if join.unpairedXCount + join.unpairedYCount > 0 {
            subtitle =
                "No matching (timestamp, group) buckets between \(axesMeta.xAxisTitle) and \(axesMeta.yAxisTitle) "
                + "(\(join.unpairedXCount) X-only, \(join.unpairedYCount) Y-only)."
        } else {
            subtitle = "No data points returned for \(axesMeta.xAxisTitle) and \(axesMeta.yAxisTitle)."
        }
        return .empty(title: "No paired points", subtitle: subtitle)
    }

    private static func capAndSortPairs(
        _ matchedPairs: [MatchedPair],
        maxPoints: Int
    ) -> [MatchedPair] {
        let newestFirst = matchedPairs.sorted { lhs, rhs in
            if lhs.key.timestampMillis != rhs.key.timestampMillis {
                return lhs.key.timestampMillis > rhs.key.timestampMillis
            }
            return compareGroupKeys(lhs.key.groupKey, rhs.key.groupKey)
        }
        let retained = Array(newestFirst.prefix(maxPoints))
        return retained.sorted { lhs, rhs in
            if lhs.groupLabel != rhs.groupLabel {
                return lhs.groupLabel < rhs.groupLabel
            }
            if lhs.key.groupKey != rhs.key.groupKey {
                return compareGroupKeys(lhs.key.groupKey, rhs.key.groupKey)
            }
            return lhs.key.timestampMillis < rhs.key.timestampMillis
        }
    }

    private static func buildGroups(from sortedPoints: [MatchedPair]) -> [ObserveScatterGroup] {
        var countsByGroupID: [String: Int] = [:]
        var orderedGroupMeta: [(id: String, label: String)] = []
        var seenIDs: Set<String> = []

        for pair in sortedPoints {
            countsByGroupID[pair.groupID, default: 0] += 1
            if seenIDs.insert(pair.groupID).inserted {
                orderedGroupMeta.append((id: pair.groupID, label: pair.groupLabel))
            }
        }

        return orderedGroupMeta.enumerated().map { index, meta in
            ObserveScatterGroup(
                id: meta.id,
                label: meta.label,
                colorIndex: index,
                symbol: ObserveScatterSymbol.symbol(at: index),
                pointCount: countsByGroupID[meta.id] ?? 0
            )
        }
    }

    private static func formatDroppedPairsNotice(
        retainedCount: Int,
        totalMatched: Int,
        cappedCount: Int,
        unpairedXCount: Int,
        unpairedYCount: Int
    ) -> String? {
        let unpairedTotal = unpairedXCount + unpairedYCount
        if cappedCount == 0 && unpairedTotal == 0 {
            return nil
        }

        var segments: [String] = []
        if cappedCount > 0 {
            segments.append("Showing newest \(retainedCount) of \(totalMatched) pairs (\(cappedCount) capped)")
        }
        if unpairedTotal > 0 {
            let bucketWord = unpairedTotal == 1 ? "bucket" : "buckets"
            segments.append(
                "\(unpairedTotal) unpaired \(bucketWord) excluded (\(unpairedXCount) X-only, \(unpairedYCount) Y-only)"
            )
        }
        return segments.joined(separator: " · ")
    }

    internal static func canonicalGroupID(from filters: [DashboardCanonicalFilter]) -> String {
        if filters.isEmpty {
            return "0:"
        }
        return filters.map { filter in
            "\(filter.key.utf8.count):\(filter.key)=\(filter.value.utf8.count):\(filter.value)"
        }.joined(separator: ";")
    }

    internal static func displayGroupLabel(from filters: [DashboardCanonicalFilter]) -> String {
        if filters.isEmpty {
            return "All"
        }
        if filters.count == 1 {
            return "\(filters[0].key)=\(filters[0].value)"
        }
        return filters.map { "\($0.key)=\($0.value)" }.joined(separator: ", ")
    }

    internal static func compareGroupKeys(
        _ lhs: [DashboardCanonicalFilter],
        _ rhs: [DashboardCanonicalFilter]
    ) -> Bool {
        let count = min(lhs.count, rhs.count)
        for index in 0..<count where lhs[index] != rhs[index] {
            return lhs[index] < rhs[index]
        }
        return lhs.count < rhs.count
    }
}
