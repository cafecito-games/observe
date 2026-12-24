// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing
import UserNotifications

@testable import ObserveKit

@Suite("ObserveKit — APNs Payload Parsing & Token Formatting")
struct PushPayloadParsingTests {
    @Test("Parses exact server APNs payload structure matching server/internal/alerts/apns.go")
    func parsesExactServerAPNsPayload() throws {
        let rawJSON = """
            {
              "aps": {
                "alert": {
                  "title": "[CRITICAL] FIRING · api.latency.p99",
                  "body": "game-server · us-east-1 · 1284 > 500"
                },
                "sound": "default"
              },
              "observe": {
                "rule_id": "game-server/api.latency.p99",
                "rule_name": "api.latency.p99",
                "state": "firing",
                "severity": "critical",
                "project": "game-server",
                "group_key": "region=us-east-1",
                "value": 1284.5,
                "threshold": 500.0,
                "operator": ">",
                "fired_at": "2026-08-29T18:10:00Z",
                "window_from": "2026-08-29T18:00:00Z",
                "window_to": "2026-08-29T18:15:00Z"
              }
            }
            """

        let parsed = try #require(AlertPushPayloadParser.parse(jsonData: Data(rawJSON.utf8)))
        #expect(parsed.ruleID == "game-server/api.latency.p99")
        #expect(parsed.ruleName == "api.latency.p99")
        #expect(parsed.state == "firing")
        #expect(parsed.severity == .critical)
        #expect(parsed.project == "game-server")
        #expect(parsed.groupKey == "region=us-east-1")
        #expect(parsed.value == 1284.5)
        #expect(parsed.threshold == 500.0)
        #expect(parsed.operatorSymbol == ">")
        #expect(parsed.title == "[CRITICAL] FIRING · api.latency.p99")
        #expect(parsed.body == "game-server · us-east-1 · 1284 > 500")

        let expectedFrom = try ObserveDateTranscoder().decode("2026-08-29T18:00:00Z")
        let expectedTo = try ObserveDateTranscoder().decode("2026-08-29T18:15:00Z")
        let expectedFiredAt = try ObserveDateTranscoder().decode("2026-08-29T18:10:00Z")
        #expect(parsed.firedAt == expectedFiredAt)
        #expect(parsed.windowFrom == expectedFrom)
        #expect(parsed.windowTo == expectedTo)
        #expect(parsed.timeRange == .absolute(from: expectedFrom, to: expectedTo))
    }

    @Test("Derives safe fallback time ranges for equal, partial, reversed, and missing windows")
    func derivesFallbackTimeRangesSafely() throws {
        let anchor = try ObserveDateTranscoder().decode("2026-08-29T18:15:00Z")

        let equalWindow = AlertPushNotification(ruleID: "rule-equal", windowFrom: anchor, windowTo: anchor)
        #expect(equalWindow.timeRange == .absolute(from: anchor.addingTimeInterval(-15 * 60), to: anchor))

        let reversedWindow = AlertPushNotification(
            ruleID: "rule-reversed",
            windowFrom: anchor,
            windowTo: anchor.addingTimeInterval(-300)
        )
        #expect(reversedWindow.timeRange == .absolute(from: anchor.addingTimeInterval(-300), to: anchor))

        let firedOnly = AlertPushNotification(ruleID: "rule-fired", firedAt: anchor)
        #expect(firedOnly.timeRange == .absolute(from: anchor.addingTimeInterval(-15 * 60), to: anchor))

        let noTimestamps = AlertPushNotification(ruleID: "rule-none")
        #expect(noTimestamps.timeRange == .last15Minutes)
    }

