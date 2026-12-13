// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Architecture Diagram Editor, Inspector & YAML Round-Trip")
@MainActor
struct ArchitectureDiagramEditorTests {
    private static let sourceWithJunctionAndAmbiguous = """
        architecture-beta
          group prod(cloud)[Production]
          service api(server)[API] in prod
          service db(database)[Orders] in prod
          junction split in prod
          api:R -- L:db
          api:R --> L:db
          api:B -- T:split
        """

    @Test("Inspector target picker lists services, groups, and unique connections while flagging ambiguous edges")
    func inspectorTargetPickerListsBindableAndFlagsAmbiguous() throws {
        let resolved = DashboardDiagramInspectorTargets.resolve(for: Self.sourceWithJunctionAndAmbiguous)
        let ids = resolved.bindable.map(\.id)
        #expect(ids.contains("prod"))
        #expect(ids.contains("api"))
        #expect(ids.contains("db"))
        #expect(ids.contains("api:B--T:split"))
        #expect(!ids.contains("split"))
        #expect(!ids.contains("api:R--L:db"))
        #expect(resolved.ambiguousSelectors == ["api:R--L:db"])

        let prodOption = try #require(resolved.bindable.first { $0.id == "prod" })
        #expect(prodOption.kindBadge == "Group")
        #expect(prodOption.displayLabel == "Production (prod)")

        let apiOption = try #require(resolved.bindable.first { $0.id == "api" })
        #expect(apiOption.kindBadge == "Service")
        #expect(apiOption.displayLabel == "API (api)")

        let cleanTargets = DashboardDiagramInspectorTargets.resolve(
            for: DashboardDiagramStarterTemplate.architecture.mermaidSource
        )
        let connOption = try #require(cleanTargets.bindable.first { $0.id == "api:R--L:db" })
        #expect(connOption.kindBadge == "Connection")
        #expect(connOption.displayLabel == "API:R → L:Orders (api:R--L:db)")
        #expect(cleanTargets.ambiguousSelectors.isEmpty)
    }

    @Test("Local validation rejects ambiguous connection and junction bindings on exact target fields")
    func localValidationRejectsAmbiguousAndJunctionTargets() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "arch-val", title: "Arch Validation")
        _ = try session.addNamedQuery(name: "api_cpu") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("service.cpu.utilization")
            mutation.setAggregation(.avg)
        }
        let widgetID = try session.tapAddPaletteWidget(.diagram)
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setMermaid(Self.sourceWithJunctionAndAmbiguous)
            try mutation.setBindings([
                DashboardDiagramBindingDraft(target: "api:R--L:db", query: "api_cpu"),
                DashboardDiagramBindingDraft(target: "split", query: "api_cpu"),
            ])
        }
        let widget = try #require(session.widget(id: widgetID))
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            widget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(diagnostics.contains { $0.field == "bindings[0].target" && $0.message.contains("ambiguous") })
        #expect(diagnostics.contains { $0.field == "bindings[1].target" && $0.message.contains("junction") })
    }

    @Test("Shared architecture fixtures match Go testdata byte-for-byte and round-trip YAML losslessly")
    func sharedArchitectureFixturesMatchGoAndRoundTrip() throws {
        let repoRootURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let goTestdataURL = repoRootURL.appendingPathComponent("sdk/go/dashboard/testdata")

        for baseName in ["valid_diagram_architecture_static", "valid_diagram_architecture"] {
            let bundledYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: baseName)
            let goYAML = try String(
                contentsOf: goTestdataURL.appendingPathComponent("\(baseName).yaml"),
                encoding: .utf8
            )
            #expect(bundledYAML == goYAML, "YAML fixture '\(baseName)' drifted from Go testdata")

            let bundledJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: baseName)
            let goJSON = try Data(contentsOf: goTestdataURL.appendingPathComponent("\(baseName).golden.json"))
            #expect(bundledJSON == goJSON, "Golden JSON fixture '\(baseName)' drifted from Go testdata")

            let decoded = try DashboardDecoder.decodeDocument(from: bundledJSON)
            let session = try DashboardEditSession(
                publishedRecord: DashboardRuntimeTestFixtures.makePublishedRecord(document: decoded)
            )
            let compiled = try session.compile()
            let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
            #expect(emittedYAML.contains("mermaid: |\n"))
            #expect(emittedYAML.contains("architecture-beta"))

            let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML)
            #expect(try DashboardDecoder.decodeDocument(from: reparsedJSON) == decoded)
        }
    }

    @Test("Adding bindings to a static architecture diagram round-trips edit -> canonical JSON -> YAML")
    func authoringRoundTripPreservesMermaidAndTargets() throws {
        let staticJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(
            named: "valid_diagram_architecture_static"
        )
        let staticDoc = try DashboardDecoder.decodeDocument(from: staticJSON)
        let editSession = try DashboardEditSession(
            publishedRecord: DashboardRuntimeTestFixtures.makePublishedRecord(document: staticDoc)
        )
        _ = try editSession.addNamedQuery(name: "api_cpu") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("service.cpu.utilization")
            mutation.setAggregation(.avg)
        }
        let widgetID = try #require(editSession.draft.sections.first?.rows.first?.widgets.first?.id)
        try editSession.updateWidget(id: widgetID) { mutation in
            try mutation.setBindings([
                DashboardDiagramBindingDraft(target: "api", label: "CPU", query: "api_cpu", unit: "%"),
                DashboardDiagramBindingDraft(target: "api:R--L:db", label: "QPS", query: "api_cpu", unit: "req/s"),
            ])
        }
        let compiled = try editSession.compile()
        let reopened = try DashboardDecoder.decodeDocument(from: compiled.canonicalJSON)
        let projectedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(projectedYAML.contains("mermaid: |\n"))
        #expect(projectedYAML.contains("- target: api"))
        #expect(projectedYAML.contains("- target: api:R--L:db"))
        let reparsed = try DashboardDecoder.decodeDocument(
            from: DashboardYAMLCodec.parseToCanonicalJSON(projectedYAML)
        )
        #expect(reparsed == reopened)
    }
}
