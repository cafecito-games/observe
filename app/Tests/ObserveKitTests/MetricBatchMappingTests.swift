// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("Domain Mapping — Batch Metrics")
struct MetricBatchMappingTests {
    @Test("Maps populated batch metrics with series, scalar, previous window, queries, and explicit null gaps")
    func mapsBatchMetricsWithExplicitGaps() throws {
        let result = try ObserveWireDecoder.decodeBatchMetricsResult(
            from: MappingTestAssertions.jsonData(BatchMappingFixtures.populatedWithGapsJSON)
        )

        #expect(result.step == 60)
        #expect(result.formulas.count == 2)
        #expect(result.queries?.count == 1)

        let rateFormula = try #require(result.formula(named: "error_rate"))
        #expect(rateFormula.output == .series)
        #expect(rateFormula.previousFrom == nil)
        #expect(rateFormula.previousTo == nil)
        #expect(rateFormula.series.count == 1)
        #expect(rateFormula.series[0].labels == ["service": "gameserver"])
        #expect(rateFormula.series[0].points.count == 2)
        #expect(rateFormula.series[0].points[0].value == 2.5)
        #expect(rateFormula.series[0].points[1].value == nil)

        let ratioFormula = try #require(result.formula(named: "error_ratio"))
        #expect(ratioFormula.output == .scalar)
        #expect(ratioFormula.previousFrom != nil)
        #expect(ratioFormula.previousTo != nil)
        #expect(ratioFormula.series[0].value == nil)
        #expect(ratioFormula.series[0].previousValue == 1.25)

        let errorsQuery = try #require(result.query(named: "errors"))
        #expect(errorsQuery.series[0].points[0].value == 5)
        #expect(result.formula(named: "missing") == nil)
        #expect(result.query(named: "missing") == nil)
    }

    @Test("Maps empty batch metrics result with omitted queries")
    func mapsEmptyBatchMetrics() throws {
        let result = try ObserveWireDecoder.decodeBatchMetricsResult(
            from: MappingTestAssertions.jsonData(BatchMappingFixtures.emptyJSON)
        )
        #expect(result.step == 10)
        #expect(result.formulas.isEmpty)
        #expect(result.queries == nil)
    }

