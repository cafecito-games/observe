// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("DashboardEditSession Round-Trip & Seeds")
@MainActor
struct DashboardEditSessionRoundTripTests {
    @Test("Published complete v1 record round-trips byte-identically with zero ephemeral IDs")
    func completeVersion1RecordRoundTrip() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        #expect(session.dashboardName == "checkout-health")
        #expect(session.baselineRevision == 3)
        #expect(session.origin.source == .published)
        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)
        #expect(session.structuralSummary.isEmpty)

        let presentTypes = Set(
            session.draft.sections
                .flatMap(\.rows)
                .flatMap(\.widgets)
                .compactMap { $0.kind.knownType }
        )
        let expectedLegacyTypes = Set(DashboardWidgetType.allCases).subtracting([
            .pie, .calendarHeatmap, .statusGrid, .funnel, .geoMap, .diagram, .stateTimeline, .treemap, .scatter,
        ])
        #expect(presentTypes == expectedLegacyTypes)

        let compiled = try session.compile()
        #expect(compiled.canonicalJSON == record.rawDocumentJSON)
        #expect(compiled.document == record.document)
        try assertNoEphemeralUUIDsSerialized(in: compiled.canonicalJSON, draft: session.draft)
    }

    @Test("Board, variable, glance, query, and formula v1 fields edit losslessly and discard cleanly")
    func editBoardAndQueryVersion1Fields() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        try session.setTitle("Checkout health v2")
        try session.setProject("payments-core")
        try session.setRange("24h")
        try session.setRefresh("1m")
        try session.updateGlance { glance in
            glance.setSections(["overview", "deep-dive"])
            glance.setDimAfter("23:00")
            glance.setAlertTakeover(.warning)
        }

        let serviceVarID = try #require(session.draft.variables.first { $0.name == "service" }?.id)
        try session.updateVariable(id: serviceVarID) { $0.setDefaultValue("payments-api") }

        let latencyQueryID = try #require(session.draft.queries.first { $0.name == "checkout_latency" }?.id)
        try session.updateNamedQuery(id: latencyQueryID) { query in
            query.setProject("payments-core")
            query.setMetric("payments.latency")
            query.setWhereFilters(["service": "$service", "region": "us-east"])
            query.setGroupBy(["service", "region"])
            try query.setTop(10)
            query.setAggregation(.p95)
            query.setStep("5m")
            query.setRange("3h")
        }

        let formulaID = try #require(session.draft.formulas.first { $0.name == "error_rate" }?.id)
        try session.updateNamedFormula(id: formulaID, expression: "(errors / total) * 100")

        let decoded = try session.compile().document
        #expect(decoded.title == "Checkout health v2")
        #expect(decoded.project == "payments-core")
        #expect(decoded.range == "24h")
        #expect(decoded.refresh == "1m")
        #expect(decoded.glance?.alertTakeover == .warning)
        #expect(decoded.variables.first { $0.name == "service" }?.defaultValue == "payments-api")
        #expect(decoded.queries["checkout_latency"]?.top == 10)
        #expect(decoded.formulas["error_rate"] == "(errors / total) * 100")

        session.discard()
        #expect(!session.isDirty)
        #expect(try session.compile().canonicalJSON == record.rawDocumentJSON)
    }

    @Test("Widget v1 fields including colour_by, threshold, transactions, and markdown edit losslessly")
    func editWidgetVersion1Fields() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        let statWidgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)
        try session.updateWidget(id: statWidgetID) { widget in
            widget.setTitle("p95 checkout")
            widget.setUnit("ms")
            widget.setSparkline(false)
            try widget.updateColourBy { colour in
                try colour.setWarnAbove(550)
                try colour.setCriticalAbove(900)
                try colour.setWarnBelow(nil)
                try colour.setCriticalBelow(nil)
            }
        }

        let meterWidgetID = session.draft.sections[0].rows[0].widgets[1].id
        try session.updateWidget(id: meterWidgetID) { widget in
            widget.setAggregationOrder(.before)
            try widget.setOf(10.0)
        }

        let timeseriesWidgetID = session.draft.sections[0].rows[1].widgets[0].id
        try session.updateWidget(id: timeseriesWidgetID) { widget in
            try widget.updateThreshold { threshold in
                threshold.setOperator(.greaterThan)
                try threshold.setValue(950)
                threshold.setLabel("Updated SLO")
            }
        }

        let txWidgetID = session.draft.sections[1].rows[3].widgets[0].id
        try session.updateWidget(id: txWidgetID) { widget in
            widget.setService("payments-api")
            widget.setOperation("http.client")
            widget.setName("POST /charge")
            try widget.setMinimumDurationMilliseconds(125.25)
            try widget.setLimit(25)
        }

        let noteWidgetID = session.draft.sections[1].rows[3].widgets[1].id
        try session.updateWidget(id: noteWidgetID) { $0.setMarkdown("Updated **runbook** text.") }

        let decoded = try session.compile().document
        #expect(decoded.sections[0].rows[0].widgets[0].colourBy?.warnAbove == 550)
        #expect(decoded.sections[0].rows[0].widgets[1].of == 10.0)
        #expect(decoded.sections[0].rows[1].widgets[0].threshold?.label == "Updated SLO")
        #expect(decoded.sections[1].rows[3].widgets[0].minimumDurationMilliseconds == 125.25)
        #expect(decoded.sections[1].rows[3].widgets[1].markdown == "Updated **runbook** text.")
    }

    @Test("New board, local record, built-in catalog entry, and duplicate seeds initialize properly")
    func sessionInitializationOrigins() throws {
        let newSession = try DashboardEditSession.makeNewBoard(
            name: "payments-ops",
            title: "Payments Ops",
            project: "payments"
        )
        #expect(newSession.dashboardName == "payments-ops")
        #expect(newSession.baselineRevision == nil)
        #expect(newSession.origin == .newBoard)
        #expect(!newSession.isDirty)
        let starterWidget = try #require(newSession.draft.sections[0].rows[0].widgets.first)
        #expect(starterWidget.span == 12)
        #expect(starterWidget.markdown == DashboardEditSession.starterNoteMarkdown)
        #expect(newSession.selection == .widget(starterWidget.id))

        let localRecord = LocalDashboardRecord(
            stableID: "local-uuid-1",
            serverProfileID: "profile-1",
            dashboardName: "payments-ops",
            title: "Payments Ops",
            rawJSON: newSession.baseline.canonicalJSON,
            createdAt: Date(),
            updatedAt: Date()
        )
        let localSession = try DashboardEditSession(localRecord: localRecord)
        #expect(localSession.baselineRevision == nil)
        #expect(localSession.origin.source == .local)

        let onCallDoc = try BuiltInDashboards.decodeOnCall()
        let onCallEntry = DashboardCatalogEntry(
            id: .builtInOnCall,
            dashboardName: BuiltInDashboards.onCallID,
            title: BuiltInDashboards.onCallTitle,
            widgetCount: onCallDoc.widgetCount,
            documentState: .loaded(onCallDoc)
        )
        let builtInSession = try DashboardEditSession(catalogEntry: onCallEntry)
        #expect(builtInSession.baselineRevision == nil)
        #expect(builtInSession.origin.source == .builtIn)
    }

    @Test("Lossless duplicate preserves version and unknown fields while updating only dashboard and title")
    func losslessDuplicatePreservesUnknownFields() throws {
        let unknownRecord = try ObserveContractFixtures.dashboardRecordWithUnknownFields()
        let duplicated = try DashboardEditSession.makeDuplicate(
            from: unknownRecord.document,
            newName: "forward-compat-copy",
            newTitle: "Forward compatible copy",
            sourceCatalogID: DashboardCatalogID(source: .published, stableID: unknownRecord.name)
        )
        #expect(duplicated.dashboardName == "forward-compat-copy")
        #expect(duplicated.draft.title == "Forward compatible copy")
        #expect(duplicated.draft.version == 2)
        #expect(duplicated.baselineRevision == nil)
        #expect(duplicated.origin.source == .local)
        #expect(!duplicated.isDirty)
        #expect(duplicated.draft.unknownFields["future_board_badge"] != nil)
        #expect(
            duplicated.draft.sections[0].rows[0].widgets[0].unknownFields["future_sparkline_style"]
                == .string("area")
        )
    }

    @Test("Corrupt baseline, invalid new-board name, and unhydrated published entry fail closed")
    func failClosedSessionInitialization() throws {
        let corruptLocal = LocalDashboardRecord(
            stableID: "corrupt-1",
            serverProfileID: "profile-1",
            dashboardName: "corrupt",
            title: "Corrupt",
            rawJSON: Data("{not valid json".utf8),
            createdAt: Date(),
            updatedAt: Date()
        )
        #expect(throws: DashboardEditError.self) {
            _ = try DashboardEditSession(localRecord: corruptLocal)
        }

        let unhydratedPublished = DashboardCatalogEntry(
            id: DashboardCatalogID(source: .published, stableID: "checkout-health"),
            dashboardName: "checkout-health",
            title: "Checkout health",
            revision: 3,
            documentState: .loading,
            publishedRecord: nil
        )
        #expect(throws: DashboardEditError.self) {
            _ = try DashboardEditSession(catalogEntry: unhydratedPublished)
        }

        #expect(throws: DashboardEditError.self) {
            _ = try DashboardEditSession.makeNewBoard(name: "Bad Name!", title: "Valid")
        }
        #expect(throws: DashboardEditError.self) {
            _ = try DashboardEditSession.makeNewBoard(name: "-leading-dash", title: "Valid")
        }
        #expect(throws: DashboardEditError.self) {
            _ = try DashboardEditSession.makeNewBoard(name: "valid-name", title: "   ")
        }
    }

    private func assertNoEphemeralUUIDsSerialized(
        in canonicalJSON: Data,
        draft: DashboardDocumentDraft
    ) throws {
        let text = try #require(String(data: canonicalJSON, encoding: .utf8))
        let allIDs: [UUID] =
            draft.variables.map(\.id)
            + draft.queries.map(\.id)
            + draft.formulas.map(\.id)
            + draft.sections.map(\.id)
            + draft.sections.flatMap(\.rows).map(\.id)
            + draft.sections.flatMap(\.rows).flatMap(\.widgets).map(\.id)
        for id in allIDs {
            #expect(!text.contains(id.uuidString))
        }
    }
}

