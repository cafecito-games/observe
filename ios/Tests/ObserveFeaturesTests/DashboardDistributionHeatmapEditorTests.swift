// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Distribution Heatmap — Editor, Validation, Live Preview & YAML Round-Trip")
@MainActor
struct DashboardDistributionHeatmapEditorTests {
    @Test("Duration parser enforces exact 10s divisibility and rejects fractional/non-multiple steps")
    func durationParserTenSecondDivisibility() {
        #expect(DashboardDurationParser.isDivisibleByTenSeconds("10s"))
        #expect(DashboardDurationParser.isDivisibleByTenSeconds("1m"))
        #expect(DashboardDurationParser.isDivisibleByTenSeconds("1m30s"))
        #expect(DashboardDurationParser.isDivisibleByTenSeconds("1h"))
        #expect(!DashboardDurationParser.isDivisibleByTenSeconds("5s"))
        #expect(!DashboardDurationParser.isDivisibleByTenSeconds("15s"))
        #expect(!DashboardDurationParser.isDivisibleByTenSeconds("10.5s"))
        #expect(!DashboardDurationParser.isDivisibleByTenSeconds("500ms"))
        #expect(!DashboardDurationParser.isDivisibleByTenSeconds("0s"))
        #expect(!DashboardDurationParser.isDivisibleByTenSeconds("-10s"))
        #expect(!DashboardDurationParser.isDivisibleByTenSeconds("invalid"))
    }

