// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Time Series Compare — Editor, Inspector, Transitions & YAML Round-Trip")
struct DashboardTimeSeriesCompareEditorTests {
    private static let timeseriesWithUnknownJSON = Data(
        """
        {
          "version": 1,
          "dashboard": "ts-compare-edit",
          "title": "Compare Edit",
          "project": "api",
          "sections": [{
            "id": "overview",
            "title": "Overview",
            "rows": [{
              "height": "medium",
              "widgets": [{
                "type": "timeseries",
                "title": "Checkout latency",
                "source": "metrics",
                "metric": "http.latency",
                "agg": "p95",
                "unit": "ms",
                "x_future_hint": "keep-me"
              }]
            }]
          }]
        }
        """.utf8
    )

    @Test("Inspector mutations nil -> previous_window -> 168h -> nil round-trip YAML and preserve unknown keys")
    func inspectorMutationsAndYAMLRoundTripLossless() throws {
        let session = try DashboardEditSession(rawJSON: Self.timeseriesWithUnknownJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        // Legacy board without compare omits compare
        let initialCompiled = try DashboardCanonicalCompiler.compile(session.draft)
        let initialYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: initialCompiled.canonicalJSON)
        #expect(!initialYAML.contains("compare:"))

        // Mutate to previous_window
        try session.updateWidget(id: widgetID) { $0.setCompare(.previousWindow) }
        #expect(session.widget(id: widgetID)?.compare == .previousWindow)

        // Mutate to 168h -> YAML -> Paste YAML -> reopen
        try session.updateWidget(id: widgetID) { $0.setCompare(.offset("168h")) }
        let weekCompiled = try DashboardCanonicalCompiler.compile(session.draft)
        let weekYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: weekCompiled.canonicalJSON)
        #expect(weekYAML.contains("compare: 168h"))
        #expect(weekYAML.contains("x_future_hint: keep-me"))

        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(weekYAML)
        let reopened = try DashboardEditSession(rawJSON: reparsedJSON, origin: .newBoard)
        let reopenedWidget = try #require(reopened.draft.sections[0].rows[0].widgets.first)
        #expect(reopenedWidget.compare == .offset("168h"))
        #expect(reopenedWidget.unit == "ms")
        #expect(reopenedWidget.unknownFields["x_future_hint"] == .string("keep-me"))

        // Clear compare back to nil
        try session.updateWidget(id: widgetID) { $0.setCompare(nil) }
        let clearedCompiled = try DashboardCanonicalCompiler.compile(session.draft)
        let clearedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: clearedCompiled.canonicalJSON)
        #expect(!clearedYAML.contains("compare:"))
        #expect(clearedYAML.contains("x_future_hint: keep-me"))
    }

    @Test("Type transitions preserve previous_window on stat and disclose/clear offset on stat or compare on bar")
    func widgetTypeTransitionsHandleCompareCleanly() throws {
        let session = try DashboardEditSession(rawJSON: Self.timeseriesWithUnknownJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        // 1. timeseries with previous_window -> stat preserves compare
        try session.updateWidget(id: widgetID) { $0.setCompare(.previousWindow) }
        let prevToStatPlan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .stat))
        #expect(!prevToStatPlan.knownFieldsToRemove.contains(.compare))
        try session.switchWidgetType(id: widgetID, to: .stat, unknownFieldsPolicy: .preserveUnknown)
        #expect(session.widget(id: widgetID)?.compare == .previousWindow)
        #expect(session.widget(id: widgetID)?.unknownFields["x_future_hint"] == .string("keep-me"))

        // Switch back to timeseries and set 168h
        try session.switchWidgetType(id: widgetID, to: .timeseries, unknownFieldsPolicy: .preserveUnknown)
        try session.updateWidget(id: widgetID) { $0.setCompare(.offset("168h")) }

        // 2. timeseries with 168h -> stat discloses and clears compare
        let offsetToStatPlan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .stat))
        #expect(offsetToStatPlan.requiresConfirmation)
        #expect(offsetToStatPlan.knownFieldsToRemove.contains(.compare))
        try session.switchWidgetType(id: widgetID, to: .stat, unknownFieldsPolicy: .preserveUnknown)
        #expect(session.widget(id: widgetID)?.compare == nil)
        #expect(session.widget(id: widgetID)?.rawObject["compare"] == nil)

        // 3. timeseries with previous_window -> bar discloses and clears compare
        try session.switchWidgetType(id: widgetID, to: .timeseries, unknownFieldsPolicy: .preserveUnknown)
        try session.updateWidget(id: widgetID) { $0.setCompare(.previousWindow) }
        let toBarPlan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .bar))
        #expect(toBarPlan.requiresConfirmation)
        #expect(toBarPlan.knownFieldsToRemove.contains(.compare))
        try session.switchWidgetType(id: widgetID, to: .bar, unknownFieldsPolicy: .preserveUnknown)
        #expect(session.widget(id: widgetID)?.compare == nil)
        #expect(session.widget(id: widgetID)?.rawObject["compare"] == nil)
    }

    @Test("Local validation and server finding mapping target widget compare field")
    func localValidationAndServerFindingMappingForCompare() throws {
        let session = try DashboardEditSession(rawJSON: Self.timeseriesWithUnknownJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)
        let refIndex = session.makeReferenceIndex()

        // Valid on timeseries
        try session.updateWidget(id: widgetID) { $0.setCompare(.offset("168h")) }
        let validDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: widgetID)),
            in: session.draft,
            referenceIndex: refIndex
        )
        #expect(!validDiags.contains { $0.field == "compare" })

        // Invalid offset on timeseries is rejected by both session compiler and local descriptor validator
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: widgetID) { $0.setCompare(.offset("7d")) }
        }
        let invalidDraft = DashboardWidgetDraft(
            kind: .known(.timeseries),
            source: .metrics,
            metric: "http.latency",
            compare: .offset("7d"),
            rawObject: [:]
        )
        let invalidOffsetDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            invalidDraft,
            in: session.draft,
            referenceIndex: refIndex
        )
        #expect(invalidOffsetDiags.contains { $0.field == "compare" })

        // Explicit offset on stat rejected locally
        let rowID = session.draft.sections[0].rows[0].id
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) {
            $0.setSource(.metrics)
            $0.setMetric("http.requests")
            $0.setCompare(.offset("24h"))
        }
        let statDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: statID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(statDiags.contains { $0.field == "compare" })

        // Server finding maps to .widgetField(id: widgetID, field: .compare)
        let finding = DashboardValidationFinding(
            sectionID: "overview",
            rowIndex: 0,
            widgetIndex: 0,
            field: "compare",
            message: "unsupported compare mode"
        )
        let mapped = DashboardValidationFindingMapper.map(finding, in: session.draft)
        #expect(mapped.target == .widgetField(id: widgetID, field: .compare))
    }

    @Test("Timeseries inspector renders historical comparison control across all modes")
    func timeseriesInspectorRendersHistoricalComparisonControl() throws {
        let session = try DashboardEditSession(rawJSON: Self.timeseriesWithUnknownJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        for mode in [DashboardCompareMode?.none, .previousWindow, .offset("168h"), .offset("48h")] {
            try session.updateWidget(id: widgetID) { $0.setCompare(mode) }
            let view = DashboardWidgetInspectorView(
                session: session,
                widgetID: widgetID,
                focusedTarget: .widgetField(id: widgetID, field: .compare),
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
