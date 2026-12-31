// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("Domain Mapping & Service — Time-Sliced Metric Distributions")
struct MetricDistributionSlicesTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_315_200)
    private static let errorFixtureJSON =
        #"{"title":"Bad Request","status":400,"detail":"step must be a positive duration divisible by 10s"}"#

    @Test("Decodes populated and empty time-sliced distribution fixtures with shared boundaries and gap slices")
    func decodesSlicedDistributionFixtures() throws {
        let populated = try ObserveContractFixtures.populatedSlicedMetricDistributionResult()
        #expect(populated.name == "latency")
        #expect(populated.stepSeconds == 10 && populated.isTimeSliced)
        #expect(populated.boundaries?.count == 33)
        #expect(populated.boundaries?.first == 1 && populated.boundaries?.last == 33)
        #expect(populated.series.count == 1)

        let slices = try #require(populated.series[0].slices)
        #expect(slices.count == 2)
        #expect(!slices[0].isMissing && slices[0].count == 2)
        #expect(slices[0].counts?.count == 32)
        #expect(slices[0].counts?.first == 1 && slices[0].counts?.last == 1)
        #expect(slices[1].isMissing && slices[1].count == Int64.zero && slices[1].counts == nil)

        let empty = try ObserveContractFixtures.emptySlicedMetricDistributionResult()
        #expect(empty.name == "latency" && empty.stepSeconds == 10 && empty.isTimeSliced)
        #expect(empty.boundaries == nil && empty.series.isEmpty)
    }

    @Test("Encodes step query parameter (10s, 1m0s, omitted) and rejects non-10s-divisible steps")
    func encodesStepAndRejectsInvalidSteps() async throws {
        let fixtureData = try ObserveContractFixtures.rawData(named: "metrics_distribution_slices", variant: .populated)
        let wholeData = try ObserveContractFixtures.rawData(named: "metrics_distribution", variant: .populated)
        let transport = StubClientTransport { request, _, _ in
            let hasStep = request.path?.contains("step=") == true
            return MetricBatchClientTests.jsonDataResponse(status: 200, data: hasStep ? fixtureData : wholeData)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)

        _ = try await client.fetchMetricDistribution(
            MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: 10),
            now: Self.fixedNow
        )
        _ = try await client.fetchMetricDistribution(
            MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: 60),
            now: Self.fixedNow
        )
        _ = try await client.fetchMetricDistribution(
            MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: nil),
            now: Self.fixedNow
        )

        #expect(queryValue("step", in: transport.recordedRequests[0].request.path) == "10s")
        #expect(queryValue("step", in: transport.recordedRequests[1].request.path) == "1m0s")
        #expect(queryValue("step", in: transport.recordedRequests[2].request.path) == nil)

        for invalidStep in [0.0, -10.0, 5.0, 15.0, 10.5, Double.nan, Double.infinity] {
            do {
                _ = try await client.fetchMetricDistribution(
                    MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: invalidStep),
                    now: Self.fixedNow
                )
                Issue.record("Expected .badRequest for invalid step \(invalidStep)")
            } catch let error as ObserveError {
                #expect(
                    error
                        == .badRequest(
                            statusCode: 400,
                            message: "step must be a positive duration divisible by 10s"
                        )
                )
            }
        }
        #expect(transport.attemptCount == 3)
    }

    @Test("Maps HTTP 400 Problem JSON error fixture to ObserveError.badRequest")
    func mapsHTTP400ProblemJSONErrorFixture() async {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 400, json: Self.errorFixtureJSON)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)
        do {
            _ = try await client.fetchMetricDistribution(
                MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: 10),
                now: Self.fixedNow
            )
            Issue.record("Expected HTTP 400 error")
        } catch let error as ObserveError {
            #expect(
                error
                    == .badRequest(
                        statusCode: 400,
                        message: "step must be a positive duration divisible by 10s"
                    )
            )
        } catch {
            Issue.record("Unexpected error type: \(error)")
        }
    }

    @Test("LiveMetricService separates cache entries for whole-window and different step durations")
    func liveMetricServiceCacheSeparatesByStep() async throws {
        let slicedData = try ObserveContractFixtures.rawData(named: "metrics_distribution_slices", variant: .populated)
        let wholeData = try ObserveContractFixtures.rawData(named: "metrics_distribution", variant: .populated)
        let transport = StubClientTransport { request, _, _ in
            let isSliced = request.path?.contains("step=") == true
            return MetricBatchClientTests.jsonDataResponse(status: 200, data: isSliced ? slicedData : wholeData)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)
        let service = LiveMetricService(client: client, metricDistributionTTL: 60)

        let wholeQuery = MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: nil)
        let step10Query = MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: 10)
        let step60Query = MetricDistributionQuery(name: "latency", timeRange: .last1Hour, step: 60)

        _ = try await service.fetchMetricDistribution(wholeQuery)
        _ = try await service.fetchMetricDistribution(wholeQuery)
        _ = try await service.fetchMetricDistribution(step10Query)
        _ = try await service.fetchMetricDistribution(step10Query)
        _ = try await service.fetchMetricDistribution(step60Query)
        #expect(transport.attemptCount == 3)
    }

    @Test("Rejects boundaries or slices when step_seconds is absent and rejects invalid step_seconds")
    func rejectsMisconfiguredStepSecondsAndOrphanSliceFields() {
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionResult", field: "boundaries") {
            try decode(
                """
                {"name":"latency","from":"2026-12-07T23:59:50Z","to":"2026-12-08T00:00:00Z",
                 "resolution":10000000000,"boundaries":[1,2],"series":[]}
                """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "slices") {
            try decode(
                """
                {"name":"latency","from":"2026-12-07T23:59:50Z","to":"2026-12-08T00:00:00Z",
                 "resolution":10000000000,"series":[{
                   "type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0.01,
                   "buckets":[{"lower":1,"upper":2,"count":1}],
                   "slices":[{"start":"2026-12-07T23:59:50Z","count":1,"counts":[1]}]
                 }]}
                """
            )
        }
        for invalidStepSeconds in [0, 5, 15, -10] {
            MappingTestAssertions.expectMappingFailure(type: "MetricDistributionResult", field: "step_seconds") {
                try decode(
                    """
                    {"name":"latency","from":"2026-12-07T23:59:50Z","to":"2026-12-08T00:00:00Z",
                     "resolution":10000000000,"step_seconds":\(invalidStepSeconds),"series":[]}
                    """
                )
            }
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionResult", field: "boundaries") {
            try decode(
                """
                {"name":"latency","from":"2026-12-07T23:59:50Z","to":"2026-12-08T00:00:00Z",
                 "resolution":10000000000,"step_seconds":10,"boundaries":[1,2],"series":[]}
                """
            )
        }
    }
}

