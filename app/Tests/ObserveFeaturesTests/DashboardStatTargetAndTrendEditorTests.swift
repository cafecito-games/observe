// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Stat Target & Trend Editor, Inspector, Validation, Transitions, and YAML")
struct DashboardStatTargetAndTrendEditorTests {
    @Test("Descriptor matrix allows target/compare_offset/compare_display/trend_polarity exclusively on stat")
    func descriptorMatrixRestrictsNewFieldsToStat() {
        let statOnlyFields: [DashboardWidgetField] = [.target, .compareOffset, .compareDisplay, .trendPolarity]
        let statDescriptor = DashboardWidgetDescriptorMatrix.descriptor(for: .stat)
        for field in statOnlyFields + [.compare] {
            #expect(statDescriptor.visualizationFields.contains(field))
        }

        for widgetType in DashboardWidgetType.allCases where widgetType != .stat {
            let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: widgetType)
            for field in statOnlyFields {
                #expect(
                    !descriptor.allSupportedFields.contains(field),
                    "\(widgetType.rawValue) must not allow \(field.rawValue)"
                )
            }
            #expect(
                descriptor.allSupportedFields.contains(.compare) == (widgetType == .timeseries),
                "\(widgetType.rawValue) compare support mismatch"
            )
        }
    }

    @Test("Local validation and edit session reject malformed and conflicting stat target/trend fields")
    func localValidationMirrorsGoRules() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "stat-val", title: "Stat Validation")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)

        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: statID) { mutation in
                mutation.setSource(.metrics)
                mutation.setMetric("users.signups")
                mutation.setCompareOffset("1d")
            }
        }

        try session.updateWidget(id: statID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("users.signups")
            mutation.setCompare(.previousWindow)
            mutation.setCompareOffset("24h")
        }
        let conflictDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: statID)), in: session.draft, referenceIndex: session.makeReferenceIndex()
        )
        #expect(conflictDiags.contains { $0.field == "compare_offset" && $0.message.contains("Cannot combine") })

        let invalidOffsetDraft = DashboardWidgetDraft(
            kind: .known(.stat), source: .metrics, metric: "users.signups",
            compare: .previousWindow, compareOffset: "1d",
            rawObject: [
                "type": .string("stat"), "source": .string("metrics"), "metric": .string("users.signups"),
                "compare": .string("previous_window"), "compare_offset": .string("1d"),
            ]
        )
        let invalidOffsetDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            invalidOffsetDraft, in: session.draft, referenceIndex: session.makeReferenceIndex()
        )
        #expect(
            invalidOffsetDiags.contains { $0.field == "compare_offset" && $0.message.contains("positive duration") })
        #expect(invalidOffsetDiags.contains { $0.field == "compare_offset" && $0.message.contains("Cannot combine") })

        try session.updateWidget(id: statID) { mutation in
            mutation.setCompare(nil)
            mutation.setCompareOffset(nil)
            mutation.setCompareDisplay(.relative)
            mutation.setTrendPolarity(.lowerIsBetter)
        }
        let danglingDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: statID)), in: session.draft, referenceIndex: session.makeReferenceIndex()
        )
        #expect(danglingDiags.contains { $0.field == "compare_display" })
        #expect(danglingDiags.contains { $0.field == "trend_polarity" })
    }

    @Test("Finding mapper focuses exact stat target and trend inspector controls")
    func findingMapperFocusesStatTargetAndTrendControls() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "stat-map", title: "Stat Mapping")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)

        let sectionID = session.draft.sections[0].sectionID
        let mappedFields: [(String, DashboardWidgetField)] = [
            ("target", .target),
            ("compare_offset", .compareOffset),
            ("compare_display", .compareDisplay),
            ("trend_polarity", .trendPolarity),
        ]
        for (rawField, expectedField) in mappedFields {
            let finding = DashboardValidationFinding(
                sectionID: sectionID,
                rowIndex: 0,
                widgetIndex: 1,
                field: rawField,
                message: "server diagnostic for \(rawField)"
            )
            let mapped = DashboardValidationFindingMapper.map(finding, in: session.draft)
            #expect(mapped.isRepresentedByControl)
            #expect(mapped.target == .widgetField(id: statID, field: expectedField))
        }
    }

    @Test("Edit session mutations and YAML round-trip preserve stat target and trend fields losslessly")
    func mutationsAndYAMLRoundTrip() throws {
        let (session, statID) = try makeConfiguredStatSession()

        // Reject invalid target mutations fail-closed.
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: statID) { try $0.setTarget(0) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: statID) { try $0.setTarget(-15) }
        }

        let compiled = try session.compile()
        let yaml = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(yaml.contains("compare_offset: 24h"))
        #expect(yaml.contains("compare_display: relative"))
        #expect(yaml.contains("trend_polarity: higher_is_better"))
        #expect(yaml.contains("target: 100"))

        let canonicalFromYAML = try DashboardYAMLCodec.parseToCanonicalJSON(yaml)
        let reparsedDoc = try ObserveWireDecoder.decodeDashboardDocument(from: canonicalFromYAML)
        let reparsedStat = try #require(reparsedDoc.sections.first?.rows.first?.widgets.last)
        #expect(reparsedStat.target == 100 && reparsedStat.compareOffset == "24h")
        #expect(reparsedStat.compareDisplay == .relative && reparsedStat.trendPolarity == .higherIsBetter)
    }

    @Test("Disabling comparison clears dependent fields and type transition clears all four stat fields")
    func disableComparisonAndTypeTransitionClearFields() throws {
        let (session, statID) = try makeConfiguredStatSession()

        try session.updateWidget(id: statID) { mutation in
            mutation.setComparisonConfiguration(compare: nil, compareOffset: nil)
        }
        let disabledWidget = try #require(session.widget(id: statID))
        #expect(disabledWidget.compare == nil && disabledWidget.compareOffset == nil)
        #expect(disabledWidget.compareDisplay == nil && disabledWidget.trendPolarity == nil)
        #expect(disabledWidget.target == 100)

        try session.updateWidget(id: statID) { mutation in
            mutation.setComparisonConfiguration(compare: nil, compareOffset: "168h")
            mutation.setCompareDisplay(.absolute)
            mutation.setTrendPolarity(.lowerIsBetter)
        }
        let switchPlan = try #require(session.planWidgetTypeSwitch(widgetID: statID, to: .meter))
        #expect(switchPlan.requiresConfirmation)
        #expect(switchPlan.knownFieldsToRemove.contains(.compareOffset))
        #expect(switchPlan.knownFieldsToRemove.contains(.compareDisplay))
        #expect(switchPlan.knownFieldsToRemove.contains(.trendPolarity))
        #expect(switchPlan.knownFieldsToRemove.contains(.target))

        try session.switchWidgetType(id: statID, to: .meter)
        let switched = try #require(session.widget(id: statID))
        #expect(switched.kind == .known(.meter))
        #expect(switched.compareOffset == nil && switched.compareDisplay == nil)
        #expect(switched.trendPolarity == nil && switched.target == nil)
        #expect(switched.rawObject["compare_offset"] == nil && switched.rawObject["compare_display"] == nil)
        #expect(switched.rawObject["trend_polarity"] == nil && switched.rawObject["target"] == nil)
    }

    private func makeConfiguredStatSession() throws -> (session: DashboardEditSession, statID: UUID) {
        let session = try DashboardEditSession.makeNewBoard(name: "stat-editor", title: "Stat Editor")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setTitle("Daily signups")
            mutation.setSource(.metrics)
            mutation.setMetric("users.signups")
            mutation.setAggregation(.sum)
            try mutation.setTarget(100)
            mutation.setComparisonConfiguration(compare: nil, compareOffset: "24h")
            mutation.setCompareDisplay(.relative)
            mutation.setTrendPolarity(.higherIsBetter)
        }
        return (session, statID)
    }

    @Test("Stat inspector view renders target and historical comparison controls at standard and AX Dynamic Type")
    func statInspectorViewRendersNewControls() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "stat-ui", title: "Stat UI")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setTitle("Checkout p99")
            mutation.setSource(.metrics)
            mutation.setMetric("checkout.latency")
            try mutation.setTarget(150)
            mutation.setComparisonConfiguration(compare: nil, compareOffset: "24h")
            mutation.setCompareDisplay(.both)
            mutation.setTrendPolarity(.lowerIsBetter)
        }

        let view = DashboardWidgetInspectorView(
            session: session,
            widgetID: statID,
            focusedTarget: .widgetField(id: statID, field: .compareOffset)
        )
        for category: ContentSizeCategory in [.large, .accessibilityExtraExtraExtraLarge] {
            let controller = UIHostingController(rootView: view.environment(\.sizeCategory, category))
            controller.view.frame = CGRect(x: 0, y: 0, width: 340, height: 1_200)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            let size = controller.sizeThatFits(in: CGSize(width: 340, height: 2_400))
            #expect(size.height > 0)
        }
    }
}
