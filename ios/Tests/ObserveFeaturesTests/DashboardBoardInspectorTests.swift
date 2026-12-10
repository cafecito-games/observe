// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Board, Variable, Query, and Formula Inspectors (#243)")
struct DashboardBoardInspectorTests {
    @Test("Board and glance validation enforces title, positive durations, HH:MM, and known sections")
    func boardAndGlanceValidation() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "api-health", title: "API Health")
        #expect(DashboardInspectorValidation.validateBoard(session.draft).isEmpty)

        #expect(DashboardInspectorValidation.isValidClockTime("00:00"))
        #expect(DashboardInspectorValidation.isValidClockTime("23:59"))
        #expect(!DashboardInspectorValidation.isValidClockTime("24:00"))
        #expect(!DashboardInspectorValidation.isValidClockTime("9:00"))
        #expect(!DashboardInspectorValidation.isValidClockTime("22:60"))

        #expect(DashboardInspectorValidation.isValidPositiveDuration("30s"))
        #expect(DashboardInspectorValidation.isValidPositiveDuration("1h30m"))
        #expect(!DashboardInspectorValidation.isValidPositiveDuration("0s"))
        #expect(!DashboardInspectorValidation.isValidPositiveDuration("-5m"))
        #expect(!DashboardInspectorValidation.isValidPositiveDuration("not-a-duration"))

        try session.setProject("$missing_project")
        try session.setRange("bad-range")
        try session.setRefresh("0s")
        try session.updateGlance { mutation in
            mutation.setSections(["overview", "unknown-section", "overview"])
            mutation.setDimAfter("25:00")
            mutation.setAlertTakeover(.critical)
        }

        let fields = Set(DashboardInspectorValidation.validateBoard(session.draft).compactMap(\.field))
        #expect(fields.contains("project"))
        #expect(fields.contains("range"))
        #expect(fields.contains("refresh"))
        #expect(fields.contains("glance.sections[1]"))
        #expect(fields.contains("glance.sections[2]"))
        #expect(fields.contains("glance.dim_after"))

        #expect(throws: DashboardEditError.self) {
            try session.setDashboardName("renamed-key")
        }
    }

    @Test("Variable rename rewrites exact $name tokens while preserving $$ escapes and unknown fields")
    func variableSafeRenameAndUnknownPreservation() throws {
        let session = try DashboardEditSession(rawJSON: Self.variableRefactorJSON, origin: .newBoard)
        let variableID = try #require(session.draft.variables.first?.id)

        let impact = try #require(session.variableRefactorImpact(id: variableID))
        #expect(impact.references.count >= 5)
        #expect(impact.hasWarnings)

        try session.renameVariableSafely(id: variableID, to: "environment")

        #expect(session.draft.variables.first?.name == "environment")
        #expect(session.draft.variables.first?.unknownFields["x_var_meta"] == .string("keep"))
        #expect(session.draft.project == "$environment")
        #expect(session.draft.title == "Service $env overview")
        #expect(session.draft.unknownFields["future_board_flag"] == .string("keep-$env"))

        let query = try #require(session.draft.queries.first)
        #expect(query.project == "$environment")
        #expect(query.whereFilters["env"] == "$environment")
        #expect(query.whereFilters["other"] == "$env_suffix")
        #expect(query.whereFilters["literal"] == "$$env")

        let widget = try #require(session.draft.sections[0].rows[0].widgets.first)
        #expect(widget.title == "Issues in $env")
        #expect(widget.service == "$environment")
        #expect(widget.search == "env:$environment $$env $env_other")
        #expect(widget.whereFilters["cluster"] == "$environment")
        #expect(widget.unknownFields["x_widget_ext"] == .object(["ref": .string("$env")]))
    }

    @Test("Variable mode switch, duplicate/invalid validation, and deterministic delete selection")
    func variableModeSwitchAndDelete() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "vars-test", title: "Vars")
        let firstID = try session.addVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")
        let secondID = try session.addVariable(name: "region", from: .dimension)
        try session.select(.variable(firstID))

        #expect(DashboardInspectorValidation.validateVariableName("env", in: session.draft) != nil)
        #expect(DashboardInspectorValidation.validateVariableName("123bad", in: session.draft) != nil)

        let switchPlan = try #require(session.planVariableModeSwitch(id: firstID, to: .dimension))
        #expect(switchPlan.requiresConfirmation)
        #expect(switchPlan.fieldsToClear == ["values"])

        try session.applyVariableModeSwitch(id: firstID, to: .dimension)
        #expect(session.variable(id: firstID)?.from == .dimension)
        #expect(session.variable(id: firstID)?.values.isEmpty == true)

        try session.removeVariableWithDeterministicSelection(id: firstID)
        #expect(session.selection == .variable(secondID))

        try session.removeVariableWithDeterministicSelection(id: secondID)
        #expect(session.selection == .board)
    }

    @Test("Named query & formula validation enforces reserved names, shared namespace, and operand top")
    func namedQueryAndFormulaNamespaceRules() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "ns-test", title: "Namespace")
        let queryID = try session.addNamedQuery(name: "errors") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.errors")
            try mutation.setTop(5)
        }
        _ = try session.addNamedFormula(name: "error_rate", expression: "errors * 100")

        #expect(
            DashboardInspectorValidation.validateSharedQueryOrFormulaName(
                "sum",
                kind: .query,
                in: session.draft
            ) != nil
        )
        #expect(
            DashboardInspectorValidation.validateSharedQueryOrFormulaName(
                "RATE",
                kind: .formula,
                in: session.draft
            ) != nil
        )
        #expect(
            DashboardInspectorValidation.validateSharedQueryOrFormulaName(
                "error_rate",
                kind: .query,
                in: session.draft
            ) != nil
        )
        #expect(
            DashboardInspectorValidation.validateSharedQueryOrFormulaName(
                "errors",
                kind: .formula,
                in: session.draft
            ) != nil
        )

        let refIndex = session.makeReferenceIndex()
        let query = try #require(session.namedQuery(id: queryID))
        let queryDiagnostics = DashboardInspectorValidation.validateNamedQuery(
            query,
            in: session.draft,
            referenceIndex: refIndex
        )
        #expect(queryDiagnostics.contains { $0.field == "top" && $0.severity == .warning })
    }

    @Test("Named query rename updates exact widget queries and AST tokens, blocking on broken formulas")
    func namedQuerySafeRenameAndUnparsableBlock() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "q-rename", title: "Query Rename")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let errorsID = try session.addNamedQuery(name: "err") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.errors")
            mutation.setAggregation(.sum)
        }
        _ = try session.addNamedQuery(name: "err_total") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.requests")
            mutation.setAggregation(.sum)
        }
        let formulaID = try session.addNamedFormula(name: "ratio", expression: "err / err_total * 100")

        let queryWidgetID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: queryWidgetID) { $0.setQuery("err") }

        let formulaWidgetID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: formulaWidgetID) { $0.setFormula("err / err_total") }

        try session.renameNamedQuerySafely(id: errorsID, to: "http_errors")

        #expect(session.namedQuery(id: errorsID)?.name == "http_errors")
        #expect(session.namedFormula(id: formulaID)?.expression == "http_errors / err_total * 100")
        #expect(session.widget(id: queryWidgetID)?.query == "http_errors")
        #expect(session.widget(id: formulaWidgetID)?.formula == "http_errors / err_total")

        try session.updateNamedFormula(id: formulaID, expression: "http_errors / (")
        let snapshotBefore = session.draft
        #expect(throws: DashboardInspectorRefactorError.self) {
            try session.renameNamedQuerySafely(id: errorsID, to: "renamed_again")
        }
        #expect(session.draft == snapshotBefore)
    }

    @Test("Named query source switch discloses incompatible fields and preserves unknown keys")
    func namedQuerySourceSwitchConfirmation() throws {
        let session = try DashboardEditSession(rawJSON: Self.querySwitchJSON, origin: .newBoard)
        let queryID = try #require(session.draft.queries.first?.id)

        let plan = try #require(session.planNamedQuerySourceSwitch(id: queryID, to: .logs))
        #expect(plan.requiresConfirmation)
        #expect(plan.fieldsToClear == ["metric", "agg", "group_by", "top"])

        try session.applyNamedQuerySourceSwitch(id: queryID, to: .logs)
        let updated = try #require(session.namedQuery(id: queryID))
        #expect(updated.source == .logs)
        #expect(updated.metric == nil)
        #expect(updated.aggregation == nil)
        #expect(updated.groupBy.isEmpty)
        #expect(updated.top == nil)
        #expect(updated.unknownFields["x_query_ext"] == .integer(42))
    }

    @Test("Named formula rename, cycle-safe completions, syntax highlighting, and deletion safety")
    func namedFormulaRefactorAndCompletions() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "f-test", title: "Formulas")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        _ = try session.addNamedQuery(name: "errors") { $0.setMetric("http.errors") }
        _ = try session.addNamedQuery(name: "total") { $0.setMetric("http.total") }
        let baseID = try session.addNamedFormula(name: "err_ratio", expression: "errors / total")
        let pctID = try session.addNamedFormula(name: "err_pct", expression: "err_ratio * 100")

        let widgetID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: widgetID) { $0.setFormula("err_pct + 1") }

        let refIndex = session.makeReferenceIndex()
        let baseCompletions = refIndex.formulaCompletions(editingFormulaName: "err_ratio").map(\.name)
        #expect(baseCompletions.contains("errors"))
        #expect(baseCompletions.contains("total"))
        #expect(!baseCompletions.contains("err_ratio"))
        #expect(!baseCompletions.contains("err_pct"))

        #expect(DashboardFormulaSyntaxHighlighter.applyCompletion("errors", to: "total + er") == "total + errors")

        let badAnalysis = DashboardFormulaLinter.analyze("errors + unknown_q", symbols: refIndex.formulaSymbols)
        let highlighted = DashboardFormulaSyntaxHighlighter.highlight(
            "errors + unknown_q",
            analysis: badAnalysis,
            symbols: refIndex.formulaSymbols
        )
        #expect(String(highlighted.characters) == "errors + unknown_q")
        #expect(!badAnalysis.isLocallyClean)

        try session.renameNamedFormulaSafely(id: baseID, to: "error_fraction")
        #expect(session.namedFormula(id: baseID)?.name == "error_fraction")
        #expect(session.namedFormula(id: pctID)?.expression == "error_fraction * 100")

        let deleteImpact = try #require(session.namedFormulaRefactorImpact(id: pctID))
        #expect(deleteImpact.references.count == 1)

        try session.select(.namedFormula(pctID))
        try session.removeNamedFormulaWithDeterministicSelection(id: pctID)
        #expect(session.selection == .namedFormula(baseID))
    }

    @Test("Unparsable formulas require delete confirmation and disclose uninspectable formula locations")
    func unparsableFormulasRequireDeleteConfirmation() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "broken-del", title: "Broken Delete")
        let queryID = try session.addNamedQuery(name: "err") { $0.setMetric("http.errors") }
        let formulaID = try session.addNamedFormula(name: "base", expression: "err * 100")
        _ = try session.addNamedFormula(name: "broken_ratio", expression: "err / (")

        let queryImpact = try #require(session.namedQueryRefactorImpact(id: queryID))
        #expect(queryImpact.isBlockedByUnparsableFormulas)
        #expect(queryImpact.requiresDeleteConfirmation)
        #expect(queryImpact.deleteConfirmationSummary().contains("broken_ratio"))

        // Remove known references to `base` so only the unparsable formula remains.
        let formulaImpact = try #require(session.namedFormulaRefactorImpact(id: formulaID))
        #expect(!formulaImpact.hasReferences)
        #expect(!formulaImpact.hasWarnings)
        #expect(formulaImpact.isBlockedByUnparsableFormulas)
        #expect(formulaImpact.requiresDeleteConfirmation)
        #expect(formulaImpact.deleteConfirmationSummary().contains("broken_ratio"))
    }
}

