// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, deterministic aggregator for the `session_health` dashboard widget.
///
/// Groups filtered ``SessionRollup`` records by release, aggregates session totals and status
/// counts (`ok`, `errored`, `crashed`, `abnormal`), computes crash-free sessions as
/// `(total - crashed) / total`, and computes adoption strictly by session count share
/// (`releaseTotal / allReturnedTotals`). Never displays or fabricates unique-user metrics.
public enum DashboardSessionHealthBuilder: Sendable {
    private struct ReleaseAccumulator {
        var total: Int64 = 0
        var ok: Int64 = 0
        var errored: Int64 = 0
        var crashed: Int64 = 0
        var abnormal: Int64 = 0
        var environments: Set<String> = []
    }

    private struct GrandTotals {
        var total: Int64 = 0
        var ok: Int64 = 0
        var errored: Int64 = 0
        var crashed: Int64 = 0
        var abnormal: Int64 = 0
    }

    private struct AggregationResult {
        let accumulators: [String: ReleaseAccumulator]
        let totals: GrandTotals
        let skippedInvalidCount: Int
    }

    private struct HealthAssessment {
        let severity: ObserveSeverity
        let label: String
        let symbolName: String
    }

    private struct SummaryInput {
        let releases: [DashboardSessionHealthReleaseRow]
        let totalReleaseCount: Int
        let totalSessions: Int64
        let formattedOverallCrashFree: String
        let overallStatusLabel: String
        let skippedInvalidCount: Int
    }

    /// Builds a deterministic session-health presentation from `rollups`.
    public static func build(
        rollups: [SessionRollup],
        filter: DashboardSessionHealthFilter = DashboardSessionHealthFilter(),
        limit: Int? = nil
    ) -> DashboardSessionHealthPresentation {
        let validLimit = limit.flatMap { $0 > 0 ? $0 : nil }
        let aggregated = aggregateRollups(rollups, filter: filter)
        let allRows = aggregated.accumulators
            .map { makeReleaseRow(release: $0.key, accumulator: $0.value, allReturnedTotals: aggregated.totals.total) }
            .sorted(by: compareRows)
        let visibleRows = validLimit.map { Array(allRows.prefix($0)) } ?? allRows
        return finalizePresentation(aggregated: aggregated, allRows: allRows, visibleRows: visibleRows)
    }

    private static func finalizePresentation(
        aggregated: AggregationResult,
        allRows: [DashboardSessionHealthReleaseRow],
        visibleRows: [DashboardSessionHealthReleaseRow]
    ) -> DashboardSessionHealthPresentation {
        let overallRate = computeCrashFreeRate(
            total: aggregated.totals.total,
            crashed: aggregated.totals.crashed
        )
        let assessment = assessHealth(crashFreeRate: overallRate, totalSessions: aggregated.totals.total)
        let formattedOverall = DashboardTelemetryFormatting.formatRatioPercent(
            overallRate,
            maxFractionDigits: 2,
            hasNonZeroRemainder: aggregated.totals.crashed > 0,
            hasNonZeroNumerator: aggregated.totals.total > aggregated.totals.crashed
        )
        let summaryInput = SummaryInput(
            releases: visibleRows,
            totalReleaseCount: allRows.count,
            totalSessions: aggregated.totals.total,
            formattedOverallCrashFree: formattedOverall,
            overallStatusLabel: assessment.label,
            skippedInvalidCount: aggregated.skippedInvalidCount
        )
        return DashboardSessionHealthPresentation(
            releases: visibleRows,
            totalReleaseCount: allRows.count,
            totalSessions: aggregated.totals.total,
            okSessions: aggregated.totals.ok,
            erroredSessions: aggregated.totals.errored,
            crashedSessions: aggregated.totals.crashed,
            abnormalSessions: aggregated.totals.abnormal,
            overallCrashFreeSessionRate: overallRate,
            overallSeverity: assessment.severity,
            overallStatusLabel: assessment.label,
            overallSymbolName: assessment.symbolName,
            formattedOverallCrashFreeRate: formattedOverall,
            skippedInvalidCount: aggregated.skippedInvalidCount,
            subtitle: makeSubtitle(
                releaseCount: allRows.count,
                totalSessions: aggregated.totals.total,
                skippedInvalidCount: aggregated.skippedInvalidCount
            ),
            footerCaption: makeFooterCaption(
                visibleReleaseCount: visibleRows.count,
                totalReleaseCount: allRows.count,
                totalSessions: aggregated.totals.total,
                skippedInvalidCount: aggregated.skippedInvalidCount
            ),
            accessibilitySummary: makeAccessibilitySummary(summaryInput)
        )
    }
}

