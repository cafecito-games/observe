// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

private final class Stage2MetricTestClock: Sendable {
    private let currentDate: LockedValue<Date>

    init(_ initial: Date = Date(timeIntervalSince1970: 1_765_315_200)) {
        self.currentDate = LockedValue(initial)
    }

    var now: Date {
        currentDate.withLock { $0 }
    }

    func advance(by seconds: TimeInterval) {
        currentDate.withLock { $0 = $0.addingTimeInterval(seconds) }
    }
}

@Suite("ObserveClient and LiveMetricService — Distributions and Caching")
struct MetricDistributionServiceTests {
    private struct StatusExpectation {
        let code: Int
        let expectUnsupported: Bool
        let expectReenrollment: Bool
    }

    private static let fixedNow = Date(timeIntervalSince1970: 1_765_315_200)

    private static var sampleDistributionQuery: MetricDistributionQuery {
        MetricDistributionQuery(
            project: "game-server",
            name: "game.tick.duration_ms",
            timeRange: .last1Hour,
            whereFilters: ["service": "gameserver", "server_id": "node-1"],
            groupBy: ["service", "system"],
            top: 2
        )
    }

    @Test("fetchMetricDistribution encodes query params accurately and validates inputs")
    func fetchMetricDistributionEncodesAndValidates() async throws {
        let fixtureData = try ObserveContractFixtures.rawData(
            named: "metrics_distribution_grouped",
            variant: .populated
        )
        let transport = StubClientTransport { request, _, operationID in
            #expect(operationID == Operations.getMetricDistribution.id)
            #expect(request.method == .get)
            return MetricBatchClientTests.jsonDataResponse(status: 200, data: fixtureData)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)

        let result = try await client.fetchMetricDistribution(Self.sampleDistributionQuery, now: Self.fixedNow)
        #expect(result.name == "game.tick.system_ms")
        #expect(result.series.count == 2)

        let path = try #require(transport.recordedRequests.first?.request.path)
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        let items = components.queryItems ?? []
        #expect(items.first(where: { $0.name == "project" })?.value == "game-server")
        #expect(items.first(where: { $0.name == "name" })?.value == "game.tick.duration_ms")
        #expect(items.filter { $0.name == "where" }.map(\.value) == ["server_id=node-1", "service=gameserver"])
        #expect(items.first(where: { $0.name == "group_by" })?.value == "service,system")
        #expect(items.first(where: { $0.name == "top" })?.value == "2")
        #expect(items.first(where: { $0.name == "from" })?.value != nil)
        #expect(items.first(where: { $0.name == "to" })?.value != nil)

        for invalidQuery in [
            MetricDistributionQuery(name: "   "),
            MetricDistributionQuery(name: "tick", top: -1),
            MetricDistributionQuery(name: "tick", whereFilters: [" ": "v"]),
            MetricDistributionQuery(name: "tick", groupBy: [""]),
        ] {
            do {
                _ = try await client.fetchMetricDistribution(invalidQuery, now: Self.fixedNow)
                Issue.record("Expected client validation error for invalid distribution query")
            } catch let error as ObserveError {
                guard case .badRequest(let statusCode, _) = error else {
                    Issue.record("Expected .badRequest, got \(error)")
                    continue
                }
                #expect(statusCode == 400)
            }
        }
        #expect(transport.attemptCount == 1)
    }

