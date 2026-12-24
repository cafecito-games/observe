// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

extension ObserveClient {
    /// Registers or updates the authenticated device's APNs push token, delivery environment, and
    /// Apple client platform (`POST /v1/devices/push`).
    public func registerDevicePushToken(
        token: String,
        environment: PushEnvironment,
        platform: PushPlatform = .current
    ) async throws -> DevicePushRegistrationStatus {
        guard let normalizedToken = PushTokenFormatter.normalizedToken(from: token) else {
            throw ObserveError.badRequest(statusCode: 400, message: "push_token is required")
        }

        let wireEnvironment = DomainMapper.mapPushEnvironmentToWire(environment)
        let wirePlatform = DomainMapper.mapPushPlatformToWire(platform)
        let dto = try await postDevicePushToken(
            body: Components.Schemas.RegisterDevicePushRequest(
                environment: wireEnvironment,
                platform: wirePlatform,
                push_token: normalizedToken
            )
        )
        return try performPushMapping { try DomainMapper.mapDevicePushResponse(dto) }
    }

    /// Idempotently clears the authenticated device's registered APNs push token and environment
    /// (`DELETE /v1/devices/push`).
    public func clearDevicePushToken() async throws -> DevicePushRegistrationStatus {
        let dto = try await deleteDevicePushToken()
        return try performPushMapping { try DomainMapper.mapDevicePushResponse(dto) }
    }

    internal func postDevicePushToken(
        body: Components.Schemas.RegisterDevicePushRequest
    ) async throws -> Components.Schemas.DevicePushResponse {
        try await perform {
            let output = try await self.generatedClient.registerDevicePushToken(body: .json(body))
            switch output {
            case .ok(let response):
                return try response.body.json
            case .badRequest(let response):
                throw Self.problemError(statusCode: 400, problem: try? response.body.application_problem_plus_json)
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .contentTooLarge(let response):
                throw Self.problemError(statusCode: 413, problem: try? response.body.application_problem_plus_json)
            case .unsupportedMediaType(let response):
                throw Self.problemError(statusCode: 415, problem: try? response.body.application_problem_plus_json)
            case .unprocessableContent(let response):
                throw Self.problemError(statusCode: 422, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    internal func deleteDevicePushToken() async throws -> Components.Schemas.DevicePushResponse {
        try await perform {
            let output = try await self.generatedClient.clearDevicePushToken()
            switch output {
            case .ok(let response):
                return try response.body.json
            case .unauthorized(let response):
                throw Self.problemError(statusCode: 401, problem: try? response.body.application_problem_plus_json)
            case .forbidden(let response):
                throw Self.problemError(statusCode: 403, problem: try? response.body.application_problem_plus_json)
            case .internalServerError(let response):
                throw Self.problemError(statusCode: 500, problem: try? response.body.application_problem_plus_json)
            case .undocumented(let statusCode, _):
                throw ObserveError.fromHTTPStatus(statusCode)
            }
        }
    }

    private func performPushMapping<T>(_ map: () throws -> T) throws -> T {
        do {
            return try map()
        } catch {
            throw ObserveError.classify(error)
        }
    }
}

extension DomainMapper {
    internal static func mapPushEnvironmentToWire(
        _ environment: PushEnvironment
    ) -> Components.Schemas.RegisterDevicePushRequest.environmentPayload {
        switch environment {
        case .sandbox:
            return .sandbox
        case .production:
            return .production
        }
    }

    internal static func mapPushPlatformToWire(
        _ platform: PushPlatform
    ) -> Components.Schemas.RegisterDevicePushRequest.platformPayload {
        switch platform {
        case .ios:
            return .ios
        case .macos:
            return .macos
        }
    }

    internal static func mapDevicePushResponse(
        _ dto: Components.Schemas.DevicePushResponse
    ) throws -> DevicePushRegistrationStatus {
        let deviceID = try requireNonEmpty(dto.device_id, typeName: "DevicePushResponse", field: "device_id")
        let environment: PushEnvironment?
        switch dto.environment {
        case .sandbox:
            environment = .sandbox
        case .production:
            environment = .production
        case nil:
            environment = nil
        }
        let platform: PushPlatform?
        switch dto.platform {
        case .ios:
            platform = .ios
        case .macos:
            platform = .macos
        case nil:
            platform = nil
        }
        return DevicePushRegistrationStatus(
            deviceID: deviceID,
            isRegistered: dto.registered,
            environment: environment,
            platform: platform
        )
    }
}
