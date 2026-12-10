// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveClient — Batch Metrics")
struct MetricBatchClientTests {
    private struct StatusExpectation {
        let code: Int
        let expectUnsupported: Bool
        let expectReenrollment: Bool
    }

    private static let fixedNow = Date(timeIntervalSince1970: 1_765_315_200)

    internal static var sampleBatchRequest: BatchMetricsRequest {
        BatchMetricsRequest(
            timeRange: .last1Hour,
            step: 60,
            queries: [
                BatchMetricQuery(
                    name: "errors",
                    source: .logs,
                    project: "game-server",
                    search: "timeout",
                    levels: [.warn, .error],
                    whereFilters: ["service": "gameserver"]
                ),
                BatchMetricQuery(
                    name: "players",
                    source: .metrics,
                    project: "game-server",
                    metric: "game.players",
                    whereFilters: ["service": "gameserver"],
                    groupBy: ["region"],
                    aggregation: .avg
                ),
            ],
            formulas: [
                BatchMetricFormula(
                    name: "errors_per_player",
                    expression: "errors / players * 100",
                    output: .series,
                    top: 5
                ),
                BatchMetricFormula(
                    name: "error_ratio",
                    expression: "errors / players * 100",
                    output: .scalar,
                    aggregation: .sum,
                    aggregationOrder: .after,
                    compare: .previousWindow
                ),
            ],
            includeQueries: true
        )
    }

    @Test("fetchBatchMetrics encodes JSON request body accurately and maps response")
    func fetchBatchMetricsEncodesAndMaps() async throws {
        let fixtureData = try ObserveContractFixtures.rawData(named: "metrics_batch", variant: .populated)
        let transport = StubClientTransport { request, _, operationID in
            #expect(operationID == Operations.batchQueryMetrics.id)
            #expect(request.method == .post)
            #expect(request.path == "/v1/metrics/batch")
            return Self.jsonDataResponse(status: 200, data: fixtureData)
        }
        let client = Self.makeClient(transport: transport)

        let result = try await client.fetchBatchMetrics(Self.sampleBatchRequest, now: Self.fixedNow)
        #expect(result.step == 60)
        #expect(result.formulas.count == 2)
        #expect(result.queries?.count == 2)

        let bodyData = try #require(transport.recordedRequests.first?.bodyData)
        let jsonObject = try #require(try JSONSerialization.jsonObject(with: bodyData) as? [String: Any])
        #expect(jsonObject["step"] as? String == "1m0s")
        #expect(jsonObject["include_queries"] as? Bool == true)
        let queries = try #require(jsonObject["queries"] as? [[String: Any]])
        #expect(queries[0]["source"] as? String == "logs")
        #expect(queries[0]["q"] as? String == "timeout")
        #expect(queries[0]["levels"] as? [String] == ["warn", "error"])
        #expect(queries[1]["metric"] as? String == "game.players")
        #expect(queries[1]["agg"] as? String == "avg")
        #expect(queries[1]["group_by"] as? [String] == ["region"])
        let formulas = try #require(jsonObject["formulas"] as? [[String: Any]])
        #expect(formulas[0]["top"] as? Int == 5)
        #expect(formulas[1]["agg_order"] as? String == "after")
        #expect(formulas[1]["compare"] as? String == "previous_window")
    }

