// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Diagram Editor, Refactoring & YAML Round-Trip")
@MainActor
struct DashboardDiagramEditorAndYAMLTests {
    @Test("Palette insertion seeds a valid static flowchart ready for immediate preview")
    func paletteInsertionSeedsReadyDiagram() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "diagram-edit", title: "Diagram Edit")
        let widgetID = try session.tapAddPaletteWidget(.diagram)
        let widget = try #require(session.widget(id: widgetID))

        #expect(widget.kind == .known(.diagram))
        #expect(widget.mermaid == DashboardWidgetSeedFactory.defaultDiagramMermaid)
        #expect(DashboardWidgetConfigurationReadiness.evaluate(widget) == .ready)

        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            widget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(diagnostics.isEmpty)
    }

    @Test("Inspector mutations, validation diagnostics, and finding mapper handle mermaid and bindings")
    func inspectorBindingMutationsValidationAndFindingMapper() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "diagram-val", title: "Diagram Validation")
        _ = try session.addNamedQuery(name: "checkout_p99") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("checkout.latency")
            mutation.setAggregation(.p99)
        }
        let widgetID = try session.tapAddPaletteWidget(.diagram)
        let originalDocument = try session.compile().document

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setMermaid("flowchart LR\n  api[Checkout API] orders@--> db[(Orders)]\n")
            try mutation.setBindings([
                DashboardDiagramBindingDraft(
                    target: "ghost",
                    query: "checkout_p99",
                    unit: "ms",
                    warnAbove: 500,
                    criticalAbove: 300
                )
            ])
        }

        let mutatedWidget = try #require(session.widget(id: widgetID))
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            mutatedWidget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(diagnostics.contains { $0.field == "bindings[0].target" })
        #expect(diagnostics.contains { $0.field == "bindings[0]" && $0.message.contains("critical_above") })

        // Server 422 findings on mermaid and bindings[...] map back to exact widget fields.
        let position = try #require(session.position(forWidgetID: widgetID))
        let mermaidFinding = DashboardValidationFinding(
            sectionID: position.sectionID,
            rowIndex: position.rowIndex,
            widgetIndex: position.widgetIndex,
            field: "mermaid",
            message: "syntax error"
        )
        let bindingFinding = DashboardValidationFinding(
            sectionID: position.sectionID,
            rowIndex: position.rowIndex,
            widgetIndex: position.widgetIndex,
            field: "bindings[0].target",
            message: "unknown target"
        )
        let mappedMermaid = DashboardValidationFindingMapper.map(mermaidFinding, in: session.draft)
        let mappedBinding = DashboardValidationFindingMapper.map(bindingFinding, in: session.draft)
        #expect(mappedMermaid.target == .widgetField(id: widgetID, field: .mermaid))
        #expect(mappedBinding.target == .widgetField(id: widgetID, field: .bindings))
        #expect(mappedMermaid.isRepresentedByControl)
        #expect(mappedBinding.isRepresentedByControl)
        #expect(originalDocument.dashboard == "diagram-val")
    }

    @Test("Renaming named queries and formulas rewrites diagram bindings atomically")
    func renameRefactoringUpdatesDiagramBindingsAtomically() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "diagram-refactor", title: "Diagram Refactor")
        let p99ID = try session.addNamedQuery(name: "checkout_p99") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("checkout.latency")
            mutation.setAggregation(.p99)
        }
        _ = try session.addNamedQuery(name: "checkout_errors") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("checkout.errors")
            mutation.setAggregation(.sum)
        }
        _ = try session.addNamedQuery(name: "checkout_total") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("checkout.requests")
            mutation.setAggregation(.sum)
        }
        let errFormulaID = try session.addNamedFormula(
            name: "error_rate",
            expression: "checkout_errors / checkout_total * 100"
        )

        let widgetID = try session.tapAddPaletteWidget(.diagram)
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setMermaid("flowchart LR\n  api[API] orders@--> db[(DB)]\n")
            try mutation.setBindings([
                DashboardDiagramBindingDraft(target: "api", query: "checkout_p99", unit: "ms"),
                DashboardDiagramBindingDraft(target: "orders", formula: "error_rate", unit: "%"),
            ])
        }

        let queryImpact = try #require(session.namedQueryRefactorImpact(id: p99ID))
        #expect(queryImpact.references.contains { $0.field == "bindings[0].query" })

        let formulaImpact = try #require(session.namedFormulaRefactorImpact(id: errFormulaID))
        #expect(formulaImpact.references.contains { $0.field == "bindings[1].formula" })

        try session.renameNamedQuerySafely(id: p99ID, to: "api_p99")
        try session.renameNamedFormulaSafely(id: errFormulaID, to: "checkout_err_pct")

        let updated = try #require(session.widget(id: widgetID))
        #expect(updated.bindings[0].query == "api_p99")
        #expect(updated.bindings[1].formula == "checkout_err_pct")
    }

    @Test("YAML emission preserves mermaid as a literal block scalar and round-trips losslessly")
    func yamlLiteralBlockRoundTripMatchesGoldenFixture() throws {
        let goldenData = try ObserveContractFixtures.rawDashboardData(named: "valid_diagram_flowchart.golden")
        let document = try DashboardDecoder.decodeDocument(from: goldenData)
        let session = try DashboardEditSession(
            publishedRecord: DashboardRuntimeTestFixtures.makePublishedRecord(document: document))

        let compiled = try session.compile()
        let yamlText = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(yamlText.contains("mermaid: |\n"))
        #expect(yamlText.contains("- target: api"))
        #expect(yamlText.contains("warn_above: 300"))

        let compiledData = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        let reparsedDoc = try DashboardDecoder.decodeDocument(from: compiledData)
        #expect(reparsedDoc == document)
    }

    @Test("Formula mode remains active without declared named formulas and when clearing inline text")
    func formulaModeRemainsAccessibleWithoutNamedFormulasAndOnClear() {
        var binding = DashboardDiagramBindingDraft(target: "api", query: "checkout_p99")
        #expect(!DashboardDiagramBindingModeEditor.isFormulaMode(binding))

        // Switching to Formula when draft declares zero named formulas must enter and stay in Formula mode.
        DashboardDiagramBindingModeEditor.switchSourceMode(
            &binding,
            toFormula: true,
            availableFormulas: [],
            availableQueries: ["checkout_p99"]
        )
        #expect(DashboardDiagramBindingModeEditor.isFormulaMode(binding))
        #expect(binding.query == nil)
        #expect(binding.formula == "")

        // Authoring and then clearing an inline formula keeps Formula mode active.
        binding.formula = "checkout_errors / checkout_total * 100"
        #expect(DashboardDiagramBindingModeEditor.isFormulaMode(binding))
        binding.formula = ""
        #expect(DashboardDiagramBindingModeEditor.isFormulaMode(binding))
        #expect(binding.synchronizedRawObject()["formula"] == nil)

        // Switching back to Query mode clears formula and agg_order and restores a declared query.
        binding.aggregationOrder = .after
        DashboardDiagramBindingModeEditor.switchSourceMode(
            &binding,
            toFormula: false,
            availableFormulas: [],
            availableQueries: ["checkout_p99"]
        )
        #expect(!DashboardDiagramBindingModeEditor.isFormulaMode(binding))
        #expect(binding.formula == nil)
        #expect(binding.aggregationOrder == nil)
        #expect(binding.query == "checkout_p99")
    }
}
