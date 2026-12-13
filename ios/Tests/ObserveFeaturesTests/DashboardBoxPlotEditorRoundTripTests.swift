// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard Box Plot Editor — Inspector Validation, Live Preview & YAML Publish Round-Trip")
@MainActor
struct DashboardBoxPlotEditorRoundTripTests {
    private typealias Support = DashboardBoxPlotTestSupport

    @Test("Inspector validation filters named queries without agg/step and rejects forbidden box_plot queries")
    func inspectorValidationEnforcesNamedQueryRules() throws {
        let (session, boxID) = try makeValidationSessionWithQueries()
        let descriptor = DashboardWidgetDescriptorMatrix.descriptor(for: .boxPlot)
        let eligibleNames = session.draft.queries.filter { descriptor.namedQueryFilter.accepts($0) }.map(\.name)
        #expect(eligibleNames == ["clean_dist"])

        try session.updateWidget(id: boxID) { $0.setQuery("with_agg") }
        #expect(
            diagnostics(for: boxID, in: session).contains {
                $0.field == "query"
                    && $0.message == "Box plot requires a metric query without agg or step; check 'with_agg'."
            }
        )

        try session.updateWidget(id: boxID) { $0.setQuery("with_step") }
        #expect(
            diagnostics(for: boxID, in: session).contains {
                $0.field == "query"
                    && $0.message == "Box plot requires a metric query without agg or step; check 'with_step'."
            }
        )

        try session.updateWidget(id: boxID) { $0.setQuery("err_logs") }
        #expect(
            diagnostics(for: boxID, in: session).contains {
                $0.field == "query" && $0.message == "Box Plot requires a metric query."
            }
        )

        try session.updateWidget(id: boxID) { $0.setQuery("clean_dist") }
        #expect(diagnostics(for: boxID, in: session).isEmpty)
    }

    @Test("Inspector validation rejects forbidden box_plot widget fields fail-closed")
    func inspectorValidationRejectsForbiddenWidgetFields() throws {
        let (session, boxID) = try makeValidationSessionWithQueries()

        try session.updateWidget(id: boxID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("api.latency")
            mutation.setAggregation(.p95)
            mutation.setStep("1m")
            mutation.setAggregations([.p50, .p99])
            mutation.setAggregationOrder(.after)
            mutation.setSearch("timeout")
            mutation.setLevels([.error])
        }
        let diagnosticFields = Set(diagnostics(for: boxID, in: session).map(\.field))
        #expect(diagnosticFields.isSuperset(of: ["agg", "step", "aggs", "agg_order", "q", "levels"]))

        try session.updateWidget(id: boxID) { mutation in
            mutation.setMetric(nil)
            mutation.setSource(.logs)
            mutation.setAggregation(nil)
            mutation.setStep(nil)
            mutation.setAggregations([])
            mutation.setAggregationOrder(nil)
            mutation.setSearch(nil)
            mutation.setLevels([])
        }
        #expect(diagnostics(for: boxID, in: session).contains { $0.field == "source" })
    }

    @Test("Editor live preview executes box_plot distribution query and handles 404 and missing quartiles")
    func editorLivePreviewBoxPlotAndFallbacks() async throws {
        let fakes = FakeObserveServices()
        let fixture = try ObserveContractFixtures.boxPlotSuccessDistributionResult()
        fakes.metrics.setMetricDistributionResponse(.success(fixture))

        let session = try makePreviewSession()
        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: fakes.container,
            rendererRegistry: .metricWidgets(),
            debounceInterval: .zero
        )
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()

        #expect(controller.phase == .live && controller.lastPreviewError == nil)
        #expect(fakes.metrics.fetchMetricDistributionCallCount == 1)
        guard case .loaded(.metricDistribution(let previewData)) = controller.currentWidgetRuntimeState?.loadState
        else {
            Issue.record("Expected live box_plot preview payload")
            return
        }
        #expect(previewData == fixture)

        let host = UIHostingController(rootView: DashboardWidgetLivePreviewView(controller: controller))
        host.view.frame = CGRect(x: 0, y: 0, width: 520, height: 280)
        host.view.layoutIfNeeded()
        #expect(host.view.bounds.width == 520)

        let legacyResult = Support.makeDistributionResult(series: [
            Support.makeSeries(release: "v1", count: 5, min: 1, max: 500)
        ])
        fakes.metrics.setMetricDistributionResponse(.success(legacyResult))
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        #expect(controller.phase == .live)
        host.view.layoutIfNeeded()

        fakes.metrics.setMetricDistributionResponse(.failure(.notFound(message: "Unsupported")))
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        #expect(controller.phase == .live && controller.lastPreviewError == nil)
        #expect(controller.currentWidgetRuntimeState == .placeholder(.serverSupportRequired(.histogram)))
    }

    @Test("YAML import -> local save -> dry-run validate -> publish -> reopen -> edit preserves all box_plot options")
    func fullYAMLImportSavePublishReopenEditRoundTrip() async throws {
        let service = FakeDashboardService(listResponse: .success([]))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let created = try DashboardLifecycleController(
            catalogStore: catalog,
            dashboardService: service,
            makeStableLocalID: { "local-box-1" }
        ).createNewBoard(title: "Release Latency Spread", storageName: "release-spread")
        let session = created.session

        service.setDryRunResponse(.success(Support.makeWriteOutcome(name: "release-spread", revision: 1, dryRun: true)))
        let pasteController = DashboardPasteYAMLController(session: session, dashboardService: service)
        pasteController.pastedText = Support.roundTripImportYAML
        await pasteController.validateCandidate()
        #expect(pasteController.canConfirmReplace)
        try pasteController.confirmReplace()

        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: created.catalogID,
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator()
        )
        #expect(commit.saveLocal() && !session.isDirty)

        let storedRev1 = try Support.makeStoredRecord(from: session, revision: 1, updatedBy: "operator")
        service.setDryRunResponse(.success(Support.makeWriteOutcome(name: "release-spread", revision: 1, dryRun: true)))
        service.setPublishResponse(
            .success(Support.makeWriteOutcome(name: "release-spread", revision: 1, dryRun: false)))
        service.setRecordResponse(.success(storedRev1))
        service.setListResponse(.success([Support.makeSummary(from: storedRev1)]))

        await commit.beginPublish()
        await commit.confirmPublish()
        #expect(service.publishDashboardCallCount == 1)

        try await verifyReopenedAndFailedWritesKeepSavedRevision(
            storedRev1: storedRev1, catalog: catalog, service: service
        )
    }

    @Test("Legacy dashboards without box_plot continue to decode, compile, and preserve unknown fields")
    func legacyDashboardsRemainPreserved() throws {
        for name in ["valid_checkout", "valid_all_widgets", "valid_unknown_fields"] {
            let yamlText = try ObserveContractFixtures.rawDashboardYAMLFixture(named: name)
            let canonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
            let session = try DashboardEditSession(rawJSON: canonicalJSON, origin: .newBoard)
            #expect(session.lastCompiledSnapshot.canonicalJSON == canonicalJSON)
        }

        let unknownFieldsRecord = try ObserveContractFixtures.dashboardRecordWithUnknownFields()
        let unknownFieldsSession = try DashboardEditSession(publishedRecord: unknownFieldsRecord)
        #expect(!unknownFieldsSession.lastCompiledSnapshot.document.unknownFields.isEmpty)

        let unknownWidgetRecord = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        let unknownWidgetSession = try DashboardEditSession(publishedRecord: unknownWidgetRecord)
        #expect(
            unknownWidgetSession.lastCompiledSnapshot.document.sections[0].rows[0].widgets[1].rawType
                == "service_topology"
        )
    }
}

