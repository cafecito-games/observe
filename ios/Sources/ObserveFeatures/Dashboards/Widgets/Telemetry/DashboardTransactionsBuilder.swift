// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, deterministic aggregator deriving per-transaction nearest-rank p99 duration, sample
/// throughput, error rate, and representative trace identity from bounded ``TransactionRecord``
/// arrays returned by `GET /v1/transactions`.
public enum DashboardTransactionsBuilder: Sendable {
    private struct GroupKey: Hashable {
        let name: String
        let operation: String?
    }

    private struct FormattedMetrics {
        let p99: String
        let throughput: String
        let errorRate: String
    }

    private struct GroupingOutcome {
        let grouped: [GroupKey: [TransactionRecord]]
        let validRecordCount: Int
        let skippedInvalidCount: Int
    }

    private struct CaptionContext {
        let visibleRowCount: Int
        let totalGroupCount: Int
        let returnedRecordCount: Int
        let validRecordCount: Int
        let skippedInvalidCount: Int
        let requestedLimit: Int?
        let hitRecordLimit: Bool
    }

    /// Aggregates `records` by `(name, operation)` using exact integer nearest-rank p99 semantics.
    ///
    /// - Rejects any record whose `durationMilliseconds` is negative or non-finite without emitting
    ///   `NaN`, `Inf`, or fabricated zeroes.
    /// - Sets `throughputPerSecond` to `nil` when `windowDurationSeconds` is missing, non-positive,
    ///   or non-finite.
    /// - Sorts rows by `p99DurationMilliseconds` descending, then `name` ascending, then `operation`
    ///   ascending, and honors positive `limit`.
    public static func build(
        records: [TransactionRecord],
        windowDurationSeconds: TimeInterval?,
        limit: Int? = nil
    ) -> DashboardTransactionsPresentation {
        let validWindow = validatedWindow(windowDurationSeconds)
        let validLimit = limit.flatMap { $0 > 0 ? $0 : nil }
        let outcome = groupValidRecords(records)

        let allRows = outcome.grouped.map { key, groupRecords in
            makeRow(key: key, records: groupRecords, windowDurationSeconds: validWindow)
        }
        .sorted(by: compareRows)

        let visibleRows = validLimit.map { Array(allRows.prefix($0)) } ?? allRows
        let hitRecordLimit = validLimit.map { records.count >= $0 } ?? false
        let isSampleLimited = validLimit != nil && (hitRecordLimit || visibleRows.count < allRows.count)

        let captionContext = CaptionContext(
            visibleRowCount: visibleRows.count,
            totalGroupCount: allRows.count,
            returnedRecordCount: records.count,
            validRecordCount: outcome.validRecordCount,
            skippedInvalidCount: outcome.skippedInvalidCount,
            requestedLimit: validLimit,
            hitRecordLimit: hitRecordLimit
        )
        let subtitle = makeSubtitle(
            rowCount: visibleRows.count,
            validRecordCount: outcome.validRecordCount,
            skippedInvalidCount: outcome.skippedInvalidCount,
            isSampleLimited: isSampleLimited
        )
        let sampleCaption = makeSampleCaption(captionContext)
        let accessibilitySummary = makeAccessibilitySummary(
            rows: visibleRows,
            validRecordCount: outcome.validRecordCount,
            skippedInvalidCount: outcome.skippedInvalidCount,
            sampleCaption: sampleCaption
        )

        return DashboardTransactionsPresentation(
            rows: visibleRows,
            returnedRecordCount: records.count,
            validRecordCount: outcome.validRecordCount,
            skippedInvalidCount: outcome.skippedInvalidCount,
            totalGroupCount: allRows.count,
            requestedLimit: validLimit,
            windowDurationSeconds: validWindow,
            isSampleLimited: isSampleLimited,
            subtitle: subtitle,
            sampleCaption: sampleCaption,
            accessibilitySummary: accessibilitySummary
        )
    }

    /// Computes exact 0-based nearest-rank p99 index (`ceil(0.99 * count) - 1`) using overflow-safe
    /// integer arithmetic without floating-point rounding drift.
    public static func nearestRankP99Index(count: Int) -> Int {
        precondition(count > 0, "nearestRankP99Index requires count > 0")
        let rank = (count / 100) * 99 + ((count % 100) * 99 + 99) / 100
        return min(max(0, rank - 1), count - 1)
    }
}

extension DashboardTransactionsBuilder {
    private static func validatedWindow(_ windowDurationSeconds: TimeInterval?) -> TimeInterval? {
        guard let windowDurationSeconds, windowDurationSeconds.isFinite, windowDurationSeconds > 0 else {
            return nil
        }
        return windowDurationSeconds
    }

