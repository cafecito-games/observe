// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Validation errors raised when normalizing an Observe server base URL.
public enum ObserveServerURLValidationError: Error, Sendable, Hashable, LocalizedError {
    case empty
    case malformed
    case unsupportedScheme(String)
    case insecureSchemeForPinning
    case insecureSchemeForEnrollment
    case missingHost
    case embeddedCredentialsNotAllowed
    case queryOrFragmentNotAllowed

    public var errorDescription: String? {
        switch self {
        case .empty:
            return "Server URL is required."
        case .malformed:
            return "Server URL is not a valid URL."
        case .unsupportedScheme(let scheme):
            return "Server URL scheme '\(scheme)' is not supported. Use https:// or http://."
        case .insecureSchemeForPinning:
            return "Certificate pinning requires an https:// server URL."
        case .insecureSchemeForEnrollment:
            return
                "Enrolment requires an https:// server URL. Over http the single-use code "
                + "and the device token it returns travel in cleartext."
        case .missingHost:
            return "Server URL must include a host name or IP address."
        case .embeddedCredentialsNotAllowed:
            return "Server URL must not include embedded credentials."
        case .queryOrFragmentNotAllowed:
            return "Server URL must not include a query string or fragment."
        }
    }
}

/// Strict validator and normalizer for Observe server URLs matching Go's `config.NormalizeAdvertiseURL`.
public enum ObserveServerURLValidator: Sendable {
    /// Why an `https://` URL is required, which decides the error reported for a
    /// cleartext URL.
    public enum HTTPSRequirement: Sendable, Hashable {
        /// `http://` is accepted.
        case notRequired
        /// Required because the payload pins a certificate fingerprint.
        case pinning
        /// Required because the URL will carry a device enrolment claim.
        case enrolment

        fileprivate var validationError: ObserveServerURLValidationError? {
            switch self {
            case .notRequired: return nil
            case .pinning: return .insecureSchemeForPinning
            case .enrolment: return .insecureSchemeForEnrollment
            }
        }
    }

    /// Validates and canonicalizes an Observe server URL.
    ///
    /// - Parameters:
    ///   - rawValue: Candidate server URL string.
    ///   - requireHTTPS: When `true`, rejects cleartext `http://` URLs.
    /// - Returns: Canonical `URL` with lowercase scheme/host and trailing path slashes removed.
    public static func normalize(_ rawValue: String, requireHTTPS: Bool = false) throws -> URL {
        try normalize(rawValue, httpsRequirement: requireHTTPS ? .pinning : .notRequired)
    }

    /// Validates and canonicalizes an Observe server URL.
    ///
    /// - Parameters:
    ///   - rawValue: Candidate server URL string.
    ///   - httpsRequirement: Whether and why `https://` is required.
    /// - Returns: Canonical `URL` with lowercase scheme/host and trailing path slashes removed.
    public static func normalize(_ rawValue: String, httpsRequirement: HTTPSRequirement) throws -> URL {
        let trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw ObserveServerURLValidationError.empty
        }
        guard !trimmed.contains("?"), !trimmed.contains("#") else {
            throw ObserveServerURLValidationError.queryOrFragmentNotAllowed
        }
        guard !containsControlCharacters(trimmed), var components = URLComponents(string: trimmed) else {
            throw ObserveServerURLValidationError.malformed
        }

        let scheme = try validateScheme(components.scheme, httpsRequirement: httpsRequirement)
        let host = try validateComponents(components)
        components.scheme = scheme
        components.host = host
        components.percentEncodedPath = trimTrailingSlashes(components.percentEncodedPath)

        guard let normalizedURL = components.url else {
            throw ObserveServerURLValidationError.malformed
        }
        return normalizedURL
    }

    private static func validateScheme(_ rawScheme: String?, httpsRequirement: HTTPSRequirement) throws -> String {
        guard let rawScheme, !rawScheme.isEmpty else {
            throw ObserveServerURLValidationError.malformed
        }
        let scheme = rawScheme.lowercased()
        switch scheme {
        case "https":
            return scheme
        case "http":
            if let error = httpsRequirement.validationError {
                throw error
            }
            return scheme
        default:
            throw ObserveServerURLValidationError.unsupportedScheme(rawScheme)
        }
    }

    private static func validateComponents(_ components: URLComponents) throws -> String {
        guard components.user == nil, components.password == nil else {
            throw ObserveServerURLValidationError.embeddedCredentialsNotAllowed
        }
        guard let rawHost = components.host, !rawHost.isEmpty else {
            throw ObserveServerURLValidationError.missingHost
        }
        guard components.query == nil, components.fragment == nil else {
            throw ObserveServerURLValidationError.queryOrFragmentNotAllowed
        }
        return rawHost.lowercased()
    }

    private static func containsControlCharacters(_ value: String) -> Bool {
        value.unicodeScalars.contains { CharacterSet.controlCharacters.contains($0) }
    }

    /// Formats a server URL's `host[:port]` for compact display badges and error messages.
    public static func hostDisplay(for url: URL) -> String {
        guard let host = url.host, !host.isEmpty else {
            return url.absoluteString
        }
        let formattedHost = host.contains(":") ? "[\(host)]" : host
        if let port = url.port {
            return "\(formattedHost):\(port)"
        }
        return formattedHost
    }

    private static func trimTrailingSlashes(_ path: String) -> String {
        var result = path
        while result.hasSuffix("/") {
            result.removeLast()
        }
        return result
    }
}

