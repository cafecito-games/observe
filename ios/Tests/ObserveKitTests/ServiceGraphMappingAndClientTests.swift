// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

private final class ServiceGraphTestClock: Sendable {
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

@Suite("Service Graph Mapping, ObserveClient & LiveTraceService")
struct ServiceGraphMappingAndClientTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_315_200)
    private static let sampleQuery = ServiceGraphQuery(
        project: "1",
        timeRange: .absolute(
            from: Date(timeIntervalSince1970: 1_765_238_400),
            to: Date(timeIntervalSince1970: 1_765_238_410)
        ),
        limit: 50
    )

    @Test("Decodes committed #474 success and empty fixtures with distinct A->B and B->A edges")
    func decodesCommittedSuccessAndEmptyFixtures() throws {
        let successData = try ObserveContractFixtures.rawData(named: "service_graph", variant: .populated)
        let graph = try ObserveWireDecoder.decodeServiceGraph(from: successData)

        #expect(graph.projectID == "1")
        #expect(graph.windowDuration == 10)
        #expect(graph.samplingUnknown)
        #expect(!graph.truncated)
        #expect(graph.edges.count == 2)

        let abEdge = graph.edges[0]
        let baEdge = graph.edges[1]
        #expect(abEdge.source == "A" && abEdge.target == "B")
        #expect(baEdge.source == "B" && baEdge.target == "A")
        #expect(abEdge.id != baEdge.id)
        #expect(abEdge.calls == 2 && abEdge.callsPerSecond == 0.2)
        #expect(abEdge.errors == 1 && abEdge.unknownOutcomes == 0 && abEdge.errorFraction == 0.5)
        #expect(abEdge.missingDurations == 0 && abEdge.p95Milliseconds == 50)
        #expect(abEdge.examples == [ServiceGraphExample(projectID: "1", traceID: "4f2a91be000000000000000000000001")])
        #expect(!abEdge.examplesTruncated)

        #expect(baEdge.calls == 1 && baEdge.callsPerSecond == 0.1)
        #expect(baEdge.errors == 0 && baEdge.unknownOutcomes == 1 && baEdge.errorFraction == nil)
        #expect(baEdge.missingDurations == 1 && baEdge.p95Milliseconds == nil)
        #expect(baEdge.knownOutcomes == 0)

        #expect(graph.coverage.scannedSpans == 13)
        #expect(graph.coverage.duplicates == 1 && graph.coverage.orphans == 1)
        #expect(graph.coverage.missingService == 1 && graph.coverage.sameService == 1)
        #expect(graph.coverage.hasIncompleteCoverage)
        #expect(graph.coverage.skippedIdentityCount == 6)

        let emptyData = try ObserveContractFixtures.rawData(named: "service_graph", variant: .empty)
        let emptyGraph = try ObserveWireDecoder.decodeServiceGraph(from: emptyData)
        #expect(emptyGraph.edges.isEmpty)
        #expect(emptyGraph.coverage.scannedSpans == 0)
        #expect(!emptyGraph.coverage.hasIncompleteCoverage)
    }

    @Test("DomainMapper.mapServiceGraph rejects malformed graph-level and coverage invariants fail-closed")
    func rejectsMalformedGraphAndCoveragePayloads() {
        let base = Self.makeValidGraphDTO()

        let emptyProject = Components.Schemas.ServiceGraph(
            coverage: base.coverage,
            edges: base.edges,
            from: base.from,
            project_id: "   ",
            sampling_unknown: true,
            to: base.to,
            truncated: false
        )
        let equalWindow = Components.Schemas.ServiceGraph(
            coverage: base.coverage,
            edges: base.edges,
            from: base.from,
            project_id: "1",
            sampling_unknown: true,
            to: base.from,
            truncated: false
        )
        let reversedWindow = Components.Schemas.ServiceGraph(
            coverage: base.coverage,
            edges: base.edges,
            from: base.to,
            project_id: "1",
            sampling_unknown: true,
            to: base.from,
            truncated: false
        )
        let negativeCoverage = Components.Schemas.ServiceGraph(
            coverage: Self.makeCoverageDTO(orphans: -1),
            edges: base.edges,
            from: base.from,
            project_id: "1",
            sampling_unknown: true,
            to: base.to,
            truncated: false
        )

        for malformed in [emptyProject, equalWindow, reversedWindow, negativeCoverage] {
            #expect(throws: MappingError.self) {
                _ = try DomainMapper.mapServiceGraph(malformed)
            }
        }
    }

    @Test("DomainMapper.mapServiceGraph rejects malformed edge invariants and duplicate directions fail-closed")
    func rejectsMalformedEdgePayloads() {
        let validEdge = Self.makeEdgeDTO()
        let invalidEdgesList: [[Components.Schemas.ServiceGraphEdge]] = [
            [Self.makeEdgeDTO(source: "A", target: "A")],
            [validEdge, validEdge],
            [Self.makeEdgeDTO(calls: 0)],
            [Self.makeEdgeDTO(callsPerSecond: -0.1)],
            [Self.makeEdgeDTO(callsPerSecond: .nan)],
            [Self.makeEdgeDTO(callsPerSecond: .infinity)],
            [Self.makeEdgeDTO(errors: -1)],
            [Self.makeEdgeDTO(unknownOutcomes: -1)],
            [Self.makeEdgeDTO(calls: 2, errors: 2, unknownOutcomes: 1)],
            [Self.makeEdgeDTO(calls: 2, missingDurations: 3)],
            [Self.makeEdgeDTO(errorFraction: -0.01)],
            [Self.makeEdgeDTO(errorFraction: 1.01)],
            [Self.makeEdgeDTO(errorFraction: .nan)],
            [Self.makeEdgeDTO(calls: 1, errors: 0, unknownOutcomes: 1, errorFraction: 0.0)],
            [Self.makeEdgeDTO(p95Ms: -1)],
            [Self.makeEdgeDTO(p95Ms: .infinity)],
            [Self.makeEdgeDTO(calls: 1, missingDurations: 1, p95Ms: 10)],
            [Self.makeEdgeDTO(examples: [Components.Schemas.ServiceGraphExample(project_id: "", trace_id: "t1")])],
            [Self.makeEdgeDTO(examples: [Components.Schemas.ServiceGraphExample(project_id: "1", trace_id: " ")])],
            [
                Self.makeEdgeDTO(examples: [
                    Components.Schemas.ServiceGraphExample(project_id: "1", trace_id: "t1"),
                    Components.Schemas.ServiceGraphExample(project_id: "1", trace_id: "t1"),
                ])
            ],
        ]

        for badEdges in invalidEdgesList {
            let dto = Self.makeValidGraphDTO(edges: badEdges)
            #expect(throws: MappingError.self) {
                _ = try DomainMapper.mapServiceGraph(dto)
            }
        }
    }

    @Test("fetchServiceGraph encodes query parameters accurately and validates inputs before transport")
    func clientEncodesQueryAndValidatesBeforeTransport() async throws {
        let fixtureData = try ObserveContractFixtures.rawData(named: "service_graph", variant: .populated)
        let transport = StubClientTransport { request, _, operationID in
            #expect(operationID == Operations.queryServiceGraph.id)
            #expect(request.method == .get)
            return MetricBatchClientTests.jsonDataResponse(status: 200, data: fixtureData)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)

        let result = try await client.fetchServiceGraph(Self.sampleQuery, now: Self.fixedNow)
        #expect(result.edges.count == 2)

        let path = try #require(transport.recordedRequests.first?.request.path)
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        let items = components.queryItems ?? []
        #expect(items.first(where: { $0.name == "project" })?.value == "1")
        #expect(items.first(where: { $0.name == "limit" })?.value == "50")
        #expect(items.first(where: { $0.name == "from" })?.value != nil)
        #expect(items.first(where: { $0.name == "to" })?.value != nil)

        let invalidQueries = [
            ServiceGraphQuery(project: "   "),
            ServiceGraphQuery(project: "1", limit: -1),
            ServiceGraphQuery(project: "1", limit: 201),
            ServiceGraphQuery(project: "1", timeRange: .relative(0)),
            ServiceGraphQuery(
                project: "1",
                timeRange: .absolute(from: Self.fixedNow, to: Self.fixedNow)
            ),
        ]
        for invalid in invalidQueries {
            do {
                _ = try await client.fetchServiceGraph(invalid, now: Self.fixedNow)
                Issue.record("Expected client validation error for \(invalid)")
            } catch let error as ObserveError {
                guard case .badRequest(let statusCode, _) = error else {
                    Issue.record("Expected badRequest, got \(error)")
                    continue
                }
                #expect(statusCode == 400)
            }
        }
        #expect(transport.attemptCount == 1)
    }

    private struct StatusExpectation {
        let code: Int
        let expectUnsupported: Bool
        let expectReenrollment: Bool
        let expectForbidden: Bool
    }

    @Test("fetchServiceGraph classifies HTTP 400 problem detail, 401, 403, and unsupported 404/405/501")
    func classifiesHTTPStatusesAndProblemDetail() async {
        let errorFixtureJSON =
            #"{"title":"Bad Request","status":400,"detail":"invalid query: limit must be between 0 and 200"}"#
        let badRequestTransport = StubClientTransport { _, _, _ in
            jsonResponse(status: 400, json: errorFixtureJSON)
        }
        let badRequestClient = MetricBatchClientTests.makeClient(transport: badRequestTransport)
        do {
            _ = try await badRequestClient.fetchServiceGraph(Self.sampleQuery, now: Self.fixedNow)
            Issue.record("Expected 400 badRequest")
        } catch let error as ObserveError {
            #expect(error == .badRequest(statusCode: 400, message: "invalid query: limit must be between 0 and 200"))
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        let matrix: [StatusExpectation] = [
            StatusExpectation(code: 401, expectUnsupported: false, expectReenrollment: true, expectForbidden: false),
            StatusExpectation(code: 403, expectUnsupported: false, expectReenrollment: false, expectForbidden: true),
            StatusExpectation(code: 404, expectUnsupported: true, expectReenrollment: false, expectForbidden: false),
            StatusExpectation(code: 405, expectUnsupported: true, expectReenrollment: false, expectForbidden: false),
            StatusExpectation(code: 501, expectUnsupported: true, expectReenrollment: false, expectForbidden: false),
        ]
        for expectation in matrix {
            let status = expectation.code
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(
                    status: status,
                    json: #"{"title":"Error","status":\#(status),"detail":"status \#(status)"}"#
                )
            }
            let client = MetricBatchClientTests.makeClient(transport: transport)
            do {
                _ = try await client.fetchServiceGraph(Self.sampleQuery, now: Self.fixedNow)
                Issue.record("Expected error for HTTP \(status)")
            } catch let error as ObserveError {
                #expect(error.isUnsupportedEndpoint == expectation.expectUnsupported)
                #expect(error.requiresReenrollment == expectation.expectReenrollment)
                #expect(error.isForbidden == expectation.expectForbidden)
            } catch {
                Issue.record("Unexpected error: \(error)")
            }
        }
    }

    @Test("LiveTraceService caches service graphs with TTL, coalesces in-flight calls, and clears on invalidateCache")
    func liveTraceServiceCachesCoalescesAndInvalidates() async throws {
        let fixtureData = try ObserveContractFixtures.rawData(named: "service_graph", variant: .populated)
        let clock = ServiceGraphTestClock()
        let transport = StubClientTransport { _, _, _ in
            try await Task.sleep(for: .milliseconds(25))
            return MetricBatchClientTests.jsonDataResponse(status: 200, data: fixtureData)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)
        let service = LiveTraceService(client: client, serviceGraphTTL: 30, now: { clock.now })
        #expect(service.serviceGraphTTL == 30)

        let queryZero = ServiceGraphQuery(project: "1", timeRange: .last1Hour, limit: 0)
        let queryNil = ServiceGraphQuery(project: "1", timeRange: .last1Hour, limit: nil)
        #expect(queryZero == queryNil)

        async let firstCall = service.fetchServiceGraph(queryZero)
        async let secondCall = service.fetchServiceGraph(queryNil)
        let (first, second) = try await (firstCall, secondCall)
        #expect(first == second)
        #expect(transport.attemptCount == 1)

        // Cached within TTL.
        clock.advance(by: 10)
        _ = try await service.fetchServiceGraph(queryNil)
        #expect(transport.attemptCount == 1)

        // Expired after TTL.
        clock.advance(by: 25)
        _ = try await service.fetchServiceGraph(queryNil)
        #expect(transport.attemptCount == 2)

        // Explicit invalidateCache clears cached entry.
        await service.invalidateCache()
        _ = try await service.fetchServiceGraph(queryNil)
        #expect(transport.attemptCount == 3)
    }
}

