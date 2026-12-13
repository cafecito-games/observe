// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Bar Modes iPad Editor Round-Trip")
struct DashboardBarModesEditorTests {
    @Test("Descriptor matrix allows bar options and log group_by/top")
    func descriptorMatrixAllowsBarOptionsAndLogGrouping() {
        let barDescriptor = DashboardWidgetDescriptorMatrix.descriptor(for: .bar)
        let logFields = barDescriptor.allowedFields(for: .inlineLogs)
        #expect(logFields.contains(.groupBy))
        #expect(logFields.contains(.top))
        #expect(logFields.contains(.orientation))
        #expect(logFields.contains(.barMode))
        #expect(logFields.contains(.categoryBy))
        #expect(logFields.contains(.seriesBy))
    }

    @Test("Edit mutations, local validation, and YAML projection round-trip preserve all bar fields")
    func mutationsValidationAndYAMLRoundTrip() throws {
        let session = try makeBarVariantsSession()
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setOrientation(.horizontal)
            mutation.setBarMode(.stackedPercent)
            mutation.setGroupBy(["service", "status_class"])
            mutation.setAggregation(.sum)
            try mutation.setColourBy(nil)
            mutation.setCategoryBy("service")
            mutation.setSeriesBy("status_class")
        }

        let mutated = try #require(session.widget(id: widgetID))
        #expect(mutated.orientation == .horizontal && mutated.barMode == .stackedPercent)
        #expect(mutated.categoryBy == "service" && mutated.seriesBy == "status_class")

        let referenceIndex = DashboardInspectorReferenceIndex(draft: session.draft)
        let validDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            mutated, in: session.draft, referenceIndex: referenceIndex
        )
        #expect(validDiags.isEmpty)

        let compiledJSON = try session.compile().canonicalJSON
        let projectedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiledJSON)
        #expect(projectedYAML.contains("orientation: horizontal"))
        #expect(projectedYAML.contains("bar_mode: stacked_percent"))
        #expect(projectedYAML.contains("category_by: service"))
        #expect(projectedYAML.contains("series_by: status_class"))
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(projectedYAML) == compiledJSON)

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setAggregation(.p99)
            try mutation.setColourBy(DashboardColourThresholdsDraft(warnAbove: 50))
        }
        let invalidDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: widgetID)), in: session.draft, referenceIndex: referenceIndex
        )
        #expect(invalidDiags.contains { $0.field == "agg" })
        #expect(invalidDiags.contains { $0.field == "colour_by" })
    }

    @Test("Server validation finding navigation targets orientation, bar_mode, category_by, and series_by")
    func serverFindingNavigationForBarFields() throws {
        let session = try makeBarVariantsSession()
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)
        let findings = [
            DashboardValidationFinding(
                sectionID: "categorical", rowIndex: 0, widgetIndex: 0,
                field: "orientation", message: "bad orientation"
            ),
            DashboardValidationFinding(
                sectionID: "categorical", rowIndex: 0, widgetIndex: 0,
                field: "bar_mode", message: "bad bar_mode"
            ),
            DashboardValidationFinding(
                sectionID: "categorical", rowIndex: 0, widgetIndex: 0,
                field: "category_by", message: "bad category_by"
            ),
            DashboardValidationFinding(
                sectionID: "categorical", rowIndex: 0, widgetIndex: 0,
                field: "series_by", message: "bad series_by"
            ),
        ]

        let navigator = DashboardValidationFindingNavigator()
        navigator.setFindings(findings, in: session)
        #expect(navigator.focusedTarget == .widgetField(id: widgetID, field: .orientation))
        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .widgetField(id: widgetID, field: .barMode))
        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .widgetField(id: widgetID, field: .categoryBy))
        navigator.navigateNext(in: session)
        #expect(navigator.focusedTarget == .widgetField(id: widgetID, field: .seriesBy))
    }

    @Test("Widget type transition from bar to stat discloses and clears all bar options")
    func barToStatTransitionClearsBarFields() throws {
        let session = try makeBarVariantsSession()
        let groupedBarID = try #require(session.draft.sections[0].rows[0].widgets.dropFirst().first?.id)

        let switchPlan = try #require(session.planWidgetTypeSwitch(widgetID: groupedBarID, to: .stat))
        #expect(switchPlan.knownFieldsToRemove.contains(.orientation))
        #expect(switchPlan.knownFieldsToRemove.contains(.barMode))
        #expect(switchPlan.knownFieldsToRemove.contains(.categoryBy))
        #expect(switchPlan.knownFieldsToRemove.contains(.seriesBy))

        try session.switchWidgetType(id: groupedBarID, to: .stat)
        let switched = try #require(session.widget(id: groupedBarID))
        #expect(switched.orientation == nil && switched.barMode == nil)
        #expect(switched.categoryBy == nil && switched.seriesBy == nil)
        #expect(switched.rawObject["orientation"] == nil && switched.rawObject["bar_mode"] == nil)
        #expect(switched.rawObject["category_by"] == nil && switched.rawObject["series_by"] == nil)
    }

    private func makeBarVariantsSession() throws -> DashboardEditSession {
        let yaml = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "valid_bar_variants")
        let json = try DashboardYAMLCodec.parseToCanonicalJSON(yaml)
        return try DashboardEditSession(rawJSON: json, origin: .newBoard)
    }
}
