// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveFeatures
import ObserveKit
import SwiftUI
import Testing

@Suite("DashboardLayoutResolver")
struct DashboardLayoutResolverTests {
    @Test("Regular width divides unspecified spans evenly across 12 columns")
    func regularEqualSpans() throws {
        let cases: [(count: Int, expectedSpans: [Int])] = [
            (1, [12]), (2, [6, 6]), (3, [4, 4, 4]), (4, [3, 3, 3, 3]), (6, [2, 2, 2, 2, 2, 2]),
        ]

        for testCase in cases {
            let widgets = (0..<testCase.count).map { makeWidget(section: "s1", row: 0, idx: $0) }
            let doc = makeDoc([
                DashboardSection(id: "s1", title: "Overview", rows: [DashboardRow(height: .compact, widgets: widgets)])
            ])
            let layout = DashboardLayoutResolver.resolve(
                document: doc, widthMode: .regular, isSectionExpanded: { _ in true })
            let row = try #require(layout.sections.first?.rows.first)

            #expect(row.slots.map(\.columnSpan) == testCase.expectedSpans)
            #expect(row.trailingEmptyColumns == 0)
            var cursor = 0
            for slot in row.slots {
                #expect(slot.columnStart == cursor)
                cursor += slot.columnSpan
            }
            #expect(cursor == 12)
        }
    }

    @Test("Regular width assigns integer remainder left-to-right among unspecified widgets")
    func regularLeftToRightRemainder() {
        let five = (0..<5).map { makeWidget(section: "s1", row: 0, idx: $0) }
        let seven = (0..<7).map { makeWidget(section: "s1", row: 1, idx: $0) }
        let section = DashboardSection(
            id: "s1",
            title: "Section",
            rows: [DashboardRow(height: .compact, widgets: five), DashboardRow(height: .medium, widgets: seven)]
        )

        let rows = DashboardLayoutResolver.resolveRows(for: section, widthMode: .regular)
        #expect(rows[0].slots.map(\.columnSpan) == [3, 3, 2, 2, 2])
        #expect(rows[0].slots.map(\.columnStart) == [0, 3, 6, 8, 10])
        #expect(rows[0].trailingEmptyColumns == 0)
        #expect(rows[1].slots.map(\.columnSpan) == [2, 2, 2, 2, 2, 1, 1])
        #expect(rows[1].slots.map(\.columnStart) == [0, 2, 4, 6, 8, 10, 11])
        #expect(rows[1].trailingEmptyColumns == 0)
    }

    @Test("Regular width preserves explicit spans and divides remaining columns left-to-right")
    func regularMixedExplicitAndUnspecifiedSpans() {
        let rowA = DashboardRow(
            height: .tall,
            widgets: [
                makeWidget(section: "s1", row: 0, idx: 0, span: 8),
                makeWidget(section: "s1", row: 0, idx: 1, span: nil),
            ])
        let rowB = DashboardRow(
            height: .medium,
            widgets: [
                makeWidget(section: "s1", row: 1, idx: 0, span: 5),
                makeWidget(section: "s1", row: 1, idx: 1, span: nil),
                makeWidget(section: "s1", row: 1, idx: 2, span: nil),
            ])
        let rowC = DashboardRow(
            height: .medium,
            widgets: [
                makeWidget(section: "s1", row: 2, idx: 0, span: nil),
                makeWidget(section: "s1", row: 2, idx: 1, span: 5),
                makeWidget(section: "s1", row: 2, idx: 2, span: nil),
            ])

        let rows = DashboardLayoutResolver.resolveRows(
            for: DashboardSection(id: "s1", title: "Mixed", rows: [rowA, rowB, rowC]),
            widthMode: .regular
        )
        #expect(rows[0].slots.map(\.columnSpan) == [8, 4])
        #expect(rows[1].slots.map(\.columnSpan) == [5, 4, 3])
        #expect(rows[2].slots.map(\.columnSpan) == [4, 5, 3])
        #expect(rows[2].slots.map(\.columnStart) == [0, 4, 9])
        #expect(rows.allSatisfy { $0.trailingEmptyColumns == 0 })
    }