    private static func groupValidRecords(_ records: [TransactionRecord]) -> GroupingOutcome {
        var grouped: [GroupKey: [TransactionRecord]] = [:]
        var validRecordCount = 0
        var skippedInvalidCount = 0

        for record in records {
            guard record.durationMilliseconds.isFinite, record.durationMilliseconds >= 0 else {
                skippedInvalidCount += 1
                continue
            }
            validRecordCount += 1
            let key = GroupKey(
                name: normalizedName(record.name),
                operation: normalizedOptional(record.operation)
            )
            grouped[key, default: []].append(record)
        }

        return GroupingOutcome(
            grouped: grouped,
            validRecordCount: validRecordCount,
            skippedInvalidCount: skippedInvalidCount
        )
    }

    private static func compareRows(
        _ lhs: DashboardTransactionSummaryRow,
        _ rhs: DashboardTransactionSummaryRow
    ) -> Bool {
        if lhs.p99DurationMilliseconds != rhs.p99DurationMilliseconds {
            return lhs.p99DurationMilliseconds > rhs.p99DurationMilliseconds
        }
        if lhs.name != rhs.name {
            return lhs.name < rhs.name
        }
        return (lhs.operation ?? "") < (rhs.operation ?? "")
    }

    private static func compareRecordsForRank(_ lhs: TransactionRecord, _ rhs: TransactionRecord) -> Bool {
        if lhs.durationMilliseconds != rhs.durationMilliseconds {
            return lhs.durationMilliseconds < rhs.durationMilliseconds
        }
        let lhsHasTrace = normalizedOptional(lhs.traceID) != nil
        let rhsHasTrace = normalizedOptional(rhs.traceID) != nil
        if lhsHasTrace != rhsHasTrace {
            return !lhsHasTrace && rhsHasTrace
        }
        if lhs.isError != rhs.isError {
            return !lhs.isError && rhs.isError
        }
        if lhs.timestamp != rhs.timestamp {
            return lhs.timestamp < rhs.timestamp
        }
        if lhs.traceID != rhs.traceID {
            return lhs.traceID > rhs.traceID
        }
        return lhs.eventID > rhs.eventID
    }

    private static func makeRow(
        key: GroupKey,
        records: [TransactionRecord],
        windowDurationSeconds: TimeInterval?
    ) -> DashboardTransactionSummaryRow {
        let sortedRecords = records.sorted(by: compareRecordsForRank)
        let p99Record = sortedRecords[nearestRankP99Index(count: sortedRecords.count)]
        let representativeTraceID =
            normalizedOptional(p99Record.traceID)
            ?? sortedRecords.reversed().compactMap { normalizedOptional($0.traceID) }.first

        let sampleCount = sortedRecords.count
        let errorCount = sortedRecords.count { $0.isError }
        let rawErrorRate = Double(errorCount) / Double(sampleCount)
        let errorRate = rawErrorRate.isFinite ? min(max(rawErrorRate, 0), 1) : 0
        let throughput = computeThroughput(sampleCount: sampleCount, windowDurationSeconds: windowDurationSeconds)
        let errorSeverity = resolveErrorSeverity(errorCount: errorCount, errorRate: errorRate)

        let formattedP99 = DashboardTelemetryFormatting.formatDurationMilliseconds(p99Record.durationMilliseconds)
        let formattedThroughput = DashboardTelemetryFormatting.formatThroughput(perSecond: throughput)
        let formattedErrorRate = DashboardTelemetryFormatting.formatRatioPercent(
            errorRate,
            maxFractionDigits: 1,
            hasNonZeroRemainder: errorCount < sampleCount,
            hasNonZeroNumerator: errorCount > 0
        )

        let rowID = key.operation.map { "\(key.name)|\($0)" } ?? key.name
        let formattedMetrics = FormattedMetrics(
            p99: formattedP99,
            throughput: formattedThroughput,
            errorRate: formattedErrorRate
        )
        let accessibilityLabel = makeRowAccessibilityLabel(
            key: key,
            sampleCount: sampleCount,
            formattedMetrics: formattedMetrics,
            hasTrace: representativeTraceID != nil
        )
        return DashboardTransactionSummaryRow(
            id: rowID,
            name: key.name,
            operation: key.operation,
            sampleCount: sampleCount,
            errorCount: errorCount,
            p99DurationMilliseconds: p99Record.durationMilliseconds,
            throughputPerSecond: throughput,
            errorRate: errorRate,
            representativeTraceID: representativeTraceID,
            errorSeverity: errorSeverity,
            formattedP99: formattedP99,
            formattedThroughput: formattedThroughput,
            formattedErrorRate: formattedErrorRate,
            accessibilityLabel: accessibilityLabel
        )
    }

    private static func computeThroughput(
        sampleCount: Int,
        windowDurationSeconds: TimeInterval?
    ) -> Double? {
        guard let windowDurationSeconds, windowDurationSeconds > 0 else {
            return nil
        }
        let computed = Double(sampleCount) / windowDurationSeconds
        return (computed.isFinite && computed >= 0) ? computed : nil
    }

    private static func resolveErrorSeverity(errorCount: Int, errorRate: Double) -> ObserveSeverity {
        if errorCount == 0 {
            return .healthy
        }
        return errorRate >= 0.05 ? .critical : .warning
    }

