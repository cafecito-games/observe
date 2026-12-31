// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("Domain Mapping — Metric Distributions")
struct MetricDistributionMappingTests {
    @Test("Maps populated and empty metric distribution results with stable series IDs")
    func mapsMetricDistributionResults() throws {
        let populated = try ObserveWireDecoder.decodeMetricDistributionResult(
            from: MappingTestAssertions.jsonData(DistributionMappingFixtures.populatedJSON)
        )
        #expect(populated.name == "game.tick.duration_ms")
        #expect(populated.series.count == 2)
        #expect(populated.series[0].id == "default")
        #expect(populated.series[0].type == .distribution)
        #expect(populated.series[0].unit == "millisecond")
        #expect(populated.series[0].count == 10)
        #expect(populated.series[0].buckets.count == 2)
        #expect(populated.series[1].id == "service=gameserver,system=physics")
        #expect(populated.series[1].unit == nil)
        #expect(populated.series[1].count == 1)

        let empty = try ObserveWireDecoder.decodeMetricDistributionResult(
            from: MappingTestAssertions.jsonData(DistributionMappingFixtures.emptyJSON)
        )
        #expect(empty.series.isEmpty)
    }

    @Test("Rejects invalid distribution top-level and series-level fields")
    func rejectsInvalidDistributionSeriesFields() {
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionResult", field: "name") {
            try ObserveWireDecoder.decodeMetricDistributionResult(
                from: MappingTestAssertions.jsonData(DistributionMappingFixtures.blankNameJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionResult", field: "to") {
            try ObserveWireDecoder.decodeMetricDistributionResult(
                from: MappingTestAssertions.jsonData(DistributionMappingFixtures.reversedWindowJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "count") {
            try decodeSeries(
                """
                {"type":"distribution","count":0,"min":1,"max":2,"relative_accuracy":0.01,
                 "buckets":[{"lower":1,"upper":2,"count":1}]}
                """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "max") {
            try decodeSeries(
                """
                {"type":"distribution","count":1,"min":10,"max":5,"relative_accuracy":0.01,
                 "buckets":[{"lower":5,"upper":10,"count":1}]}
                """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "relative_accuracy") {
            try decodeSeries(
                """
                {"type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0,
                 "buckets":[{"lower":1,"upper":2,"count":1}]}
                """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "buckets") {
            try decodeSeries(
                #"{"type":"distribution","count":1,"min":1,"max":2,"relative_accuracy":0.01,"buckets":[]}"#
            )
        }
    }

    @Test("Rejects invalid distribution bucket bounds, overlap, zero count, and sum mismatch")
    func rejectsInvalidDistributionBucketFields() {
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionBucket", field: "upper") {
            try decodeSeries(
                """
                {"type":"distribution","count":1,"min":1,"max":10,"relative_accuracy":0.01,
                 "buckets":[{"lower":6,"upper":4,"count":1}]}
                """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionBucket", field: "lower") {
            try decodeSeries(
                """
                {"type":"distribution","count":2,"min":1,"max":10,"relative_accuracy":0.01,
                 "buckets":[{"lower":1,"upper":6,"count":1},{"lower":5,"upper":10,"count":1}]}
                """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionBucket", field: "count") {
            try decodeSeries(
                """
                {"type":"distribution","count":1,"min":1,"max":10,"relative_accuracy":0.01,
                 "buckets":[{"lower":1,"upper":10,"count":0}]}
                """
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "MetricDistributionSeries", field: "count") {
            try decodeSeries(
                """
                {"type":"distribution","count":5,"min":1,"max":10,"relative_accuracy":0.01,
                 "buckets":[{"lower":1,"upper":5,"count":2},{"lower":5,"upper":10,"count":2}]}
                """
            )
        }
    }

    @Test("Rejects non-finite bounds and Int64 overflow in MetricDistributionSeries DTOs")
    func rejectsNonFiniteAndOverflowDistributionDTOs() {
        let nonFiniteSeries = Components.Schemas.MetricDistributionSeries(
            buckets: [Components.Schemas.MetricDistributionBucket(count: 1, lower: 1, upper: 2)],
            count: 1,
            max: .infinity,
            min: 1,
            relative_accuracy: 0.01,
            _type: .distribution
        )
        #expect(
            throws: MappingError(
                typeName: "MetricDistributionSeries",
                field: "max",
                reason: "must be a finite number"
            )
        ) {
            _ = try DomainMapper.mapMetricDistributionSeries(nonFiniteSeries)
        }

        let overflowSeries = Components.Schemas.MetricDistributionSeries(
            buckets: [
                Components.Schemas.MetricDistributionBucket(count: Int64.max, lower: 1, upper: 5),
                Components.Schemas.MetricDistributionBucket(count: 1, lower: 5, upper: 10),
            ],
            count: Int64.max,
            max: 10,
            min: 1,
            relative_accuracy: 0.01,
            _type: .distribution
        )
        #expect(
            throws: MappingError(
                typeName: "MetricDistributionSeries",
                field: "buckets",
                reason: "bucket count sum overflows Int64"
            )
        ) {
            _ = try DomainMapper.mapMetricDistributionSeries(overflowSeries)
        }
    }

    private func decodeSeries(_ seriesBody: String) throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: MappingTestAssertions.jsonData(DistributionMappingFixtures.wrap(seriesBody: seriesBody))
        )
    }
}

private enum DistributionMappingFixtures {
    static let populatedJSON = """
        {
          "name": "game.tick.duration_ms",
          "from": "2026-12-09T20:41:39Z",
          "to": "2026-12-09T21:01:39Z",
          "resolution": 60000000000,
          "series": [
            {
              "type": "distribution",
              "unit": "millisecond",
              "count": 10,
              "min": 1.0,
              "max": 20.0,
              "relative_accuracy": 0.01,
              "buckets": [
                {"lower": 1.0, "upper": 10.0, "count": 6},
                {"lower": 10.0, "upper": 20.0, "count": 4}
              ]
            },
            {
              "type": "distribution",
              "labels": {"system": "physics", "service": "gameserver"},
              "count": 1,
              "min": 9.0,
              "max": 9.0,
              "relative_accuracy": 0.01,
              "buckets": [
                {"lower": 9.0, "upper": 9.0, "count": 1}
              ]
            }
          ]
        }
        """

    static let emptyJSON = """
        {"name":"game.tick.duration_ms","from":"2026-12-09T20:41:39Z",
         "to":"2026-12-09T21:01:39Z","resolution":60000000000,"series":[]}
        """

    static let blankNameJSON = """
        {"name":" ","from":"2026-12-09T20:41:39Z",
         "to":"2026-12-09T21:01:39Z","resolution":60000000000,"series":[]}
        """

    static let reversedWindowJSON = """
        {"name":"tick","from":"2026-12-09T21:01:39Z",
         "to":"2026-12-09T20:41:39Z","resolution":60000000000,"series":[]}
        """

    static func wrap(seriesBody: String) -> String {
        """
        {
          "name": "game.tick.duration_ms",
          "from": "2026-12-09T20:41:39Z",
          "to": "2026-12-09T21:01:39Z",
          "resolution": 60000000000,
          "series": [\(seriesBody)]
        }
        """
    }
}
