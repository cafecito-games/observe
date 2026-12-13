// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Widget Descriptor Matrix")
struct DashboardWidgetDescriptorMatrixTests {
    @Test("All widget types have descriptors mirroring sdk/go/dashboard/validate_widget.go")
    func allDescriptorsMatchGoValidationMatrix() {
        #expect(DashboardWidgetDescriptorMatrix.allDescriptors.count == DashboardWidgetType.allCases.count)
        #expect(
            Set(DashboardWidgetDescriptorMatrix.allDescriptors.map(\.widgetType))
                == Set(DashboardWidgetType.allCases)
        )

        let expectations = Self.metricExpectations + Self.operationalExpectations
        #expect(expectations.count == DashboardWidgetType.allCases.count)
        for expectation in expectations {
            verifyExpectation(expectation)
        }
    }

    private func verifyExpectation(_ expectation: MatrixExpectation) {
        let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: expectation.type)
        #expect(descriptor.requiresDataSource == expectation.requiresDataSource)
        #expect(descriptor.supportedInputModes.contains(.formula) == expectation.supportsFormula)
        #expect(descriptor.supportedInputModes.contains(.inlineLogs) == expectation.supportsInlineLogs)
        #expect(descriptor.supportsAggregationOrder == expectation.supportsAggOrder)
        #expect(descriptor.aggregationPolicy == expectation.expectedAggregationPolicy)
        #expect(descriptor.namedQueryFilter == expectation.expectedNamedQueryFilter)

        let defaultMode = descriptor.supportedInputModes.first ?? .none
        let defaultAllowed = descriptor.allowedFields(for: defaultMode)
        for field in expectation.mustAllowInDefaultMode {
            #expect(
                defaultAllowed.contains(field),
                "\(expectation.type.rawValue) should allow \(field.rawValue) in default mode"
            )
        }
        let allSupported = descriptor.allSupportedFields
        for forbidden in expectation.mustForbidEverywhere {
            #expect(
                !allSupported.contains(forbidden),
                "\(expectation.type.rawValue) must forbid \(forbidden.rawValue)"
            )
        }
    }

    @Test("Formula mode allows agg_order only on stat/meter and always forbids group_by")
    func formulaModeFieldRules() {
        let statDescriptor = DashboardWidgetDescriptorMatrix.descriptor(for: .stat)
        let statFormulaFields = statDescriptor.allowedFields(for: .formula)
        #expect(statFormulaFields.contains(.aggregationOrder))
        #expect(!statFormulaFields.contains(.groupBy))
        #expect(!statDescriptor.allowedFields(for: .inlineMetrics).contains(.aggregationOrder))

        let meterDescriptor = DashboardWidgetDescriptorMatrix.descriptor(for: .meter)
        #expect(meterDescriptor.allowedFields(for: .formula).contains(.aggregationOrder))
        #expect(!meterDescriptor.allowedFields(for: .formula).contains(.groupBy))

        let tsDescriptor = DashboardWidgetDescriptorMatrix.descriptor(for: .timeseries)
        #expect(!tsDescriptor.allowedFields(for: .formula).contains(.aggregationOrder))
        #expect(!tsDescriptor.allowedFields(for: .formula).contains(.groupBy))
    }

    @Test("Palette starter widgets seed note markdown and put data widgets in Needs data source state")
    func starterWidgetSeedsAndNeedsDataSourceState() {
        for type in DashboardWidgetType.allCases {
            let starter = DashboardWidgetDescriptorMatrix.makeStarterWidget(type: type)
            let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: type)
            #expect(DashboardWidgetDescriptorMatrix.needsDataSource(starter) == descriptor.requiresDataSource)
            if type == .note {
                #expect(starter.markdown == DashboardEditSession.starterNoteMarkdown)
            }
        }
    }

    @Test("Widget validation mirrors Go rules for meter, quantile_band, and stacked_area")
    func widgetValidationMirrorsGoRules() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "val-matrix", title: "Validation Matrix")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        _ = try session.addNamedQuery(name: "p95_lat") { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.duration")
            mutation.setAggregation(.p95)
        }
        _ = try session.addNamedQuery(name: "err_logs") { mutation in
            mutation.setSource(.logs)
            mutation.setLevels([.error])
        }

        let meterID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .meter), intoRow: rowID)
        try session.updateWidget(id: meterID) {
            $0.setSource(.metrics)
            $0.setMetric("http.requests")
        }
        let meterDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: meterID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(meterDiags.contains { $0.field == "of" })

        let qbID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .quantileBand), intoRow: rowID)
        try session.updateWidget(id: qbID) {
            $0.setQuery("err_logs")
            $0.setAggregations([.p95])
        }
        let qbDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: qbID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(qbDiags.contains { $0.field == "query" })
        #expect(qbDiags.contains { $0.field == "aggs" })

        let saID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stackedArea), intoRow: rowID)
        try session.updateWidget(id: saID) { $0.setFormula("p95_lat * 2") }
        let saDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: saID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(saDiags.contains { $0.field == "formula" })
    }

    @Test("Local widget validation rejects meter style on non-meter widgets")
    func localValidationRejectsStyleOnNonMeterWidget() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "style-val", title: "Style Validation")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])

        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) {
            $0.setSource(.metrics)
            $0.setMetric("http.requests")
            $0.setStyle(.radial)
        }
        let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: statID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(diagnostics.contains { $0.field == "style" })
    }

    @Test("Widget validation mirrors Go rules for stack_mode and percent threshold range")
    func widgetValidationMirrorsGoStackModeRules() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "val-stack", title: "Validation Stack")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])

        let saID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stackedArea), intoRow: rowID)
        try session.updateWidget(id: saID) {
            $0.setSource(.metrics)
            $0.setMetric("http.requests")
            $0.setAggregation(.rate)
            $0.setStackMode(.percent)
            try $0.setThreshold(DashboardThresholdRuleDraft(op: .greaterThanOrEqual, value: 105))
        }
        let saThresholdDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: saID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(saThresholdDiags.contains { $0.field == "threshold.value" })

        let tsID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .timeseries), intoRow: rowID)
        try session.updateWidget(id: tsID) {
            $0.setSource(.metrics)
            $0.setMetric("http.requests")
            $0.setStackMode(.percent)
        }
        let tsDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: tsID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(tsDiags.contains { $0.field == "stack_mode" })
    }

    @Test("Colour thresholds enforce local pair ordering and finite double parsing rejects NaN/inf")
    func colourThresholdsAndFiniteDoubleValidation() {
        let invertedAbove = DashboardColourThresholdsDraft(warnAbove: 90, criticalAbove: 50)
        let invertedBelow = DashboardColourThresholdsDraft(warnBelow: 10, criticalBelow: 20)
        #expect(
            DashboardInspectorValidation.validateColourThresholds(invertedAbove)
                .contains { $0.field == "colour_by.critical_above" }
        )
        #expect(
            DashboardInspectorValidation.validateColourThresholds(invertedBelow)
                .contains { $0.field == "colour_by.critical_below" }
        )
        #expect(DashboardInspectorValidation.parseFiniteDouble("NaN") == nil)
        #expect(DashboardInspectorValidation.parseFiniteDouble("inf") == nil)
        #expect(DashboardInspectorValidation.parseFiniteDouble("42.5") == 42.5)
    }

    @Test("histogram_mode is allowed exclusively on histogram widgets and rejected on all other widget types")
    func histogramModeAllowedOnlyOnHistogramWidgets() throws {
        for widgetType in DashboardWidgetType.allCases {
            let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: widgetType)
            if widgetType == .histogram {
                #expect(descriptor.allSupportedFields.contains(.histogramMode))
            } else {
                #expect(
                    !descriptor.allSupportedFields.contains(.histogramMode),
                    "\(widgetType.rawValue) must forbid histogram_mode"
                )
            }
        }

        let session = try DashboardEditSession.makeNewBoard(name: "hist-val", title: "Hist Val")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])

        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("http.requests")
            mutation.setHistogramMode(.cdf)
        }
        let statDiagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
            try #require(session.widget(id: statID)),
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(statDiagnostics.contains { $0.field == "histogram_mode" })
    }
}

extension DashboardWidgetDescriptorMatrixTests {
}
