// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

private final class DashboardServiceClock: Sendable {
    private let currentDate: LockedValue<Date>

    init(_ initial: Date = Date(timeIntervalSince1970: 1_765_200_000)) {
        self.currentDate = LockedValue(initial)
    }

    var now: Date {
        currentDate.withLock { $0 }
    }

    func advance(by seconds: TimeInterval) {
        currentDate.withLock { $0 = $0.addingTimeInterval(seconds) }
    }
}

@Suite("Dashboard Client Operations")
struct DashboardClientTests {
    @Test("ObserveClient lists dashboards and fetches full lossless records with bearer auth")
    func clientListAndGetDashboard() async throws {
        let listData = try ObserveContractFixtures.rawDashboardData(named: "list_populated")
        let recordData = try ObserveContractFixtures.rawDashboardData(named: "record_unknown_widget")

        let transport = StubClientTransport { request, _, operationID in
            #expect(request.headerFields[.authorization] == "Bearer secret-dashboard-token")
            switch operationID {
            case "listDashboards":
                #expect(request.method == .get)
                #expect(request.path == "/v1/dashboards")
                return binaryJSONResponse(status: 200, data: listData)
            case "getDashboard":
                #expect(request.method == .get)
                #expect(request.path == "/v1/dashboards/future-widgets-board")
                return binaryJSONResponse(status: 200, data: recordData)
            default:
                throw ObserveError.notFound(message: "Unexpected operation \(operationID)")
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "secret-dashboard-token",
            retryPolicy: .disabled,
            transport: transport
        )

        let summaries = try await client.listDashboards()
        #expect(summaries.count == 2)

        let record = try await client.getDashboard(name: "future-widgets-board")
        #expect(record.name == "future-widgets-board")
        #expect(record.document.sections[0].rows[0].widgets[1].rawType == "service_topology")
    }

    @Test("ObserveClient.getDashboard rejects empty and oversized raw bodies as decodingFailed")
    func clientRejectsEmptyAndOversizedBodies() async throws {
        let transport = StubClientTransport { request, _, _ in
            switch request.path {
            case "/v1/dashboards/empty-body":
                return (HTTPResponse(status: .ok), nil)
            case "/v1/dashboards/zero-bytes":
                return binaryJSONResponse(status: 200, data: Data())
            case "/v1/dashboards/oversized":
                return binaryJSONResponse(status: 200, data: Data(repeating: UInt8(ascii: " "), count: 1_024))
            case "/v1/dashboards/oversized-stream":
                let stream = AsyncStream<ArraySlice<UInt8>> { continuation in
                    continuation.yield(ArraySlice(repeating: UInt8(ascii: "{"), count: 300))
                    continuation.yield(ArraySlice(repeating: UInt8(ascii: " "), count: 300))
                    continuation.finish()
                }
                return (HTTPResponse(status: .ok), HTTPBody(stream, length: .unknown, iterationBehavior: .single))
            default:
                throw ObserveError.notFound(message: "Unexpected path \(request.path ?? "")")
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "test-token",
            retryPolicy: .disabled,
            transport: transport
        )

        for name in ["empty-body", "zero-bytes"] {
            await expectAsyncDecodingFailed {
                _ = try await client.getDashboard(name: name)
            }
        }

        for name in ["oversized", "oversized-stream"] {
            await expectAsyncDecodingFailed {
                _ = try await client.getDashboard(name: name, maxBytes: 512)
            }
        }
    }

    @Test("ObserveClient.getDashboard preserves authentication, pinning, and notFound error classification")
    func clientPreservesAuthPinningAndNotFoundErrors() async {
        let authClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "revoked",
            retryPolicy: .disabled,
            transport: StubClientTransport { _, _, _ in
                jsonResponse(status: 401, json: #"{"detail":"token revoked"}"#)
            }
        )
        await expectReenrollmentError(.unauthorized(statusCode: 401, message: "token revoked")) {
            _ = try await authClient.getDashboard(name: "checkout-health")
        }

        let pinClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "valid",
            retryPolicy: .disabled,
            transport: StubClientTransport { _, _, _ in
                throw ObserveError.fingerprintMismatch(expected: "aa:bb", actual: "cc:dd")
            }
        )
        await expectReenrollmentError(.fingerprintMismatch(expected: "aa:bb", actual: "cc:dd")) {
            _ = try await pinClient.getDashboard(name: "checkout-health")
        }

        let notFoundClient = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "valid",
            retryPolicy: .disabled,
            transport: StubClientTransport { _, _, _ in
                jsonResponse(status: 404, json: #"{"detail":"dashboard not found"}"#)
            }
        )
        await #expect(throws: ObserveError.notFound(message: "dashboard not found")) {
            _ = try await notFoundClient.getDashboard(name: "missing")
        }
    }

