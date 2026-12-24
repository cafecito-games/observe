// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("Dashboard Annotations Decoding & Canonical JSON")
struct DashboardAnnotationsDecoderTests {
    private struct BadAnnotationCase {
        let label: String
        let annotationsJSON: String
        let expectedPathFragment: String
    }

    private static let validAnnotatedBoardJSON = """
        {
          "version": 1,
          "dashboard": "latency-annotated",
          "title": "Latency Annotated",
          "project": "prod",
          "range": "1h",
          "refresh": "30s",
          "queries": {
            "deploys": {"source": "logs", "where": {"event_type": "deployment"}},
            "incidents": {"source": "logs", "levels": ["error"], "where": {"event_type": "incident"}}
          },
          "sections": [{
            "id": "overview",
            "title": "Overview",
            "rows": [{
              "height": "medium",
              "widgets": [
                {
                  "type": "timeseries",
                  "title": "API Latency",
                  "metric": "http.server.duration",
                  "agg": "p99",
                  "annotations": [
                    {
                      "query": "deploys",
                      "kind": "deployment",
                      "label": "Releases",
                      "label_field": "release",
                      "limit": 80,
                      "x_future_tag": "canary"
                    },
                    {
                      "query": "incidents",
                      "kind": "incident"
                    }
                  ]
                },
                {
                  "type": "timeseries",
                  "title": "Legacy Chart",
                  "metric": "http.server.duration",
                  "agg": "p50"
                }
              ]
            }]
          }]
        }
        """

    private static let badAnnotationCases: [BadAnnotationCase] = [
        BadAnnotationCase(label: "non-array string", annotationsJSON: "\"bad\"", expectedPathFragment: "annotations"),
        BadAnnotationCase(label: "explicit null array", annotationsJSON: "null", expectedPathFragment: "annotations"),
        BadAnnotationCase(
            label: "non-object element", annotationsJSON: "[123]", expectedPathFragment: "annotations[0]"),
        BadAnnotationCase(
            label: "missing query",
            annotationsJSON: "[{\"kind\":\"deployment\"}]",
            expectedPathFragment: "annotations[0].query"
        ),
        BadAnnotationCase(
            label: "empty query",
            annotationsJSON: "[{\"query\":\"\",\"kind\":\"deployment\"}]",
            expectedPathFragment: "annotations[0].query"
        ),
        BadAnnotationCase(
            label: "padded query",
            annotationsJSON: "[{\"query\":\" deploys \",\"kind\":\"deployment\"}]",
            expectedPathFragment: "annotations[0].query"
        ),
        BadAnnotationCase(
            label: "missing kind",
            annotationsJSON: "[{\"query\":\"deploys\"}]",
            expectedPathFragment: "annotations[0].kind"
        ),
        BadAnnotationCase(
            label: "null kind",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":null}]",
            expectedPathFragment: "annotations[0].kind"
        ),
        BadAnnotationCase(
            label: "empty kind",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"\"}]",
            expectedPathFragment: "annotations[0].kind"
        ),
        BadAnnotationCase(
            label: "whitespace kind",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"   \"}]",
            expectedPathFragment: "annotations[0].kind"
        ),
        BadAnnotationCase(
            label: "padded kind",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\" deployment \"}]",
            expectedPathFragment: "annotations[0].kind"
        ),
        BadAnnotationCase(
            label: "unknown kind",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"release\"}]",
            expectedPathFragment: "annotations[0].kind"
        ),
        BadAnnotationCase(
            label: "non-string kind",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":42}]",
            expectedPathFragment: "annotations[0].kind"
        ),
        BadAnnotationCase(
            label: "non-string label",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"deployment\",\"label\":123}]",
            expectedPathFragment: "annotations[0].label"
        ),
        BadAnnotationCase(
            label: "non-string label_field",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"deployment\",\"label_field\":true}]",
            expectedPathFragment: "annotations[0].label_field"
        ),
        BadAnnotationCase(
            label: "negative limit",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"deployment\",\"limit\":-1}]",
            expectedPathFragment: "annotations[0].limit"
        ),
        BadAnnotationCase(
            label: "limit above 200",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"deployment\",\"limit\":201}]",
            expectedPathFragment: "annotations[0].limit"
        ),
        BadAnnotationCase(
            label: "null limit",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"deployment\",\"limit\":null}]",
            expectedPathFragment: "annotations[0].limit"
        ),
        BadAnnotationCase(
            label: "non-int limit",
            annotationsJSON: "[{\"query\":\"deploys\",\"kind\":\"deployment\",\"limit\":\"50\"}]",
            expectedPathFragment: "annotations[0].limit"
        ),
    ]

