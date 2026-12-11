// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Execution context used to tailor ``ObserveErrorGuidance`` copy between initial enrolment
/// claims and ongoing authenticated server requests.
public enum ObserveErrorContext: Sendable, Hashable {
    /// Post-enrolment authenticated Query API requests (alerts, issues, logs, metrics, traces).
    case authenticatedRequest
    /// Initial single-use code claim (`POST /v1/enroll/claim`).
    case enrollmentClaim
}

/// Specific reason the user must re-enrol the device rather than retrying an existing credential.
public enum ObserveReenrollmentReason: Sendable, Hashable {
    case fingerprintMismatch(expected: String, actual: String?)
    case tokenUnauthorized
}

/// Semantic category for presenting an ``ObserveError`` in UI banners and blocking states.
public enum ObserveErrorGuidanceKind: Sendable, Hashable {
    case reenrollmentRequired(ObserveReenrollmentReason)
    case invalidEnrollmentCode
    case unreachableServer(hostDisplay: String?)
    case retryableFailure
    case validationFailure
}

/// Reusable user-facing guidance derived from ``ObserveError`` for enrolment and triage screens.
public struct ObserveErrorGuidance: Sendable, Hashable {
    public let kind: ObserveErrorGuidanceKind
    public let title: String
    public let message: String
    public let detail: String?
    public let primaryActionTitle: String
    public let requiresReenrollment: Bool
    public let isRetryable: Bool

    public init(
        kind: ObserveErrorGuidanceKind,
        title: String,
        message: String,
        detail: String? = nil,
        primaryActionTitle: String,
        requiresReenrollment: Bool,
        isRetryable: Bool
    ) {
        self.kind = kind
        self.title = title
        self.message = message
        self.detail = detail
        self.primaryActionTitle = primaryActionTitle
        self.requiresReenrollment = requiresReenrollment
        self.isRetryable = isRetryable
    }
}

extension ObserveError {
    /// Builds structured user-facing error guidance so every feature screen treats certificate
    /// fingerprint mismatches, revoked tokens, unreachable hosts, and expired claim codes
    /// consistently.
    public func presentationGuidance(
        serverURL: URL? = nil,
        context: ObserveErrorContext = .authenticatedRequest
    ) -> ObserveErrorGuidance {
        switch self {
        case .fingerprintMismatch(let expected, let actual):
            return Self.fingerprintMismatchGuidance(expected: expected, actual: actual, serverURL: serverURL)
        case .unauthorized(let statusCode, let message):
            return Self.unauthorizedGuidance(
                statusCode: statusCode,
                message: message,
                serverURL: serverURL,
                context: context
            )
        case .unreachable(let underlyingMessage):
            return Self.unreachableGuidance(
                underlyingMessage: underlyingMessage,
                serverURL: serverURL,
                context: context
            )
        case .rateLimited(let retryAfter, _):
            return Self.rateLimitedGuidance(retryAfter: retryAfter)
        case .serverError(let statusCode, let message) where statusCode == 501:
            return Self.unsupportedEndpointGuidance(message: message)
        case .serverError(let statusCode, let message):
            return ObserveErrorGuidance(
                kind: .retryableFailure,
                title: "Server error (\(statusCode))",
                message: "The Observe server returned an unexpected error. Try again shortly.",
                detail: message,
                primaryActionTitle: "Try again",
                requiresReenrollment: false,
                isRetryable: true
            )
        default:
            return nonRetryableFailureGuidance()
        }
    }

    private func nonRetryableFailureGuidance() -> ObserveErrorGuidance {
        switch self {
        case .badRequest(let statusCode, let message) where statusCode == 405:
            return Self.unsupportedEndpointGuidance(message: message)
        case .badRequest(_, let message):
            let resolvedMessage = (message?.isEmpty == false) ? message! : "The server rejected the request."
            return Self.simpleGuidance(kind: .validationFailure, title: "Request rejected", message: resolvedMessage)
        case .notFound(let message):
            return Self.notFoundGuidance(message: message)
        case .dashboardConflict, .dashboardValidationFailed, .indeterminateWriteOutcome:
            return dashboardWriteFailureGuidance()
        case .cancelled:
            return Self.simpleGuidance(
                kind: .retryableFailure,
                title: "Request cancelled",
                message: "The request was cancelled before it completed.",
                isRetryable: true
            )
        case .decodingFailed(let message):
            return Self.simpleGuidance(
                kind: .validationFailure,
                title: "Unexpected server response",
                message: "Could not read the server's response.",
                detail: message
            )
        case .mappingFailed(let mappingError):
            return Self.simpleGuidance(
                kind: .validationFailure,
                title: "Unexpected server response",
                message: "The server response was missing required fields.",
                detail: mappingError.errorDescription
            )
        default:
            return Self.simpleGuidance(
                kind: .retryableFailure,
                title: "Connection failed",
                message: "A network error interrupted the connection to the server.",
                detail: errorDescription
            )
        }
    }

