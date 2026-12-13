// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

@Suite("TraceWaterfall Row Lookup")
struct TraceWaterfallLookupTests {
    @Test("row(for:) preserves first-match semantics on duplicate spanIDs and returns nil for missing IDs")
    func rowLookupPreservesFirstMatchAndHandlesMissingIDs() throws {
        let traceID = "trace-row-lookup"
        let firstRow = makeRow(spanID: "dup-span", traceID: traceID, displayName: "first.op", offsetMs: 0)
        let secondRow = makeRow(spanID: "dup-span", traceID: traceID, displayName: "second.op", offsetMs: 15)
        let uniqueRow = makeRow(spanID: "unique-span", traceID: traceID, displayName: "unique.op", offsetMs: 40)

        let waterfall = makeWaterfall(traceID: traceID, title: "Lookup Test", rows: [firstRow, secondRow, uniqueRow])

        let resolvedDuplicate = try #require(waterfall.row(for: "dup-span"))
        #expect(resolvedDuplicate.displayName == "first.op")
        #expect(waterfall.row(for: "unique-span")?.displayName == "unique.op")
        #expect(waterfall.row(for: "missing-span") == nil)
        #expect(waterfall.row(for: "") == nil)

        let emptyWaterfall = makeWaterfall(traceID: traceID, title: "Empty", rows: [])
        #expect(emptyWaterfall.row(for: "dup-span") == nil)
    }

    @Test("TraceWaterfall Equatable and Hashable semantics remain sound with indexed row lookup")
    func equatableAndHashableSemantics() {
        let traceID = "trace-equatable"
        let rows = [
            makeRow(spanID: "span-1", traceID: traceID, displayName: "first", offsetMs: 0),
            makeRow(spanID: "span-2", traceID: traceID, displayName: "second", offsetMs: 10),
        ]

        let waterfallA = makeWaterfall(traceID: traceID, title: "Same", rows: rows)
        let waterfallB = makeWaterfall(traceID: traceID, title: "Same", rows: rows)
        let differentTitle = makeWaterfall(traceID: traceID, title: "Different", rows: rows)
        let differentRows = makeWaterfall(traceID: traceID, title: "Same", rows: Array(rows.reversed()))

        #expect(waterfallA == waterfallB)
        #expect(waterfallA.hashValue == waterfallB.hashValue)
        #expect(Set([waterfallA, waterfallB]).count == 1)
        #expect(waterfallA != differentTitle)
        #expect(waterfallA != differentRows)
    }

    @Test("row(for:) resolves all spans accurately on a 1,000-row waterfall")
    func rowLookupScalesToLargeWaterfalls() {
        let traceID = "trace-large-lookup"
        let rows = (0..<1_000).map { index in
            makeRow(
                spanID: "span-\(index)",
                traceID: traceID,
                displayName: "op.\(index)",
                offsetMs: Double(index)
            )
        }
        let waterfall = makeWaterfall(traceID: traceID, title: "Large", rows: rows)

        for index in stride(from: 0, to: 1_000, by: 7) {
            let row = waterfall.row(for: "span-\(index)")
            #expect(row?.displayName == "op.\(index)")
        }
        #expect(waterfall.row(for: "span-999")?.displayName == "op.999")
        #expect(waterfall.row(for: "span-1000") == nil)
    }

    // MARK: - Private Helpers

    private func makeWaterfall(traceID: String, title: String, rows: [TraceWaterfallRow]) -> TraceWaterfall {
        TraceWaterfall(
            traceID: traceID,
            title: title,
            startTimestamp: rows.first?.span.startTimestamp,
            endTimestamp: rows.last?.span.endTimestamp,
            totalDurationMilliseconds: rows.isEmpty ? 0 : 100,
            rows: rows,
            serviceLegend: [],
            errorSpanCount: 0,
            totalLogCount: 0,
            totalEventCount: 0,
            correlatedEvents: [],
            defaultSelectedSpanID: rows.first?.spanID
        )
    }

    private func makeRow(
        spanID: String,
        traceID: String,
        displayName: String,
        offsetMs: Double
    ) -> TraceWaterfallRow {
        let span = TraceTestSupport.span(
            .init(
                id: spanID,
                traceID: traceID,
                operation: displayName,
                offsetMs: offsetMs,
                durationMs: 10,
                service: "api"
            )
        )
        return TraceWaterfallRow(
            spanID: span.spanID,
            parentSpanID: span.parentSpanID,
            traceID: span.traceID,
            span: span,
            depth: 0,
            isTransactionRoot: false,
            isOrphan: false,
            hasBrokenCycleParent: false,
            displayName: displayName,
            subtitle: nil,
            serviceName: "api",
            hasExplicitService: true,
            servicePaletteIndex: 0,
            offsetMilliseconds: offsetMs,
            durationMilliseconds: 10,
            selfDurationMilliseconds: 10,
            isError: false,
            visualTreatment: .normal(statusLabel: "OK"),
            attributes: [],
            correlatedLogs: [],
            relatedIssue: nil
        )
    }
}