extension DashboardBoardInspectorTests {
    private static let variableRefactorJSON = Data(
        """
        {
          "version": 1, "dashboard": "var-refactor", "title": "Service $env overview",
          "project": "$env", "future_board_flag": "keep-$env",
          "variables": [{"name": "env", "values": ["prod", "staging"], "default": "prod", "x_var_meta": "keep"}],
          "queries": {
            "req": {
              "source": "metrics", "metric": "http.requests", "project": "$env",
              "where": {"env": "$env", "other": "$env_suffix", "literal": "$$env"}
            }
          },
          "sections": [{
            "id": "overview", "title": "Overview",
            "rows": [{
              "height": "medium",
              "widgets": [{
                "type": "issue_list", "title": "Issues in $env", "service": "$env",
                "q": "env:$env $$env $env_other", "where": {"cluster": "$env"},
                "x_widget_ext": {"ref": "$env"}
              }]
            }]
          }]
        }
        """.utf8
    )

    private static let querySwitchJSON = Data(
        """
        {
          "version": 1, "dashboard": "q-switch", "title": "Query Switch",
          "queries": {
            "primary": {
              "source": "metrics", "metric": "cpu.usage", "agg": "avg",
              "group_by": ["host"], "top": 5, "x_query_ext": 42
            }
          },
          "sections": [{
            "id": "overview", "title": "Overview",
            "rows": [{"height": "medium", "widgets": [{"type": "note", "markdown": "hello"}]}]
          }]
        }
        """.utf8
    )
}
