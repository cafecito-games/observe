// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

extension ObserveClient {
    /// Lists configured notification destinations without exposing their secrets.
    public func listAlertDestinations() async throws -> [AlertDestination] {
        var request = HTTPRequest(method: .get, scheme: nil, authority: nil, path: "/v1/alerts/notifiers")
        request.headerFields[.accept] = "application/json"
        let (_, body) = try await sendRaw(
            request: request,
            operationID: "listAlertNotifiers"
        )
        let response: AlertNotifierListDTO = try await decodeAlertRuleResponse(
            body,
            emptyMessage: "Alert destinations response was empty."
        )
        return response.notifiers.map {
            AlertDestination(name: $0.name, type: $0.type, mode: $0.mode, isDefault: $0.isDefault)
        }
    }

    /// Creates or updates one metric alert while preserving every other rule in its rule set.
    public func createMetricAlert(_ request: MetricAlertRuleRequest) async throws -> AlertRuleCreationResult {
        try Self.validateMetricAlertRequest(request)

        let pathAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
        guard let encodedRuleSet = request.ruleSetName.addingPercentEncoding(withAllowedCharacters: pathAllowed) else {
            throw ObserveError.badRequest(statusCode: 400, message: "Invalid alert group.")
        }

        let payload = PutAlertRuleSetDTO(
            ruleset: request.ruleSetName,
            source: "observe-ios",
            rules: [AlertRuleEntryDTO(request: request)]
        )
        let data = try JSONEncoder().encode(payload)
        var httpRequest = HTTPRequest(
            method: .put,
            scheme: nil,
            authority: nil,
            path: "/v1/alerts/rulesets/\(encodedRuleSet)?prune=false"
        )
        httpRequest.headerFields[.contentType] = "application/json"
        httpRequest.headerFields[.accept] = "application/json"
        let (_, body) = try await sendRaw(
            request: httpRequest,
            body: HTTPBody(data),
            operationID: "putAlertRuleSet"
        )
        let response: AlertRuleSetPutResponseDTO = try await decodeAlertRuleResponse(
            body,
            emptyMessage: "Alert creation response was empty."
        )
        return AlertRuleCreationResult(
            ruleSetName: response.ruleset,
            revision: response.revision,
            createdRuleIDs: response.created,
            updatedRuleIDs: response.updated
        )
    }

    private func decodeAlertRuleResponse<T: Decodable & Sendable>(
        _ body: HTTPBody?,
        emptyMessage: String
    ) async throws -> T {
        guard let body else {
            throw ObserveError.decodingFailed(message: emptyMessage)
        }
        return try await perform {
            let data = try await Data(collecting: body, upTo: 1_048_576)
            do {
                return try JSONDecoder().decode(T.self, from: data)
            } catch {
                throw ObserveError.decodingFailed(message: "Could not read the alert response.")
            }
        }
    }

    private static func validateMetricAlertRequest(_ request: MetricAlertRuleRequest) throws {
        let required = [request.ruleSetName, request.ruleID, request.project, request.metric, request.aggregation]
        guard required.allSatisfy({ !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }) else {
            throw ObserveError.badRequest(statusCode: 400, message: "Alert name, project, and metric are required.")
        }
        guard request.threshold.isFinite else {
            throw ObserveError.badRequest(statusCode: 400, message: "Threshold must be a number.")
        }
        guard request.windowSeconds > 0, request.forSeconds >= 0, request.repeatIntervalSeconds > 0 else {
            throw ObserveError.badRequest(statusCode: 400, message: "Alert timing values are invalid.")
        }
    }
}

private struct AlertNotifierListDTO: Decodable, Sendable {
    let notifiers: [AlertNotifierDTO]
}

private struct AlertNotifierDTO: Decodable, Sendable {
    let name: String
    let type: String
    let mode: String?
    let isDefault: Bool

    enum CodingKeys: String, CodingKey {
        case name
        case type
        case mode
        case isDefault = "default"
    }
}

private struct PutAlertRuleSetDTO: Encodable {
    let ruleset: String
    let source: String
    let rules: [AlertRuleEntryDTO]
}

private struct AlertRuleEntryDTO: Encodable {
    let id: String
    let type: String
    let project: String
    let metric: String
    let aggregation: String
    let window: Int64
    let filters: [String: String]
    let groupBy: [String]
    let comparisonOperator: String
    let threshold: Double
    let forDuration: Int64
    let repeatInterval: Int64
    let notifyResolved: Bool
    let notify: String
    let severity: String

    init(request: MetricAlertRuleRequest) {
        id = request.ruleID
        type = "metric_threshold"
        project = request.project
        metric = request.metric
        aggregation = request.aggregation
        window = request.windowSeconds * 1_000_000_000
        filters = request.filters
        groupBy = request.groupBy
        comparisonOperator = request.comparisonOperator
        threshold = request.threshold
        forDuration = request.forSeconds * 1_000_000_000
        repeatInterval = request.repeatIntervalSeconds * 1_000_000_000
        notifyResolved = request.notifyResolved
        notify = request.notificationDestination
        severity = request.severity.rawValue
    }

    enum CodingKeys: String, CodingKey {
        case id = "ID"
        case type = "Type"
        case project = "Project"
        case metric = "Metric"
        case aggregation = "Agg"
        case window = "Window"
        case filters = "Where"
        case groupBy = "GroupBy"
        case comparisonOperator = "Op"
        case threshold = "Threshold"
        case forDuration = "For"
        case repeatInterval = "RepeatInterval"
        case notifyResolved = "NotifyResolved"
        case notify = "Notify"
        case severity = "Severity"
    }
}

private struct AlertRuleSetPutResponseDTO: Decodable, Sendable {
    let ruleset: String
    let revision: Int64
    let created: [String]
    let updated: [String]
}
