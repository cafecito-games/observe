// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Annotations — Editor, Descriptor Matrix, Refactors, Transitions & YAML Round-Trip")
struct DashboardAnnotationsEditorRoundTripTests {
    private static let annotatedBoardJSON = Data(
        """
        {
          "version": 1,
          "dashboard": "annotated-edit",
          "title": "Annotated Edit",
          "project": "prod",
          "queries": {
            "latency": {"source": "metrics", "metric": "http.server.duration", "agg": "p99"},
            "deploys": {"source": "logs", "where": {"event_type": "deployment"}},
            "incidents": {"source": "logs", "levels": ["error"], "where": {"event_type": "incident"}}
          },
          "sections": [{
            "id": "overview",
            "title": "Overview",
            "rows": [{
              "height": "medium",
              "widgets": [{
                "type": "timeseries",
                "title": "API Latency",
                "query": "latency",
                "threshold": {"op": ">", "value": 250, "label": "SLO"},
                "annotations": [
                  {
                    "query": "deploys",
                    "kind": "deployment",
                    "label": "Releases",
                    "label_field": "release",
                    "limit": 60,
                    "x_custom_ann": "keep-me"
                  }
                ],
                "x_custom_widget": true
              }]
            }]
          }]
        }
        """.utf8
    )

    @Test("Descriptor matrix attaches annotations exclusively to timeseries and mirrors Go validation locally")
    func descriptorMatrixExclusivityAndLocalValidation() throws {
        for widgetType in DashboardWidgetType.allCases {
            let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: widgetType)
            if widgetType == .timeseries {
                #expect(descriptor.visualizationFields.contains(.annotations))
            } else {
                #expect(!descriptor.visualizationFields.contains(.annotations))
                #expect(!descriptor.allSupportedFields.contains(.annotations))
            }
        }

