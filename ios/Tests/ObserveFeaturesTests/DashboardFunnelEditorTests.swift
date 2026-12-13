// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Funnel Editor, YAML & Refactors")
struct DashboardFunnelEditorTests {
    @Test("Bundled funnel YAML and golden JSON round-trip identically")
    @MainActor
    func bundledFunnelYAMLRoundTripsIdentically() throws {
        let yamlText = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "funnel")
        let goldenData = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "funnel")
        let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenData)
        guard case .object(let goldenObject) = goldenValue else {
            Issue.record("Golden fixture 'funnel' is not a JSON object.")
            return
        }
        let expectedCanonicalJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)
        let parsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        #expect(parsedJSON == expectedCanonicalJSON)

        let reemittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: parsedJSON)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(reemittedYAML) == expectedCanonicalJSON)
    }

    @Test("Edit session supports stage reordering, layout toggle, and safe query/formula renames")
    @MainActor
    func editorStageReorderingLayoutToggleAndSafeRefactors() throws {
        let yamlText = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "funnel")
        let parsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        let session = try DashboardEditSession(rawJSON: parsedJSON, origin: .newBoard)
        let funnelID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)

        try session.updateWidget(id: funnelID) { mutation in
            mutation.setFunnelLayout(.horizontal)
            var reordered = mutation.widget.steps
            reordered.swapAt(0, 1)
            try mutation.setSteps(reordered)
        }
        let updated = try #require(session.widget(id: funnelID))
        #expect(updated.funnelLayout == .horizontal)
        #expect(updated.steps.map(\.stepID) == ["shipping", "cart", "paid"])

        let cartQueryID = try #require(session.draft.queries.first { $0.name == "checkout_cart" }?.id)
        let impact = try #require(session.namedQueryRefactorImpact(id: cartQueryID))
        #expect(impact.references.contains { $0.field.hasPrefix("steps[") && $0.field.hasSuffix(".query") })

        try session.renameNamedQuerySafely(id: cartQueryID, to: "cart_viewed")
        let afterQueryRename = try #require(session.widget(id: funnelID))
        #expect(afterQueryRename.steps[1].query == "cart_viewed")

        let secondFunnelID = try #require(session.draft.sections.first?.rows.first?.widgets.last?.id)
        let paidFormulaID = try #require(session.draft.formulas.first { $0.name == "paid_total" }?.id)
        let formulaImpact = try #require(session.namedFormulaRefactorImpact(id: paidFormulaID))
        #expect(formulaImpact.references.contains { $0.field == "steps[1].formula" })

        try session.renameNamedFormulaSafely(id: paidFormulaID, to: "completed_paid")
        let afterFormulaRename = try #require(session.widget(id: secondFunnelID))
        #expect(afterFormulaRename.steps[1].formula == "completed_paid")
    }

    @Test("Formula entry stays accessible with zero named formulas and omits empty formula from JSON")
    @MainActor
    func formulaEntryAccessibleWithZeroNamedFormulas() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "funnel-edit", title: "Funnel Edit")
        let seededID = try session.tapAddPaletteWidget(.funnel)
        try session.updateWidget(id: seededID) { mutation in
            try mutation.setSteps([
                DashboardFunnelStepDraft(stepID: "s1", label: "Start", query: nil, formula: "")
            ])
        }
        let draftStep = try #require(session.widget(id: seededID)?.steps.first)
        #expect(draftStep.formula == "")
        #expect(draftStep.compiledRawObject()["formula"] == nil)
    }
}