    @Test("fetchMetricDistribution maps documented and unsupported HTTP status codes cleanly")
    func mapsDistributionHTTPStatusCodes() async {
        let expectations: [StatusExpectation] = [
            StatusExpectation(code: 400, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 401, expectUnsupported: false, expectReenrollment: true),
            StatusExpectation(code: 403, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 404, expectUnsupported: true, expectReenrollment: false),
            StatusExpectation(code: 405, expectUnsupported: true, expectReenrollment: false),
            StatusExpectation(code: 422, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 500, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 501, expectUnsupported: true, expectReenrollment: false),
        ]

        for expectation in expectations {
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(
                    status: expectation.code,
                    json: #"{"title":"Error","status":\#(expectation.code),"detail":"dist \#(expectation.code)"}"#
                )
            }
            let client = MetricBatchClientTests.makeClient(transport: transport)
            do {
                _ = try await client.fetchMetricDistribution(Self.sampleDistributionQuery, now: Self.fixedNow)
                Issue.record("Expected error for distribution status \(expectation.code)")
            } catch let error as ObserveError {
                #expect(error.isUnsupportedEndpoint == expectation.expectUnsupported)
                #expect(error.requiresReenrollment == expectation.expectReenrollment)
                #expect(error.errorDescription?.contains("dist \(expectation.code)") == true)
            } catch {
                Issue.record("Unexpected error: \(error)")
            }
        }
    }

    @Test("LiveMetricService caches batch and distribution with independent TTLs and clears on invalidateCache")
    func liveMetricServiceCachesAndInvalidatesBatchAndDistribution() async throws {
        let batchData = try ObserveContractFixtures.rawData(named: "metrics_batch", variant: .populated)
        let distributionData = try ObserveContractFixtures.rawData(named: "metrics_distribution", variant: .populated)
        let clock = Stage2MetricTestClock()
        let transport = StubClientTransport { _, _, operationID in
            if operationID == Operations.batchQueryMetrics.id {
                return MetricBatchClientTests.jsonDataResponse(status: 200, data: batchData)
            }
            return MetricBatchClientTests.jsonDataResponse(status: 200, data: distributionData)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)
        let service = LiveMetricService(
            client: client,
            metricBatchTTL: 10,
            metricDistributionTTL: 30,
            now: { clock.now }
        )
        #expect(service.metricBatchTTL == 10)
        #expect(service.metricDistributionTTL == 30)

        let firstBatch = try await service.fetchBatchMetrics(MetricBatchClientTests.sampleBatchRequest)
        let secondBatch = try await service.fetchBatchMetrics(MetricBatchClientTests.sampleBatchRequest)
        let firstDist = try await service.fetchMetricDistribution(Self.sampleDistributionQuery)
        let secondDist = try await service.fetchMetricDistribution(Self.sampleDistributionQuery)
        #expect(firstBatch == secondBatch)
        #expect(firstDist == secondDist)
        #expect(transport.attemptCount == 2)

        clock.advance(by: 15)
        _ = try await service.fetchBatchMetrics(MetricBatchClientTests.sampleBatchRequest)
        _ = try await service.fetchMetricDistribution(Self.sampleDistributionQuery)
        #expect(transport.attemptCount == 3)

        await service.invalidateCache()
        _ = try await service.fetchBatchMetrics(MetricBatchClientTests.sampleBatchRequest)
        _ = try await service.fetchMetricDistribution(Self.sampleDistributionQuery)
        #expect(transport.attemptCount == 5)
    }

    @Test("LiveMetricService coalesces concurrent batch and distribution requests with partial cancellation isolation")
    func liveMetricServiceCoalescesBatchAndDistribution() async throws {
        let batchData = try ObserveContractFixtures.rawData(named: "metrics_batch", variant: .populated)
        let distributionData = try ObserveContractFixtures.rawData(named: "metrics_distribution", variant: .populated)
        let batchGate = FakeSuspensionGate()
        let distributionGate = FakeSuspensionGate()

        let transport = StubClientTransport { _, _, operationID in
            if operationID == Operations.batchQueryMetrics.id {
                try await batchGate.wait()
                return MetricBatchClientTests.jsonDataResponse(status: 200, data: batchData)
            }
            try await distributionGate.wait()
            return MetricBatchClientTests.jsonDataResponse(status: 200, data: distributionData)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)
        let service = LiveMetricService(client: client, metricBatchTTL: 30, metricDistributionTTL: 30)

        let cancelledBatch = Task { try await service.fetchBatchMetrics(MetricBatchClientTests.sampleBatchRequest) }
        await batchGate.waitUntilArrivals(atLeast: 1)
        let survivingBatch = Task { try await service.fetchBatchMetrics(MetricBatchClientTests.sampleBatchRequest) }
        try await Task.sleep(for: .milliseconds(20))
        cancelledBatch.cancel()
        await #expect(throws: ObserveError.cancelled) {
            _ = try await cancelledBatch.value
        }
        batchGate.releaseAll()
        let batchResult = try await survivingBatch.value
        #expect(batchResult.formulas.count == 2)

        let cancelledDist = Task { try await service.fetchMetricDistribution(Self.sampleDistributionQuery) }
        await distributionGate.waitUntilArrivals(atLeast: 1)
        let survivingDist = Task { try await service.fetchMetricDistribution(Self.sampleDistributionQuery) }
        try await Task.sleep(for: .milliseconds(20))
        cancelledDist.cancel()
        await #expect(throws: ObserveError.cancelled) {
            _ = try await cancelledDist.value
        }
        distributionGate.releaseAll()
        let distResult = try await survivingDist.value
        #expect(distResult.name == "game.tick.duration_ms")

        #expect(transport.attemptCount == 2)
    }
}