    private func expectReenrollmentError(
        _ expected: ObserveError,
        operation: () async throws -> Void
    ) async {
        do {
            try await operation()
            Issue.record("Expected \(expected)")
        } catch let error as ObserveError {
            #expect(error == expected)
            #expect(error.requiresReenrollment)
        } catch {
            Issue.record("Unexpected error \(error)")
        }
    }
}

@Suite("Live Dashboard Service")
struct LiveDashboardServiceTests {
    @Test("LiveDashboardService keys full records by (name, expectedRevision) without sending revision in URL")
    func liveServiceCachesByRevisionWithoutQueryParameter() async throws {
        let clock = DashboardServiceClock()
        let baseData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")
        let baseText = try #require(String(data: baseData, encoding: .utf8))
        let revision4Data = Data(
            baseText.replacingOccurrences(of: "\"revision\": 3", with: "\"revision\": 4").utf8
        )
        let fetchCount = LockedValue(0)
        let transport = StubClientTransport { request, _, operationID in
            #expect(operationID == "getDashboard")
            #expect(request.path == "/v1/dashboards/checkout-health")
            let count = fetchCount.withLock { value -> Int in
                value += 1
                return value
            }
            return binaryJSONResponse(status: 200, data: count == 1 ? baseData : revision4Data)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "test-token",
            retryPolicy: .disabled,
            transport: transport
        )
        let service = LiveDashboardService(
            client: client,
            dashboardListTTL: 30,
            dashboardRecordTTL: 300,
            now: { clock.now }
        )

        let first = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        let cached = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(first == cached)
        #expect(first.revision == 3)
        #expect(transport.attemptCount == 1)

        let updated = try await service.getDashboard(name: "checkout-health", expectedRevision: 4)
        #expect(updated.revision == 4)
        #expect(transport.attemptCount == 2)

        await service.invalidateCache()
        _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 4)
        #expect(transport.attemptCount == 3)
    }

    @Test("LiveDashboardService coalesces concurrent reads and isolates partial waiter cancellation")
    func liveServiceCoalescingAndPartialCancellation() async throws {
        let clock = DashboardServiceClock()
        let gate = FakeSuspensionGate()
        let recordData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")

        let transport = StubClientTransport { _, _, _ in
            try await gate.wait()
            return binaryJSONResponse(status: 200, data: recordData)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "test-token",
            retryPolicy: .disabled,
            transport: transport
        )
        let service = LiveDashboardService(
            client: client,
            dashboardListTTL: 30,
            dashboardRecordTTL: 300,
            now: { clock.now }
        )

        let cancelledCaller = Task {
            try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        }
        await gate.waitUntilArrivals(atLeast: 1)

        let survivingCaller = Task {
            try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        }
        try await Task.sleep(for: .milliseconds(20))
        #expect(transport.attemptCount == 1)

        cancelledCaller.cancel()
        await #expect(throws: ObserveError.cancelled) {
            _ = try await cancelledCaller.value
        }

        gate.releaseAll()
        let record = try await survivingCaller.value
        #expect(record.name == "checkout-health")
        #expect(transport.attemptCount == 1)
    }

    @Test("Failed decode does not populate cache and failed refresh preserves prior cached good record")
    func liveServiceDoesNotCacheFailedDecodeOrOverwriteCachedGoodValue() async throws {
        let clock = DashboardServiceClock()
        let validData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")
        let malformedData = try ObserveContractFixtures.rawDashboardData(named: "record_malformed_known_field")

        let mode = LockedValue<String>("malformed")
        let transport = StubClientTransport { _, _, _ in
            switch mode.withLock({ $0 }) {
            case "malformed":
                return binaryJSONResponse(status: 200, data: malformedData)
            case "valid":
                return binaryJSONResponse(status: 200, data: validData)
            default:
                return jsonResponse(status: 500, json: #"{"detail":"boom"}"#)
            }
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "test-token",
            retryPolicy: .disabled,
            transport: transport
        )
        let service = LiveDashboardService(
            client: client,
            dashboardListTTL: 60,
            dashboardRecordTTL: 60,
            now: { clock.now }
        )

        await expectAsyncDecodingFailed {
            _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        }
        #expect(transport.attemptCount == 1)

        mode.withLock { $0 = "valid" }
        let goodRecord = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(goodRecord.revision == 3)
        #expect(transport.attemptCount == 2)

        mode.withLock { $0 = "malformed" }
        await expectAsyncDecodingFailed {
            _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 4)
        }
        #expect(transport.attemptCount == 3)

        let preserved = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(preserved == goodRecord)
        #expect(transport.attemptCount == 3)
    }

    @Test("ObserveServiceContainer wires dashboards and invalidates both list and record caches atomically")
    func serviceContainerInvalidatesDashboardCaches() async throws {
        let clock = DashboardServiceClock()
        let listData = try ObserveContractFixtures.rawDashboardData(named: "list_populated")
        let recordData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")

        let transport = StubClientTransport { _, _, operationID in
            switch operationID {
            case "listDashboards":
                return binaryJSONResponse(status: 200, data: listData)
            case "getDashboard":
                return binaryJSONResponse(status: 200, data: recordData)
            default:
                throw ObserveError.notFound(message: "Unexpected operation \(operationID)")
            }
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "test-token",
            retryPolicy: .disabled,
            transport: transport
        )
        let container = ObserveServiceContainer.live(
            client: client,
            cacheConfiguration: ObserveServiceCacheConfiguration(
                dashboardListTTL: 60,
                dashboardRecordTTL: 60
            ),
            now: { clock.now }
        )

        let summaries = try await container.dashboards.listDashboards()
        let record = try await container.dashboards.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(summaries.count == 2)
        #expect(record.name == "checkout-health")
        #expect(transport.attemptCount == 2)

        _ = try await container.dashboards.listDashboards()
        _ = try await container.dashboards.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(transport.attemptCount == 2)

        await container.invalidateAllCaches()

        _ = try await container.dashboards.listDashboards()
        _ = try await container.dashboards.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(transport.attemptCount == 4)
    }
}

private func binaryJSONResponse(status: Int, data: Data) -> (HTTPResponse, HTTPBody?) {
    var headers = HTTPFields()
    headers[.contentType] = "application/json"
    let response = HTTPResponse(status: HTTPResponse.Status(code: status), headerFields: headers)
    return (response, HTTPBody(data))
}

private func expectAsyncDecodingFailed(_ operation: () async throws -> Void) async {
    do {
        try await operation()
        Issue.record("Expected ObserveError.decodingFailed to be thrown")
    } catch let error as ObserveError {
        guard case .decodingFailed = error else {
            Issue.record("Expected ObserveError.decodingFailed, got \(error)")
            return
        }
    } catch {
        Issue.record("Expected ObserveError.decodingFailed, got \(error)")
    }
}
