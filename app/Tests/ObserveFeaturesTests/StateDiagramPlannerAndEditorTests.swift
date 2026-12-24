// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard State Diagram Query Planning, Editor & YAML")
@MainActor
struct StateDiagramPlannerAndEditorTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    private struct InvalidPlanCase {
        let label: String
        let widget: DashboardWidget
        let expectedSubstring: String
    }

    @Test("Static stateDiagram-v2 and stateDiagram without bindings plan to noRequest with zero requests")
    func staticStateDiagramsPlanToNoRequest() throws {
        let sources = [
            "stateDiagram-v2\n  [*] --> Lobby\n  Lobby --> Matchmaking: queue\n",
            "stateDiagram\n  [*] --> Lobby\n  Lobby --> Matchmaking: queue\n",
        ]
        for source in sources {
            let diagram = makeStateDiagramWidget(mermaid: source)
            let plan = DashboardQueryPlanner.compile(document: makeDocument(widgets: [diagram]), now: Self.baseNow)
            #expect(plan.requests.isEmpty)
            let widgetPlan = try #require(plan.widgetPlan(at: diagram.position))
            #expect(widgetPlan.state == .noRequest)
        }
    }

    @Test("Bound state diagram deduplicates shared queries and coalesces formula bindings into one batch")
    func deduplicatesSharedQueriesAndCoalescesFormulas() throws {
        let sharedDiagram = makeStateDiagramWidget(
            mermaid: "stateDiagram-v2\n  [*] --> Lobby\n  Lobby --> Matchmaking: queue\n",
            bindings: [
                DashboardDiagramBinding(target: "Lobby", query: "matchmaking_players", unit: "players"),
                DashboardDiagramBinding(target: "Matchmaking", query: "matchmaking_players", unit: "players"),
            ]
        )
        let siblingStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 1),
            kind: .known(.stat),
            title: "Queue players",
            query: "matchmaking_players",
            unit: "players"
        )
        let dedupPlan = DashboardQueryPlanner.compile(
            document: makeDocument(widgets: [sharedDiagram, siblingStat]),
            now: Self.baseNow
        )
        #expect(dedupPlan.requests.count == 1)

        let formulaDiagram = makeStateDiagramWidget(
            mermaid: "stateDiagram-v2\n  Lobby --> Matchmaking: queue\n  Lobby --> Matchmaking: retry\n",
            bindings: [
                DashboardDiagramBinding(target: "Lobby->Matchmaking:retry", formula: "retry_ratio", unit: "%")
            ]
        )
        let formulaStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 1),
            kind: .known(.stat),
            title: "Retry ratio",
            formula: "retry_ratio",
            unit: "%"
        )
        let batchPlan = DashboardQueryPlanner.compile(
            document: makeDocument(widgets: [formulaDiagram, formulaStat]),
            now: Self.baseNow
        )
        #expect(batchPlan.requests.count == 1)
        if case .metricBatch(let batch) = batchPlan.requests.first {
            #expect(batch.queries.map(\.name) == ["matchmaking_queue_rate", "matchmaking_retry_rate"])
        } else {
            Issue.record("Expected coalesced metricBatch request")
        }
    }

    @Test("Query planner fails closed on ambiguous transitions, missing or structural targets, and unsafe syntax")
    func failsClosedOnInvalidStateDiagrams() throws {
        for entry in makeInvalidPlanCases() {
            let plan = DashboardQueryPlanner.compile(document: makeDocument(widgets: [entry.widget]), now: Self.baseNow)
            #expect(plan.requests.isEmpty, "Failed state diagram '\(entry.label)' must issue zero requests")
            let state = try #require(plan.widgetPlan(at: entry.widget.position)?.state)
            guard case .failed(let error) = state else {
                Issue.record("Expected .failed for '\(entry.label)', got \(state)")
                continue
            }
            #expect(
                error.localizedDescription.lowercased().contains(entry.expectedSubstring.lowercased()),
                "Expected '\(entry.expectedSubstring)' in '\(error.localizedDescription)'"
            )
        }
    }

    private struct EditableStateFixture {
        let session: DashboardEditSession
        let widgetID: UUID
        let playersID: UUID
        let formulaID: UUID
    }

    @Test("Editor preserves state bindings across description rename and refactors query/formula renames")
    func editorDescriptionRenameAndRefactorRewrites() throws {
        let fixture = try makeEditableStateSession()
        try fixture.session.updateWidget(id: fixture.widgetID) { mutation in
            mutation.setMermaid(
                """
                stateDiagram-v2
                  state "Waiting for Match" as Matchmaking
                  Lobby --> Matchmaking: queue
                  Lobby --> Matchmaking: retry
                """
            )
        }
        let renamedWidget = try #require(fixture.session.widget(id: fixture.widgetID))
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            renamedWidget,
            in: fixture.session.draft,
            referenceIndex: fixture.session.makeReferenceIndex()
        )
        #expect(diagnostics.isEmpty)

        try fixture.session.renameNamedQuerySafely(id: fixture.playersID, to: "queue_depth")
        try fixture.session.renameNamedFormulaSafely(id: fixture.formulaID, to: "retry_pct")
        let refactored = try #require(fixture.session.widget(id: fixture.widgetID))
        #expect(refactored.bindings[0].query == "queue_depth")
        #expect(refactored.bindings[1].formula == "retry_pct")
    }

    @Test("Local editor validation blocks ambiguous transition targets while preserving baseline")
    func editorValidationBlocksAmbiguousTargets() throws {
        let fixture = try makeEditableStateSession()
        try fixture.session.updateWidget(id: fixture.widgetID) { mutation in
            mutation.setMermaid(
                """
                stateDiagram-v2
                  Lobby --> Matchmaking: retry
                  Lobby --> Matchmaking: retry
                """
            )
        }
        let ambiguousWidget = try #require(fixture.session.widget(id: fixture.widgetID))
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            ambiguousWidget,
            in: fixture.session.draft,
            referenceIndex: fixture.session.makeReferenceIndex()
        )
        #expect(
            diagnostics.contains { diag in
                diag.field == "bindings[1].target" && diag.message.contains("ambiguous transitions")
            }
        )
    }

    @Test("YAML emission preserves multiline stateDiagram-v2 as literal block scalar and round-trips losslessly")
    func yamlLiteralBlockRoundTripMatchesStateGoldenFixture() throws {
        let goldenData = try ObserveContractFixtures.rawDashboardData(named: "valid_diagram_state_bound.golden")
        let document = try DashboardDecoder.decodeDocument(from: goldenData)
        let session = try DashboardEditSession(
            publishedRecord: DashboardRuntimeTestFixtures.makePublishedRecord(document: document)
        )

        let compiled = try session.compile()
        let yamlText = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(yamlText.contains("mermaid: |\n"))
        #expect(yamlText.contains("stateDiagram-v2"))
        #expect(yamlText.contains("Matchmaking->Playing:matched"))

        let reparsedData = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        let reparsedDoc = try DashboardDecoder.decodeDocument(from: reparsedData)
        #expect(reparsedDoc == document)
    }
}

