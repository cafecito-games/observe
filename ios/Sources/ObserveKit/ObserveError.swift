// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

/// Typed error raised when a decoded wire DTO cannot be mapped into a valid domain model.
public struct MappingError: Error, Sendable, Hashable, LocalizedError {
    /// Name of the domain type whose mapping failed (for example, `"MetricQueryResult"`).
    public let typeName: String
    /// Wire or domain field name that failed validation or parsing (for example, `"step"`).
    public let field: String
    /// Human-readable explanation of why the field could not be mapped.
    public let reason: String

    public init(typeName: String, field: String, reason: String) {
        self.typeName = typeName
        self.field = field
        self.reason = reason
    }

    public var errorDescription: String? {
        "Failed to map \(typeName).\(field): \(reason)"
    }
}

/// Typed errors surfaced by ``ObserveClient`` so callers and stores can distinguish
/// terminal security or authentication failures from transient network or server issues.
public enum ObserveError: Error, Sendable, Hashable, LocalizedError {
    /// The server could not be reached or the underlying network connection failed.
    case unreachable(message: String)
    /// The server's TLS leaf certificate SHA-256 fingerprint did not match the enrolled pin.
    case fingerprintMismatch(expected: String, actual: String?)
    /// Authentication failed (HTTP 401 or 403), such as an invalid, expired, or revoked token.
    case unauthorized(statusCode: Int = 401, message: String? = nil)
    /// The server rate-limited the request (HTTP 429).
    case rateLimited(retryAfter: TimeInterval?, message: String? = nil)
    /// The server rejected the request as malformed or unsupported (HTTP 400, 413, 422, or other 4xx).
    case badRequest(statusCode: Int = 400, message: String? = nil)
    /// The requested resource was not found (HTTP 404).
    case notFound(message: String? = nil)
    /// Dashboard optimistic concurrency conflict (HTTP 409) with current server revision metadata.
    case dashboardConflict(DashboardConflictMetadata)
    /// Dashboard submission failed server-side validation (HTTP 422) with structured findings.
    case dashboardValidationFailed(DashboardValidationFailure)
    /// A mutating write timed out or lost connection after dispatch; callers must refetch to reconcile.
    case indeterminateWriteOutcome(message: String)
    /// The server returned a 5xx failure response.
    case serverError(statusCode: Int, message: String? = nil)
    /// The request or retry backoff wait was cancelled.
    case cancelled
    /// The server response could not be decoded according to the OpenAPI contract.
    case decodingFailed(message: String)
    /// A decoded wire payload failed validation or conversion into a domain model.
    case mappingFailed(MappingError)
    /// An unexpected non-retryable transport or protocol failure occurred.
    case transport(message: String)

    /// Convenience factory for a typed DTO-to-domain mapping failure naming the offending field.
    public static func mappingFailed(type: String, field: String, reason: String) -> ObserveError {
        .mappingFailed(MappingError(typeName: type, field: field, reason: reason))
    }

    /// Indicates whether the failure is transient and eligible for automatic retry.
    ///
    /// Security and authentication errors (`.fingerprintMismatch`, `.unauthorized`),
    /// client errors (`.badRequest`, `.notFound`), HTTP `501 Not Implemented`, and `.cancelled`
    /// are never retried.
    public var isRetryable: Bool {
        switch self {
        case .unreachable,
            .rateLimited:
            return true
        case .serverError(let statusCode, _):
            return statusCode != 501
        case .fingerprintMismatch,
            .unauthorized,
            .badRequest,
            .notFound,
            .dashboardConflict,
            .dashboardValidationFailed,
            .indeterminateWriteOutcome,
            .cancelled,
            .decodingFailed,
            .mappingFailed,
            .transport:
            return false
        }
    }

