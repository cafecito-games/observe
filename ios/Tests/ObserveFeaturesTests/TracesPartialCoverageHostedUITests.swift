// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Traces Partial Coverage Hosted Simulator UI & Dynamic Type")
@MainActor
struct TracesPartialCoverageHostedUITests {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let enUS = Locale(identifier: "en_US")

    @Test("Hosted TracesTabView renders populated and empty partial states at AX5 with detail/back intact")
    func hostedPartialPopulatedAndEmptyStatesAtLargestDynamicType() async throws {
        let fixture = try makeHostedPartialFixture()
        defer { fixture.harness.cleanup() }
        await fixture.store.load()

        let hosted = makeHostedView(
            NavigationStack {
                TracesTabView(context: fixture.context, store: fixture.store)
            }
            .environment(\.dynamicTypeSize, .accessibility5)
            .environment(\.locale, Self.enUS)
            .environment(\.timeZone, Self.utc)
        )
        defer { hosted.teardown() }
        await flushMainRunLoop()

        #expect(hosted.controller.view.bounds.size == CGSize(width: 390, height: 844))
        #expect(fixture.store.hasPartialListCoverage == true)

        // Detail navigation and back return keep loaded partial rows and coverage intact.
        fixture.store.openTrace(traceID: fixture.summary.traceID, using: fixture.context.router)
        #expect(fixture.context.router.tracesPath.count == 1)
        fixture.context.router.tracesPath.removeLast()
        #expect(fixture.context.router.tracesPath.isEmpty)
        #expect(fixture.store.summaries == [fixture.summary])
        #expect(fixture.store.listCoverage == fixture.partialCoverage)

        // Transition to empty partial state and verify AX5 layout stays stable.
        fixture.service.setTracesResponse(
            .success(TracePage(traces: [], nextCursor: nil, hasMore: false, coverage: fixture.partialCoverage))
        )
        await fixture.store.refresh()
        await flushMainRunLoop()
        #expect(fixture.store.summaries.isEmpty)
        #expect(fixture.store.hasPartialListCoverage == true)
    }

    @Test("Hosted filter editor renders combined partial + truncated counts and refinement actions reset pagination")
    func hostedFilterEditorAndRefinementActions() async throws {
        let fixture = try makeHostedPartialFixture()
        defer { fixture.harness.cleanup() }
        await fixture.store.load()

        let editorHosted = makeHostedView(
            TraceFilterEditorSheet(store: fixture.store, system: fixture.context.services.system)
                .environment(\.dynamicTypeSize, .accessibility5)
                .environment(\.locale, Self.enUS)
                .environment(\.timeZone, Self.utc)
        )
        defer { editorHosted.teardown() }
        await flushMainRunLoop()
        #expect(editorHosted.controller.view.bounds.height == 844)
        #expect(fixture.store.facets.isPartialCoverage == true)
        #expect(fixture.store.facets.isFieldsTruncated == true)

        let completeCoverage = TraceQueryCoverage(
            isPartial: false,
            reason: nil,
            requestedFromTimestamp: fixture.partialCoverage.requestedFromTimestamp,
            requestedToTimestamp: fixture.partialCoverage.requestedToTimestamp,
            effectiveFromTimestamp: fixture.partialCoverage.requestedFromTimestamp,
            effectiveToTimestamp: fixture.partialCoverage.requestedToTimestamp,
            candidatesExamined: 1,
            candidateLimit: 10_000
        )
        fixture.service.setTracesResponse(
            .success(
                TracePage(
                    traces: [fixture.summary],
                    nextCursor: nil,
                    hasMore: false,
                    coverage: completeCoverage
                )
            )
        )

        // Project refinement and time refinement restart at page one and clear partial notice when complete.
        await fixture.store.selectProject("1")
        #expect(fixture.store.filter.project == "1")
        #expect(fixture.store.hasPartialListCoverage == false)
        #expect(fixture.service.recordedTraceQueries.last?.cursor == nil)

        fixture.context.setTimeRange(.last1Hour)
        await fixture.store.updateTimeRange(fixture.context.timeRange)
        #expect(fixture.store.timeRange == .last1Hour)
        #expect(fixture.service.recordedTraceQueries.last?.cursor == nil)
    }