    private func dashboardWriteFailureGuidance() -> ObserveErrorGuidance {
        switch self {
        case .dashboardConflict(let metadata):
            return Self.simpleGuidance(
                kind: .validationFailure,
                title: "Dashboard conflict",
                message: "A newer revision (\(metadata.currentRevision)) exists on the server.",
                detail: metadata.message
            )
        case .dashboardValidationFailed(let failure):
            let detail =
                failure.findings.isEmpty
                ? failure.message
                : failure.findings.map(\.formattedDescription).joined(separator: "\n")
            return Self.simpleGuidance(
                kind: .validationFailure,
                title: "Dashboard validation failed",
                message: failure.message ?? "The server rejected the dashboard document.",
                detail: detail
            )
        case .indeterminateWriteOutcome(let message):
            return ObserveErrorGuidance(
                kind: .retryableFailure,
                title: "Could not confirm update",
                message: "The connection was interrupted after sending your request. "
                    + "Refresh from the server to confirm whether your changes were saved before trying again.",
                detail: message.isEmpty ? nil : message,
                primaryActionTitle: "Refresh",
                requiresReenrollment: false,
                isRetryable: false
            )
        default:
            return Self.simpleGuidance(
                kind: .validationFailure,
                title: "Dashboard update failed",
                message: errorDescription ?? "The dashboard update failed."
            )
        }
    }

    private static func notFoundGuidance(message: String?) -> ObserveErrorGuidance {
        let trimmed = message?.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let detail = trimmed, !detail.isEmpty else {
            return simpleGuidance(
                kind: .validationFailure,
                title: "Endpoint not found",
                message: "The server does not expose this endpoint."
            )
        }
        let lowered = detail.lowercased()
        let isEndpointNotFound =
            lowered == "not found"
            || lowered == "404 not found"
            || lowered == "404 page not found"
            || lowered == "page not found"
            || lowered.contains("endpoint")
            || lowered.contains("route")
        if isEndpointNotFound {
            return simpleGuidance(
                kind: .validationFailure,
                title: "Endpoint not found",
                message: detail
            )
        }
        return simpleGuidance(
            kind: .validationFailure,
            title: "Not found",
            message: detail
        )
    }

    private static func unsupportedEndpointGuidance(message: String?) -> ObserveErrorGuidance {
        let resolvedMessage =
            (message?.isEmpty == false) ? message! : "The Observe server does not support this endpoint."
        return simpleGuidance(
            kind: .validationFailure,
            title: "Endpoint not supported",
            message: resolvedMessage
        )
    }

    private static func simpleGuidance(
        kind: ObserveErrorGuidanceKind,
        title: String,
        message: String,
        detail: String? = nil,
        isRetryable: Bool = false
    ) -> ObserveErrorGuidance {
        ObserveErrorGuidance(
            kind: kind,
            title: title,
            message: message,
            detail: detail,
            primaryActionTitle: "Try again",
            requiresReenrollment: false,
            isRetryable: isRetryable
        )
    }

    private static func fingerprintMismatchGuidance(
        expected: String,
        actual: String?,
        serverURL: URL?
    ) -> ObserveErrorGuidance {
        let expectedDisplay = abbreviateFingerprint(expected)
        let detail: String
        if let actual {
            detail = "Pinned: \(expectedDisplay) · Server presented: \(abbreviateFingerprint(actual))"
        } else {
            detail = "Pinned: \(expectedDisplay)"
        }
        let hostClause = serverURL.map { " for \(ObserveServerURLValidator.hostDisplay(for: $0))" } ?? ""
        return ObserveErrorGuidance(
            kind: .reenrollmentRequired(.fingerprintMismatch(expected: expected, actual: actual)),
            title: "Certificate changed — re-enrol required",
            message:
                "The TLS certificate\(hostClause) does not match the pinned fingerprint. "
                + "If the server certificate was rotated, verify it and re-enrol this device "
                + "with a fresh QR code from 'observe enroll --qr'.",
            detail: detail,
            primaryActionTitle: "Re-enrol server",
            requiresReenrollment: true,
            isRetryable: false
        )
    }