extension ServiceGraphMappingAndClientTests {
    // MARK: - DTO Factories

    private static func makeCoverageDTO(orphans: Int64 = 0) -> Components.Schemas.ServiceGraphCoverage {
        Components.Schemas.ServiceGraphCoverage(
            ambiguous_parents: 0,
            ambiguous_spans: 0,
            duplicates: 0,
            edges_truncated: false,
            invalid_spans: 0,
            missing_service: 0,
            orphans: orphans,
            same_service: 0,
            scan_truncated: false,
            scanned_spans: 5
        )
    }

    private static func makeEdgeDTO(
        source: String = "A",
        target: String = "B",
        calls: Int64 = 2,
        callsPerSecond: Double = 0.2,
        errors: Int64 = 1,
        unknownOutcomes: Int64 = 0,
        errorFraction: Double? = 0.5,
        missingDurations: Int64 = 0,
        p95Ms: Double? = 50,
        examples: [Components.Schemas.ServiceGraphExample] = [
            Components.Schemas.ServiceGraphExample(project_id: "1", trace_id: "trace-1")
        ]
    ) -> Components.Schemas.ServiceGraphEdge {
        Components.Schemas.ServiceGraphEdge(
            calls: calls,
            calls_per_second: callsPerSecond,
            error_fraction: errorFraction,
            errors: errors,
            examples: examples,
            examples_truncated: false,
            missing_durations: missingDurations,
            p95_ms: p95Ms,
            source: source,
            target: target,
            unknown_outcomes: unknownOutcomes
        )
    }

    private static func makeValidGraphDTO(
        edges: [Components.Schemas.ServiceGraphEdge] = [makeEdgeDTO()]
    ) -> Components.Schemas.ServiceGraph {
        Components.Schemas.ServiceGraph(
            coverage: makeCoverageDTO(),
            edges: edges,
            from: Date(timeIntervalSince1970: 1_765_238_400),
            project_id: "1",
            sampling_unknown: true,
            to: Date(timeIntervalSince1970: 1_765_238_410),
            truncated: false
        )
    }
}