extension MetricDistributionSlicesTests {
    @Test("Rejects missing, short, non-finite, or non-increasing boundaries on populated sliced responses")
    func rejectsMalformedBoundaries() {
        let baseSeries = """
            {"type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0.01,
             "buckets":[{"lower":1,"upper":2,"count":1}],
             "slices":[{"start":"2026-12-07T23:59:50Z","count":1,"counts":[1]}]}
            """
        for boundariesClause in ["", #""boundaries":[1],"#, #""boundaries":[1,1],"#, #""boundaries":[2,1],"#] {
            MappingTestAssertions.expectMappingFailure(type: "MetricDistributionResult", field: "boundaries") {
                try decode(
                    """
                    {"name":"latency","from":"2026-12-07T23:59:50Z","to":"2026-12-08T00:00:00Z",
                     "resolution":10000000000,"step_seconds":10,\(boundariesClause)"series":[\(baseSeries)]}
                    """
                )
            }
        }

        let nonFiniteDTO = Components.Schemas.MetricDistributionResult(
            boundaries: [1, .infinity],
            from: Date(timeIntervalSince1970: 1_796_687_990),
            name: "latency",
            resolution: 10_000_000_000,
            series: [
                Components.Schemas.MetricDistributionSeries(
                    buckets: [Components.Schemas.MetricDistributionBucket(count: 1, lower: 1, upper: 2)],
                    count: 1,
                    max: 2,
                    min: 1,
                    relative_accuracy: 0.01,
                    slices: [
                        Components.Schemas.MetricDistributionSlice(
                            count: 1,
                            counts: [1],
                            start: Date(timeIntervalSince1970: 1_796_687_990)
                        )
                    ],
                    _type: .distribution
                )
            ],
            step_seconds: 10,
            to: Date(timeIntervalSince1970: 1_796_688_000)
        )
        #expect(
            throws: MappingError(
                typeName: "MetricDistributionResult",
                field: "boundaries",
                reason: "must be a finite number"
            )
        ) {
            _ = try DomainMapper.mapMetricDistributionResult(nonFiniteDTO)
        }
    }

    @Test("Rejects missing slices, misaligned starts, non-step gaps, and multi-series timestamp mismatch")
    func rejectsMalformedSliceGridAndAlignment() {
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "slices") {
            try decodeSliced(
                boundaries: "[1,2]",
                series: """
                    [{"type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0.01,
                      "buckets":[{"lower":1,"upper":2,"count":1}]}]
                    """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSlice", field: "start") {
            try decodeSliced(
                boundaries: "[1,2]",
                series: """
                    [{"type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0.01,
                      "buckets":[{"lower":1,"upper":2,"count":1}],
                      "slices":[{"start":"2026-12-07T23:59:55Z","count":1,"counts":[1]}]}]
                    """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSlice", field: "start") {
            try decodeSliced(
                boundaries: "[1,2]",
                series: """
                    [{"type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0.01,
                      "buckets":[{"lower":1,"upper":2,"count":1}],
                      "slices":[
                        {"start":"2026-12-07T23:59:50Z","count":1,"counts":[1]},
                        {"start":"2026-12-08T00:00:10Z","count":0}
                      ]}]
                    """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "slices") {
            try decodeSliced(
                boundaries: "[1,2]",
                series: """
                    [
                      {"type":"distribution","labels":{"service":"a"},"count":1,"min":1,"max":2,
                       "relative_accuracy":0.01,"buckets":[{"lower":1,"upper":2,"count":1}],
                       "slices":[{"start":"2026-12-07T23:59:50Z","count":1,"counts":[1]}]},
                      {"type":"distribution","labels":{"service":"b"},"count":1,"min":1,"max":2,
                       "relative_accuracy":0.01,"buckets":[{"lower":1,"upper":2,"count":1}],
                       "slices":[{"start":"2026-12-08T00:00:00Z","count":1,"counts":[1]}]}
                    ]
                    """
            )
        }
    }

    private struct SliceFailureCase {
        let type: String
        let field: String
        let boundaries: String
        let series: String
    }

    private static let malformedCountCases: [SliceFailureCase] = [
        SliceFailureCase(
            type: "MetricDistributionSlice",
            field: "counts",
            boundaries: "[1,2]",
            series:
                #"[{"type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0.01,"#
                + #""buckets":[{"lower":1,"upper":2,"count":1}],"#
                + #""slices":[{"start":"2026-12-07T23:59:50Z","count":1,"counts":[1]},"#
                + #"{"start":"2026-12-08T00:00:00Z","count":0,"counts":[0]}]}]"#
        ),
        SliceFailureCase(
            type: "MetricDistributionSlice",
            field: "counts",
            boundaries: "[1,2,3]",
            series:
                #"[{"type":"distribution","count":1,"min":1,"max":3,"relative_accuracy":0.01,"#
                + #""buckets":[{"lower":1,"upper":3,"count":1}],"#
                + #""slices":[{"start":"2026-12-07T23:59:50Z","count":1,"counts":[1]}]}]"#
        ),
        SliceFailureCase(
            type: "MetricDistributionSlice",
            field: "counts",
            boundaries: "[1,2,3]",
            series:
                #"[{"type":"distribution","count":1,"min":1,"max":3,"relative_accuracy":0.01,"#
                + #""buckets":[{"lower":1,"upper":3,"count":1}],"#
                + #""slices":[{"start":"2026-12-07T23:59:50Z","count":1,"counts":[2,-1]}]}]"#
        ),
        SliceFailureCase(
            type: "MetricDistributionSlice",
            field: "count",
            boundaries: "[1,2,3]",
            series:
                #"[{"type":"distribution","count":2,"min":1,"max":3,"relative_accuracy":0.01,"#
                + #""buckets":[{"lower":1,"upper":3,"count":2}],"#
                + #""slices":[{"start":"2026-12-07T23:59:50Z","count":2,"counts":[1,0]}]}]"#
        ),
        SliceFailureCase(
            type: "MetricDistributionSeries",
            field: "slices",
            boundaries: "[1,2]",
            series:
                #"[{"type":"distribution","count":3,"min":1,"max":2,"relative_accuracy":0.01,"#
                + #""buckets":[{"lower":1,"upper":2,"count":3}],"#
                + #""slices":[{"start":"2026-12-07T23:59:50Z","count":2,"counts":[2]}]}]"#
        ),
    ]

    @Test("Rejects counts on missing slices, counts length/negative/sum mismatches, and series total mismatch")
    func rejectsMalformedSliceCountsAndSeriesTotals() {
        for testCase in Self.malformedCountCases {
            MappingTestAssertions.expectMappingFailure(type: testCase.type, field: testCase.field) {
                try decodeSliced(boundaries: testCase.boundaries, series: testCase.series)
            }
        }
    }

    private func decode(_ json: String) throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(from: MappingTestAssertions.jsonData(json))
    }

    private func decodeSliced(boundaries: String, series: String) throws -> MetricDistributionResult {
        try decode(
            """
            {"name":"latency","from":"2026-12-07T23:59:50Z","to":"2026-12-08T00:00:10Z",
             "resolution":10000000000,"step_seconds":10,"boundaries":\(boundaries),"series":\(series)}
            """
        )
    }

    private func queryValue(_ name: String, in path: String?) -> String? {
        guard let path, let components = URLComponents(string: "https://observe.example.com" + path) else {
            return nil
        }
        return components.queryItems?.first(where: { $0.name == name })?.value
    }
}