    @Test("Heatmap mode switching discloses/clears incompatible fields, seeds 1m step, and omits on group")
    func heatmapModeTransitionsAndDisclosures() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "hm-edit", title: "Heatmap Edit")
        let widgetID = try insertSeededHeatmap(into: session)

        let paletteItem = DashboardWidgetPaletteCatalog.item(for: .heatmap)
        #expect(paletteItem.matches(searchQuery: "distribution latency time-sliced heatmap_mode"))
        let seededHeatmap = DashboardWidgetSeedFactory.makeSeed(for: .heatmap)
        #expect(seededHeatmap.heatmapMode == nil && seededHeatmap.effectiveHeatmapMode == .group)

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setFormula("a / b")
            mutation.setAggregation(.p99)
            mutation.setUnit("ms")
            mutation.setWhereFilters(["env": "prod"])
            mutation.setGroupBy(["service"])
            try mutation.setTop(5)
        }

        let toDistPlan = try #require(session.planHeatmapModeSwitch(widgetID: widgetID, to: .distribution))
        #expect(toDistPlan.requiresConfirmation)
        #expect(toDistPlan.fieldsToClear.contains(.formula) && toDistPlan.fieldsToClear.contains(.aggregation))

        try session.applyHeatmapModeSwitch(id: widgetID, to: .distribution)
        let afterDist = try #require(session.widget(id: widgetID))
        #expect(afterDist.heatmapMode == .distribution && afterDist.formula == nil && afterDist.aggregation == nil)
        #expect(afterDist.step == "1m" && afterDist.unit == "ms" && afterDist.top == 5)
        #expect(afterDist.whereFilters == ["env": "prod"] && afterDist.groupBy == ["service"])

        let typeSwitchPlan = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .timeseries))
        #expect(typeSwitchPlan.knownFieldsToRemove.contains(.heatmapMode))

        let toGroupPlan = try #require(session.planHeatmapModeSwitch(widgetID: widgetID, to: .group))
        #expect(!toGroupPlan.requiresConfirmation)
        try session.applyHeatmapModeSwitch(id: widgetID, to: .group)
        let afterGroup = try #require(session.widget(id: widgetID))
        #expect(afterGroup.heatmapMode == nil && afterGroup.rawObject["heatmap_mode"] == nil)
        #expect(afterGroup.step == "1m" && afterGroup.unit == "ms" && afterGroup.groupBy == ["service"])
    }

    @Test("Local validation rejects named query with agg and maps server 422 findings to inspector fields")
    func validationAndFindingNavigation() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "hm-valid", title: "Valid")
        _ = try session.addNamedQuery(name: "agg_latency") { query in
            query.setMetric("latency")
            query.setAggregation(.p99)
            query.setStep("1m")
        }
        let widgetID = try insertSeededHeatmap(into: session)
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setHeatmapMode(.distribution)
            mutation.setQuery("agg_latency")
        }

        let issuesWithAgg = DashboardGlobalLocalValidator.blockingIssues(for: session)
        #expect(issuesWithAgg.contains(where: { $0.field == "query" && $0.message.contains("agg") }))

        let sectionID = session.draft.sections[0].sectionID
        let stepFinding = DashboardValidationFinding(
            sectionID: sectionID, rowIndex: 0, widgetIndex: 1, field: "step", message: "step must be divisible by 10s"
        )
        let mappedStep = DashboardValidationFindingMapper.map(stepFinding, in: session.draft)
        #expect(mappedStep.isRepresentedByControl && mappedStep.target == .widgetField(id: widgetID, field: .step))

        let modeFinding = DashboardValidationFinding(
            sectionID: sectionID, rowIndex: 0, widgetIndex: 1, field: "heatmap_mode", message: "bad mode"
        )
        let mappedMode = DashboardValidationFindingMapper.map(modeFinding, in: session.draft)
        #expect(
            mappedMode.isRepresentedByControl && mappedMode.target == .widgetField(id: widgetID, field: .heatmapMode)
        )
    }

    @Test("Live preview pauses on non-10s step and resumes once valid step is entered")
    func livePreviewPauseAndResume() async throws {
        let fakes = FakeObserveServices()
        let slicedFixture = try ObserveContractFixtures.populatedSlicedMetricDistributionResult()
        fakes.metrics.setMetricDistributionResponse(.success(slicedFixture))

        let session = try DashboardEditSession.makeNewBoard(name: "hm-preview", title: "Preview")
        let widgetID = try insertSeededHeatmap(into: session)
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setHeatmapMode(.distribution)
            mutation.setSource(.metrics)
            mutation.setMetric("latency")
            mutation.setStep("15s")
        }
        try session.select(.widget(widgetID))

        let preview = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: fakes.container,
            debounceInterval: .zero
        )
        preview.schedulePreview(for: session)
        await preview.waitForPendingPreview()
        #expect(fakes.metrics.fetchMetricDistributionCallCount == 0)
        if case .incompletePlaceholder(let message) = preview.phase {
            #expect(message.contains("10s"))
        } else {
            Issue.record("Expected incompletePlaceholder on non-10s step, got \(preview.phase)")
        }

        try session.updateWidget(id: widgetID) { $0.setStep("10s") }
        preview.schedulePreview(for: session)
        await preview.waitForPendingPreview()
        #expect(fakes.metrics.fetchMetricDistributionCallCount == 1)
        #expect(fakes.metrics.recordedMetricDistributionQueries.first?.step == 10)
        #expect(preview.phase == .live)
    }

    @Test("YAML import emits heatmap_mode after top and preserves options across publish, reopen, and failure")
    func yamlRoundTripPublishAndFailurePreservation() async throws {
        let parsedRoot = try DashboardYAMLParser.parse(Self.distributionHeatmapYAML)
        let canonicalData = try DashboardCanonicalCompiler.encodeCanonicalJSON(parsedRoot)
        let emittedYAML = try DashboardYAMLEmitter.emit(parsedRoot)
        let topIndex = try #require(emittedYAML.range(of: "top: 4")?.lowerBound)
        let modeIndex = try #require(emittedYAML.range(of: "heatmap_mode: distribution")?.lowerBound)
        let stepIndex = try #require(emittedYAML.range(of: "step: 1m")?.lowerBound)
        #expect(topIndex < modeIndex && modeIndex < stepIndex)

        let service = FakeDashboardService(listResponse: .success([]))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let storedRev1 = try await publishDistributionDraft(
            rawJSON: canonicalData,
            catalog: catalog,
            service: service
        )
        let reopened = try DashboardEditSession(publishedRecord: storedRev1)
        let reopenedWidget = try #require(reopened.draft.sections[0].rows[0].widgets.first)
        #expect(reopenedWidget.heatmapMode == .distribution && reopenedWidget.step == "5m")
        #expect(reopenedWidget.unit == "ms" && reopenedWidget.groupBy == ["route"] && reopenedWidget.top == 4)
        #expect(reopenedWidget.whereFilters == ["service": "api"])
        #expect(reopenedWidget.unknownFields["future_hint"] == .string("preserve_me"))

        try reopened.updateWidget(id: reopenedWidget.id) { $0.setStep("10m") }
        service.setDryRunResponse(.failure(.serverError(statusCode: 500, message: "server unavailable")))
        let failedCommit = DashboardCommitController(
            session: reopened,
            activeCatalogID: DashboardCatalogID(source: .published, stableID: "latency-dist"),
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator()
        )
        await failedCommit.beginPublish()
        #expect(reopened.baselineRevision == 1 && reopened.isDirty)
        #expect(reopened.widget(id: reopenedWidget.id)?.step == "10m")

        let legacyRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let legacySession = try DashboardEditSession(publishedRecord: legacyRecord)
        #expect(try legacySession.compile().canonicalJSON == legacyRecord.rawDocumentJSON)
    }
}

