// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Widget Palette, Seeds & Tap-to-Add Placement")
@MainActor
struct DashboardPaletteAndSeedTests {
    @Test("Palette catalog covers all widget types matching viewer titles and icons")
    func catalogCoversAllWidgetTypesMatchingViewerVocabulary() {
        let items = DashboardWidgetPaletteCatalog.allItems
        #expect(items.count == DashboardWidgetType.allCases.count)
        #expect(DashboardWidgetType.allCases.count == 28)
        #expect(Set(items.map(\.widgetType)) == Set(DashboardWidgetType.allCases))

        for item in items {
            #expect(!item.title.isEmpty)
            #expect(!item.subtitle.isEmpty)
            #expect(!item.systemImage.isEmpty)

            let wireWidget = DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
                kind: .known(item.widgetType)
            )
            #expect(DashboardWidgetDisplayTitle.resolve(for: wireWidget) == item.title)
        }
    }

    @Test("Palette grouping and search filter across titles, wire types, and keywords")
    func paletteGroupingAndSearch() {
        let allSections = DashboardWidgetPaletteCatalog.groupedSections()
        #expect(allSections.count == 3)
        #expect(allSections.flatMap(\.items).count == DashboardWidgetType.allCases.count)

        let lineResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "line chart")
            .flatMap(\.items)
        #expect(lineResults.contains { $0.widgetType == .timeseries })

        let issueResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "issue_list")
            .flatMap(\.items)
        #expect(issueResults.map(\.widgetType) == [.issueList])

        let histogramResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "HISTOGRAM")
            .flatMap(\.items)
        #expect(histogramResults.map(\.widgetType) == [.histogram])

        for noteQuery in ["markdown", "table", "checklist", "runbook", "triage", "note"] {
            let noteResults = DashboardWidgetPaletteCatalog.groupedSections(matching: noteQuery)
                .flatMap(\.items)
            #expect(noteResults.contains { $0.widgetType == .note })
        }
        #expect(DashboardWidgetPaletteCatalog.item(for: .note).title == "Note")

        let boxPlotTypeResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "box_plot")
            .flatMap(\.items)
        #expect(boxPlotTypeResults.map(\.widgetType) == [.boxPlot])

        let quartilesResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "quartiles")
            .flatMap(\.items)
        #expect(quartilesResults.map(\.widgetType) == [.boxPlot])

        let serviceGraphResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "service_graph")
            .flatMap(\.items)
        #expect(serviceGraphResults.map(\.widgetType) == [.serviceGraph])

        let statusGridResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "fleet")
            .flatMap(\.items)
        #expect(statusGridResults.map(\.widgetType) == [.statusGrid])

        let scatterResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "scatter")
            .flatMap(\.items)
        #expect(scatterResults.map(\.widgetType) == [.scatter])

        let calendarHeatmapResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "calendar")
            .flatMap(\.items)
        #expect(calendarHeatmapResults.map(\.widgetType) == [.calendarHeatmap])

        let geoMapResults = DashboardWidgetPaletteCatalog.groupedSections(matching: "choropleth")
            .flatMap(\.items)
        #expect(geoMapResults.map(\.widgetType) == [.geoMap])

        let noMatches = DashboardWidgetPaletteCatalog.groupedSections(matching: "nonexistent-xyz")
        #expect(noMatches.isEmpty)
    }

    @Test("All widget minimal seeds compile cleanly and report accurate Needs Configuration state")
    func allWidgetSeedsCompileAndReportReadiness() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "seed-check", title: "Seed Check")
        let expectedNeedsConfig: Set<DashboardWidgetType> = [
            .stat, .meter, .timeseries, .quantileBand, .stackedArea, .bar, .pie, .heatmap, .calendarHeatmap,
            .statusGrid, .histogram, .boxPlot, .funnel, .geoMap, .stateTimeline, .treemap, .scatter, .serviceGraph,
            .table,
        ]

        for widgetType in DashboardWidgetType.allCases {
            try session.select(.board)
            let newID = try session.tapAddPaletteWidget(widgetType)
            let widget = try #require(session.widget(id: newID))
            let readiness = DashboardWidgetConfigurationReadiness.evaluate(widget)

            if expectedNeedsConfig.contains(widgetType) {
                #expect(readiness.needsConfiguration)
                #expect(readiness.primaryReason != nil)
            } else {
                #expect(readiness == .ready)
            }
            assertSeedDefaults(for: widgetType, widget: widget)
        }

        let compiled = try session.compile()
        #expect(compiled.document.sections.first?.rows.count == 1 + DashboardWidgetType.allCases.count)

        // Configuring a metric-backed widget transitions it to `.ready`.
        let statID = try #require(
            session.draft.sections.first?.rows.flatMap(\.widgets).first { $0.kind == .known(.stat) }?.id
        )
        try session.updateWidget(id: statID) { $0.setMetric("api.latency") }
        let updatedStat = try #require(session.widget(id: statID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(updatedStat) == .ready)

        let serviceGraphID = try #require(
            session.draft.sections.first?.rows.flatMap(\.widgets).first { $0.kind == .known(.serviceGraph) }?.id
        )
        let rawServiceGraph = try #require(session.widget(id: serviceGraphID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(rawServiceGraph, boardProject: "checkout-api") == .ready)
        try session.updateWidget(id: serviceGraphID) { $0.setProject("checkout-api") }
        let updatedServiceGraph = try #require(session.widget(id: serviceGraphID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(updatedServiceGraph) == .ready)
    }

    private func assertSeedDefaults(for widgetType: DashboardWidgetType, widget: DashboardWidgetDraft) {
        switch widgetType {
        case .meter:
            #expect(widget.of == DashboardWidgetSeedFactory.defaultMeterDenominator)
        case .stackedArea, .pie, .treemap, .funnel:
            #expect(widget.aggregation == .sum)
        case .calendarHeatmap:
            #expect(widget.aggregation == .sum)
            #expect(widget.timeZone == DashboardWidget.defaultCalendarHeatmapTimeZone)
        case .statusGrid:
            #expect(widget.aggregation == .last)
            #expect(widget.freshness == "5m")
            #expect(widget.statusSort == .name)
            #expect(widget.colourBy?.warnAbove == 80)
            #expect(widget.colourBy?.criticalAbove == 95)
        case .geoMap:
            #expect(widget.mapScope == .world)
        case .stateTimeline:
            #expect(widget.aggregation == .last)
            #expect(widget.stateMap.count == 2)
        case .note:
            #expect(widget.markdown == DashboardWidgetSeedFactory.defaultNoteMarkdown)
        case .diagram:
            #expect(widget.mermaid == DashboardWidgetSeedFactory.defaultDiagramMermaid)
        default:
            break
        }
    }

    @Test("Tap-to-add inserts after selected widget with capacity or creates a medium row below when full")
    func tapToAddWithSelectedWidget() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "tap-widget", title: "Tap Widget")
        let firstWidgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)
        try session.select(.widget(firstWidgetID))

        // Row has [12] -> capacity 11 -> inserts after selected widget with 3 cols ([9, 3]).
        let addedID = try session.tapAddPaletteWidget(.stat)
        #expect(session.selection == .widget(addedID))
        let row0 = session.draft.sections[0].rows[0]
        #expect(row0.widgets.count == 2)
        #expect(row0.widgets[1].id == addedID)
        #expect(row0.widgets.map(\.span) == [9, 3])

        // Fill row0 up to 12 one-column widgets.
        for _ in 0..<10 {
            _ = try session.tapAddPaletteWidget(.note)
        }
        #expect(session.draft.sections[0].rows[0].widgets.count == 12)
        #expect(session.draft.sections[0].rows[0].widgets.map(\.span) == Array(repeating: 1, count: 12))

        // Row0 is now full -> tapping adds a new medium 12-column row immediately below row0.
        let overflowID = try session.tapAddPaletteWidget(.alertStatus)
        #expect(session.selection == .widget(overflowID))
        #expect(session.draft.sections[0].rows.count == 2)
        let row1 = session.draft.sections[0].rows[1]
        #expect(row1.height == .medium)
        #expect(row1.widgets.count == 1)
        #expect(row1.widgets[0].id == overflowID)
        #expect(row1.widgets[0].span == 12)
    }

    @Test("Tap-to-add respects selected row, selected section, and no-selection placement rules")
    func tapToAddWithRowSectionAndBoardSelection() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "tap-containers", title: "Tap Containers")
        let section0ID = session.draft.sections[0].id
        let row0ID = session.draft.sections[0].rows[0].id
        let (section1ID, _) = try session.createSectionWithInitialWidget(
            sectionID: "second",
            title: "Second",
            initialWidgetType: .issueList
        )

        // Selected row with capacity -> appends to end of that row.
        try session.select(.row(row0ID))
        let rowAppendedID = try session.tapAddPaletteWidget(.timeseries)
        #expect(session.draft.sections[0].rows[0].widgets.last?.id == rowAppendedID)
        #expect(session.draft.sections[0].rows[0].widgets.map(\.span) == [9, 3])

        // Selected section -> appends a new medium row to that section (not the last section).
        try session.select(.section(section0ID))
        let sectionRowWidgetID = try session.tapAddPaletteWidget(.logVolume)
        #expect(session.draft.sections[0].rows.count == 2)
        #expect(session.draft.sections[0].rows[1].height == .medium)
        #expect(session.draft.sections[0].rows[1].widgets.first?.id == sectionRowWidgetID)
        #expect(session.draft.sections[0].rows[1].widgets.first?.span == 12)

        // No canvas selection (.board) -> appends a new medium row to the last section.
        try session.select(.board)
        let lastSectionWidgetID = try session.tapAddPaletteWidget(.transactions)
        let lastSection = try #require(session.section(id: section1ID))
        #expect(lastSection.rows.count == 2)
        #expect(lastSection.rows[1].height == .medium)
        #expect(lastSection.rows[1].widgets.first?.id == lastSectionWidgetID)
        #expect(lastSection.rows[1].widgets.first?.span == 12)
    }
}