    private static func makeRowAccessibilityLabel(
        key: GroupKey,
        sampleCount: Int,
        formattedMetrics: FormattedMetrics,
        hasTrace: Bool
    ) -> String {
        var parts: [String] = [key.name]
        if let operation = key.operation {
            parts.append("operation \(operation)")
        }
        parts.append("p99 \(formattedMetrics.p99)")
        if formattedMetrics.throughput != "—" {
            parts.append("throughput \(formattedMetrics.throughput)")
        } else {
            parts.append("throughput unavailable")
        }
        parts.append("error rate \(formattedMetrics.errorRate)")
        let sampleWord = sampleCount == 1 ? "sample" : "samples"
        parts.append("\(sampleCount) returned \(sampleWord)")
        if hasTrace {
            parts.append("opens representative trace")
        }
        return parts.joined(separator: ", ")
    }

    private static func makeSubtitle(
        rowCount: Int,
        validRecordCount: Int,
        skippedInvalidCount: Int,
        isSampleLimited: Bool
    ) -> String {
        if rowCount == 0 && skippedInvalidCount > 0 {
            return "Invalid transaction durations"
        }
        if validRecordCount == 0 {
            return "0 returned records"
        }
        let sampleNoun = validRecordCount == 1 ? "record" : "records"
        let formattedCount = DashboardTelemetryFormatting.formatCount(validRecordCount)
        if isSampleLimited {
            return "Sample of \(formattedCount) returned \(sampleNoun) (limited)"
        }
        return "Sample of \(formattedCount) returned \(sampleNoun)"
    }

    private static func makeSampleCaption(_ ctx: CaptionContext) -> String {
        if ctx.validRecordCount == 0 && ctx.skippedInvalidCount > 0 {
            let countText = DashboardTelemetryFormatting.formatCount(ctx.skippedInvalidCount)
            let recordWord = ctx.skippedInvalidCount == 1 ? "record" : "records"
            return "Rejected \(countText) returned \(recordWord) with invalid duration."
        }
        guard ctx.returnedRecordCount > 0 else {
            return "No transactions returned in this time range."
        }
        let formattedValid = DashboardTelemetryFormatting.formatCount(ctx.validRecordCount)
        let recordWord = ctx.validRecordCount == 1 ? "record" : "records"
        var segments: [String] = []

        if let requestedLimit = ctx.requestedLimit, ctx.hitRecordLimit {
            let limitText = DashboardTelemetryFormatting.formatCount(requestedLimit)
            if ctx.visibleRowCount < ctx.totalGroupCount {
                segments.append(
                    "Top \(ctx.visibleRowCount) of \(ctx.totalGroupCount) groups · "
                        + "sample of \(formattedValid) returned \(recordWord) "
                        + "(limit \(limitText) reached; not global totals)"
                )
            } else {
                segments.append(
                    "Sample stats over \(formattedValid) returned \(recordWord) "
                        + "(limit \(limitText) reached; not global totals)"
                )
            }
        } else if ctx.visibleRowCount < ctx.totalGroupCount {
            segments.append(
                "Top \(ctx.visibleRowCount) of \(ctx.totalGroupCount) groups · "
                    + "sample of \(formattedValid) returned \(recordWord)"
            )
        } else if let requestedLimit = ctx.requestedLimit {
            let limitText = DashboardTelemetryFormatting.formatCount(requestedLimit)
            segments.append(
                "Sample stats over \(formattedValid) returned \(recordWord) (query limit \(limitText))"
            )
        } else {
            segments.append("Sample stats based on \(formattedValid) returned \(recordWord)")
        }

        if ctx.skippedInvalidCount > 0 {
            let skippedText = DashboardTelemetryFormatting.formatCount(ctx.skippedInvalidCount)
            segments.append("\(skippedText) invalid skipped")
        }
        return segments.joined(separator: " · ")
    }

    private static func makeAccessibilitySummary(
        rows: [DashboardTransactionSummaryRow],
        validRecordCount: Int,
        skippedInvalidCount: Int,
        sampleCaption: String
    ) -> String {
        if rows.isEmpty && skippedInvalidCount > 0 {
            return "Transactions unavailable. \(sampleCaption)"
        }
        if rows.isEmpty {
            return "No transactions in this time range."
        }
        let groupWord = rows.count == 1 ? "group" : "groups"
        let recordWord = validRecordCount == 1 ? "record" : "records"
        var parts: [String] = [
            "\(rows.count) transaction \(groupWord) from \(validRecordCount) returned \(recordWord)"
        ]
        if let slowest = rows.first {
            parts.append("slowest \(slowest.name) at p99 \(slowest.formattedP99)")
        }
        parts.append(sampleCaption)
        return parts.joined(separator: ". ") + "."
    }

    private static func normalizedName(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "(unnamed transaction)" : trimmed
    }

    private static func normalizedOptional(_ raw: String?) -> String? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