/// Typed errors raised when parsing an Observe enrolment QR payload.
public enum EnrollmentQRPayloadError: Error, Sendable, Hashable, LocalizedError {
    case emptyPayload
    case foreignPayload
    case malformedPayload(reason: String)
    case missingServerURL
    case invalidServerURL(ObserveServerURLValidationError)
    case missingCode
    case invalidCode(reason: String)
    case invalidFingerprint(reason: String)
    case invalidLabel(reason: String)

    public var errorDescription: String? {
        switch self {
        case .emptyPayload:
            return "QR code is empty."
        case .foreignPayload:
            return "This QR code is not an Observe enrolment code. Run 'observe enroll --qr' and scan again."
        case .malformedPayload(let reason):
            return "Malformed Observe enrolment QR code: \(reason)"
        case .missingServerURL:
            return "Observe enrolment QR code is missing the server URL."
        case .invalidServerURL(let validationError):
            return validationError.errorDescription ?? "Observe enrolment QR code contains an invalid server URL."
        case .missingCode:
            return "Observe enrolment QR code is missing the single-use claim code."
        case .invalidCode(let reason):
            return "Observe enrolment QR code contains an invalid claim code: \(reason)"
        case .invalidFingerprint(let reason):
            return "Observe enrolment QR code contains an invalid certificate fingerprint: \(reason)"
        case .invalidLabel(let reason):
            return "Observe enrolment QR code contains an invalid server label: \(reason)"
        }
    }
}

/// Strict, validated representation of the QR payload emitted by `observe enroll --qr`.
///
/// Format produced by `cmd/observe/enroll.go`:
/// `observe://enroll?url=<advertised_url>&code=<single_use_code>[&fp=<sha256:hex>][&label=<name>|&profile=<name>]`
///
/// The single-use `code` is intentionally redacted from `description` and `debugDescription`.
public struct EnrollmentQRPayload: Sendable, Hashable, CustomStringConvertible, CustomDebugStringConvertible {
    private static let allowedQueryKeys: Set<String> = ["url", "code", "fp", "label", "profile"]

    public let serverURL: URL
    public let code: String
    public let pinnedFingerprint: CertificateFingerprint?
    public let label: String?

    /// Compact `host[:port]` display label derived from `serverURL`.
    public var hostDisplay: String {
        ObserveServerURLValidator.hostDisplay(for: serverURL)
    }

    /// Suggested human-readable profile name preferring an explicit QR label over `hostDisplay`.
    public var suggestedProfileName: String {
        if let label, !label.isEmpty {
            return label
        }
        return hostDisplay
    }

    public var description: String {
        let fingerprintSummary = pinnedFingerprint?.shortDisplay ?? "none"
        let labelSummary = label ?? "none"
        return
            "EnrollmentQRPayload(serverURL: \(serverURL.absoluteString), code: <redacted>, "
            + "pinnedFingerprint: \(fingerprintSummary), label: \(labelSummary))"
    }

    public var debugDescription: String {
        description
    }

    public init(
        serverURL: URL,
        code: String,
        pinnedFingerprint: CertificateFingerprint? = nil,
        label: String? = nil
    ) {
        self.serverURL = serverURL
        self.code = code
        self.pinnedFingerprint = pinnedFingerprint
        self.label = label
    }