    /// Indicates whether the UI should stop retrying and prompt the user to re-enroll the device.
    ///
    /// Only TLS certificate pin mismatches and HTTP `401 Unauthorized` (invalid, expired, or
    /// revoked tokens) indicate that the device's enrolment itself is broken. HTTP `403 Forbidden`
    /// indicates a valid token that lacks a specific endpoint grant or permission, so it must not
    /// wipe the enrolled profile or claim the device was revoked.
    public var requiresReenrollment: Bool {
        switch self {
        case .fingerprintMismatch:
            return true
        case .unauthorized(let statusCode, _):
            return statusCode == 401
        case .unreachable,
            .rateLimited,
            .badRequest,
            .notFound,
            .dashboardConflict,
            .dashboardValidationFailed,
            .indeterminateWriteOutcome,
            .serverError,
            .cancelled,
            .decodingFailed,
            .mappingFailed,
            .transport:
            return false
        }
    }

    /// Indicates whether the server accepted authentication semantics or denied access with HTTP `403 Forbidden`.
    public var isForbidden: Bool {
        if case .unauthorized(let statusCode, _) = self {
            return statusCode == 403
        }
        return false
    }

    /// Indicates whether the server rejected the request with HTTP `409 Conflict`.
    public var isConflict: Bool {
        switch self {
        case .dashboardConflict:
            return true
        case .badRequest(let statusCode, _):
            return statusCode == 409
        default:
            return false
        }
    }

    /// Indicates whether the server reported that the requested endpoint or HTTP method is not
    /// supported (HTTP `404 Not Found`, `405 Method Not Allowed`, or `501 Not Implemented`).
    ///
    /// Feature stores use this to degrade newer endpoints gracefully against older Observe servers
    /// without retrying or triggering device re-enrolment.
    public var isUnsupportedEndpoint: Bool {
        switch self {
        case .notFound:
            return true
        case .badRequest(let statusCode, _):
            return statusCode == 405
        case .serverError(let statusCode, _):
            return statusCode == 501
        default:
            return false
        }
    }

    /// Indicates whether a mutating write ended in an ambiguous transport failure that must be
    /// reconciled by refetching server state before retrying.
    public var isIndeterminateWriteOutcome: Bool {
        if case .indeterminateWriteOutcome = self {
            return true
        }
        return false
    }

    public var errorDescription: String? {
        switch self {
        case .unreachable(let message):
            return "Server unreachable: \(message)"
        case .fingerprintMismatch(let expected, let actual):
            if let actual {
                return "Server certificate fingerprint mismatch (expected \(expected), got \(actual))."
            }
            return "Server certificate fingerprint mismatch (expected \(expected))."
        case .unauthorized(let statusCode, let message):
            let label = statusCode == 403 ? "Forbidden" : "Unauthorized"
            if let message, !message.isEmpty {
                return "\(label) (\(statusCode)): \(message)"
            }
            if statusCode == 403 {
                return "Forbidden (\(statusCode)): this device does not have permission for this action."
            }
            return "Unauthorized (\(statusCode)): token is invalid or revoked."
        case .rateLimited(let retryAfter, let message):
            let suffix = retryAfter.map { " Retry after \(Int($0.rounded(.up)))s." } ?? ""
            if let message, !message.isEmpty {
                return "Rate limited: \(message)\(suffix)"
            }
            return "Rate limited by server.\(suffix)"
        case .badRequest(let statusCode, let message):
            if let message, !message.isEmpty {
                return "Request rejected (\(statusCode)): \(message)"
            }
            return "Request rejected (\(statusCode))."
        case .notFound(let message):
            if let message, !message.isEmpty {
                return "Resource not found: \(message)"
            }
            return "Resource not found."
        case .dashboardConflict(let metadata):
            let detail = metadata.message?.isEmpty == false ? metadata.message! : "Conflict"
            return "Dashboard conflict (current revision \(metadata.currentRevision)): \(detail)"
        case .dashboardValidationFailed(let failure):
            if !failure.findings.isEmpty {
                let joined = failure.findings.map(\.formattedDescription).joined(separator: "; ")
                return "Dashboard validation failed: \(joined)"
            }
            let detail = failure.message?.isEmpty == false ? failure.message! : "Unprocessable Entity"
            return "Dashboard validation failed: \(detail)"
        case .indeterminateWriteOutcome(let message):
            return "Write outcome indeterminate — refresh from the server before retrying: \(message)"
        case .serverError(let statusCode, let message):
            if let message, !message.isEmpty {
                return "Server error (\(statusCode)): \(message)"
            }
            return "Server error (\(statusCode))."
        case .cancelled:
            return "Request was cancelled."
        case .decodingFailed(let message):
            return "Failed to decode server response: \(message)"
        case .mappingFailed(let mappingError):
            return mappingError.errorDescription
        case .transport(let message):
            return "Transport error: \(message)"
        }
    }

