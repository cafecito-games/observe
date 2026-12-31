// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("Box Plot Contract Fixtures, Distribution Quartiles & Widget Decoding")
struct BoxPlotFixtureDecodingTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_200_000)

    private struct NonFiniteQuartileCase {
        let field: String
        let p25: Double?
        let p50: Double?
        let p75: Double?
    }

    @Test("Bundled iOS box_plot fixtures are byte-identical to Go sdk/go/client/testdata/box_plot")
    func bundledFixturesMatchGoTestdataByteForByte() throws {
        let repoRootURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let goFixturesURL = repoRootURL.appendingPathComponent("sdk/go/client/testdata/box_plot")

        for mapping in ObserveContractFixtures.boxPlotFixtureFileMappings {
            let bundled = try ObserveContractFixtures.rawDashboardData(named: mapping.bundledName)
            let goData = try Data(contentsOf: goFixturesURL.appendingPathComponent(mapping.goFileName))
            #expect(
                bundled == goData,
                "Fixture '\(mapping.bundledName)' drifted from sdk/go/client/testdata/box_plot/\(mapping.goFileName)"
            )
        }
    }

    @Test("Decodes shared success.json covering skewed, zero-quartile, and singleton groups")
    func decodesSharedSuccessFixture() throws {
        let result = try ObserveContractFixtures.boxPlotSuccessDistributionResult()
        #expect(result.name == "api.latency" && result.series.count == 3)

        let skewed = try #require(result.series.first { $0.labels["release"] == "v1" })
        #expect(skewed.unit == "millisecond" && skewed.count == 5 && skewed.min == 1 && skewed.max == 500)
        #expect(skewed.hasAnyQuartile && skewed.hasValidMonotoneQuartiles)
        #expect(abs(try #require(skewed.p25) - 1.993661701417341) < 1e-9)
        #expect(abs(try #require(skewed.p50) - 2.9742334234766927) < 1e-9)
        #expect(abs(try #require(skewed.p75) - 4.0148353330285715) < 1e-9)

        let zeroQuartiles = try #require(result.series.first { $0.labels["release"] == "v2" })
        #expect(zeroQuartiles.count == 3 && zeroQuartiles.min == 0 && zeroQuartiles.max == 0)
        #expect(zeroQuartiles.p25 == 0 && zeroQuartiles.p50 == 0 && zeroQuartiles.p75 == 0)
        #expect(zeroQuartiles.hasAnyQuartile && zeroQuartiles.hasValidMonotoneQuartiles)

        let singleton = try #require(result.series.first { $0.labels["release"] == "v3" })
        #expect(singleton.count == 1 && singleton.min == 5 && singleton.max == 5)
        #expect(singleton.p25 == 5 && singleton.p50 == 5 && singleton.p75 == 5)
        #expect(singleton.hasAnyQuartile && singleton.hasValidMonotoneQuartiles)
    }

    @Test("Decodes shared empty.json and maps shared error.json 400 Problem Details to ObserveError.badRequest")
    func decodesEmptyAndErrorFixtures() async throws {
        let empty = try ObserveContractFixtures.boxPlotEmptyDistributionResult()
        #expect(empty.name == "api.latency" && empty.series.isEmpty)

        let errorBytes = try ObserveContractFixtures.rawBoxPlotErrorData()
        let transport = StubClientTransport { _, _, _ in
            MetricBatchClientTests.jsonDataResponse(status: 400, data: errorBytes)
        }
        let client = MetricBatchClientTests.makeClient(transport: transport)

        do {
            _ = try await client.fetchMetricDistribution(
                MetricDistributionQuery(name: "api.latency", timeRange: .last1Hour, groupBy: ["release"]),
                now: Self.fixedNow
            )
            Issue.record("Expected 400 ObserveError.badRequest from shared error.json fixture")
        } catch let error as ObserveError {
            guard case .badRequest(let statusCode, let message) = error else {
                Issue.record("Expected .badRequest, got \(error)")
                return
            }
            #expect(statusCode == 400 && message?.contains("invalid 'top'") == true)
        }
    }

    @Test("Older-server payloads omitting quartiles and nonmonotone finite quartiles decode cleanly")
    func decodesMissingAndNonmonotoneFiniteQuartilesCleanly() throws {
        let legacy = try ObserveWireDecoder.decodeMetricDistributionResult(
            from: MappingTestAssertions.jsonData(BoxPlotDecodingJSONFixtures.legacyMissingQuartiles)
        )
        let legacySeries = try #require(legacy.series.first)
        #expect(legacySeries.p25 == nil && legacySeries.p50 == nil && legacySeries.p75 == nil)
        #expect(!legacySeries.hasAnyQuartile && !legacySeries.hasValidMonotoneQuartiles)

        let nonmonotone = try ObserveWireDecoder.decodeMetricDistributionResult(
            from: MappingTestAssertions.jsonData(BoxPlotDecodingJSONFixtures.nonmonotoneFiniteQuartiles)
        )
        let nonmonotoneSeries = try #require(nonmonotone.series.first)
        #expect(nonmonotoneSeries.p25 == 30 && nonmonotoneSeries.p50 == 20 && nonmonotoneSeries.p75 == 35)
        #expect(nonmonotoneSeries.hasAnyQuartile && !nonmonotoneSeries.hasValidMonotoneQuartiles)
    }

    @Test("Rejects non-finite p25, p50, or p75 quartile DTO values with MappingError")
    func rejectsNonFiniteQuartileDTOs() {
        let bucket = Components.Schemas.MetricDistributionBucket(count: 2, lower: 1, upper: 10)
        let cases = [
            NonFiniteQuartileCase(field: "p25", p25: .nan, p50: 5, p75: 8),
            NonFiniteQuartileCase(field: "p50", p25: 2, p50: .infinity, p75: 8),
            NonFiniteQuartileCase(field: "p75", p25: 2, p50: 5, p75: -.infinity),
        ]

        for testCase in cases {
            let dto = Components.Schemas.MetricDistributionSeries(
                buckets: [bucket],
                count: 2,
                max: 10,
                min: 1,
                p25: testCase.p25,
                p50: testCase.p50,
                p75: testCase.p75,
                relative_accuracy: 0.01,
                _type: .distribution
            )
            #expect(
                throws: MappingError(
                    typeName: "MetricDistributionSeries",
                    field: testCase.field,
                    reason: "must be a finite number"
                )
            ) {
                _ = try DomainMapper.mapMetricDistributionSeries(dto)
            }
        }
    }

    @Test("DashboardDecoder decodes type box_plot as .known(.boxPlot) preserving all options and unknownFields")
    func decodesBoxPlotWidgetAndPreservesUnknownFields() throws {
        let document = try DashboardDecoder.decodeDocument(
            from: MappingTestAssertions.jsonData(BoxPlotDecodingJSONFixtures.boxPlotDocument)
        )
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)
        #expect(widget.kind == .known(.boxPlot) && widget.rawType == "box_plot")
        #expect(widget.title == "Release Latency" && widget.span == 8)
        #expect(widget.project == "checkout-api" && widget.range == "2h")
        #expect(widget.source == .metrics && widget.metric == "api.latency")
        #expect(widget.whereFilters == ["env": "prod"] && widget.groupBy == ["release", "region"])
        #expect(widget.top == 6 && widget.unit == "ms")
        #expect(widget.unknownFields["whiskers"] == .string("min_max"))
    }
}