extension DashboardEditSessionRoundTripTests {
    @Test("Meter style edits round-trip through YAML projection and decode without losing sibling or unknown fields")
    func meterStyleEditAndYAMLRoundTrip() throws {
        let legacySession = try DashboardEditSession(rawJSON: Self.meterStyleRoundTripJSON, origin: .newBoard)
        let meterID = try #require(legacySession.draft.sections[0].rows[0].widgets.first?.id)
        let initialWidget = try #require(legacySession.widget(id: meterID))
        #expect(initialWidget.style == nil && initialWidget.effectiveMeterStyle == .linear)
        #expect(initialWidget.rawObject["style"] == nil)

        let untouchedCompiled = try legacySession.compile()
        let untouchedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: untouchedCompiled.canonicalJSON)
        #expect(!untouchedYAML.contains("style:"))

        try legacySession.updateWidget(id: meterID) { $0.setStyle(.radial) }
        let radialCompiled = try legacySession.compile()
        let projectedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: radialCompiled.canonicalJSON)
        let ofRange = try #require(projectedYAML.range(of: "of: 100\n"))
        let styleRange = try #require(projectedYAML.range(of: "style: radial\n"))
        #expect(ofRange.lowerBound < styleRange.lowerBound)

        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(projectedYAML)
        let reopenedSession = try DashboardEditSession(rawJSON: reparsedJSON, origin: .newBoard)
        let reopened = try #require(reopenedSession.draft.sections[0].rows[0].widgets.first)
        #expect(reopened.style == .radial && reopened.effectiveMeterStyle == .radial)
        #expect(reopened.of == 100 && reopened.unit == "%" && reopened.formula == "acquired / limit * 100")
        #expect(reopened.aggregationOrder == .before)
        #expect(reopened.colourBy?.warnAbove == 75 && reopened.colourBy?.criticalAbove == 90)
        #expect(reopened.unknownFields["x_custom_badge"] == .string("primary"))
        #expect(reopened.duplicateWithFreshIdentity().style == .radial)
    }

    private static let meterStyleRoundTripJSON = Data(
        """
        {
          "version": 1,
          "dashboard": "pool-board",
          "title": "Pool Board",
          "queries": {
            "acquired": {"metric": "db.pool.connections.acquired"},
            "limit": {"metric": "db.pool.connections.max"}
          },
          "sections": [{
            "id": "pool",
            "title": "Pool",
            "rows": [{
              "height": "medium",
              "widgets": [{
                "type": "meter",
                "title": "Connection pool",
                "formula": "acquired / limit * 100",
                "agg": "last",
                "agg_order": "before",
                "of": 100,
                "unit": "%",
                "colour_by": {"warn_above": 75, "critical_above": 90},
                "x_custom_badge": "primary"
              }]
            }]
          }]
        }
        """.utf8
    )
}
