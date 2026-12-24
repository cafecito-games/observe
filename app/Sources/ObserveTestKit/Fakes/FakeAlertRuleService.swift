// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import os

/// Controllable alert-rule service fake with destination and submission call recording.
public final class FakeAlertRuleService: AlertRuleService, Sendable {
    private let destinationsStub: FakeEndpointStub<Int, [AlertDestination]>
    private let creationStub: FakeEndpointStub<MetricAlertRuleRequest, AlertRuleCreationResult>
    private let delayState: OSAllocatedUnfairLock<FakeDelay>

    public init(
        destinations: FakeResponse<[AlertDestination]> = .success([
            AlertDestination(name: "default", type: "discord", isDefault: true)
        ]),
        creation: FakeResponse<AlertRuleCreationResult> = .success(
            AlertRuleCreationResult(
                ruleSetName: "default",
                revision: 1,
                createdRuleIDs: ["metric-alert"],
                updatedRuleIDs: []
            )
        ),
        delay: FakeDelay = .none
    ) {
        destinationsStub = FakeEndpointStub(defaultResponse: destinations)
        creationStub = FakeEndpointStub(defaultResponse: creation)
        delayState = OSAllocatedUnfairLock(initialState: delay)
    }

    public static func failing(with error: ObserveError) -> FakeAlertRuleService {
        FakeAlertRuleService(destinations: .failure(error), creation: .failure(error))
    }

    public var listDestinationsCallCount: Int { destinationsStub.callCount }
    public var createMetricAlertCallCount: Int { creationStub.callCount }
    public var recordedRequests: [MetricAlertRuleRequest] { creationStub.recordedInputs }

    public func setDelay(_ delay: FakeDelay) {
        delayState.withLock { $0 = delay }
    }

    public func resetRecordedCalls() {
        destinationsStub.resetRecordedCalls()
        creationStub.resetRecordedCalls()
    }

    public func listAlertDestinations() async throws -> [AlertDestination] {
        try await destinationsStub.execute(0, fallbackDelay: delayState.withLock { $0 })
    }

    public func createMetricAlert(_ request: MetricAlertRuleRequest) async throws -> AlertRuleCreationResult {
        try await creationStub.execute(request, fallbackDelay: delayState.withLock { $0 })
    }
}
