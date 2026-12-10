// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("DashboardEditSession Lifecycle, Replacement & Determinism")
@MainActor
struct DashboardEditSessionLifecycleTests {
    @Test("Atomic replaceWorkingDocument preserves baseline and never partially mutates on failure")
    func atomicWorkingDocumentReplacement() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)

        let selectedWidgetID = session.draft.sections[0].rows[0].widgets[0].id
        try session.select(.widget(selectedWidgetID))
        try session.setTitle("My unsaved title")
        let priorDraft = session.draft
        let priorSnapshot = session.lastCompiledSnapshot

        #expect(throws: DashboardEditError.self) {
            try session.replaceWorkingDocument(with: Data("{invalid".utf8))
        }
        #expect(session.draft == priorDraft)
        #expect(session.selection == .widget(selectedWidgetID))
        #expect(session.lastCompiledSnapshot == priorSnapshot)

        let otherBoard = try DashboardEditSession.makeNewBoard(
            name: "different-board",
            title: "Different"
        )
        #expect(
            throws: DashboardEditError.immutableDashboardName(
                expected: "checkout-health",
                attempted: "different-board"
            )
        ) {
            try session.replaceWorkingDocument(with: otherBoard.baseline.canonicalJSON)
        }
        #expect(session.draft == priorDraft)
        #expect(session.selection == .widget(selectedWidgetID))

        var pastedObject = try decodeJSONObject(from: record.rawDocumentJSON)
        pastedObject["title"] = .string("Pasted from YAML")
        let pastedJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(pastedObject)

        try session.replaceWorkingDocument(with: pastedJSON)
        #expect(session.draft.title == "Pasted from YAML")
        #expect(session.baselineRevision == 3)
        #expect(session.isDirty)
        #expect(session.changedItemCount == 1)
        #expect(session.selection == .board)

        try session.replaceWorkingDocument(with: record.rawDocumentJSON)
        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)
    }

    @Test("Atomic replaceBaseline updates revision and clears dirty state on Reload Theirs")
    func atomicBaselineReplacement() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        try session.setTitle("Local edit before 409")
        #expect(session.isDirty)

        var rev4Object = try decodeJSONObject(from: record.rawDocumentJSON)
        rev4Object["title"] = .string("Server revision 4")
        let rev4DocJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(rev4Object)
        let rev4Doc = try DashboardDecoder.decodeDocument(from: rev4DocJSON)
        let rev4Record = DashboardRecord(
            name: record.name,
            revision: 4,
            createdAt: record.createdAt,
            updatedAt: Date(),
            updatedBy: "ci-bot",
            document: rev4Doc
        )

        try session.replaceBaseline(with: rev4Record)
        #expect(session.baselineRevision == 4)
        #expect(session.draft.title == "Server revision 4")
        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)

        let wrongBoard = try DashboardEditSession.makeNewBoard(name: "other", title: "Other")
        let wrongRecord = DashboardRecord(
            name: "other",
            revision: 5,
            createdAt: Date(),
            updatedAt: Date(),
            updatedBy: "ci-bot",
            document: wrongBoard.baseline.document
        )
        #expect(
            throws: DashboardEditError.immutableDashboardName(
                expected: "checkout-health",
                attempted: "other"
            )
        ) {
            try session.replaceBaseline(with: wrongRecord)
        }
        #expect(session.baselineRevision == 4)
    }

    @Test("Compilation failure identifies offending entity/field and preserves lastCompiledSnapshot")
    func nonDestructiveCompilationFailure() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithUnknownFields()
        let session = try DashboardEditSession(publishedRecord: record)
        let lastGoodSnapshot = session.lastCompiledSnapshot

        var corruptedDraft = session.draft
        let widgetID = corruptedDraft.sections[0].rows[0].widgets[0].id
        corruptedDraft.sections[0].rows[0].widgets[0].rawObject["future_weight"] = .double(.infinity)
        session.installDraftForCompilationVerification(corruptedDraft)

        do {
            _ = try session.compile()
            Issue.record("Expected compile() to fail on non-finite number")
        } catch let error as DashboardEditError {
            #expect(error.offendingEntity == .widget(id: widgetID, rawType: "stat", field: nil))
            #expect(error.errorDescription?.contains("Non-finite") == true)
        }

        #expect(session.lastCompiledSnapshot == lastGoodSnapshot)
        #expect(session.lastCompilationError != nil)

        session.discard()
        #expect(session.lastCompilationError == nil)
        #expect(try session.compile() == lastGoodSnapshot)
    }

    @Test("Canonical compilation is deterministic across mutation orders and discard/replay")
    func deterministicCanonicalCompilation() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let sessionA = try DashboardEditSession(publishedRecord: record)
        let sessionB = try DashboardEditSession(publishedRecord: record)

        try sessionA.setTitle("Deterministic Board")
        try sessionA.setRefresh("1m")
        _ = try sessionA.addNamedQuery(name: "zeta_q") { $0.setMetric("api.zeta") }
        _ = try sessionA.addNamedQuery(name: "alpha_q") { $0.setMetric("api.alpha") }
        _ = try sessionA.addNamedFormula(name: "z_rate", expression: "zeta_q / alpha_q")
        _ = try sessionA.addNamedFormula(name: "a_rate", expression: "alpha_q * 100")

        _ = try sessionB.addNamedFormula(name: "a_rate", expression: "alpha_q * 100")
        _ = try sessionB.addNamedFormula(name: "z_rate", expression: "zeta_q / alpha_q")
        _ = try sessionB.addNamedQuery(name: "alpha_q") { $0.setMetric("api.alpha") }
        _ = try sessionB.addNamedQuery(name: "zeta_q") { $0.setMetric("api.zeta") }
        try sessionB.setRefresh("1m")
        try sessionB.setTitle("Deterministic Board")

        let jsonA = try sessionA.compile().canonicalJSON
        let jsonB = try sessionB.compile().canonicalJSON
        #expect(jsonA == jsonB)

        sessionA.discard()
        #expect(try sessionA.compile().canonicalJSON == record.rawDocumentJSON)

        let text = try #require(String(data: jsonA, encoding: .utf8))
        #expect(!text.contains("\\/"))
        let alphaIdx = try #require(text.range(of: "\"alpha_q\"")?.lowerBound)
        let zetaIdx = try #require(text.range(of: "\"zeta_q\"")?.lowerBound)
        #expect(alphaIdx < zetaIdx)
    }

    @Test("Variables, named queries, named formulas, and sections expose deterministic summaries")
    func structuralSummaryAcrossAllEntityCategories() throws {
        let session = try DashboardEditSession.makeNewBoard(
            name: "summary-board",
            title: "Summary Board"
        )

        let varID = try session.addVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")
        let queryID = try session.addNamedQuery(name: "req_count") { query in
            query.setMetric("api.requests")
            query.setAggregation(.rate)
        }
        let formulaID = try session.addNamedFormula(name: "req_pct", expression: "req_count * 100")
        let newSectionID = try session.addSection(
            sectionID: "latency",
            title: "Latency",
            initialWidget: DashboardWidgetDraft.makeKnown(type: .timeseries, title: "p99")
        )

        try session.updateNamedQuery(id: queryID) { try $0.setName("requests_total") }
        try session.updateNamedFormula(id: formulaID, name: "requests_pct", expression: "requests_total * 100")
        #expect(session.namedQuery(id: queryID)?.name == "requests_total")
        #expect(session.namedFormula(id: formulaID)?.name == "requests_pct")

        let summary = session.structuralSummary
        #expect(summary.variablesAdded == 1)
        #expect(summary.namedQueriesAdded == 1)
        #expect(summary.namedFormulasAdded == 1)
        #expect(summary.sectionsAdded == 1)
        #expect(summary.rowsAdded == 1)
        #expect(summary.widgetsAdded == 1)
        #expect(summary.changedItemCount == 6)
        #expect(!summary.summaryLines.isEmpty)

        try session.removeVariable(id: varID)
        try session.removeNamedQuery(id: queryID)
        try session.removeNamedFormula(id: formulaID)
        try session.removeSection(id: newSectionID)

        #expect(!session.isDirty)
        #expect(session.changedItemCount == 0)
        #expect(session.structuralSummary.isEmpty)
        #expect(try session.compile().canonicalJSON == session.baseline.canonicalJSON)
    }

    private func decodeJSONObject(from data: Data) throws -> [String: JSONValue] {
        let value = try JSONDecoder().decode(JSONValue.self, from: data)
        return try #require(value.objectValue)
    }
}
