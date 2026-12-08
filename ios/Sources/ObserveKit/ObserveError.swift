// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

/// Typed errors surfaced by ``ObserveClient`` so callers and stores can distinguish
/// terminal security or authentication failures from transient network or server issues.
public enum ObserveError: Error, Sendable, Equatable, LocalizedError {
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
    /// The server returned a 5xx failure response.
    case serverError(statusCode: Int, message: String? = nil)
    /// The request or retry backoff wait was cancelled.
    case cancelled
    /// The server response could not be decoded according to the OpenAPI contract.
    case decodingFailed(message: String)
    /// An unexpected non-retryable transport or protocol failure occurred.
    case transport(message: String)

    /// Indicates whether the failure is transient and eligible for automatic retry.
    ///
    /// Security and authentication errors (`.fingerprintMismatch`, `.unauthorized`),
    /// client errors (`.badRequest`, `.notFound`), and `.cancelled` are never retried.
    public var isRetryable: Bool {
        switch self {
        case .unreachable,
            .rateLimited,
            .serverError:
            return true
        case .fingerprintMismatch,
            .unauthorized,
            .badRequest,
            .notFound,
            .cancelled,
            .decodingFailed,
            .transport:
            return false
        }
    }

    /// Indicates whether the UI should stop retrying and prompt the user to re-enroll the device.
    public var requiresReenrollment: Bool {
        switch self {
        case .fingerprintMismatch,
            .unauthorized:
            return true
        case .unreachable,
            .rateLimited,
            .badRequest,
            .notFound,
            .serverError,
            .cancelled,
            .decodingFailed,
            .transport:
            return false
        }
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
            if let message, !message.isEmpty {
                return "Unauthorized (\(statusCode)): \(message)"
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
        case .serverError(let statusCode, let message):
            if let message, !message.isEmpty {
                return "Server error (\(statusCode)): \(message)"
            }
            return "Server error (\(statusCode))."
        case .cancelled:
            return "Request was cancelled."
        case .decodingFailed(let message):
            return "Failed to decode server response: \(message)"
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
            return .decodingFailed(message: decodingError.localizedDescription)
        }
        if let urlError = error as? URLError {
            return classifyURLError(urlError)
        }
        return .transport(message: error.localizedDescription)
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
