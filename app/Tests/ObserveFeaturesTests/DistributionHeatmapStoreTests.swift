// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard Distribution Heatmap — Store Runtime, Older Server & View Hosting")
@MainActor
struct DistributionHeatmapStoreTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)
    private static let posix = Locale(identifier: "en_US_POSIX")

    @Test("DashboardStore issues one request per query, discards stale responses, and handles HTTP 400 errors")
    func storeSingleRequestStaleDiscardAndBudgetError() async throws {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        let slicedFixture = try ObserveContractFixtures.populatedSlicedMetricDistributionResult()
        let gate = FakeSuspensionGate()
        let firstCall = LockedTestBox(true)

        services.metrics.setMetricDistributionHandler { query in
            if firstCall.value {
                firstCall.value = false
                try await gate.wait()
            }
            if query.whereFilters["env"] == "too-wide" {
                throw ObserveError.badRequest(
                    statusCode: 400,
                    message: "distribution grid exceeds 4096 cells; increase step, shorten the range or reduce groups"
                )
            }
            return slicedFixture
        }

        let pos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let document = DistributionHeatmapTestFixtures.makeBoard(position: pos, step: "10s", variableDefault: "prod")
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)

        store.onAppear()
        await gate.waitUntilArrivals(atLeast: 1)

        store.setSelectedVariable("too-wide", for: "env")
        await store.waitForActiveRefresh()
        gate.releaseAll()
        try await Task.sleep(for: .milliseconds(25))

        #expect(services.metrics.fetchMetricDistributionCallCount == 2)
        guard case .executable(let execState) = store.widgetState(at: pos),
            case .failed(let error) = execState.loadState
        else {
            Issue.record("Expected HTTP 400 failure state after scope change")
            return
        }
        let card = DashboardWidgetCardPresentation.make(
            widget: document.sections[0].rows[0].widgets[0],
            runtimeState: store.widgetState(at: pos),
            hasConcreteRenderer: true
        )
        #expect(!card.canRetry)
        #expect(error.errorDescription?.contains("distribution grid exceeds 4096 cells") == true)

        store.setSelectedVariable("prod", for: "env")
        await store.waitForActiveRefresh()
        #expect(services.metrics.fetchMetricDistributionCallCount == 3)
        guard case .loaded(.metricDistribution(let loaded)) = store.widgetState(at: pos)?.loadState else {
            Issue.record("Expected loaded sliced distribution")
            return
        }
        #expect(loaded == slicedFixture)
    }

    @Test("Older server HTTP 404/405/501 degrades to neutral unavailable placeholder without failing board")
    func olderServerHTTPStatusDegradesCleanly() async {
        let pos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let document = DistributionHeatmapTestFixtures.makeBoard(position: pos, step: "10s", variableDefault: "prod")
        let unsupportedErrors: [ObserveError] = [
            .notFound(message: "Not found"),
            .badRequest(statusCode: 405, message: "Method not allowed"),
            .serverError(statusCode: 501, message: "Not implemented"),
        ]
        for error in unsupportedErrors {
            let services = FakeObserveServices()
            services.metrics.setMetricDistributionResponse(.failure(error))
            let store = await DashboardViewerTestSupport.makeStore(
                document: document,
                services: services,
                clock: DashboardTestClock(Self.baseNow)
            )
            await store.refresh()
            #expect(store.widgetState(at: pos) == .placeholder(.serverSupportRequired(.distributionHeatmap)))
            #expect(store.refreshError == nil)
        }
    }

    @Test("Older server HTTP 200 without step_seconds (populated or empty) shows unavailable placeholder")
    func olderServerLegacy200ResponseNeverFabricatesSlices() async throws {
        let pos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let document = DistributionHeatmapTestFixtures.makeBoard(position: pos, step: "10s", variableDefault: "prod")
        let widget = document.sections[0].rows[0].widgets[0]
        let legacyResults = [
            try ObserveContractFixtures.populatedMetricDistributionResult(),
            try ObserveContractFixtures.emptyMetricDistributionResult(),
        ]

        for legacyResult in legacyResults {
            let services = FakeObserveServices()
            services.metrics.setMetricDistributionResponse(.success(legacyResult))
            let store = await DashboardViewerTestSupport.makeStore(
                document: document,
                services: services,
                clock: DashboardTestClock(Self.baseNow)
            )
            await store.refresh()
            #expect(store.widgetState(at: pos) == .placeholder(.serverSupportRequired(.distributionHeatmap)))

            let card = DashboardWidgetCardPresentation.make(
                widget: widget,
                runtimeState: store.widgetState(at: pos),
                hasConcreteRenderer: true
            )
            #expect(card.phase == .serverSupportRequired(.distributionHeatmap))
            #expect(card.placeholderCopy?.title == "Needs server support")
            #expect(card.placeholderCopy?.badgeText == "SERVER SUPPORT")

            let directOutcome = HeatmapWidgetPresentationBuilder.build(
                widget: widget,
                document: document,
                data: .metricDistribution(legacyResult),
                locale: Self.posix
            )
            guard case .serverSupportRequired(let copy) = directOutcome else {
                Issue.record("Expected serverSupportRequired from presentation builder")
                continue
            }
            #expect(copy.title == "Needs server support")
        }
    }

    @Test("HeatmapWidgetView hosts distribution mode cleanly in compact and regular layouts")
    func distributionHeatmapViewHosting() throws {
        let pos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let document = DistributionHeatmapTestFixtures.makeBoard(position: pos, step: "10s", variableDefault: "prod")
        let widget = document.sections[0].rows[0].widgets[0]
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        let slicedFixture = try ObserveContractFixtures.populatedSlicedMetricDistributionResult()
        let outcome = HeatmapWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            widgetPlan: plan.widgetPlan(at: pos),
            data: .metricDistribution(slicedFixture),
            locale: Self.posix
        )

        for widthMode in [DashboardLayoutWidthMode.compact, .regular] {
            let view = HeatmapWidgetView(
                title: "Latency Distribution",
                rowHeight: .medium,
                widthMode: widthMode,
                outcome: outcome
            )
            let host = UIHostingController(rootView: view)
            host.view.frame = CGRect(x: 0, y: 0, width: widthMode == .compact ? 340 : 620, height: 280)
            host.view.layoutIfNeeded()
            #expect(host.view.bounds.width > 0)
        }
    }
}