extension StateDiagramPlannerAndEditorTests {
    private func makeDocument(
        widgets: [DashboardWidget],
        project: String? = "game-matchmaker"
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "matchmaking-state",
            title: "Matchmaking State",
            project: project,
            range: "1h",
            variables: [
                DashboardVariable(name: "region", values: ["us-east", "eu-west"], defaultValue: "us-east")
            ],
            queries: [
                "matchmaking_players": DashboardNamedQuery(
                    metric: "matchmaker.queue.players",
                    whereFilters: ["region": "$region"],
                    aggregation: .last
                ),
                "matchmaking_matched_rate": DashboardNamedQuery(
                    metric: "matchmaker.matches.started",
                    whereFilters: ["region": "$region"],
                    aggregation: .rate
                ),
                "matchmaking_queue_rate": DashboardNamedQuery(
                    metric: "matchmaker.queue.enqueued",
                    whereFilters: ["region": "$region"],
                    aggregation: .rate
                ),
                "matchmaking_retry_rate": DashboardNamedQuery(
                    metric: "matchmaker.queue.retried",
                    whereFilters: ["region": "$region"],
                    aggregation: .rate
                ),
            ],
            formulas: ["retry_ratio": "matchmaking_retry_rate / matchmaking_queue_rate * 100"],
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: [DashboardRow(height: .tall, widgets: widgets)]
                )
            ]
        )
    }

    private func makeStateDiagramWidget(
        mermaid: String,
        bindings: [DashboardDiagramBinding] = []
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Matchmaking",
            mermaid: mermaid,
            bindings: bindings
        )
    }

    private func makeInvalidPlanCases() -> [InvalidPlanCase] {
        var cases: [InvalidPlanCase] = [
            InvalidPlanCase(
                label: "ambiguous transition",
                widget: makeStateDiagramWidget(
                    mermaid: "stateDiagram-v2\n  Lobby --> Matchmaking: queue\n  Lobby --> Matchmaking: queue\n",
                    bindings: [
                        DashboardDiagramBinding(target: "Lobby->Matchmaking:queue", query: "matchmaking_queue_rate")
                    ]
                ),
                expectedSubstring: "ambiguous transitions"
            ),
            InvalidPlanCase(
                label: "missing state",
                widget: makeStateDiagramWidget(
                    mermaid: "stateDiagram-v2\n  [*] --> Lobby\n",
                    bindings: [DashboardDiagramBinding(target: "Ghost", query: "matchmaking_players")]
                ),
                expectedSubstring: "bindable state or transition"
            ),
            InvalidPlanCase(
                label: "unsafe click",
                widget: makeStateDiagramWidget(
                    mermaid: "stateDiagram-v2\n  Lobby --> Playing\n  click Lobby \"https://example.com\"\n"
                ),
                expectedSubstring: "click"
            ),
        ]
        cases.append(contentsOf: makeStructuralInvalidCases())
        return cases
    }

    private func makeStructuralInvalidCases() -> [InvalidPlanCase] {
        let structuralDiagram = """
            stateDiagram-v2
              state Active {
                [*] --> On
                --
                [*] --> Ready
              }
              state f1 <<fork>>
              [*] --> f1
              f1 --> Active
              note "Standalone" as N1
            """
        let structuralTargets = [
            ("structural star", "[*]"),
            ("structural fork", "f1"),
            ("structural region", "Active:region1"),
            ("structural floating note", "N1"),
        ]
        return structuralTargets.map { label, target in
            InvalidPlanCase(
                label: label,
                widget: makeStateDiagramWidget(
                    mermaid: structuralDiagram,
                    bindings: [DashboardDiagramBinding(target: target, query: "matchmaking_players")]
                ),
                expectedSubstring: "structural state diagram element"
            )
        }
    }

    private func makeEditableStateSession() throws -> EditableStateFixture {
        let session = try DashboardEditSession.makeNewBoard(name: "state-edit", title: "State Edit")
        let playersID = try session.addNamedQuery(name: "matchmaking_players") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("matchmaker.queue.players")
            mutation.setAggregation(.last)
        }
        _ = try session.addNamedQuery(name: "matchmaking_queue_rate") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("matchmaker.queue.enqueued")
            mutation.setAggregation(.rate)
        }
        _ = try session.addNamedQuery(name: "matchmaking_retry_rate") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("matchmaker.queue.retried")
            mutation.setAggregation(.rate)
        }
        let formulaID = try session.addNamedFormula(
            name: "retry_ratio",
            expression: "matchmaking_retry_rate / matchmaking_queue_rate * 100"
        )
        let widgetID = try session.tapAddPaletteWidget(.diagram)
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setMermaid(
                """
                stateDiagram-v2
                  state "In Queue" as Matchmaking
                  Lobby --> Matchmaking: queue
                  Lobby --> Matchmaking: retry
                """
            )
            try mutation.setBindings([
                DashboardDiagramBindingDraft(target: "Matchmaking", query: "matchmaking_players", unit: "players"),
                DashboardDiagramBindingDraft(target: "Lobby->Matchmaking:retry", formula: "retry_ratio", unit: "%"),
            ])
        }
        return EditableStateFixture(
            session: session,
            widgetID: widgetID,
            playersID: playersID,
            formulaID: formulaID
        )
    }
}