extension DashboardSessionHealthBuilder {
    private static func aggregateRollups(
        _ rollups: [SessionRollup],
        filter: DashboardSessionHealthFilter
    ) -> AggregationResult {
        var accumulators: [String: ReleaseAccumulator] = [:]
        var skippedInvalidCount = 0

        for rollup in rollups {
            guard filter.matches(rollup) else {
                continue
            }
            guard isValid(rollup) else {
                skippedInvalidCount += 1
                continue
            }
            let releaseKey = normalizedRelease(rollup.release)
            var current = accumulators[releaseKey] ?? ReleaseAccumulator()
            current.total = saturatingAdd(current.total, rollup.total)
            current.ok = saturatingAdd(current.ok, rollup.ok)
            current.errored = saturatingAdd(current.errored, rollup.errored)
            current.crashed = saturatingAdd(current.crashed, rollup.crashed)
            current.abnormal = saturatingAdd(current.abnormal, rollup.abnormal)
            let trimmedEnv = rollup.environment.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmedEnv.isEmpty {
                current.environments.insert(trimmedEnv)
            }
            accumulators[releaseKey] = current
        }

        var totals = GrandTotals()
        for acc in accumulators.values {
            totals.total = saturatingAdd(totals.total, acc.total)
            totals.ok = saturatingAdd(totals.ok, acc.ok)
            totals.errored = saturatingAdd(totals.errored, acc.errored)
            totals.crashed = saturatingAdd(totals.crashed, acc.crashed)
            totals.abnormal = saturatingAdd(totals.abnormal, acc.abnormal)
        }

        return AggregationResult(
            accumulators: accumulators,
            totals: totals,
            skippedInvalidCount: skippedInvalidCount
        )
    }

    private static func compareRows(
        _ lhs: DashboardSessionHealthReleaseRow,
        _ rhs: DashboardSessionHealthReleaseRow
    ) -> Bool {
        if lhs.totalSessions != rhs.totalSessions {
            return lhs.totalSessions > rhs.totalSessions
        }
        return lhs.release < rhs.release
    }

    private static func isValid(_ rollup: SessionRollup) -> Bool {
        let nonNegative =
            rollup.total >= 0 && rollup.ok >= 0 && rollup.errored >= 0
            && rollup.crashed >= 0 && rollup.abnormal >= 0
        guard nonNegative, rollup.crashed <= rollup.total else {
            return false
        }
        return rollup.crashFreeRate.isFinite && rollup.crashFreeRate >= 0 && rollup.crashFreeRate <= 1
    }

    private static func computeCrashFreeRate(total: Int64, crashed: Int64) -> Double? {
        guard total > 0 else {
            return nil
        }
        let nonCrashed = max(Int64(0), total - crashed)
        let ratio = Double(nonCrashed) / Double(total)
        return ratio.isFinite ? min(max(ratio, 0), 1) : nil
    }

    private static func computeAdoptionRate(releaseTotal: Int64, allReturnedTotals: Int64) -> Double? {
        guard allReturnedTotals > 0 else {
            return nil
        }
        let ratio = Double(releaseTotal) / Double(allReturnedTotals)
        return ratio.isFinite ? min(max(ratio, 0), 1) : nil
    }

