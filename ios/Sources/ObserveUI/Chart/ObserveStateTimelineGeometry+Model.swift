// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension ObserveStateTimelineGeometry {
    private struct BoundedRowSelection {
        let keptRows: [ObserveStateTimelineRow]
        let keptIntervalCount: Int
        let truncatedByIntervals: Bool
    }

    /// Builds a deterministically bounded ``ObserveStateTimelineModel`` across ordered series rows.
    public static func buildModel(
        seriesRows: [SeriesInput],
        window: ClosedRange<Date>,
        step: TimeInterval,
        mappings: [ObserveStateTimelineMappingRule],
        maxRows: Int = ObserveStateTimelineModel.defaultMaxRows,
        maxIntervals: Int = ObserveStateTimelineModel.defaultMaxIntervals,
        unitLabel: String? = nil,
        formatValue: ((Double) -> String)? = nil
    ) throws(BuildError) -> ObserveStateTimelineModel {
        let effectiveMaxRows = max(1, maxRows)
        let effectiveMaxIntervals = max(1, maxIntervals)
        let (candidateRows, totalIntervalCount) = try buildCandidateRows(
            seriesRows: seriesRows,
            window: window,
            step: step,
            mappings: mappings,
            maxRows: effectiveMaxRows,
            formatValue: formatValue
        )
        let bounded = applyIntervalCap(candidateRows: candidateRows, maxIntervals: effectiveMaxIntervals)
        let truncatedByRows = seriesRows.count > effectiveMaxRows
        let notice = makeTruncationNotice(
            keptRowCount: bounded.keptRows.count,
            totalRowCount: seriesRows.count,
            keptIntervalCount: bounded.keptIntervalCount,
            totalIntervalCount: totalIntervalCount,
            wasTruncated: truncatedByRows || bounded.truncatedByIntervals,
            maxIntervals: effectiveMaxIntervals
        )
        return ObserveStateTimelineModel(
            rows: bounded.keptRows,
            legendItems: buildLegendItems(mappings: mappings, rows: bounded.keptRows),
            timeDomain: window,
            step: step,
            totalRowCount: seriesRows.count,
            totalIntervalCount: totalIntervalCount,
            wasTruncated: truncatedByRows || bounded.truncatedByIntervals,
            truncationNotice: notice,
            unitLabel: unitLabel
        )
    }

    /// Formats a non-negative duration cleanly for selection readouts and VoiceOver.
    public static func formatDuration(_ duration: TimeInterval) -> String {
        guard duration.isFinite, duration > 0 else {
            return "0s"
        }
        if duration < 1 {
            let milliseconds = Int((duration * 1_000).rounded())
            return "\(max(1, milliseconds))ms"
        }
        let totalSeconds = Int(duration.rounded())
        let days = totalSeconds / 86_400
        let hours = (totalSeconds % 86_400) / 3_600
        let minutes = (totalSeconds % 3_600) / 60
        let seconds = totalSeconds % 60

        var parts: [String] = []
        if days > 0 { parts.append("\(days)d") }
        if hours > 0 { parts.append("\(hours)h") }
        if minutes > 0 { parts.append("\(minutes)m") }
        if seconds > 0 || parts.isEmpty { parts.append("\(seconds)s") }
        return parts.joined(separator: " ")
    }

    /// Formats a finite numeric value concisely without trailing `.0` noise.
    public static func formatRawNumber(_ value: Double) -> String {
        let normalized = normalizeZero(value)
        if normalized.rounded() == normalized, abs(normalized) < 1e15 {
            return String(format: "%.0f", locale: Locale(identifier: "en_US_POSIX"), normalized)
        }
        return String(format: "%.4g", locale: Locale(identifier: "en_US_POSIX"), normalized)
    }

    /// Formats an interval start or end timestamp with second-level precision.
    public static func formatBoundaryTimestamp(
        _ date: Date,
        in domain: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let span = domain.upperBound.timeIntervalSince(domain.lowerBound)
        let formatter = DateFormatter()
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.timeZone = timeZone
        formatter.locale = locale
        formatter.dateFormat = span >= 86_400 ? "MMM d HH:mm:ss" : "HH:mm:ss"
        return formatter.string(from: date)
    }

    // swiftlint:disable:next function_parameter_count
    private static func buildCandidateRows(
        seriesRows: [SeriesInput],
        window: ClosedRange<Date>,
        step: TimeInterval,
        mappings: [ObserveStateTimelineMappingRule],
        maxRows: Int,
        formatValue: ((Double) -> String)?
    ) throws(BuildError) -> ([ObserveStateTimelineRow], Int) {
        var candidates: [ObserveStateTimelineRow] = []
        candidates.reserveCapacity(min(seriesRows.count, maxRows))
        var totalIntervalCount = 0

        for (index, series) in seriesRows.enumerated() {
            let intervals = try buildIntervals(
                samples: series.samples,
                window: window,
                step: step,
                mappings: mappings,
                rowIndex: index,
                rowLabel: series.label,
                formatValue: formatValue
            )
            totalIntervalCount += intervals.count
            if index < maxRows {
                candidates.append(
                    ObserveStateTimelineRow(rowIndex: index, label: series.label, intervals: intervals)
                )
            }
        }
        return (candidates, totalIntervalCount)
    }

    private static func applyIntervalCap(
        candidateRows: [ObserveStateTimelineRow],
        maxIntervals: Int
    ) -> BoundedRowSelection {
        var keptRows: [ObserveStateTimelineRow] = []
        var keptIntervalCount = 0
        var truncatedByIntervals = false

        for row in candidateRows {
            if !keptRows.isEmpty, keptIntervalCount + row.intervals.count > maxIntervals {
                truncatedByIntervals = true
                break
            }
            if keptRows.isEmpty, row.intervals.count > maxIntervals {
                let capped = Array(row.intervals.prefix(maxIntervals))
                keptRows.append(
                    ObserveStateTimelineRow(rowIndex: row.rowIndex, label: row.label, intervals: capped)
                )
                keptIntervalCount += capped.count
                truncatedByIntervals = true
                break
            }
            keptRows.append(row)
            keptIntervalCount += row.intervals.count
        }
        return BoundedRowSelection(
            keptRows: keptRows,
            keptIntervalCount: keptIntervalCount,
            truncatedByIntervals: truncatedByIntervals
        )
    }

    private static func buildLegendItems(
        mappings: [ObserveStateTimelineMappingRule],
        rows: [ObserveStateTimelineRow]
    ) -> [ObserveStateTimelineLegendItem] {
        var items = mappings.enumerated().map { index, rule in
            ObserveStateTimelineLegendItem(
                id: "mapped:\(index)",
                label: rule.label,
                stateKind: .mapped(mappingIndex: index, label: rule.label, tone: rule.tone)
            )
        }
        let allKinds = rows.flatMap { $0.intervals.map(\.stateKind) }
        if allKinds.contains(where: {
            if case .unknown = $0 { return true }
            return false
        }) {
            items.append(
                ObserveStateTimelineLegendItem(id: "unknown", label: "Unknown", stateKind: .unknown(rawValue: 0))
            )
        }
        if allKinds.contains(.gap) {
            items.append(ObserveStateTimelineLegendItem(id: "gap", label: "No data", stateKind: .gap))
        }
        return items
    }

    // swiftlint:disable:next function_parameter_count
    private static func makeTruncationNotice(
        keptRowCount: Int,
        totalRowCount: Int,
        keptIntervalCount: Int,
        totalIntervalCount: Int,
        wasTruncated: Bool,
        maxIntervals: Int
    ) -> String? {
        guard wasTruncated else {
            return nil
        }
        if keptRowCount < totalRowCount {
            return "Showing \(keptRowCount) of \(totalRowCount) series "
                + "(\(keptIntervalCount) of \(totalIntervalCount) intervals; limit \(maxIntervals))."
        }
        return "Showing \(keptIntervalCount) of \(totalIntervalCount) intervals (limit \(maxIntervals))."
    }
}
