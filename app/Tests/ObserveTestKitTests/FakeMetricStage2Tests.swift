// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Fake Metric Service — Batch and Distribution")
struct FakeMetricStage2Tests {
    private static let sampleBatchRequest = BatchMetricsRequest(
        timeRange: .last1Hour,
        queries: [BatchMetricQuery(name: "players", metric: "game.players")],
        formulas: [BatchMetricFormula(name: "doubled", expression: "players * 2")]
    )
    private static let sampleDistributionQuery = MetricDistributionQuery(
        project: "game-server",
        name: "game.tick.duration_ms",
        timeRange: .last1Hour
    )

    @Test("Populated and empty fakes return fixture batch and distribution payloads and record calls")
    func populatedAndEmptyBatchAndDistributionFakes() async throws {
        let populated = try FakeObserveServices.populated()
        let batch = try await populated.container.metrics.fetchBatchMetrics(Self.sampleBatchRequest)
        #expect(batch.formulas.count == 2)
        #expect(populated.metrics.fetchBatchMetricsCallCount == 1)
        #expect(populated.metrics.recordedBatchMetricsRequests == [Self.sampleBatchRequest])

        let distribution = try await populated.container.metrics.fetchMetricDistribution(
            Self.sampleDistributionQuery
        )
        #expect(!distribution.series.isEmpty)
        #expect(populated.metrics.fetchMetricDistributionCallCount == 1)
        #expect(populated.metrics.recordedMetricDistributionQueries == [Self.sampleDistributionQuery])

        populated.resetRecordedCalls()
        #expect(populated.metrics.fetchBatchMetricsCallCount == 0)
        #expect(populated.metrics.fetchMetricDistributionCallCount == 0)

        let empty = try FakeObserveServices.empty()
        let emptyBatch = try await empty.container.metrics.fetchBatchMetrics(Self.sampleBatchRequest)
        #expect(emptyBatch.formulas.allSatisfy { $0.series.isEmpty })
        let emptyDistribution = try await empty.container.metrics.fetchMetricDistribution(
            Self.sampleDistributionQuery
        )
        #expect(emptyDistribution.series.isEmpty)
    }

    @Test("Failing fake surfaces every ObserveError including unsupported-server 404, 405, and 501")
    func failingFakeBatchAndDistributionErrors() async {
        let errors: [ObserveError] = [
            .badRequest(statusCode: 400, message: "invalid formula"),
            .unauthorized(statusCode: 401, message: "revoked"),
            .unauthorized(statusCode: 403, message: "missing grant"),
            .notFound(message: "older server"),
            .badRequest(statusCode: 405, message: "method not allowed"),
            .badRequest(statusCode: 413, message: "too large"),
            .badRequest(statusCode: 415, message: "unsupported media type"),
            .badRequest(statusCode: 422, message: "unprocessable"),
            .serverError(statusCode: 500, message: "internal"),
            .serverError(statusCode: 501, message: "not implemented"),
            .unreachable(message: "offline"),
            .cancelled,
        ]
        for expectedError in errors {
            let fake = FakeMetricService.failing(with: expectedError)
            await #expect(throws: expectedError) {
                _ = try await fake.fetchBatchMetrics(Self.sampleBatchRequest)
            }
            await #expect(throws: expectedError) {
                _ = try await fake.fetchMetricDistribution(Self.sampleDistributionQuery)
            }
        }
    }

    @Test("FakeMetricService queues unsupported 404, 405, and 501 responses cleanly")
    func queuedUnsupportedResponses() async throws {
        let fake = try FakeMetricService.populated()
        fake.enqueueBatchMetricsResponse(.failure(.notFound(message: "older server")))
        fake.enqueueBatchMetricsResponse(.failure(.badRequest(statusCode: 405, message: "method not allowed")))
        fake.enqueueBatchMetricsResponse(.failure(.serverError(statusCode: 501, message: "not implemented")))
        fake.enqueueMetricDistributionResponse(.failure(.serverError(statusCode: 501, message: "not implemented")))

        for _ in 0..<3 {
            do {
                _ = try await fake.fetchBatchMetrics(Self.sampleBatchRequest)
                Issue.record("Expected unsupported endpoint error")
            } catch let error as ObserveError {
                #expect(error.isUnsupportedEndpoint)
                #expect(!error.requiresReenrollment)
                #expect(!error.isRetryable)
            }
        }
        do {
            _ = try await fake.fetchMetricDistribution(Self.sampleDistributionQuery)
            Issue.record("Expected unsupported 501 error")
        } catch let error as ObserveError {
            #expect(error.isUnsupportedEndpoint)
            #expect(!error.requiresReenrollment)
            #expect(!error.isRetryable)
        }
        #expect(fake.fetchBatchMetricsCallCount == 3)
        #expect(fake.fetchMetricDistributionCallCount == 1)
    }

    @Test("FakeMetricService supports custom handlers and explicit gap payloads")
    func customHandlersAndGapPayloads() async throws {
        let fake = try FakeMetricService.populated()
        let gapTimestamp = Date(timeIntervalSince1970: 1_000)
        fake.setBatchMetricsHandler { _ in
            BatchMetricsResult(
                from: gapTimestamp,
                to: Date(timeIntervalSince1970: 1_600),
                step: 60,
                formulas: [
                    BatchFormulaResult(
                        name: "doubled",
                        output: .series,
                        series: [BatchMetricSeries(points: [BatchMetricPoint(timestamp: gapTimestamp, value: nil)])]
                    )
                ]
            )
        }
        fake.setMetricDistributionHandler { requested in
            MetricDistributionResult(
                name: requested.name,
                from: gapTimestamp,
                to: Date(timeIntervalSince1970: 1_600),
                series: []
            )
        }

        let batch = try await fake.fetchBatchMetrics(Self.sampleBatchRequest)
        #expect(batch.formula(named: "doubled")?.series.first?.points.first?.value == nil)
        let distribution = try await fake.fetchMetricDistribution(Self.sampleDistributionQuery)
        #expect(distribution.name == "game.tick.duration_ms")
        #expect(distribution.series.isEmpty)
        #expect(fake.fetchBatchMetricsCallCount == 1)
        #expect(fake.fetchMetricDistributionCallCount == 1)
    }
}