extension DashboardBoxPlotEditorRoundTripTests {
    private func makeValidationSessionWithQueries() throws -> (DashboardEditSession, UUID) {
        let session = try DashboardEditSession.makeNewBoard(name: "box-val", title: "Box Validation")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        _ = try session.addNamedQuery(name: "clean_dist") {
            $0.setSource(.metrics)
            $0.setMetric("api.latency")
            $0.setGroupBy(["release"])
        }
        _ = try session.addNamedQuery(name: "with_agg") {
            $0.setSource(.metrics)
            $0.setMetric("api.latency")
            $0.setAggregation(.p99)
        }
        _ = try session.addNamedQuery(name: "with_step") {
            $0.setSource(.metrics)
            $0.setMetric("api.latency")
            $0.setStep("1m")
        }
        _ = try session.addNamedQuery(name: "err_logs") {
            $0.setSource(.logs)
            $0.setLevels([.error])
        }
        let boxID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .boxPlot), intoRow: rowID)
        return (session, boxID)
    }

    private func makePreviewSession() throws -> DashboardEditSession {
        let session = try DashboardEditSession.makeNewBoard(name: "preview-box", title: "Box Plot Preview")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let boxID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .boxPlot), intoRow: rowID)
        try session.updateWidget(id: boxID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("api.latency")
            mutation.setTitle("Release Latency")
            mutation.setGroupBy(["release"])
            mutation.setUnit("ms")
        }
        try session.select(.widget(boxID))
        return session
    }

    private func diagnostics(for widgetID: UUID, in session: DashboardEditSession) -> [DashboardInspectorDiagnostic] {
        guard let widget = session.widget(id: widgetID) else { return [] }
        return DashboardWidgetDescriptorMatrix.validateWidget(
            widget, in: session.draft, referenceIndex: session.makeReferenceIndex()
        )
    }

    private func verifyReopenedAndFailedWritesKeepSavedRevision(
        storedRev1: DashboardRecord,
        catalog: DashboardCatalogStore,
        service: FakeDashboardService
    ) async throws {
        let reopenedSession = try DashboardEditSession(publishedRecord: storedRev1)
        let widgets = reopenedSession.lastCompiledSnapshot.document.sections[0].rows[0].widgets
        #expect(widgets.count == 2)
        #expect(widgets[0].kind == .known(.boxPlot) && widgets[0].query == "latency_raw" && widgets[0].span == 6)
        #expect(widgets[0].project == "checkout-api" && widgets[0].range == "1h" && widgets[0].unit == "ms")
        #expect(widgets[1].kind == .known(.boxPlot) && widgets[1].metric == "api.latency" && widgets[1].top == 8)
        #expect(widgets[1].whereFilters == ["env": "$env"] && widgets[1].groupBy == ["release"])
        #expect(widgets[1].unit == "ms" && widgets[1].unknownFields["future_whiskers"] == .string("observed"))

        let inlineWidgetID = reopenedSession.draft.sections[0].rows[0].widgets[1].id
        try reopenedSession.updateWidget(id: inlineWidgetID) { $0.setTitle("Edited Release Spread") }

        let publishedID = DashboardCatalogID(source: .published, stableID: "release-spread")
        let publishCommit = DashboardCommitController(
            session: reopenedSession,
            activeCatalogID: publishedID,
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator()
        )

        service.setDryRunResponse(
            .failure(
                .dashboardValidationFailed(
                    DashboardValidationFailure(
                        message: "Validation failed",
                        findings: [
                            DashboardValidationFinding(
                                sectionID: "latency",
                                rowIndex: 0,
                                widgetIndex: 1,
                                field: "unit",
                                message: "bad"
                            )
                        ]
                    )
                )
            )
        )
        await publishCommit.beginPublish()
        #expect(service.publishDashboardCallCount == 1 && catalog.entry(for: publishedID)?.revision == 1)

        service.setDryRunResponse(.success(Support.makeWriteOutcome(name: "release-spread", revision: 2, dryRun: true)))
        service.setPublishResponse(
            .failure(.dashboardConflict(DashboardConflictMetadata(currentRevision: 2, updatedBy: "other-operator")))
        )
        await publishCommit.beginPublish()
        await publishCommit.confirmPublish()
        #expect(catalog.entry(for: publishedID)?.revision == 1)
    }
}