private enum BoxPlotDecodingJSONFixtures {
    static let legacyMissingQuartiles = """
        {
          "name": "api.latency",
          "from": "2026-12-08T00:00:00Z",
          "to": "2026-12-08T00:01:00Z",
          "resolution": 10000000000,
          "series": [
            {
              "type": "distribution",
              "unit": "millisecond",
              "labels": {"release": "v1"},
              "count": 4,
              "min": 10,
              "max": 40,
              "relative_accuracy": 0.01,
              "buckets": [{"lower": 10, "upper": 40, "count": 4}]
            }
          ]
        }
        """

    static let nonmonotoneFiniteQuartiles = """
        {
          "name": "api.latency",
          "from": "2026-12-08T00:00:00Z",
          "to": "2026-12-08T00:01:00Z",
          "resolution": 10000000000,
          "series": [
            {
              "type": "distribution",
              "unit": "millisecond",
              "labels": {"release": "v1"},
              "count": 4,
              "min": 10,
              "max": 40,
              "relative_accuracy": 0.01,
              "buckets": [{"lower": 10, "upper": 40, "count": 4}],
              "p25": 30,
              "p50": 20,
              "p75": 35
            }
          ]
        }
        """

    static let boxPlotDocument = """
        {
          "version": 1,
          "dashboard": "box-plot-board",
          "title": "Latency Comparison",
          "sections": [
            {
              "id": "main",
              "title": "Main",
              "rows": [
                {
                  "height": "medium",
                  "widgets": [
                    {
                      "type": "box_plot",
                      "title": "Release Latency",
                      "span": 8,
                      "project": "checkout-api",
                      "range": "2h",
                      "source": "metrics",
                      "metric": "api.latency",
                      "where": {"env": "prod"},
                      "group_by": ["release", "region"],
                      "top": 6,
                      "unit": "ms",
                      "whiskers": "min_max"
                    }
                  ]
                }
              ]
            }
          ]
        }
        """
}
