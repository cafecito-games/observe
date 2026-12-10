// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension TraceListPresentation {
    /// Formats whole-trace duration compactly matching the Traces design (`1.28 s`, `892 ms`, `8.85 ms`).
    public static func formatDuration(
        milliseconds: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard milliseconds.isFinite else {
            return "—"
        }
        let clamped = max(milliseconds, 0)
        if clamped >= 1_000 && clamped < 60_000 {
            let seconds = clamped / 1_000
            let digits = seconds >= 10 ? 1 : 2
            let factor = pow(10.0, Double(digits))
            let rounded = (seconds * factor).rounded() / factor
            if rounded == rounded.rounded() {
                return "\(Int(rounded)) s"
            }
            let format = digits == 1 ? "%.1f s" : "%.2f s"
            return String(format: format, locale: locale, rounded)
        }
        if clamped >= 60_000 {
            return ObserveDurationFormatter.format(milliseconds: clamped, locale: locale)
        }
        return TraceWaterfallBuilder.formatRowDuration(milliseconds: clamped, locale: locale)
    }

    /// Formats the result summary header line below the Traces title using server facet evidence
    /// when fresh and otherwise truthful loaded-page counts.
    public static func resultSummaryLine(
        loadedCount: Int,
        hasMore: Bool,
        facets: TraceFacetDiscoveryState,
        loadedErrorCount: Int
    ) -> String {
        if let matchingTraces = facets.matchingTracesCount {
            let traceNoun = matchingTraces == 1 ? "trace" : "traces"
            if let errorCount = facets.errorOutcomeCount, errorCount > 0 {
                let errorNoun = errorCount == 1 ? "error" : "errors"
                return "\(matchingTraces) \(traceNoun) · \(errorCount) \(errorNoun)"
            }
            return "\(matchingTraces) \(traceNoun)"
        }

        let countText = hasMore ? "\(loadedCount)+" : "\(loadedCount)"
        let traceNoun = loadedCount == 1 && !hasMore ? "trace" : "traces"
        if loadedErrorCount > 0 {
            let errorNoun = loadedErrorCount == 1 ? "error" : "errors"
            return "\(countText) \(traceNoun) · \(loadedErrorCount) \(errorNoun)"
        }
        return "\(countText) \(traceNoun)"
    }

    /// Formats the primary Apply button title in the filter editor sheet.
    public static func applyButtonTitle(
        draft: TraceFilterState,
        activeFilter: TraceFilterState,
        facets: TraceFacetDiscoveryState
    ) -> String {
        guard draft.normalized() == activeFilter.normalized() else {
            return "Apply filters"
        }
        guard let matching = facets.matchingTracesCount else {
            return "Apply filters"
        }
        let noun = matching == 1 ? "trace" : "traces"
        return "Show \(matching) \(noun)"
    }

    /// Compact display string for the trace summary's participating services.
    public static func serviceDisplayText(for services: [String]) -> String? {
        guard let first = services.first else {
            return nil
        }
        if services.count == 1 {
            return first
        }
        return "\(first) +\(services.count - 1)"
    }

    /// Status label displayed in the footer of a trace summary row.
    public static func outcomeText(for summary: TraceSummary) -> String {
        if summary.errorCount > 0 {
            return "\(summary.errorCount) \(summary.errorCount == 1 ? "error" : "errors")"
        }
        return "ok"
    }

    public static func spanCountText(_ count: Int) -> String {
        "\(count) \(count == 1 ? "span" : "spans")"
    }

    public static func transactionCountText(_ count: Int) -> String {
        "\(count) \(count == 1 ? "transaction" : "transactions")"
    }

    public static func serviceCountText(_ count: Int) -> String {
        "\(count) \(count == 1 ? "service" : "services")"
    }

    /// Complete VoiceOver accessibility label for one ``TraceSummary`` row.
    public static func summaryRowAccessibilityLabel(
        for summary: TraceSummary,
        relativeTimestamp: String
    ) -> String {
        var parts: [String] = [
            summary.name,
            formatDuration(milliseconds: summary.durationMilliseconds),
            outcomeText(for: summary),
            spanCountText(summary.spanCount),
        ]
        if summary.transactionCount > 1 {
            parts.append(transactionCountText(summary.transactionCount))
        }
        if !summary.services.isEmpty {
            parts.append(summary.services.joined(separator: ", "))
        }
        parts.append("trace \(TraceWaterfallBuilder.abbreviatedTraceID(summary.traceID))")
        parts.append(relativeTimestamp)
        return parts.joined(separator: ", ")
    }

    /// Formats a numeric millisecond value cleanly for text-field editing.
    public static func editableDurationText(milliseconds: Double?) -> String {
        guard let milliseconds, milliseconds.isFinite else {
            return ""
        }
        if milliseconds == milliseconds.rounded() {
            return String(Int64(milliseconds))
        }
        return String(format: "%.2f", locale: Locale(identifier: "en_US_POSIX"), milliseconds)
    }

    /// Formats a contextual facet count for display in filter editor rows.
    public static func formattedCount(_ count: Int64) -> String {
        let formatter = NumberFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.numberStyle = .decimal
        return formatter.string(from: NSNumber(value: count)) ?? String(count)
    }

    /// Formats the trailing contextual count shown on a Scope row inside ``TraceFilterEditorSheet``.
    public static func scopeRowCountText(
        selectedValues: [String],
        facetField: TraceFacetField?
    ) -> String? {
        guard let facetField else {
            return nil
        }
        if selectedValues.count == 1, let selected = selectedValues.first {
            if let matched = facetField.values.first(where: { $0.value == selected }) {
                return formattedCount(matched.count)
            }
        }
        let valueCount = formattedCount(Int64(facetField.values.count))
        return facetField.valuesTruncated ? "\(valueCount)+" : valueCount
    }
}