    @Test("Rejects invalid batch metrics top-level ranges, step, and duplicate names")
    func rejectsInvalidBatchTopLevelFields() {
        MappingTestAssertions.expectMappingFailure(type: "BatchMetricsResult", field: "to") {
            try ObserveWireDecoder.decodeBatchMetricsResult(
                from: MappingTestAssertions.jsonData(BatchMappingFixtures.reversedRangeJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "BatchMetricsResult", field: "step") {
            try ObserveWireDecoder.decodeBatchMetricsResult(
                from: MappingTestAssertions.jsonData(BatchMappingFixtures.zeroStepJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "BatchMetricsResult", field: "formulas") {
            try ObserveWireDecoder.decodeBatchMetricsResult(
                from: MappingTestAssertions.jsonData(BatchMappingFixtures.duplicateFormulasJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "BatchMetricsResult", field: "queries") {
            try ObserveWireDecoder.decodeBatchMetricsResult(
                from: MappingTestAssertions.jsonData(BatchMappingFixtures.duplicateQueriesJSON)
            )
        }
    }

    @Test("Rejects blank formula names and invalid previous comparison bounds")
    func rejectsInvalidBatchFormulaMetadata() {
        MappingTestAssertions.expectMappingFailure(type: "BatchFormulaResult", field: "name") {
            try ObserveWireDecoder.decodeBatchMetricsResult(
                from: MappingTestAssertions.jsonData(BatchMappingFixtures.blankFormulaNameJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "BatchFormulaResult", field: "previous_from") {
            try ObserveWireDecoder.decodeBatchMetricsResult(
                from: MappingTestAssertions.jsonData(BatchMappingFixtures.halfPreviousBoundsJSON)
            )
        }
        MappingTestAssertions.expectMappingFailure(type: "BatchFormulaResult", field: "previous_to") {
            try ObserveWireDecoder.decodeBatchMetricsResult(
                from: MappingTestAssertions.jsonData(BatchMappingFixtures.invertedPreviousBoundsJSON)
            )
        }
    }

    @Test("Rejects non-finite float values inside batch metric points and scalar series")
    func rejectsNonFiniteBatchFloats() {
        let now = Date(timeIntervalSince1970: 1_765_315_200)
        let nanPoint = Components.Schemas.BatchMetricPoint(timestamp: now, value: .nan)
        let infSeries = Components.Schemas.BatchMetricSeries(value: .infinity)
        let negInfPrevSeries = Components.Schemas.BatchMetricSeries(previous_value: -.infinity)

        #expect(throws: MappingError(typeName: "BatchMetricPoint", field: "value", reason: "must be a finite number")) {
            _ = try DomainMapper.mapBatchMetricPoint(nanPoint)
        }
        #expect(
            throws: MappingError(typeName: "BatchMetricSeries", field: "value", reason: "must be a finite number")
        ) {
            _ = try DomainMapper.mapBatchMetricSeries(infSeries)
        }
        #expect(
            throws: MappingError(
                typeName: "BatchMetricSeries",
                field: "previous_value",
                reason: "must be a finite number"
            )
        ) {
            _ = try DomainMapper.mapBatchMetricSeries(negInfPrevSeries)
        }
    }
}

private enum BatchMappingFixtures {
    static let populatedWithGapsJSON = """
        {
          "from": "2026-12-09T21:15:00Z",
          "to": "2026-12-09T21:35:00Z",
          "step": 60000000000,
          "formulas": [
            {
              "name": "error_rate",
              "output": "series",
              "series": [
                {
                  "labels": {"service": "gameserver"},
                  "points": [
                    {"timestamp": "2026-12-09T21:30:00Z", "value": 2.5},
                    {"timestamp": "2026-12-09T21:31:00Z", "value": null}
                  ]
                }
              ]
            },
            {
              "name": "error_ratio",
              "output": "scalar",
              "previous_from": "2026-12-09T20:55:00Z",
              "previous_to": "2026-12-09T21:15:00Z",
              "series": [
                {"value": null, "previous_value": 1.25}
              ]
            }
          ],
          "queries": [
            {
              "name": "errors",
              "output": "series",
              "series": [
                {
                  "points": [
                    {"timestamp": "2026-12-09T21:30:00Z", "value": 5}
                  ]
                }
              ]
            }
          ]
        }
        """

    static let emptyJSON = """
        {"from":"2026-12-09T21:15:00Z","to":"2026-12-09T21:35:00Z","step":10000000000,"formulas":[]}
        """

    static let reversedRangeJSON = """
        {"from":"2026-12-09T21:35:00Z","to":"2026-12-09T21:15:00Z","step":60000000000,"formulas":[]}
        """

    static let zeroStepJSON = """
        {"from":"2026-12-09T21:15:00Z","to":"2026-12-09T21:35:00Z","step":0,"formulas":[]}
        """

    static let blankFormulaNameJSON = """
        {"from":"2026-12-09T21:15:00Z","to":"2026-12-09T21:35:00Z","step":60000000000,
         "formulas":[{"name":"  ","output":"series","series":[]}]}
        """

    static let duplicateFormulasJSON = """
        {"from":"2026-12-09T21:15:00Z","to":"2026-12-09T21:35:00Z","step":60000000000,
         "formulas":[
           {"name":"dup","output":"series","series":[]},
           {"name":"dup","output":"scalar","series":[]}
         ]}
        """

    static let duplicateQueriesJSON = """
        {"from":"2026-12-09T21:15:00Z","to":"2026-12-09T21:35:00Z","step":60000000000,
         "formulas":[],
         "queries":[
           {"name":"q1","output":"series","series":[]},
           {"name":"q1","output":"series","series":[]}
         ]}
        """

    static let halfPreviousBoundsJSON = """
        {"from":"2026-12-09T21:15:00Z","to":"2026-12-09T21:35:00Z","step":60000000000,
         "formulas":[{
           "name":"ratio","output":"scalar","series":[],
           "previous_from":"2026-12-09T20:55:00Z"
         }]}
        """

    static let invertedPreviousBoundsJSON = """
        {"from":"2026-12-09T21:15:00Z","to":"2026-12-09T21:35:00Z","step":60000000000,
         "formulas":[{
           "name":"ratio","output":"scalar","series":[],
           "previous_from":"2026-12-09T21:15:00Z",
           "previous_to":"2026-12-09T20:55:00Z"
         }]}
        """
}