    @Test("Rejects malformed payloads and safely ignores non-numeric booleans")
    func rejectsMalformedPayloads() throws {
        #expect(AlertPushPayloadParser.parse(userInfo: [:]) == nil)
        #expect(AlertPushPayloadParser.parse(userInfo: ["observe": "not-a-dict"]) == nil)
        #expect(AlertPushPayloadParser.parse(userInfo: ["observe": [:]]) == nil)
        #expect(AlertPushPayloadParser.parse(userInfo: ["observe": ["rule_id": "   "]]) == nil)
        #expect(AlertPushPayloadParser.parse(userInfo: ["observe": ["rule_id": 42]]) == nil)
        #expect(AlertPushPayloadParser.parse(jsonData: Data("not json".utf8)) == nil)

        let payloadWithBooleans: [AnyHashable: Any] = [
            "observe": [
                "rule_id": "rule-bool-check",
                "value": true,
                "threshold": false,
                "server_id": "srv-prod",
                "server_url": "https://prod.observe.example.com:8081",
            ]
        ]
        let parsed = try #require(AlertPushPayloadParser.parse(userInfo: payloadWithBooleans))
        #expect(parsed.ruleID == "rule-bool-check")
        #expect(parsed.value == nil)
        #expect(parsed.threshold == nil)
        #expect(parsed.serverID == "srv-prod")
        #expect(parsed.serverURL == URL(string: "https://prod.observe.example.com:8081"))
    }

    @Test("Formats APNs Data tokens to canonical lowercase hex and validates normalized tokens")
    func formatsAndValidatesDeviceTokens() {
        let tokenBytes = Data([0x00, 0x0A, 0x1F, 0xAB, 0xCD, 0xEF])
        #expect(PushTokenFormatter.hexString(from: tokenBytes) == "000a1fabcdef")
        #expect(PushTokenFormatter.hexString(from: Data()).isEmpty)

        #expect(PushTokenFormatter.normalizedToken(from: "  AABBCCDD  ") == "aabbccdd")
        #expect(PushTokenFormatter.normalizedToken(from: "   ") == nil)
        #expect(PushTokenFormatter.normalizedToken(from: "aa bb") == nil)
    }
}