        let session = try DashboardEditSession(rawJSON: Self.annotatedBoardJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)
        let index = DashboardInspectorReferenceIndex(draft: session.draft)
        let validWidget = try #require(session.widget(id: widgetID))
        #expect(
            DashboardWidgetDescriptorMatrix.validateWidget(validWidget, in: session.draft, referenceIndex: index)
                .isEmpty
        )

        // Duplicate query + metric query + invalid label_field + control-char label -> all caught locally.
        try session.updateWidget(id: widgetID) { mutation in
            try mutation.setAnnotations([
                DashboardWidgetAnnotationDraft(query: "deploys", kind: .deployment, label: "Bad\nLabel"),
                DashboardWidgetAnnotationDraft(query: "deploys", kind: .incident, labelField: "attr."),
                DashboardWidgetAnnotationDraft(query: "latency", kind: .deployment),
            ])
        }
        let invalidWidget = try #require(session.widget(id: widgetID))
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            invalidWidget,
            in: session.draft,
            referenceIndex: DashboardInspectorReferenceIndex(draft: session.draft)
        )
        #expect(diagnostics.contains { $0.field == "annotations[0].label" })
        #expect(diagnostics.contains { $0.field == "annotations[1].query" })
        #expect(diagnostics.contains { $0.field == "annotations[1].label_field" })
        #expect(diagnostics.contains { $0.field == "annotations[2].query" })
    }

    @Test("Lossless YAML <-> draft <-> canonical JSON round-trip preserves key order and unknown fields")
    func losslessYAMLAndCanonicalJSONRoundTrip() throws {
        let session = try DashboardEditSession(rawJSON: Self.annotatedBoardJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        let compiled = try DashboardCanonicalCompiler.compile(session.draft)
        let yaml = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)

        let thresholdRange = try #require(yaml.range(of: "threshold:"))
        let annotationsRange = try #require(yaml.range(of: "annotations:"))
        #expect(thresholdRange.lowerBound < annotationsRange.lowerBound)
        #expect(yaml.contains("x_custom_ann: keep-me"))
        #expect(yaml.contains("x_custom_widget: true"))

        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(yaml)
        let reopened = try DashboardEditSession(rawJSON: reparsedJSON, origin: .newBoard)
        let reopenedWidget = try #require(reopened.draft.sections[0].rows[0].widgets.first)
        #expect(reopenedWidget.annotations.count == 1)
        #expect(reopenedWidget.annotations[0].query == "deploys")
        #expect(reopenedWidget.annotations[0].kind == .deployment)
        #expect(reopenedWidget.annotations[0].label == "Releases")
        #expect(reopenedWidget.annotations[0].labelField == "release")
        #expect(reopenedWidget.annotations[0].limit == 60)
        #expect(reopenedWidget.annotations[0].unknownFields["x_custom_ann"] == .string("keep-me"))
        #expect(reopenedWidget.unknownFields["x_custom_widget"] == .bool(true))

        // Adding a second annotation updates diff summary against the same-identity baseline draft.
        let baselineDraft = session.draft
        try session.updateWidget(id: widgetID) { mutation in
            var next = mutation.widget.annotations
            next.append(DashboardWidgetAnnotationDraft(query: "incidents", kind: .incident))
            try mutation.setAnnotations(next)
        }
        let summary = DashboardEditChangeDiff.summarize(baseline: baselineDraft, current: session.draft)
        #expect(summary.widgetsModified == 1)
    }

    @Test("renameNamedQuerySafely rewrites annotations[i].query and reference index tracks unknown fields")
    func renameNamedQueryRewritesAnnotationsAndIndexesUnknownFields() throws {
        let session = try DashboardEditSession(rawJSON: Self.annotatedBoardJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)
        let deploysQueryID = try #require(session.draft.queries.first { $0.name == "deploys" }?.id)

        let initialIndex = DashboardInspectorReferenceIndex(draft: session.draft)
        #expect(initialIndex.references(toNamedQuery: "deploys").contains { $0.field == "annotations[0].query" })
        #expect(initialIndex.unknownObjectWarnings.contains { $0.description.contains("x_custom_ann") })

        try session.renameNamedQuerySafely(id: deploysQueryID, to: "prod_deploys")
        let updatedWidget = try #require(session.widget(id: widgetID))
        #expect(updatedWidget.annotations.count == 1)
        #expect(updatedWidget.annotations[0].query == "prod_deploys")
        #expect(updatedWidget.annotations[0].unknownFields["x_custom_ann"] == .string("keep-me"))
    }

    @Test("Switching widget type away from timeseries discloses and clears annotations")
    func widgetTypeTransitionDisclosesAndClearsAnnotations() throws {
        let session = try DashboardEditSession(rawJSON: Self.annotatedBoardJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        let plan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .stat))
        #expect(plan.requiresConfirmation)
        #expect(plan.knownFieldsToRemove.contains(.annotations))

        try session.switchWidgetType(id: widgetID, to: .stat)
        let converted = try #require(session.widget(id: widgetID))
        #expect(converted.kind == .known(.stat))
        #expect(converted.annotations.isEmpty)
        #expect(converted.rawObject["annotations"] == nil)
    }

    @Test("Timeseries inspector renders annotations editor cleanly")
    func timeseriesInspectorRendersAnnotationsEditor() throws {
        let session = try DashboardEditSession(rawJSON: Self.annotatedBoardJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        let view = DashboardWidgetInspectorView(
            session: session,
            widgetID: widgetID,
            focusedTarget: .widgetField(id: widgetID, field: .annotations),
            serverDiagnostics: [],
            onResizeWidget: { _ in }
        )
        let controller = UIHostingController(rootView: view)
        controller.view.frame = CGRect(x: 0, y: 0, width: 340, height: 840)
        controller.view.setNeedsLayout()
        controller.view.layoutIfNeeded()
        #expect(controller.sizeThatFits(in: CGSize(width: 340, height: 2_000)).height > 0)
    }
}