    private static func makeReleaseRow(
        release: String,
        accumulator: ReleaseAccumulator,
        allReturnedTotals: Int64
    ) -> DashboardSessionHealthReleaseRow {
        let crashFreeRate = computeCrashFreeRate(total: accumulator.total, crashed: accumulator.crashed)
        let adoptionRate = computeAdoptionRate(releaseTotal: accumulator.total, allReturnedTotals: allReturnedTotals)
        let assessment = assessHealth(crashFreeRate: crashFreeRate, totalSessions: accumulator.total)

        let formattedCrashFree = DashboardTelemetryFormatting.formatRatioPercent(
            crashFreeRate,
            maxFractionDigits: 2,
            hasNonZeroRemainder: accumulator.crashed > 0,
            hasNonZeroNumerator: accumulator.total > accumulator.crashed
        )
        let formattedAdoption = DashboardTelemetryFormatting.formatRatioPercent(
            adoptionRate,
            maxFractionDigits: 1,
            hasNonZeroRemainder: accumulator.total < allReturnedTotals,
            hasNonZeroNumerator: accumulator.total > 0
        )

        let base = DashboardSessionHealthReleaseRow(
            release: release,
            environments: accumulator.environments.sorted(),
            totalSessions: accumulator.total,
            okSessions: accumulator.ok,
            erroredSessions: accumulator.errored,
            crashedSessions: accumulator.crashed,
            abnormalSessions: accumulator.abnormal,
            crashFreeSessionRate: crashFreeRate,
            sessionAdoptionRate: adoptionRate,
            healthSeverity: assessment.severity,
            healthStatusLabel: assessment.label,
            healthSymbolName: assessment.symbolName,
            formattedCrashFreeRate: formattedCrashFree,
            formattedSessionAdoption: formattedAdoption,
            accessibilityLabel: ""
        )
        return DashboardSessionHealthReleaseRow(
            release: base.release,
            environments: base.environments,
            totalSessions: base.totalSessions,
            okSessions: base.okSessions,
            erroredSessions: base.erroredSessions,
            crashedSessions: base.crashedSessions,
            abnormalSessions: base.abnormalSessions,
            crashFreeSessionRate: base.crashFreeSessionRate,
            sessionAdoptionRate: base.sessionAdoptionRate,
            healthSeverity: base.healthSeverity,
            healthStatusLabel: base.healthStatusLabel,
            healthSymbolName: base.healthSymbolName,
            formattedCrashFreeRate: base.formattedCrashFreeRate,
            formattedSessionAdoption: base.formattedSessionAdoption,
            accessibilityLabel: makeRowAccessibilityLabel(for: base)
        )
    }

    private static func assessHealth(
        crashFreeRate: Double?,
        totalSessions: Int64
    ) -> HealthAssessment {
        guard let crashFreeRate, totalSessions > 0 else {
            return HealthAssessment(severity: .neutral, label: "No sessions", symbolName: "minus.circle")
        }
        if crashFreeRate >= 0.995 {
            return HealthAssessment(severity: .healthy, label: "Healthy", symbolName: "checkmark.circle.fill")
        }
        if crashFreeRate >= 0.98 {
            return HealthAssessment(
                severity: .warning,
                label: "Degraded",
                symbolName: "exclamationmark.triangle.fill"
            )
        }
        return HealthAssessment(severity: .critical, label: "At risk", symbolName: "xmark.octagon.fill")
    }

    private static func makeRowAccessibilityLabel(for row: DashboardSessionHealthReleaseRow) -> String {
        var parts: [String] = ["Release \(row.release)"]
        if !row.environments.isEmpty {
            parts.append("environments \(row.environments.joined(separator: ", "))")
        }
        if row.formattedCrashFreeRate == "—" {
            parts.append("crash-free sessions unavailable")
        } else {
            parts.append("\(row.formattedCrashFreeRate) crash-free sessions")
        }
        parts.append("status \(row.healthStatusLabel.lowercased())")
        if row.formattedSessionAdoption == "—" {
            parts.append("session adoption unavailable")
        } else {
            parts.append("\(row.formattedSessionAdoption) of returned sessions")
        }
        let breakdown =
            "\(row.totalSessions) total, \(row.okSessions) ok, \(row.erroredSessions) errored, "
            + "\(row.crashedSessions) crashed, \(row.abnormalSessions) abnormal"
        parts.append(breakdown)
        return parts.joined(separator: ", ")
    }