@Suite("ObserveKit — Push Registration Client & Live Service")
struct PushRegistrationClientTests {
    @Test("ObserveClient registers device push token matching POST /v1/devices/push OpenAPI contract")
    func clientRegistersDevicePushToken() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(
                status: 200,
                json: #"{"device_id":"dev_ios_1","registered":true,"environment":"sandbox"}"#
            )
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_push_token_123456",
            retryPolicy: .disabled,
            transport: transport
        )

        let registered = try await client.registerDevicePushToken(
            token: "DEADBEEF00112233",
            environment: .sandbox
        )
        #expect(registered.deviceID == "dev_ios_1")
        #expect(registered.isRegistered)
        #expect(registered.environment == .sandbox)

        let postRecord = try #require(transport.recordedRequests.first)
        #expect(postRecord.request.method == .post)
        #expect(postRecord.request.path == "/v1/devices/push")
        #expect(postRecord.request.headerFields[.authorization] == "Bearer obs_dev_push_token_123456")

        let postBodyData = try #require(postRecord.bodyData)
        let postJSON = try #require(
            try JSONSerialization.jsonObject(with: postBodyData) as? [String: String]
        )
        #expect(postJSON["push_token"] == "deadbeef00112233")
        #expect(postJSON["environment"] == "sandbox")
        #if os(macOS)
            #expect(postJSON["platform"] == "macos")
        #else
            #expect(postJSON["platform"] == "ios")
        #endif
    }

    @Test("ObserveClient sends explicit platform payload and decodes response platform")
    func clientSendsExplicitPlatformPayload() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(
                status: 200,
                json: #"{"device_id":"dev_mac_1","registered":true,"environment":"production","platform":"macos"}"#
            )
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_push_token_123456",
            retryPolicy: .disabled,
            transport: transport
        )

        let registered = try await client.registerDevicePushToken(
            token: "AABBCCDD",
            environment: .production,
            platform: .macos
        )
        #expect(registered.platform == .macos)
        let postBodyData = try #require(transport.recordedRequests.first?.bodyData)
        let postJSON = try #require(
            try JSONSerialization.jsonObject(with: postBodyData) as? [String: String]
        )
        #expect(postJSON["platform"] == "macos")
    }

    @Test("ObserveClient clears push token via DELETE /v1/devices/push and rejects empty token")
    func clientClearsPushTokenAndRejectsEmpty() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: #"{"device_id":"dev_ios_1","registered":false}"#)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_push_token_123456",
            retryPolicy: .disabled,
            transport: transport
        )

        let cleared = try await client.clearDevicePushToken()
        #expect(cleared.deviceID == "dev_ios_1")
        #expect(!cleared.isRegistered)
        #expect(cleared.environment == nil)

        let deleteRecord = try #require(transport.recordedRequests.first)
        #expect(deleteRecord.request.method == .delete)
        #expect(deleteRecord.request.path == "/v1/devices/push")
        #expect(deleteRecord.request.headerFields[.authorization] == "Bearer obs_dev_push_token_123456")

        do {
            _ = try await client.registerDevicePushToken(token: "   ", environment: .production)
            Issue.record("Expected badRequest for empty push_token")
        } catch let error as ObserveError {
            guard case .badRequest(let statusCode, _) = error else {
                Issue.record("Expected badRequest, got \(error)")
                return
            }
            #expect(statusCode == 400)
        }
    }

    @Test("LivePushRegistrationService performs uncached writes and foreground policy presents visibly")
    func livePushServiceAndForegroundPresentationPolicy() async throws {
        let transport = StubClientTransport { _, _, operationID in
            if operationID == Operations.registerDevicePushToken.id {
                return jsonResponse(
                    status: 200,
                    json: #"{"device_id":"dev_1","registered":true,"environment":"production"}"#
                )
            }
            return jsonResponse(status: 200, json: #"{"device_id":"dev_1","registered":false}"#)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_123",
            retryPolicy: .disabled,
            transport: transport
        )
        let service = LivePushRegistrationService(client: client)

        _ = try await service.registerPushToken("aabbcc", environment: .production)
        _ = try await service.registerPushToken("aabbcc", environment: .production)
        _ = try await service.clearPushToken()
        #expect(transport.attemptCount == 3)

        let options = ObservePushPresentationPolicy.foregroundOptions(for: [:])
        #expect(options.contains(.banner))
        #expect(options.contains(.list))
        #expect(options.contains(.sound))
    }

    @Test("Invalidating LiveAlertService cache before push open bypasses stale firing snapshot")
    func liveAlertServiceInvalidationBypassesStaleFiringSnapshot() async throws {
        let counter = LockedValue(0)
        let transport = StubClientTransport { _, _, _ in
            let callIndex = counter.withLock { value -> Int in
                value += 1
                return value
            }
            let status = (callIndex == 1) ? "firing" : "ok"
            let value = (callIndex == 1) ? 1284.0 : 140.0
            let json =
                #"{"states":[{"rule_id":"game-server/api.latency.p99","state":"\#(status)","#
                + #""severity":"critical","since":"2026-08-29T18:00:00Z","#
                + #""last_eval":"2026-08-29T18:10:00Z","last_value":\#(value)}],"history":[]}"#
            return jsonResponse(status: 200, json: json)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_123",
            retryPolicy: .disabled,
            transport: transport
        )
        let alertService = LiveAlertService(
            client: client,
            alertsTTL: 60,
            now: { Date(timeIntervalSince1970: 1_788_027_000) }
        )

        #expect((try await alertService.fetchAlerts(historyLimit: 200)).states.first?.status == .firing)
        #expect((try await alertService.fetchAlerts(historyLimit: 200)).states.first?.status == .firing)
        #expect(transport.attemptCount == 1)

        await alertService.invalidateCache()
        let refreshed = try await alertService.fetchAlerts(historyLimit: 200)
        #expect(refreshed.states.first?.status == .ok)
        #expect(refreshed.states.first?.lastValue == 140.0)
        #expect(transport.attemptCount == 2)
    }
}