    /// Strictly parses an Observe enrolment QR string, rejecting foreign, malformed,
    /// incomplete, insecure, or unrecognized payloads without partial acceptance.
    public static func parse(_ rawPayload: String) throws -> EnrollmentQRPayload {
        let trimmed = rawPayload.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw EnrollmentQRPayloadError.emptyPayload
        }
        guard !trimmed.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
            throw EnrollmentQRPayloadError.malformedPayload(reason: "control characters are not allowed.")
        }
        guard let components = URLComponents(string: trimmed) else {
            throw EnrollmentQRPayloadError.foreignPayload
        }
        guard components.scheme?.lowercased() == "observe",
            components.host?.lowercased() == "enroll"
        else {
            throw EnrollmentQRPayloadError.foreignPayload
        }
        guard components.user == nil,
            components.password == nil,
            components.port == nil,
            components.fragment == nil
        else {
            throw EnrollmentQRPayloadError.malformedPayload(
                reason: "unexpected user info, port, or fragment in enrolment URI."
            )
        }
        guard components.path.isEmpty || components.path == "/" else {
            throw EnrollmentQRPayloadError.malformedPayload(reason: "unexpected path '\(components.path)'.")
        }

        let queryValues = try parseStrictQueryItems(components.queryItems)

        guard let rawServerURL = queryValues["url"] else {
            throw EnrollmentQRPayloadError.missingServerURL
        }
        guard let rawCode = queryValues["code"] else {
            throw EnrollmentQRPayloadError.missingCode
        }

        let pinnedFingerprint = try parseOptionalFingerprint(queryValues["fp"])
        // HTTPS is required for every enrolment payload, not only pinned ones:
        // the claim carries the single-use code and returns a long-lived device
        // bearer token, so an on-path observer of an http claim learns both and
        // an active attacker can race the claim.
        let normalizedServerURL = try parseServerURL(
            rawServerURL,
            httpsRequirement: pinnedFingerprint != nil ? .pinning : .enrolment
        )
        let validatedCode = try validateClaimCode(rawCode)
        let validatedLabel = try parseOptionalLabel(
            labelValue: queryValues["label"],
            profileValue: queryValues["profile"]
        )

        return EnrollmentQRPayload(
            serverURL: normalizedServerURL,
            code: validatedCode,
            pinnedFingerprint: pinnedFingerprint,
            label: validatedLabel
        )
    }

    private static func parseStrictQueryItems(_ queryItems: [URLQueryItem]?) throws -> [String: String] {
        guard let queryItems, !queryItems.isEmpty else {
            throw EnrollmentQRPayloadError.missingServerURL
        }

        var values: [String: String] = [:]
        for item in queryItems {
            let key = item.name.lowercased()
            guard allowedQueryKeys.contains(key) else {
                throw EnrollmentQRPayloadError.malformedPayload(reason: "unrecognized parameter '\(item.name)'.")
            }
            guard values[key] == nil else {
                throw EnrollmentQRPayloadError.malformedPayload(reason: "duplicate parameter '\(key)'.")
            }
            guard let value = item.value else {
                throw EnrollmentQRPayloadError.malformedPayload(reason: "parameter '\(key)' is missing a value.")
            }
            values[key] = value
        }
        return values
    }

    private static func parseServerURL(
        _ rawServerURL: String,
        httpsRequirement: ObserveServerURLValidator.HTTPSRequirement
    ) throws -> URL {
        do {
            return try ObserveServerURLValidator.normalize(rawServerURL, httpsRequirement: httpsRequirement)
        } catch let error as ObserveServerURLValidationError {
            if case .empty = error {
                throw EnrollmentQRPayloadError.missingServerURL
            }
            throw EnrollmentQRPayloadError.invalidServerURL(error)
        }
    }

    private static func parseOptionalFingerprint(_ rawFingerprint: String?) throws -> CertificateFingerprint? {
        guard let rawFingerprint else {
            return nil
        }
        let trimmed = rawFingerprint.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw EnrollmentQRPayloadError.invalidFingerprint(reason: "fingerprint parameter must not be empty.")
        }
        guard let parsed = CertificateFingerprint(rawValue: trimmed) else {
            throw EnrollmentQRPayloadError.invalidFingerprint(
                reason: "expected a SHA-256 hex digest (sha256:<64 hex characters>)."
            )
        }
        return parsed
    }

    private static func validateClaimCode(_ rawCode: String) throws -> String {
        let trimmed = rawCode.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw EnrollmentQRPayloadError.missingCode
        }
        let containsWhitespaceOrControl = trimmed.unicodeScalars.contains { scalar in
            CharacterSet.whitespacesAndNewlines.contains(scalar)
                || CharacterSet.controlCharacters.contains(scalar)
        }
        guard !containsWhitespaceOrControl else {
            throw EnrollmentQRPayloadError.invalidCode(reason: "claim code must not contain whitespace.")
        }
        return trimmed
    }

    private static func parseOptionalLabel(
        labelValue: String?,
        profileValue: String?
    ) throws -> String? {
        if labelValue != nil, profileValue != nil {
            throw EnrollmentQRPayloadError.malformedPayload(
                reason: "payload must not specify both 'label' and 'profile'."
            )
        }
        guard let rawLabel = labelValue ?? profileValue else {
            return nil
        }
        let trimmed = rawLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw EnrollmentQRPayloadError.invalidLabel(reason: "label must not be empty.")
        }
        guard !trimmed.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
            throw EnrollmentQRPayloadError.invalidLabel(reason: "label must not contain control characters.")
        }
        return trimmed
    }
}
