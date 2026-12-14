// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Trace Coverage Presentation & Formatting")
@MainActor
struct TraceCoveragePresentationTests {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let enUS = Locale(identifier: "en_US")
    private static let deDE = Locale(identifier: "de_DE")
    private static let calendar: Calendar = {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(secondsFromGMT: 0)!
        return cal
    }()

    @Test("Partial notice formats searched duration, actual limit, localized endpoints, and VoiceOver text")
    func standardPartialCoverageFormatting() throws {
        let coverage = try Self.make3h42mCoverage(candidateLimit: 10_000)
        let listNotice = try #require(
            TraceCoveragePresentation.notice(
                for: coverage,
                scope: .list,
                locale: Self.enUS,
                timeZone: Self.utc,
                calendar: Self.calendar
            )
        )
        #expect(
            listNotice.message
                == "Searched 3h 42m of 24h. Reached the 10,000 trace limit. Earlier activity wasn’t searched."
        )
        #expect(listNotice.headline == "Partial time coverage")
        #expect(listNotice.intervalDetail?.contains("Covered") == true)
        #expect(listNotice.compactScopeLabel == "3h 42m")
        #expect(listNotice.accessibilityLabel.contains(listNotice.message))
        #expect(!listNotice.message.localizedCaseInsensitiveContains("older matches exist"))
        #expect(TraceCoveragePresentation.emptyPartialTitle == "No matches in the searched interval.")
    }

    @Test("Facet notice uses localized limit formatting and complete coverage produces no notice")
    func facetNoticeLocalizationAndCompleteCoverage() throws {
        let coverage = try Self.make3h42mCoverage(candidateLimit: 2_500)
        let deNotice = try #require(
            TraceCoveragePresentation.notice(
                for: coverage,
                scope: .facets,
                locale: Self.deDE,
                timeZone: Self.utc,
                calendar: Self.calendar
            )
        )
        #expect(deNotice.message.contains("2.500"))
        #expect(deNotice.message.contains("Counts cover 3h 42m of 24h."))
        #expect(deNotice.message.contains("Earlier activity wasn’t counted."))

        let complete = TraceQueryCoverage(
            isPartial: false,
            reason: nil,
            requestedFromTimestamp: coverage.requestedFromTimestamp,
            requestedToTimestamp: coverage.requestedToTimestamp,
            effectiveFromTimestamp: coverage.requestedFromTimestamp,
            effectiveToTimestamp: coverage.requestedToTimestamp,
            candidatesExamined: 50,
            candidateLimit: 10_000
        )
        #expect(TraceCoveragePresentation.notice(for: complete, scope: .list) == nil)
    }

    @Test("Rounding collisions and subsecond cuts escalate to explicit localized endpoints")
    func roundingCollisionAndSubsecondEndpointEscalation() throws {
        let requestedFrom = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-13T14:00:00Z"))
        let requestedTo = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T14:00:00Z"))
        let fiveSecondCut = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-13T14:00:05Z"))
        let fiveSecondCoverage = TraceQueryCoverage(
            isPartial: true,
            reason: .materializedTraceLimit,
            requestedFromTimestamp: requestedFrom,
            requestedToTimestamp: requestedTo,
            effectiveFromTimestamp: fiveSecondCut,
            effectiveToTimestamp: requestedTo,
            candidatesExamined: 10_000,
            candidateLimit: 10_000
        )
        let fiveSecondNotice = try #require(
            TraceCoveragePresentation.notice(
                for: fiveSecondCoverage,
                scope: .list,
                locale: Self.enUS,
                timeZone: Self.utc,
                calendar: Self.calendar
            )
        )
        #expect(!fiveSecondNotice.message.contains("24h of 24h"))
        #expect(fiveSecondNotice.message.contains(":00:05"))
        #expect(fiveSecondNotice.intervalDetail == nil)

        let hourFrom = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T10:00:00.000000000Z"))
        let hourTo = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T11:00:00.000000000Z"))
        let nanoCut = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T10:00:00.000000001Z"))
        let nanoCoverage = TraceQueryCoverage(
            isPartial: true,
            reason: .materializedTraceLimit,
            requestedFromTimestamp: hourFrom,
            requestedToTimestamp: hourTo,
            effectiveFromTimestamp: nanoCut,
            effectiveToTimestamp: hourTo,
            candidatesExamined: 500,
            candidateLimit: 500
        )
        let nanoNotice = try #require(
            TraceCoveragePresentation.notice(
                for: nanoCoverage,
                scope: .list,
                locale: Self.enUS,
                timeZone: Self.utc,
                calendar: Self.calendar
            )
        )
        #expect(!nanoNotice.message.contains("1h of 1h"))
        #expect(nanoNotice.message.contains(".000000001"))
        #expect(nanoNotice.message.contains(".000000000"))
    }

    @Test("Result summary line and Apply button scope counts truthfully for partial facets")
    func partialFacetsScopeSummaryAndApplyButton() throws {
        let partialCoverage = try Self.make3h42mCoverage(candidateLimit: 10_000)
        let partialFacetResult = TraceFacetsResult(
            from: partialCoverage.requestedFrom,
            to: partialCoverage.requestedTo,
            matchingTraces: 18,
            fields: [
                TraceFacetField(
                    promotedField: .outcome,
                    matchingTraces: 18,
                    values: [TraceFacetValue(value: "error", count: 3)]
                )
            ],
            fieldsTruncated: false,
            coverage: partialCoverage
        )
        let partialFacets = TraceFacetDiscoveryState(status: .loaded, lastResult: partialFacetResult, isStale: false)
        let activeFilter = TraceFilterState(timeRange: .last24Hours)

        #expect(
            TraceListPresentation.resultSummaryLine(
                loadedCount: 18,
                hasMore: false,
                facets: partialFacets,
                loadedErrorCount: 3,
                listCoverage: nil,
                locale: Self.enUS,
                timeZone: Self.utc
            ) == "18 traces · 3 errors · in 3h 42m"
        )
        #expect(
            TraceListPresentation.applyButtonTitle(
                draft: activeFilter,
                activeFilter: activeFilter,
                facets: partialFacets,
                locale: Self.enUS,
                timeZone: Self.utc
            ) == "Show 18 traces in 3h 42m"
        )
    }

    @Test("Result summary line scopes fallback list counts and preserves legacy formatting")
    func partialListFallbackAndLegacyFormatting() throws {
        let partialCoverage = try Self.make3h42mCoverage(candidateLimit: 10_000)
        let activeFilter = TraceFilterState(timeRange: .last24Hours)
        let failedFacets = TraceFacetDiscoveryState(
            status: .failed(.serverError(statusCode: 500, message: "Busy")),
            lastResult: nil,
            isStale: false
        )
        #expect(
            TraceListPresentation.resultSummaryLine(
                loadedCount: 50,
                hasMore: true,
                facets: failedFacets,
                loadedErrorCount: 2,
                listCoverage: partialCoverage,
                locale: Self.enUS,
                timeZone: Self.utc
            ) == "50+ traces · 2 errors · in 3h 42m"
        )

        let legacyFacets = TraceFacetDiscoveryState(
            status: .loaded,
            lastResult: TraceFacetsResult(
                from: partialCoverage.requestedFrom,
                to: partialCoverage.requestedTo,
                matchingTraces: 18,
                fields: [],
                fieldsTruncated: false,
                coverage: nil
            ),
            isStale: false
        )
        #expect(
            TraceListPresentation.applyButtonTitle(
                draft: activeFilter,
                activeFilter: activeFilter,
                facets: legacyFacets,
                locale: Self.enUS,
                timeZone: Self.utc
            ) == "Show 18 traces"
        )
    }

    private static func make3h42mCoverage(candidateLimit: Int64) throws -> TraceQueryCoverage {
        let requestedTo = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T14:00:00Z"))
        let requestedFrom = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-13T14:00:00Z"))
        let effectiveFrom = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T10:18:00Z"))
        return TraceQueryCoverage(
            isPartial: true,
            reason: .materializedTraceLimit,
            requestedFromTimestamp: requestedFrom,
            requestedToTimestamp: requestedTo,
            effectiveFromTimestamp: effectiveFrom,
            effectiveToTimestamp: requestedTo,
            candidatesExamined: candidateLimit,
            candidateLimit: candidateLimit
        )
    }
}
