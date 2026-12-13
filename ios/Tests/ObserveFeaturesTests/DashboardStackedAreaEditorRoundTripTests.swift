// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Stacked Area Stack Mode Editor, YAML Round-Trip & Transitions")
struct DashboardStackedAreaEditorRoundTripTests {
    private static let stackedAreaWithUnknownJSON = Data(
        """
        {
          "version": 1, "dashboard": "status-mix-edit", "title": "Status Mix Edit",
          "sections": [{
            "id": "overview", "title": "Overview",
            "rows": [{
              "height": "medium",
              "widgets": [{
                "type": "stacked_area", "title": "HTTP status mix",
                "source": "metrics", "metric": "http.requests", "agg": "rate",
                "group_by": ["status_class"], "unit": "req/s", "x_future_flag": true
              }]
            }]
          }]
        }
        """.utf8
    )

    @Test("Editor mutation sets and clears stack_mode while preserving unknown sibling keys")
    func inspectorMutationSetsAndClearsStackModeLosslessly() throws {
        let session = try DashboardEditSession(rawJSON: Self.stackedAreaWithUnknownJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        let initialWidget = try #require(session.widget(id: widgetID))
        #expect(initialWidget.stackMode == nil && initialWidget.effectiveStackMode == .absolute)
        #expect(initialWidget.rawObject["stack_mode"] == nil)

        try session.updateWidget(id: widgetID) { $0.setStackMode(.percent) }
        let percentWidget = try #require(session.widget(id: widgetID))
        #expect(percentWidget.stackMode == .percent && percentWidget.rawObject["stack_mode"] == .string("percent"))
        #expect(percentWidget.unknownFields["x_future_flag"] == .bool(true))

        let compiled = try DashboardCanonicalCompiler.compile(session.draft)
        let yamlText = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(yamlText.contains("stack_mode: percent") && yamlText.contains("x_future_flag: true"))

        let reparsedData = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        let reopened = try DashboardEditSession(rawJSON: reparsedData, origin: .newBoard)
        let reopenedWidget = try #require(reopened.draft.sections[0].rows[0].widgets.first)
        #expect(reopenedWidget.stackMode == .percent && reopenedWidget.unknownFields["x_future_flag"] == .bool(true))

        try session.updateWidget(id: widgetID) { $0.setStackMode(nil) }
        let clearedWidget = try #require(session.widget(id: widgetID))
        #expect(clearedWidget.stackMode == nil && clearedWidget.rawObject["stack_mode"] == nil)
        #expect(clearedWidget.unknownFields["x_future_flag"] == .bool(true))
        let clearedJSON = try DashboardCanonicalCompiler.compile(session.draft).canonicalJSON
        #expect(!(try DashboardYAMLCodec.emitYAML(fromJSONData: clearedJSON)).contains("stack_mode"))
    }

    @Test("Switching widget type away from stacked_area discloses and clears stack_mode")
    func widgetTypeTransitionDisclosesAndClearsStackMode() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "transition-stack", title: "Transition")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])

        let stackedID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stackedArea), intoRow: rowID)
        try session.updateWidget(id: stackedID) {
            $0.setSource(.metrics)
            $0.setMetric("http.requests")
            $0.setAggregation(.rate)
            $0.setStackMode(.percent)
        }

        let plan = try #require(session.planWidgetTypeSwitch(widgetID: stackedID, to: .timeseries))
        #expect(plan.requiresConfirmation && plan.knownFieldsToRemove.contains(.stackMode))

        try session.switchWidgetType(id: stackedID, to: .timeseries)
        let converted = try #require(session.widget(id: stackedID))
        #expect(converted.kind == .known(.timeseries))
        #expect(converted.stackMode == nil && converted.rawObject["stack_mode"] == nil)
    }

    @Test("Stacked area inspector renders stack mode segmented control in absolute and percent modes")
    func stackedAreaInspectorRendersStackModeControl() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "inspector-stack", title: "Inspector Stack")
        let sectionID = session.draft.sections[0].id
        let starter = DashboardWidgetDescriptorMatrix.makeStarterWidget(type: .stackedArea)
        _ = try session.addRow(inSection: sectionID, height: .medium, widget: starter)
        try session.updateWidget(id: starter.id) {
            $0.setSource(.metrics)
            $0.setMetric("http.requests")
            $0.setAggregation(.rate)
        }

        for mode in [DashboardStackMode?.none, .percent] {
            try session.updateWidget(id: starter.id) { $0.setStackMode(mode) }
            let view = DashboardWidgetInspectorView(
                session: session,
                widgetID: starter.id,
                focusedTarget: .widgetField(id: starter.id, field: .stackMode),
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
}
