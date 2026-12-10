// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("Alert Rule Operations")
struct AlertRuleOperationsTests {
    @Test("Lists destinations and creates a typed metric alert with device authentication")
    func listsDestinationsAndCreatesMetricAlert() async throws {
        AlertRuleStubURLProtocol.reset()
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [AlertRuleStubURLProtocol.self]

        let client = ObserveClient(
            baseURL: try #require(URL(string: "https://observe.test")),
            bearerToken: "obs_dev_alert_rules",
            retryPolicy: .disabled,
            sessionConfiguration: configuration
        )
        defer { Task { await client.invalidate() } }

        let destinations = try await client.listAlertDestinations()
        #expect(
            destinations == [
                AlertDestination(
                    name: "on-call",
                    type: "discord",
                    mode: "webhook",
                    isDefault: true
                )
            ])

        let result = try await client.createMetricAlert(
            MetricAlertRuleRequest(
                ruleSetName: "game-server",
                ruleID: "game-tick-p99",
                project: "game-server",
                metric: "game.tick.duration_ms",
                aggregation: "p99",
                windowSeconds: 300,
                filters: ["env": "prod"],
                groupBy: ["server_id"],
                comparisonOperator: ">",
                threshold: 50,
                forSeconds: 120,
                notificationDestination: "on-call",
                severity: .warning
            ))

        #expect(result.ruleSetName == "game-server")
        #expect(result.revision == 4)
        #expect(result.createdRuleIDs == ["game-tick-p99"])
        #expect(result.updatedRuleIDs.isEmpty)

        let requests = AlertRuleStubURLProtocol.capturedRequests
        #expect(requests.count == 2)
        #expect(requests.allSatisfy { $0.authorization == "Bearer obs_dev_alert_rules" })
        #expect(requests[0].method == "GET")
        #expect(requests[0].path == "/v1/alerts/notifiers")
        #expect(requests[1].method == "PUT")
        #expect(requests[1].path == "/v1/alerts/rulesets/game-server")
        #expect(requests[1].query == "prune=false")
        #expect(requests[1].contentType == "application/json")

        try Self.assertAlertPayload(requests[1])
    }

    private static func assertAlertPayload(_ request: CapturedAlertRuleRequest) throws {
        let body = try #require(request.body)
        let json = try #require(JSONSerialization.jsonObject(with: body) as? [String: Any])
        #expect(json["ruleset"] as? String == "game-server")
        #expect(json["source"] as? String == "observe-ios")
        let rules = try #require(json["rules"] as? [[String: Any]])
        let rule = try #require(rules.first)
        #expect(rule["ID"] as? String == "game-tick-p99")
        #expect(rule["Type"] as? String == "metric_threshold")
        #expect(rule["Metric"] as? String == "game.tick.duration_ms")
        #expect(rule["Agg"] as? String == "p99")
        #expect(rule["Window"] as? Int64 == 300_000_000_000)
        #expect(rule["For"] as? Int64 == 120_000_000_000)
        #expect(rule["RepeatInterval"] as? Int64 == 1_800_000_000_000)
        #expect(rule["Where"] as? [String: String] == ["env": "prod"])
        #expect(rule["GroupBy"] as? [String] == ["server_id"])
        #expect(rule["Op"] as? String == ">")
        #expect(rule["Threshold"] as? Double == 50)
        #expect(rule["Notify"] as? String == "on-call")
        #expect(rule["NotifyResolved"] as? Bool == true)
        #expect(rule["Severity"] as? String == "warning")
    }
}

private struct CapturedAlertRuleRequest: Sendable {
    let method: String?
    let path: String
    let query: String?
    let authorization: String?
    let contentType: String?
    let body: Data?
}

private final class AlertRuleStubURLProtocol: URLProtocol, @unchecked Sendable {
    private static let requests = LockedValue<[CapturedAlertRuleRequest]>([])

    static func reset() {
        requests.withLock { $0 = [] }
    }

    static var capturedRequests: [CapturedAlertRuleRequest] {
        requests.withLock { $0 }
    }

    override static func canInit(with request: URLRequest) -> Bool { true }
    override static func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let captured = CapturedAlertRuleRequest(
            method: request.httpMethod,
            path: request.url?.path ?? "",
            query: request.url?.query,
            authorization: request.value(forHTTPHeaderField: "Authorization"),
            contentType: request.value(forHTTPHeaderField: "Content-Type"),
            body: Self.readBody(from: request)
        )
        Self.requests.withLock { $0.append(captured) }

        guard let url = request.url else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        guard let payload = Self.payload(for: request.httpMethod, path: url.path) else {
            client?.urlProtocol(self, didFailWithError: URLError(.unsupportedURL))
            return
        }

        guard
            let response = HTTPURLResponse(
                url: url,
                statusCode: 200,
                httpVersion: "HTTP/1.1",
                headerFields: ["Content-Type": "application/json"]
            )
        else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: payload)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}

    private static func payload(for method: String?, path: String) -> Data? {
        switch (method, path) {
        case ("GET", "/v1/alerts/notifiers"):
            return Data(
                #"{"notifiers":[{"name":"on-call","type":"discord","mode":"webhook","default":true}]}"#.utf8
            )
        case ("PUT", "/v1/alerts/rulesets/game-server"):
            return Data(
                """
                {
                  "ruleset": "game-server",
                  "revision": 4,
                  "dry_run": false,
                  "created": ["game-tick-p99"],
                  "updated": [],
                  "deleted": [],
                  "unchanged": [],
                  "resolved_notifications": []
                }
                """.utf8
            )
        default:
            return nil
        }
    }

    private static func readBody(from request: URLRequest) -> Data? {
        if let body = request.httpBody {
            return body
        }
        guard let stream = request.httpBodyStream else {
            return nil
        }
        stream.open()
        defer { stream.close() }

        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 4_096)
        while true {
            let count = stream.read(&buffer, maxLength: buffer.count)
            guard count > 0 else { break }
            data.append(buffer, count: count)
        }
        return data
    }
}
