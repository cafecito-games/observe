// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveUI
import Testing

@Suite("Trace List Presentation & Accessibility")
@MainActor
struct TraceListPresentationTests {
    @Test("Active chip order, copy, tones, sheet count, and VoiceOver removal labels match contract")
    func activeChipsOrderAndAccessibility() {
        let filter = TraceFilterState(
            timeRange: .last15Minutes,
            queryText: "checkout",
            errorsOnly: true,
            minimumDurationMilliseconds: 500,
            services: ["stripe", "checkout-api"],
            environment: "production",
            release: "2026.12.10",
            operations: ["http.server"],
            serverID: "node-1",
            tags: [TraceTagPredicate(key: "region", value: "eu")]
        )

        let chips = TraceListPresentation.activeChips(for: filter)
        #expect(
            chips.map(\.title) == [
                "errors",
                "≥ 500 ms",
                "service=checkout-api",
                "service=stripe",
                "env=production",
                "op=http.server",
                "release=2026.12.10",
                "server=node-1",
                "region=eu",
            ]
        )
        #expect(chips[0].tone == .severity(.critical))
        #expect(chips[1].tone == .severity(.warning))
        #expect(chips[2].isMonospaced == true)

        for chip in chips {
            #expect(ObserveFilterChip.isValidRemoveAccessibilityLabel(chip.removeAccessibilityLabel))
        }

        #expect(filter.sheetOnlyActiveFilterCount == 4)
        #expect(TraceListPresentation.filterButtonTitle(for: filter) == "Filter · 4")
        #expect(TraceListPresentation.filterButtonAccessibilityLabel(for: filter) == "Open trace filters, 9 active")

        let emptyFilter = TraceFilterState(timeRange: .last1Hour)
        #expect(TraceListPresentation.activeChips(for: emptyFilter).isEmpty)
        #expect(TraceListPresentation.filterButtonTitle(for: emptyFilter) == "Filter")
    }

    @Test("Duration chip formatting covers min-only, max-only, and bounded ranges")
    func durationChipFormatting() {
        let minOnly = TraceListPresentation.formatDurationChip(
            minimumMilliseconds: 1_000,
            maximumMilliseconds: nil
        )
        #expect(minOnly?.title == "≥ 1 s")

        let maxOnly = TraceListPresentation.formatDurationChip(
            minimumMilliseconds: nil,
            maximumMilliseconds: 250
        )
        #expect(maxOnly?.title == "≤ 250 ms")

        let bounded = TraceListPresentation.formatDurationChip(
            minimumMilliseconds: 100,
            maximumMilliseconds: 1_500
        )
        #expect(bounded?.title == "100 ms–1.50 s")
    }

    @Test("TraceSummary row formatting and accessibility label expose full distributed trace evidence")
    func summaryRowFormattingAndAccessibility() {
        let base = Date(timeIntervalSince1970: 1_765_207_500)
        let summary = TraceSummary(
            traceID: "4f2a91be00112233445566778899ac81",
            projectID: "1",
            name: "POST /checkout",
            startedAt: base.addingTimeInterval(-1.284),
            lastActivityAt: base,
            durationMilliseconds: 1_284,
            services: ["checkout-api", "postgres", "stripe"],
            spanCount: 9,
            transactionCount: 3,
            errorCount: 1,
            environment: "production",
            release: "2026.12.10"
        )

        #expect(TraceListPresentation.formatDuration(milliseconds: summary.durationMilliseconds) == "1.28 s")
        #expect(TraceListPresentation.serviceDisplayText(for: summary.services) == "checkout-api +2")
        #expect(TraceListPresentation.outcomeText(for: summary) == "1 error")
        #expect(TraceListPresentation.spanCountText(summary.spanCount) == "9 spans")
        #expect(TraceListPresentation.transactionCountText(summary.transactionCount) == "3 transactions")
        #expect(TraceListPresentation.serviceCountText(summary.services.count) == "3 services")

        let label = TraceListPresentation.summaryRowAccessibilityLabel(
            for: summary,
            relativeTimestamp: "12s ago"
        )
        #expect(label.contains("POST /checkout"))
        #expect(label.contains("1.28 s"))
        #expect(label.contains("1 error"))
        #expect(label.contains("9 spans"))
        #expect(label.contains("3 transactions"))
        #expect(label.contains("checkout-api, postgres, stripe"))
        #expect(label.contains("4f2a91be…c81"))
        #expect(label.contains("12s ago"))
    }

    @Test("Result summary line stays truthful across fresh and stale facets")
    func resultSummaryLineFormatting() {
        let facetResult = makeSampleFacetResult()
        let freshFacets = TraceFacetDiscoveryState(status: .loaded, lastResult: facetResult, isStale: false)
        #expect(
            TraceListPresentation.resultSummaryLine(
                loadedCount: 18,
                hasMore: false,
                facets: freshFacets,
                loadedErrorCount: 3
            ) == "18 traces · 3 errors"
        )

        let staleFacets = TraceFacetDiscoveryState(status: .loading, lastResult: facetResult, isStale: true)
        #expect(
            TraceListPresentation.resultSummaryLine(
                loadedCount: 50,
                hasMore: true,
                facets: staleFacets,
                loadedErrorCount: 2
            ) == "50+ traces · 2 errors"
        )
    }

    @Test("Filter editor Apply title and scope row counts reflect draft changes and truncation")
    func editorApplyTitleAndScopeCounts() {
        let facetResult = makeSampleFacetResult()
        let freshFacets = TraceFacetDiscoveryState(status: .loaded, lastResult: facetResult, isStale: false)

        let active = TraceFilterState(timeRange: .last15Minutes)
        #expect(
            TraceListPresentation.applyButtonTitle(draft: active, activeFilter: active, facets: freshFacets)
                == "Show 18 traces"
        )
        let modified = TraceFilterState(timeRange: .last15Minutes, errorsOnly: true)
        #expect(
            TraceListPresentation.applyButtonTitle(draft: modified, activeFilter: active, facets: freshFacets)
                == "Apply filters"
        )

        let serviceFacet = facetResult.promotedField(.service)
        #expect(
            TraceListPresentation.scopeRowCountText(selectedValues: ["checkout-api"], facetField: serviceFacet)
                == "18"
        )
        #expect(
            TraceListPresentation.scopeRowCountText(selectedValues: [], facetField: serviceFacet)
                == "2+"
        )
    }

    private func makeSampleFacetResult() -> TraceFacetsResult {
        let base = Date(timeIntervalSince1970: 1_765_207_500)
        return TraceFacetsResult(
            from: base.addingTimeInterval(-900),
            to: base,
            matchingTraces: 18,
            fields: [
                TraceFacetField(
                    promotedField: .outcome,
                    matchingTraces: 18,
                    values: [
                        TraceFacetValue(value: "ok", count: 15),
                        TraceFacetValue(value: "error", count: 3),
                    ]
                ),
                TraceFacetField(
                    promotedField: .service,
                    matchingTraces: 18,
                    values: [
                        TraceFacetValue(value: "checkout-api", count: 18),
                        TraceFacetValue(value: "stripe", count: 6),
                    ],
                    valuesTruncated: true
                ),
            ],
            fieldsTruncated: false
        )
    }
}