    // MARK: - Helpers

    private struct PartialHostedContext {
        let harness: ShellTestHarness
        let context: ObserveShellContext
        let service: FakeTraceService
        let store: TracesListStore
        let summary: TraceSummary
        let partialCoverage: TraceQueryCoverage
    }

    private struct HostedWindow {
        let window: UIWindow
        let controller: UIViewController

        @MainActor
        func teardown() {
            window.isHidden = true
            window.rootViewController = nil
        }
    }

    private func makeHostedPartialFixture() throws -> PartialHostedContext {
        let partialCoverage = try Self.makeSamplePartialCoverage()
        let summary = Self.makeSampleSummary(endDate: partialCoverage.requestedTo)
        let facets = Self.makeSampleFacets(coverage: partialCoverage)

        let harness = try ShellTestHarness()
        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
        let shellStore = harness.makeShellStore()
        shellStore.setSelectedTimeRange(.last24Hours)
        let context = try #require(shellStore.makeShellContext())
        let service = FakeTraceService(
            tracesResponse: .success(
                TracePage(traces: [summary], nextCursor: nil, hasMore: false, coverage: partialCoverage)
            ),
            traceFacetsResponse: .success(facets)
        )
        let store = TracesListStore(
            traceService: service,
            timeRange: .last24Hours,
            serverID: context.activeServer.id,
            serverURL: context.activeServer.baseURL
        )
        return PartialHostedContext(
            harness: harness,
            context: context,
            service: service,
            store: store,
            summary: summary,
            partialCoverage: partialCoverage
        )
    }

    private static func makeSamplePartialCoverage() throws -> TraceQueryCoverage {
        let requestedFrom = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-13T14:00:00Z"))
        let requestedTo = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T14:00:00Z"))
        let effectiveFrom = try #require(TraceCoverageTimestamp.parseRFC3339("2026-12-14T10:18:00Z"))
        return TraceQueryCoverage(
            isPartial: true,
            reason: .materializedTraceLimit,
            requestedFromTimestamp: requestedFrom,
            requestedToTimestamp: requestedTo,
            effectiveFromTimestamp: effectiveFrom,
            effectiveToTimestamp: requestedTo,
            candidatesExamined: 10_000,
            candidateLimit: 10_000
        )
    }

    private static func makeSampleSummary(endDate: Date) -> TraceSummary {
        TraceSummary(
            traceID: "4f2a91be00112233445566778899ac81",
            projectID: "1",
            name: "POST /checkout",
            startedAt: endDate.addingTimeInterval(-1.2),
            lastActivityAt: endDate,
            durationMilliseconds: 1_200,
            services: ["checkout-api"],
            spanCount: 8,
            transactionCount: 2,
            errorCount: 1
        )
    }

    private static func makeSampleFacets(coverage: TraceQueryCoverage) -> TraceFacetsResult {
        TraceFacetsResult(
            from: coverage.requestedFrom,
            to: coverage.requestedTo,
            matchingTraces: 12,
            fields: [
                TraceFacetField(
                    promotedField: .service,
                    matchingTraces: 12,
                    values: [TraceFacetValue(value: "checkout-api", count: 12)],
                    valuesTruncated: true
                )
            ],
            fieldsTruncated: true,
            coverage: coverage
        )
    }

    private func makeHostedView<V: View>(_ rootView: V) -> HostedWindow {
        let controller = UIHostingController(rootView: rootView)
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 390, height: 844))
        window.rootViewController = controller
        window.makeKeyAndVisible()
        controller.view.setNeedsLayout()
        controller.view.layoutIfNeeded()
        return HostedWindow(window: window, controller: controller)
    }

    private func flushMainRunLoop() async {
        for _ in 0..<4 {
            await Task.yield()
            try? await Task.sleep(for: .milliseconds(15))
        }
    }
}