    private static func unauthorizedGuidance(
        statusCode: Int,
        message: String?,
        serverURL: URL?,
        context: ObserveErrorContext
    ) -> ObserveErrorGuidance {
        switch context {
        case .enrollmentClaim:
            return ObserveErrorGuidance(
                kind: .invalidEnrollmentCode,
                title: "Code no longer valid",
                message: "This code is no longer valid — generate a new one.",
                detail: "Run 'observe enroll --qr' again to mint a fresh single-use code.",
                primaryActionTitle: "Scan a new code",
                requiresReenrollment: false,
                isRetryable: false
            )
        case .authenticatedRequest:
            let hostClause = serverURL.map { " on \(ObserveServerURLValidator.hostDisplay(for: $0))" } ?? ""
            if statusCode == 403 {
                let detail = message?.trimmingCharacters(in: .whitespacesAndNewlines)
                return ObserveErrorGuidance(
                    kind: .validationFailure,
                    title: "Permission required",
                    message:
                        "This device does not have permission for this action\(hostClause). "
                        + "Re-enrol with updated grants if this capability was recently enabled.",
                    detail: detail?.isEmpty == false ? detail : nil,
                    primaryActionTitle: "Try again",
                    requiresReenrollment: false,
                    isRetryable: false
                )
            }
            return ObserveErrorGuidance(
                kind: .reenrollmentRequired(.tokenUnauthorized),
                title: "Device access revoked — re-enrol required",
                message:
                    "This device's token is no longer accepted\(hostClause). "
                    + "Re-enrol this device by scanning a fresh QR code from 'observe enroll --qr'.",
                detail: nil,
                primaryActionTitle: "Re-enrol server",
                requiresReenrollment: true,
                isRetryable: false
            )
        }
    }

    private static func unreachableGuidance(
        underlyingMessage: String,
        serverURL: URL?,
        context: ObserveErrorContext
    ) -> ObserveErrorGuidance {
        let hostDisplay = serverURL.map { ObserveServerURLValidator.hostDisplay(for: $0) }
        let targetLabel = hostDisplay ?? "the Observe server"
        let title = hostDisplay.map { "Could not reach \($0)" } ?? "Server unreachable"
        let causeGuidance: String
        switch context {
        case .enrollmentClaim:
            causeGuidance =
                "Could not reach \(targetLabel). Your phone may be on a different network or VPN, "
                + "or the advertised URL (--advertise-url) may not be reachable from this device."
        case .authenticatedRequest:
            causeGuidance =
                "Could not reach \(targetLabel). Check your network or VPN connection and try again."
        }
        let detail = underlyingMessage.trimmingCharacters(in: .whitespacesAndNewlines)
        return ObserveErrorGuidance(
            kind: .unreachableServer(hostDisplay: hostDisplay),
            title: title,
            message: causeGuidance,
            detail: detail.isEmpty ? nil : detail,
            primaryActionTitle: "Try again",
            requiresReenrollment: false,
            isRetryable: true
        )
    }

    private static func rateLimitedGuidance(retryAfter: TimeInterval?) -> ObserveErrorGuidance {
        let waitClause = retryAfter.map { " Wait \(Int($0.rounded(.up)))s and try again." } ?? " Try again shortly."
        return ObserveErrorGuidance(
            kind: .retryableFailure,
            title: "Too many requests",
            message: "The server rate-limited this request.\(waitClause)",
            detail: nil,
            primaryActionTitle: "Try again",
            requiresReenrollment: false,
            isRetryable: true
        )
    }

    private static func abbreviateFingerprint(_ rawFingerprint: String) -> String {
        if let parsed = CertificateFingerprint(rawValue: rawFingerprint) {
            return parsed.shortDisplay
        }
        let trimmed = rawFingerprint.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.count > 16 else {
            return trimmed
        }
        return "\(trimmed.prefix(15))…"
    }
}