    @Test("fetchBatchMetrics omits nil step and fails closed on invalid requests without network I/O")
    func fetchBatchMetricsClientValidation() async throws {
        let fixtureData = try ObserveContractFixtures.rawData(named: "metrics_batch", variant: .empty)
        let transport = StubClientTransport { _, _, _ in
            Self.jsonDataResponse(status: 200, data: fixtureData)
        }
        let client = Self.makeClient(transport: transport)

        let minimal = BatchMetricsRequest(
            timeRange: .last15Minutes,
            step: nil,
            queries: [BatchMetricQuery(name: "a", metric: "m")],
            formulas: [BatchMetricFormula(name: "f", expression: "a")]
        )
        _ = try await client.fetchBatchMetrics(minimal, now: Self.fixedNow)
        let bodyData = try #require(transport.recordedRequests.first?.bodyData)
        let jsonObject = try #require(try JSONSerialization.jsonObject(with: bodyData) as? [String: Any])
        #expect(jsonObject["step"] == nil)
        #expect(transport.attemptCount == 1)

        for invalid in Self.invalidBatchRequests() {
            do {
                _ = try await client.fetchBatchMetrics(invalid, now: Self.fixedNow)
                Issue.record("Expected client validation error for invalid batch request")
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

    @Test("fetchBatchMetrics maps documented and unsupported HTTP status codes cleanly")
    func mapsBatchHTTPStatusCodes() async {
        let expectations: [StatusExpectation] = [
            StatusExpectation(code: 400, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 401, expectUnsupported: false, expectReenrollment: true),
            StatusExpectation(code: 403, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 404, expectUnsupported: true, expectReenrollment: false),
            StatusExpectation(code: 405, expectUnsupported: true, expectReenrollment: false),
            StatusExpectation(code: 413, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 415, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 422, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 500, expectUnsupported: false, expectReenrollment: false),
            StatusExpectation(code: 501, expectUnsupported: true, expectReenrollment: false),
        ]

        for expectation in expectations {
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(
                    status: expectation.code,
                    json: #"{"title":"Error","status":\#(expectation.code),"detail":"batch \#(expectation.code)"}"#
                )
            }
            let client = Self.makeClient(transport: transport)
            do {
                _ = try await client.fetchBatchMetrics(Self.sampleBatchRequest, now: Self.fixedNow)
                Issue.record("Expected error for batch status \(expectation.code)")
            } catch let error as ObserveError {
                #expect(error.isUnsupportedEndpoint == expectation.expectUnsupported)
                #expect(error.requiresReenrollment == expectation.expectReenrollment)
                #expect(error.errorDescription?.contains("batch \(expectation.code)") == true)
            } catch {
                Issue.record("Unexpected error: \(error)")
            }
        }
    }

    @Test("fetchBatchMetrics retries transient 500 with body replay and fails fast on 404, 405, and 501")
    func batchRetries500AndFailsFastOnUnsupportedStatuses() async throws {
        let fixtureData = try ObserveContractFixtures.rawData(named: "metrics_batch", variant: .populated)
        let attempts = LockedValue(0)
        let sleepRecorder = SleepRecorder()
        let retryTransport = StubClientTransport { _, _, _ in
            let current = attempts.withLock { count -> Int in
                count += 1
                return count
            }
            if current == 1 {
                return jsonResponse(status: 500, json: #"{"detail":"transient failure"}"#)
            }
            return Self.jsonDataResponse(status: 200, data: fixtureData)
        }
        let retryingClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: ObserveRetryPolicy(maxRetries: 2, baseDelay: 0.1, maxDelay: 1.0, jitterFactor: 0),
            transport: retryTransport,
            sleep: { duration in sleepRecorder.record(duration) }
        )

        let recovered = try await retryingClient.fetchBatchMetrics(Self.sampleBatchRequest, now: Self.fixedNow)
        #expect(recovered.formulas.count == 2)
        #expect(retryTransport.attemptCount == 2)
        #expect(retryTransport.recordedRequests[0].bodyData == retryTransport.recordedRequests[1].bodyData)
        #expect(sleepRecorder.recorded == [.seconds(0.1)])

        for status in [404, 405, 501] {
            let unsupportedTransport = StubClientTransport { _, _, _ in
                jsonResponse(status: status, json: #"{"detail":"unsupported"}"#)
            }
            let sleeps = SleepRecorder()
            let client = ObserveClient(
                baseURL: ObserveTestFixtures.baseURL,
                bearerToken: "obs_dev_token",
                retryPolicy: ObserveRetryPolicy(maxRetries: 2, baseDelay: 0.1, maxDelay: 1.0, jitterFactor: 0),
                transport: unsupportedTransport,
                sleep: { duration in sleeps.record(duration) }
            )
            do {
                _ = try await client.fetchBatchMetrics(Self.sampleBatchRequest, now: Self.fixedNow)
                Issue.record("Expected unsupported error for \(status)")
            } catch let error as ObserveError {
                #expect(error.isUnsupportedEndpoint)
                #expect(!error.isRetryable)
                #expect(!error.requiresReenrollment)
            }
            #expect(unsupportedTransport.attemptCount == 1)
            #expect(sleeps.recorded.isEmpty)
        }
    }
}

extension MetricBatchClientTests {
    fileprivate static func invalidBatchRequests() -> [BatchMetricsRequest] {
        invalidBatchStructureRequests() + invalidBatchIdentifierRequests()
    }

    private static func invalidBatchStructureRequests() -> [BatchMetricsRequest] {
        let validQuery = BatchMetricQuery(name: "a", metric: "m")
        let validFormula = BatchMetricFormula(name: "f", expression: "a")
        return [
            BatchMetricsRequest(
                timeRange: .absolute(from: fixedNow, to: fixedNow),
                queries: [validQuery],
                formulas: [validFormula]
            ),
            BatchMetricsRequest(step: 1.5, queries: [validQuery], formulas: [validFormula]),
            BatchMetricsRequest(queries: [], formulas: [validFormula]),
            BatchMetricsRequest(queries: [validQuery], formulas: [], includeQueries: false),
            BatchMetricsRequest(
                queries: [BatchMetricQuery(name: "a", source: .metrics, metric: nil)],
                formulas: [validFormula]
            ),
            BatchMetricsRequest(
                queries: [BatchMetricQuery(name: "a", source: .metrics, metric: "m", search: "err")],
                formulas: [validFormula]
            ),
            BatchMetricsRequest(
                queries: [BatchMetricQuery(name: "a", source: .logs, metric: "m")],
                formulas: [validFormula]
            ),
            BatchMetricsRequest(
                queries: [BatchMetricQuery(name: "a", source: .logs, aggregation: .sum)],
                formulas: [validFormula]
            ),
            BatchMetricsRequest(
                queries: [validQuery],
                formulas: [BatchMetricFormula(name: "f", expression: "a", output: .series, aggregationOrder: .after)]
            ),
            BatchMetricsRequest(
                queries: [validQuery],
                formulas: [BatchMetricFormula(name: "f", expression: "a", output: .series, compare: .previousWindow)]
            ),
            BatchMetricsRequest(
                queries: [validQuery],
                formulas: [BatchMetricFormula(name: "f", expression: "a", top: -1)]
            ),
        ]
    }

    private static func invalidBatchIdentifierRequests() -> [BatchMetricsRequest] {
        let validQuery = BatchMetricQuery(name: "a", metric: "m")
        let validFormula = BatchMetricFormula(name: "f", expression: "a")
        return [
            BatchMetricsRequest(
                queries: [
                    BatchMetricQuery(name: "a", metric: "m1"),
                    BatchMetricQuery(name: " a ", metric: "m2"),
                ],
                formulas: [validFormula]
            ),
            BatchMetricsRequest(
                queries: [validQuery],
                formulas: [
                    BatchMetricFormula(name: "f", expression: "a"),
                    BatchMetricFormula(name: "f", expression: "a * 2"),
                ]
            ),
            BatchMetricsRequest(
                queries: [validQuery],
                formulas: [BatchMetricFormula(name: "a", expression: "a * 2")]
            ),
            BatchMetricsRequest(
                queries: [BatchMetricQuery(name: "a", metric: "m", groupBy: ["service", "service"])],
                formulas: [validFormula]
            ),
        ]
    }

    internal static func makeClient(transport: StubClientTransport) -> ObserveClient {
        ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )
    }

    internal static func jsonDataResponse(status: Int, data: Data) -> (HTTPResponse, HTTPBody?) {
        var headers = HTTPFields()
        headers[.contentType] = "application/json"
        let response = HTTPResponse(status: HTTPResponse.Status(code: status), headerFields: headers)
        return (response, HTTPBody(data))
    }
}