extension DashboardDistributionHeatmapEditorTests {
    private static let distributionHeatmapYAML = """
        version: 1
        dashboard: latency-dist
        title: Latency Distribution
        project: checkout
        range: 1h
        sections:
          - id: overview
            title: Overview
            rows:
              - height: medium
                widgets:
                  - type: heatmap
                    title: Request Latency
                    metric: http.server.duration
                    where:
                      service: api
                    group_by:
                      - route
                    top: 4
                    heatmap_mode: distribution
                    step: 1m
                    unit: ms
                    future_hint: preserve_me
        """

    private func insertSeededHeatmap(into session: DashboardEditSession) throws -> UUID {
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        return try session.insertWidget(DashboardWidgetSeedFactory.makeSeed(for: .heatmap), intoRow: rowID)
    }

    private func publishDistributionDraft(
        rawJSON: Data,
        catalog: DashboardCatalogStore,
        service: FakeDashboardService
    ) async throws -> DashboardRecord {
        let now = Date(timeIntervalSince1970: 1_765_200_000)
        let localRecord = LocalDashboardRecord(
            stableID: "local-dist-1",
            serverProfileID: "server-1",
            dashboardName: "latency-dist",
            title: "Latency Distribution",
            rawJSON: rawJSON,
            createdAt: now,
            updatedAt: now,
            isBuiltInOverride: false
        )
        let session = try DashboardEditSession(localRecord: localRecord)
        let widgetID = try #require(session.draft.sections[0].rows[0].widgets.first?.id)
        try session.updateWidget(id: widgetID) { $0.setStep("5m") }

        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: DashboardCatalogID(source: .local, stableID: localRecord.stableID),
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator()
        )
        #expect(commit.saveLocal())

        let compiled = try session.compile()
        let storedRev1 = DashboardRecord(
            name: "latency-dist", revision: 1, createdAt: now, updatedAt: now,
            updatedBy: "operator", document: compiled.document, rawJSON: compiled.canonicalJSON
        )
        let diff = DashboardDiff(sectionsAdded: ["overview"])
        let dryRun = DashboardSubmissionOutcome(
            name: "latency-dist", revision: 1, isDryRun: true,
            createdAt: now, updatedAt: now, updatedBy: "operator", diff: diff
        )
        let publish = DashboardSubmissionOutcome(
            name: "latency-dist", revision: 1, isDryRun: false,
            createdAt: now, updatedAt: now, updatedBy: "operator", diff: diff
        )
        service.setDryRunResponse(.success(dryRun))
        service.setPublishResponse(.success(publish))
        service.setRecordResponse(.success(storedRev1))

        await commit.beginPublish()
        #expect(service.dryRunDashboardCallCount == 1)
        await commit.confirmPublish()
        #expect(service.publishDashboardCallCount == 1)
        return storedRev1
    }
}