    @Test("Regular width preserves authored widths and leaves trailing space on under-filled explicit rows")
    func regularUnderFilledExplicitRowsLeaveTrailingSpace() {
        let twoFours = DashboardRow(
            height: .compact,
            widgets: [
                makeWidget(section: "s1", row: 0, idx: 0, span: 4),
                makeWidget(section: "s1", row: 0, idx: 1, span: 4),
            ])
        let singleSix = DashboardRow(
            height: .medium,
            widgets: [
                makeWidget(section: "s1", row: 1, idx: 0, span: 6)
            ])

        let rows = DashboardLayoutResolver.resolveRows(
            for: DashboardSection(id: "s1", title: "Under-filled", rows: [twoFours, singleSix]),
            widthMode: .regular
        )
        #expect(rows[0].slots.map(\.columnSpan) == [4, 4])
        #expect(rows[0].slots.map(\.columnStart) == [0, 4])
        #expect(rows[0].trailingEmptyColumns == 4)
        #expect(rows[1].slots.map(\.columnSpan) == [6])
        #expect(rows[1].trailingEmptyColumns == 6)
    }

    @Test("12-column row geometry aligns full rows flush to trailing edge and preserves trailing space")
    func columnGeometryPixelMath() {
        let geometry = DashboardRowColumnGeometry(containerWidth: 1_000, columnCount: 12, columnSpacing: 12)
        let left = geometry.frame(columnStart: 0, columnSpan: 8, height: 216)
        let right = geometry.frame(columnStart: 8, columnSpan: 4, height: 216)
        #expect(left.minX == 0)
        #expect(abs((right.minX - left.maxX) - 12) < 0.001)
        #expect(abs(right.maxX - 1_000) < 0.001)

        let first = geometry.frame(columnStart: 0, columnSpan: 4, height: 128)
        let second = geometry.frame(columnStart: 4, columnSpan: 4, height: 128)
        let expectedTrailing = geometry.width(forSpan: 4) + 12
        #expect(abs((1_000 - second.maxX) - expectedTrailing) < 0.001)
        #expect(abs(first.width - second.width) < 0.001)
    }

