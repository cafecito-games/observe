// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Secret device credentials stored per enrolled server profile in the Keychain.
///
/// The full bearer `token` is strictly redacted from `description` and `debugDescription`.
public struct ServerCredentials: Sendable, Hashable, CustomStringConvertible, CustomDebugStringConvertible {
    public let token: String
    public let pinnedFingerprint: CertificateFingerprint?

    /// Non-secret recognition prefix suitable for confirmation screens and logs.
    public var tokenPrefix: String {
        ObserveTokenRedactor.displayPrefix(for: token)
    }

    public var description: String {
        let fingerprintSummary = pinnedFingerprint?.shortDisplay ?? "none"
        return "ServerCredentials(token: \(tokenPrefix), pinnedFingerprint: \(fingerprintSummary))"
    }

    public var debugDescription: String {
        description
    }

    public init(token: String, pinnedFingerprint: CertificateFingerprint?) {
        self.token = token
        self.pinnedFingerprint = pinnedFingerprint
    }
}

/// Errors thrown while saving, loading, or deleting server credentials.
///
/// Error descriptions never include bearer token material.
public enum CredentialStoreError: Error, Sendable, Hashable, LocalizedError {
    case invalidProfileID
    case invalidToken
    case encodingFailed
    case decodingFailed
    case keychainFailure(status: Int32)

    public var errorDescription: String? {
        switch self {
        case .invalidProfileID:
            return "Server profile identifier must not be empty."
        case .invalidToken:
            return "Device bearer token must not be empty."
        case .encodingFailed:
            return "Failed to encode device credentials for secure storage."
        case .decodingFailed:
            return "Stored device credentials are corrupted and could not be read."
        case .keychainFailure(let status):
            return "Keychain operation failed with status \(status)."
        }
    }
}

/// Secure storage abstraction for per-server bearer tokens and pinned certificate fingerprints.
public protocol CredentialStore: Sendable {
    func saveCredentials(_ credentials: ServerCredentials, forProfileID profileID: String) throws
    func loadCredentials(forProfileID profileID: String) throws -> ServerCredentials?
    func deleteCredentials(forProfileID profileID: String) throws
}
