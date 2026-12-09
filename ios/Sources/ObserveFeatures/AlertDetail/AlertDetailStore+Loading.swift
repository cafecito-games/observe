// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension AlertDetailStore {
    internal func performFullLoad(invalidateCache: Bool) async {
        ruleGeneration += 1
        let currentRuleGen = ruleGeneration
        let targetRange = activeTimeRange
        let anchorDate = clock()
        referenceDate = anchorDate
        isRefreshing = true

        prepareLoadingPhasesIfNeeded()
        defer {
            if currentRuleGen == ruleGeneration {
                isRefreshing = false
            }
        }

        if invalidateCache {
            await invalidateAllServiceCaches()
        }

        guard !Task.isCancelled, currentRuleGen == ruleGeneration else {
            return
        }

        guard let detail = await fetchResolvedRuleSnapshot(generation: currentRuleGen) else {
            return
        }

        ruleState = .loaded(detail)
        await loadSeriesAndCorrelations(
            for: detail,
            timeRange: targetRange,
            anchorDate: anchorDate,
            invalidateBaselineCache: invalidateCache
        )
    }

    internal func reloadForCurrentTimeRange() async {
        guard let detail = ruleState.value else {
            await performFullLoad(invalidateCache: false)
            return
        }
        await loadSeriesAndCorrelations(
            for: detail,
            timeRange: activeTimeRange,
            anchorDate: referenceDate,
            invalidateBaselineCache: false
        )
    }

    internal func loadSeriesAndCorrelations(
        for detail: AlertRuleDetailSnapshot,
        timeRange: TimeRange,
        anchorDate: Date,
        invalidateBaselineCache: Bool
    ) async {
        seriesGeneration += 1
        logsGeneration += 1
        issueGeneration += 1
        traceGeneration += 1

        let targetSeriesGen = seriesGeneration
        let targetLogsGen = logsGeneration
        let targetIssueGen = issueGeneration
        let targetTraceGen = traceGeneration

        series = .loading
        correlatedLogs = .loading
        correlatedIssue = .loading
        slowestTrace = .loading

        await withTaskGroup(of: Void.self) { group in
            group.addTask {
                await self.runSeriesLoad(
                    detail: detail,
                    timeRange: timeRange,
                    anchorDate: anchorDate,
                    generation: targetSeriesGen,
                    invalidateBaselineCache: invalidateBaselineCache
                )
            }
            group.addTask {
                await self.runLogsLoad(detail: detail, timeRange: timeRange, generation: targetLogsGen)
            }
            group.addTask {
                await self.runIssueLoad(
                    detail: detail,
                    timeRange: timeRange,
                    anchorDate: anchorDate,
                    generation: targetIssueGen
                )
            }
            group.addTask {
                await self.runTraceLoad(detail: detail, timeRange: timeRange, generation: targetTraceGen)
            }
        }
    }

    internal func runSeriesLoad(
        detail: AlertRuleDetailSnapshot,
        timeRange: TimeRange,
        anchorDate: Date,
        generation: Int,
        invalidateBaselineCache: Bool
    ) async {
        guard !Task.isCancelled, generation == seriesGeneration else {
            return
        }

        let params = timeRange.queryParameters(now: anchorDate)
        let window = AlertSeriesWindow(timeRange: timeRange, bounds: params.from...params.to, step: params.step)

        guard let metricName = detail.metadata.metricName, !metricName.isEmpty else {
            if !Task.isCancelled && generation == seriesGeneration {
                series = .loaded(AlertDetailCalculator.buildNonMetricSeriesState(detail: detail, window: window))
            }
            return
        }

        series = .loading
        let aggregation = detail.metadata.aggregation ?? (detail.metadata.kind == .absence ? .count : .avg)
        let context = SeriesLoadContext(
            detail: detail,
            window: window,
            baselineKey: AlertBaselineCacheKey(
                metricName: metricName,
                aggregation: aggregation,
                filters: detail.metadata.groupFilters
            ),
            generation: generation,
            windowDuration: params.duration,
            invalidateCache: invalidateBaselineCache
        )
        await executeMetricSeriesLoad(context: context, windowEnd: params.to)
    }

    private func executeMetricSeriesLoad(context: SeriesLoadContext, windowEnd: Date) async {
        let primaryQuery = MetricQuery(
            name: context.baselineKey.metricName,
            timeRange: context.window.timeRange,
            step: context.window.step,
            aggregations: [context.baselineKey.aggregation],
            whereFilters: context.baselineKey.filters
        )
        let needsBaselineFetch = shouldFetchBaseline(
            windowDuration: context.windowDuration,
            key: context.baselineKey,
            invalidateCache: context.invalidateCache
        )

        guard needsBaselineFetch else {
            _ = await fetchAndPublishPrimarySeries(primaryQuery: primaryQuery, context: context)
            return
        }

        async let baselineSamples = Self.fetchBaselineSamples(
            service: metricService,
            key: context.baselineKey,
            windowEnd: windowEnd
        )

        guard let primaryResult = await fetchAndPublishPrimarySeries(primaryQuery: primaryQuery, context: context)
        else {
            return
        }

        let fetchedSamples = await baselineSamples
        applyFetchedBaseline(fetchedSamples, context: context, queryResult: primaryResult)
    }

    private func fetchAndPublishPrimarySeries(
        primaryQuery: MetricQuery,
        context: SeriesLoadContext
    ) async -> MetricQueryResult? {
        guard !Task.isCancelled, context.generation == seriesGeneration else {
            return nil
        }

        let primaryResult: MetricQueryResult
        do {
            primaryResult = try await metricService.fetchMetrics(primaryQuery)
        } catch {
            handleSeriesFailure(error, generation: context.generation)
            return nil
        }

        guard !Task.isCancelled, context.generation == seriesGeneration else {
            return nil
        }

        publishSeriesState(
            detail: context.detail,
            window: context.window,
            queryResult: primaryResult,
            baselineInput: cachedBaselineInput(
                windowDuration: context.windowDuration,
                key: context.baselineKey,
                invalidateCache: context.invalidateCache
            )
        )
        return primaryResult
    }

    private func prepareLoadingPhasesIfNeeded() {
        guard !ruleState.isLoaded else {
            return
        }
        ruleState = .loading
        series = .loading
        correlatedLogs = .loading
        correlatedIssue = .loading
        slowestTrace = .loading
    }

    private func invalidateAllServiceCaches() async {
        cachedBaselineKey = nil
        cachedBaselineSamples = nil
        await alertService.invalidateCache()
        await metricService.invalidateCache()
        await logService.invalidateCache()
        await issueService.invalidateCache()
        await traceService.invalidateCache()
    }

    private func fetchResolvedRuleSnapshot(generation: Int) async -> AlertRuleDetailSnapshot? {
        let snapshot: AlertsSnapshot
        do {
            snapshot = try await alertService.fetchAlerts(historyLimit: historyLimit)
        } catch {
            handleRuleFailure(error, generation: generation)
            return nil
        }

        guard !Task.isCancelled, generation == ruleGeneration else {
            return nil
        }

        guard let detail = AlertDetailCalculator.resolveRuleSnapshot(ruleID: ruleID, from: snapshot) else {
            ruleState = .failed(.notFound(message: "Alert rule '\(ruleID)' was not found."))
            return nil
        }
        return detail
    }

    private func shouldFetchBaseline(
        windowDuration: TimeInterval,
        key: AlertBaselineCacheKey,
        invalidateCache: Bool
    ) -> Bool {
        windowDuration < AlertDetailBaseline.defaultLookbackDuration
            && (invalidateCache || cachedBaselineKey != key || cachedBaselineSamples == nil)
    }

    private func cachedBaselineInput(
        windowDuration: TimeInterval,
        key: AlertBaselineCacheKey,
        invalidateCache: Bool
    ) -> AlertBaselineInput? {
        let canUseCache =
            windowDuration < AlertDetailBaseline.defaultLookbackDuration
            && !invalidateCache
            && cachedBaselineKey == key
        guard canUseCache, let samples = cachedBaselineSamples else {
            return nil
        }
        return AlertBaselineInput(samples: samples, lookbackLabel: "24h")
    }

    private func publishSeriesState(
        detail: AlertRuleDetailSnapshot,
        window: AlertSeriesWindow,
        queryResult: MetricQueryResult,
        baselineInput: AlertBaselineInput?
    ) {
        series = .loaded(
            AlertDetailCalculator.buildSeriesState(
                detail: detail,
                window: window,
                queryResult: queryResult,
                baselineInput: baselineInput
            )
        )
    }

    private func applyFetchedBaseline(
        _ fetchedSamples: [Double]?,
        context: SeriesLoadContext,
        queryResult: MetricQueryResult
    ) {
        guard !Task.isCancelled, context.generation == seriesGeneration else {
            return
        }
        guard let fetchedSamples, !fetchedSamples.isEmpty else {
            return
        }
        cachedBaselineKey = context.baselineKey
        cachedBaselineSamples = fetchedSamples
        publishSeriesState(
            detail: context.detail,
            window: context.window,
            queryResult: queryResult,
            baselineInput: AlertBaselineInput(samples: fetchedSamples, lookbackLabel: "24h")
        )
    }

    private nonisolated static func fetchBaselineSamples(
        service: any MetricService,
        key: AlertBaselineCacheKey,
        windowEnd: Date
    ) async -> [Double]? {
        guard !Task.isCancelled else {
            return nil
        }
        let lookbackDuration = AlertDetailBaseline.defaultLookbackDuration
        let lookbackRange = TimeRange.absolute(
            from: windowEnd.addingTimeInterval(-lookbackDuration),
            to: windowEnd
        )
        let baselineQuery = MetricQuery(
            name: key.metricName,
            timeRange: lookbackRange,
            step: TimeRange.defaultStep(for: lookbackDuration),
            aggregations: [key.aggregation],
            whereFilters: key.filters
        )
        do {
            let result = try await service.fetchMetrics(baselineQuery)
            return AlertDetailCalculator.extractRawSamples(
                from: result.series,
                preferredAggregation: key.aggregation
            ).map(\.value)
        } catch {
            return nil
        }
    }
}

private struct SeriesLoadContext: Sendable {
    let detail: AlertRuleDetailSnapshot
    let window: AlertSeriesWindow
    let baselineKey: AlertBaselineCacheKey
    let generation: Int
    let windowDuration: TimeInterval
    let invalidateCache: Bool
}

internal struct AlertBaselineCacheKey: Sendable, Hashable {
    let metricName: String
    let aggregation: MetricAggregation
    let filters: [String: String]
}