    internal static func fromHTTPStatus(
        _ statusCode: Int,
        retryAfter: TimeInterval? = nil,
        message: String? = nil
    ) -> ObserveError {
        let normalizedMessage = message?.trimmingCharacters(in: .whitespacesAndNewlines)
        let nonEmptyMessage = (normalizedMessage?.isEmpty == false) ? normalizedMessage : nil

        switch statusCode {
        case 401, 403:
            return .unauthorized(statusCode: statusCode, message: nonEmptyMessage)
        case 404:
            return .notFound(message: nonEmptyMessage)
        case 429:
            return .rateLimited(retryAfter: retryAfter, message: nonEmptyMessage)
        case 400..<500:
            return .badRequest(statusCode: statusCode, message: nonEmptyMessage)
        case 500..<600:
            return .serverError(statusCode: statusCode, message: nonEmptyMessage)
        default:
            return .transport(
                message: nonEmptyMessage ?? "Unexpected HTTP status code \(statusCode)."
            )
        }
    }

    internal static func classify(_ error: any Error) -> ObserveError {
        if let observeError = error as? ObserveError {
            return observeError
        }
        if let mappingError = error as? MappingError {
            return .mappingFailed(mappingError)
        }
        if let clientError = error as? ClientError {
            if let underlying = clientError.underlyingError as? ObserveError {
                return underlying
            }
            return classify(clientError.underlyingError)
        }
        if error is CancellationError {
            return .cancelled
        }
        if let decodingError = error as? DecodingError {
            return .decodingFailed(message: describeDecodingError(decodingError))
        }
        if let urlError = error as? URLError {
            return classifyURLError(urlError)
        }
        return .transport(message: error.localizedDescription)
    }

    private static func describeDecodingError(_ error: DecodingError) -> String {
        switch error {
        case .keyNotFound(let key, let context):
            let path = formatCodingPath(context.codingPath + [key])
            return "Missing required key '\(path)': \(context.debugDescription)"
        case .valueNotFound(let valueType, let context):
            let path = formatCodingPath(context.codingPath)
            return "Null or missing value for '\(path)' (expected \(valueType)): \(context.debugDescription)"
        case .typeMismatch(let expectedType, let context):
            let path = formatCodingPath(context.codingPath)
            return "Type mismatch for '\(path)' (expected \(expectedType)): \(context.debugDescription)"
        case .dataCorrupted(let context):
            let path = formatCodingPath(context.codingPath)
            if path.isEmpty {
                return context.debugDescription
            }
            return "Corrupted data at '\(path)': \(context.debugDescription)"
        @unknown default:
            return error.localizedDescription
        }
    }

    private static func formatCodingPath(_ codingPath: [any CodingKey]) -> String {
        codingPath.map { key in
            if let intValue = key.intValue {
                return "[\(intValue)]"
            }
            return key.stringValue
        }.joined(separator: ".")
    }

    private static func classifyURLError(_ urlError: URLError) -> ObserveError {
        switch urlError.code {
        case .cancelled:
            return .cancelled
        case .timedOut,
            .cannotFindHost,
            .cannotConnectToHost,
            .networkConnectionLost,
            .dnsLookupFailed,
            .notConnectedToInternet,
            .internationalRoamingOff,
            .callIsActive,
            .dataNotAllowed,
            .resourceUnavailable:
            return .unreachable(message: urlError.localizedDescription)
        default:
            return .transport(message: urlError.localizedDescription)
        }
    }
}