    @Test("Decodes valid annotations, omits legacy empty annotations, and round-trips preserving unknownFields")
    func decodesAndRoundTripsAnnotationsLosslessly() throws {
        let document = try DashboardDecoder.decodeDocument(from: Data(Self.validAnnotatedBoardJSON.utf8))
        let widgets = try #require(document.sections.first?.rows.first?.widgets)
        #expect(widgets.count == 2)

        let annotated = widgets[0]
        #expect(annotated.unknownFields.isEmpty)
        #expect(annotated.annotations.count == 2)
        #expect(annotated.annotations[0].query == "deploys")
        #expect(annotated.annotations[0].kind == .deployment)
        #expect(annotated.annotations[0].label == "Releases")
        #expect(annotated.annotations[0].labelField == "release")
        #expect(annotated.annotations[0].effectiveLimit == 80)
        #expect(annotated.annotations[0].unknownFields["x_future_tag"] == .string("canary"))

        #expect(annotated.annotations[1].query == "incidents")
        #expect(annotated.annotations[1].kind == .incident)
        #expect(annotated.annotations[1].effectiveLimit == DashboardWidgetAnnotation.defaultLimit)
        #expect(annotated.annotations[1].displayCategoryLabel == "Incidents")
        #expect(widgets[1].annotations.isEmpty)

        let reconstructed = DashboardDocument(
            version: document.version,
            dashboard: document.dashboard,
            title: document.title,
            project: document.project,
            range: document.range,
            refresh: document.refresh,
            queries: document.queries,
            sections: document.sections,
            rawJSON: nil
        )
        let decodedJSON = try JSONDecoder().decode(JSONValue.self, from: reconstructed.rawJSON)
        let encodedWidgets =
            decodedJSON.objectValue?["sections"]?.arrayValue?.first?.objectValue?["rows"]?.arrayValue?.first?
            .objectValue?["widgets"]?.arrayValue
        #expect(encodedWidgets?[0].objectValue?["annotations"]?.arrayValue?.count == 2)
        #expect(encodedWidgets?[1].objectValue?["annotations"] == nil)
        #expect(try DashboardDecoder.decodeDocument(from: reconstructed.rawJSON) == document)
    }

    @Test("Rejects malformed annotations, strict kind violations, and out-of-range limits fail-closed")
    func rejectsInvalidAnnotationsFailClosed() {
        for entry in Self.badAnnotationCases {
            let json = """
                {
                  "version": 1, "dashboard": "bad-annotations", "title": "Bad Annotations",
                  "sections": [{
                    "id": "main", "title": "Main",
                    "rows": [{
                      "height": "medium",
                      "widgets": [{
                        "type": "timeseries", "metric": "http.server.duration",
                        "annotations": \(entry.annotationsJSON)
                      }]
                    }]
                  }]
                }
                """
            do {
                _ = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
                Issue.record("Expected decoding failure for \(entry.label)")
            } catch let error as ObserveError {
                if case .decodingFailed(let message) = error {
                    #expect(
                        message.contains(entry.expectedPathFragment),
                        "Expected \(entry.expectedPathFragment) in '\(message)' for \(entry.label)"
                    )
                } else {
                    Issue.record("Expected decodingFailed for \(entry.label), got \(error)")
                }
            } catch {
                Issue.record("Unexpected error for \(entry.label): \(error)")
            }
        }
    }
}
