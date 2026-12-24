// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Internal wire request payload for `POST /v1/enroll/claim`.
internal struct EnrollmentClaimRequestDTO: Encodable, Sendable {
    internal let code: String
    internal let displayName: String

    private enum CodingKeys: String, CodingKey {
        case code
        case displayName = "display_name"
    }
}

/// Internal wire response DTO for `POST /v1/enroll/claim`.
///
/// Fields are decoded as optionals so absent or `null` required wire fields surface as
/// typed ``MappingError`` failures naming the offending field.
internal struct EnrollmentClaimResponseDTO: Decodable, Sendable {
    internal let deviceID: String?
    internal let displayName: String?
    internal let token: String?
    internal let grants: [String]?
    internal let createdAt: Date?

    private enum CodingKeys: String, CodingKey {
        case deviceID = "device_id"
        case displayName = "display_name"
        case token
        case grants
        case createdAt = "created_at"
    }
}

/// Internal wire DTO for an enrolled device entry.
internal struct EnrolledDeviceDTO: Decodable, Sendable {
    internal let id: String?
    internal let displayName: String?
    internal let grants: [String]?
    internal let createdAt: Date?
    internal let lastSeenAt: Date?
    internal let revokedAt: Date?

    private enum CodingKeys: String, CodingKey {
        case id
        case displayName = "display_name"
        case grants
        case createdAt = "created_at"
        case lastSeenAt = "last_seen_at"
        case revokedAt = "revoked_at"
    }
}

/// Internal wire response envelope for `GET /v1/devices`.
internal struct DeviceListResponseDTO: Decodable, Sendable {
    internal let devices: [EnrolledDeviceDTO]?
}

extension DomainMapper {
    internal static func mapEnrollmentClaim(_ dto: EnrollmentClaimResponseDTO) throws -> EnrollmentClaim {
        let deviceID = try requireNonEmpty(dto.deviceID, typeName: "EnrollmentClaim", field: "device_id")
        let displayName = try requireNonEmpty(dto.displayName, typeName: "EnrollmentClaim", field: "display_name")
        let token = try requireNonEmpty(dto.token, typeName: "EnrollmentClaim", field: "token")
        guard let createdAt = dto.createdAt else {
            throw MappingError(
                typeName: "EnrollmentClaim",
                field: "created_at",
                reason: "required timestamp is missing"
            )
        }
        let grants = try mapGrants(dto.grants, typeName: "EnrollmentClaim")
        return EnrollmentClaim(
            deviceID: deviceID,
            displayName: displayName,
            token: token,
            grants: grants,
            createdAt: createdAt
        )
    }

    internal static func mapEnrolledDevice(_ dto: EnrolledDeviceDTO) throws -> EnrolledDevice {
        let deviceID = try requireNonEmpty(dto.id, typeName: "EnrolledDevice", field: "id")
        let displayName = try requireNonEmpty(dto.displayName, typeName: "EnrolledDevice", field: "display_name")
        guard let createdAt = dto.createdAt else {
            throw MappingError(
                typeName: "EnrolledDevice",
                field: "created_at",
                reason: "required timestamp is missing"
            )
        }
        let grants = try mapGrants(dto.grants, typeName: "EnrolledDevice")
        return EnrolledDevice(
            id: deviceID,
            displayName: displayName,
            grants: grants,
            createdAt: createdAt,
            lastSeenAt: dto.lastSeenAt,
            revokedAt: dto.revokedAt
        )
    }

    internal static func mapEnrolledDevices(_ dto: DeviceListResponseDTO) throws -> [EnrolledDevice] {
        guard let devices = dto.devices else {
            throw MappingError(
                typeName: "DeviceListResponse",
                field: "devices",
                reason: "required field is missing"
            )
        }
        return try devices.map(mapEnrolledDevice)
    }

    internal static func parseContentDispositionFilename(_ headerValue: String?) -> String? {
        guard let headerValue else {
            return nil
        }
        for rawPart in headerValue.split(separator: ";") {
            let trimmed = rawPart.trimmingCharacters(in: .whitespacesAndNewlines)
            guard trimmed.lowercased().hasPrefix("filename=") else {
                continue
            }
            var value = String(trimmed.dropFirst("filename=".count)).trimmingCharacters(in: .whitespacesAndNewlines)
            if value.hasPrefix("\""), value.hasSuffix("\""), value.count >= 2 {
                value = String(value.dropFirst().dropLast())
            }
            return optionalNonEmpty(value)
        }
        return nil
    }

    private static func mapGrants(_ rawGrants: [String]?, typeName: String) throws -> [DeviceGrant] {
        guard let rawGrants else {
            return []
        }
        return try rawGrants.enumerated().map { index, rawGrant in
            do {
                return try DeviceGrant(wireValue: rawGrant)
            } catch {
                throw MappingError(
                    typeName: typeName,
                    field: "grants[\(index)]",
                    reason: "grant entry must not be empty"
                )
            }
        }
    }
}