    private static func makeSubtitle(
        releaseCount: Int,
        totalSessions: Int64,
        skippedInvalidCount: Int
    ) -> String {
        if releaseCount == 0 && skippedInvalidCount > 0 {
            return "Invalid session rollups"
        }
        if releaseCount == 0 {
            return "0 sessions"
        }
        let releaseWord = releaseCount == 1 ? "release" : "releases"
        let sessionWord = totalSessions == 1 ? "session" : "sessions"
        let formattedTotal = DashboardTelemetryFormatting.formatCount(totalSessions)
        return "\(formattedTotal) \(sessionWord) · \(releaseCount) \(releaseWord)"
    }

    private static func makeFooterCaption(
        visibleReleaseCount: Int,
        totalReleaseCount: Int,
        totalSessions: Int64,
        skippedInvalidCount: Int
    ) -> String? {
        if totalReleaseCount == 0 && skippedInvalidCount > 0 {
            let countText = DashboardTelemetryFormatting.formatCount(skippedInvalidCount)
            let rollupWord = skippedInvalidCount == 1 ? "rollup" : "rollups"
            return
                "Rejected \(countText) invalid session \(rollupWord) with negative or out-of-range values."
        }
        var parts: [String] = []
        if visibleReleaseCount < totalReleaseCount {
            parts.append("Showing top \(visibleReleaseCount) of \(totalReleaseCount) releases by session count")
        } else if totalReleaseCount > 0 {
            parts.append("Adoption measures share of returned sessions")
        }
        if totalReleaseCount > 0 && totalSessions == 0 {
            parts.append("All matching rollups reported zero sessions")
        }
        if skippedInvalidCount > 0 {
            let skippedText = DashboardTelemetryFormatting.formatCount(skippedInvalidCount)
            parts.append("\(skippedText) invalid rollups skipped")
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    private static func makeAccessibilitySummary(_ input: SummaryInput) -> String {
        if input.releases.isEmpty && input.skippedInvalidCount > 0 {
            return "Session health unavailable. \(input.skippedInvalidCount) invalid rollups rejected."
        }
        if input.releases.isEmpty {
            return "No session rollups in this time range."
        }
        let releaseWord = input.totalReleaseCount == 1 ? "release" : "releases"
        if input.totalSessions == 0 {
            return
                "\(input.totalReleaseCount) \(releaseWord) with zero total sessions. "
                + "Crash-free session rate unavailable."
        }
        let overallLine =
            "\(input.formattedOverallCrashFree) crash-free sessions "
            + "(\(input.overallStatusLabel.lowercased())) across \(input.totalSessions) sessions "
            + "in \(input.totalReleaseCount) \(releaseWord)"
        var parts: [String] = [overallLine]
        if let leading = input.releases.first {
            let leadingLine =
                "leading release \(leading.release) at \(leading.formattedSessionAdoption) session adoption "
                + "and \(leading.formattedCrashFreeRate) crash-free sessions"
            parts.append(leadingLine)
        }
        if input.skippedInvalidCount > 0 {
            parts.append("\(input.skippedInvalidCount) invalid rollups skipped")
        }
        return parts.joined(separator: ". ") + "."
    }

    private static func normalizedRelease(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "(unreleased)" : trimmed
    }

    private static func saturatingAdd(_ lhs: Int64, _ rhs: Int64) -> Int64 {
        let (sum, overflow) = lhs.addingReportingOverflow(rhs)
        return overflow ? Int64.max : sum
    }
}