    @Test("Compact width flattens rows into one full-width widget per row with stable positional IDs")
    func compactFlatteningPreservesOrderHeightsAndPositionalIDs() {
        let document = makeMultiSectionBoard()
        let regular = DashboardLayoutResolver.resolve(
            document: document, widthMode: .regular, isSectionExpanded: { _ in true })
        let compact = DashboardLayoutResolver.resolve(
            document: document, widthMode: .compact, isSectionExpanded: { _ in true })

        #expect(compact.sections.map(\.id) == ["overview", "details"])
        #expect(compact.sections[0].rows.map(\.height) == [.compact, .compact, .tall, .tall])
        #expect(compact.sections[1].rows.map(\.height) == [.medium])

        for row in compact.sections.flatMap(\.rows) {
            #expect(row.slots.count == 1)
            #expect(row.slots[0].columnStart == 0)
            #expect(row.slots[0].columnSpan == 12)
            #expect(row.trailingEmptyColumns == 0)
        }

        let expectedIDs = [
            DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0),
            DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1),
            DashboardWidgetPosition(sectionID: "overview", rowIndex: 1, widgetIndex: 0),
            DashboardWidgetPosition(sectionID: "overview", rowIndex: 1, widgetIndex: 1),
            DashboardWidgetPosition(sectionID: "details", rowIndex: 0, widgetIndex: 0),
        ]
        #expect(regular.allVisibleSlots.map(\.id) == expectedIDs)
        #expect(compact.allVisibleSlots.map(\.id) == expectedIDs)
    }

    @Test("Collapsed sections emit zero rows while retaining document order and widget counts")
    func collapsedSectionsEmitZeroRows() {
        let doc = makeDoc([
            DashboardSection(
                id: "open",
                title: "Open",
                collapsed: false,
                rows: [DashboardRow(height: .compact, widgets: [makeWidget(section: "open", row: 0, idx: 0)])]
            ),
            DashboardSection(
                id: "closed",
                title: "Closed",
                collapsed: true,
                rows: [
                    DashboardRow(
                        height: .medium,
                        widgets: [
                            makeWidget(section: "closed", row: 0, idx: 0),
                            makeWidget(section: "closed", row: 0, idx: 1),
                        ]
                    )
                ]
            ),
        ])

        let layout = DashboardLayoutResolver.resolve(
            document: doc, widthMode: .regular, isSectionExpanded: { !$0.collapsed })
        #expect(layout.sections.map(\.id) == ["open", "closed"])
        #expect(layout.sections[0].isExpanded && layout.sections[0].rows.count == 1)
        #expect(
            !layout.sections[1].isExpanded && layout.sections[1].widgetCount == 2 && layout.sections[1].rows.isEmpty)
        #expect(layout.visibleWidgetCount == 1)
    }

    @Test("Glance visibleSectionIDs allowlist filters sections in document order")
    func glanceSectionFilteringPreservesDocumentOrder() {
        let doc = makeDoc(
            ["alpha", "beta", "gamma"].map { sectionID in
                DashboardSection(
                    id: sectionID,
                    title: sectionID,
                    rows: [DashboardRow(height: .compact, widgets: [makeWidget(section: sectionID, row: 0, idx: 0)])]
                )
            })
        let layout = DashboardLayoutResolver.resolve(
            document: doc,
            widthMode: .regular,
            isSectionExpanded: { _ in true },
            visibleSectionIDs: ["gamma", "alpha"]
        )
        #expect(layout.sections.map(\.id) == ["alpha", "gamma"])
    }

    @Test("Corrupt local row exceeding 12 columns wraps defensively without zero-width slots")
    func corruptOverflowRowWrapsDefensively() {
        let section = DashboardSection(
            id: "corrupt",
            title: "Corrupt",
            rows: [
                DashboardRow(
                    height: .medium,
                    widgets: [
                        makeWidget(section: "corrupt", row: 0, idx: 0, span: 8),
                        makeWidget(section: "corrupt", row: 0, idx: 1, span: 8),
                    ])
            ]
        )
        let rows = DashboardLayoutResolver.resolveRows(for: section, widthMode: .regular)
        #expect(rows.count == 2)
        #expect(rows[0].slots.map(\.columnSpan) == [8])
        #expect(rows[0].trailingEmptyColumns == 4)
        #expect(rows[1].slots.map(\.columnSpan) == [8])
        #expect(rows[1].trailingEmptyColumns == 4)
    }

    @Test("Width mode matches ObserveShellLayoutMode for compact, regular, and nil size classes")
    func widthModeMatchesShellLayoutMode() {
        #if os(macOS)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .regular) == .regular)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .compact) == .regular)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: nil) == .regular)
        #else
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .regular) == .regular)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: .compact) == .compact)
            #expect(DashboardLayoutWidthMode.resolve(horizontalSizeClass: nil) == .compact)
        #endif
    }
}

extension DashboardLayoutResolverTests {
    fileprivate func makeMultiSectionBoard() -> DashboardDocument {
        makeDoc([
            DashboardSection(
                id: "overview",
                title: "Overview",
                rows: [
                    DashboardRow(
                        height: .compact,
                        widgets: [
                            makeWidget(section: "overview", row: 0, idx: 0, span: 4),
                            makeWidget(section: "overview", row: 0, idx: 1, span: 4),
                        ]
                    ),
                    DashboardRow(
                        height: .tall,
                        widgets: [
                            makeWidget(section: "overview", row: 1, idx: 0, span: 8),
                            makeWidget(section: "overview", row: 1, idx: 1, span: 4),
                        ]
                    ),
                ]
            ),
            DashboardSection(
                id: "details",
                title: "Details",
                rows: [
                    DashboardRow(height: .medium, widgets: [makeWidget(section: "details", row: 0, idx: 0, span: 6)])
                ]
            ),
        ])
    }

    fileprivate func makeWidget(section: String, row: Int, idx: Int, span: Int? = nil) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: section, rowIndex: row, widgetIndex: idx),
            kind: .known(.stat),
            title: "Widget \(row)-\(idx)",
            span: span,
            metric: "api.latency",
            aggregation: .p99
        )
    }

    fileprivate func makeDoc(_ sections: [DashboardSection]) -> DashboardDocument {
        DashboardDocument(dashboard: "layout-test", title: "Layout test", sections: sections)
    }
}
