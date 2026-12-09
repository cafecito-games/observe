// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure helpers for parsing and formatting comma-separated GitHub issue label inputs.
public enum GitHubLabelParser: Sendable {
    /// Splits a comma- or newline-separated label string into trimmed, deduplicated labels.
    public static func parse(_ rawText: String) -> [String] {
        var seen: Set<String> = []
        var result: [String] = []

        for segment in rawText.components(separatedBy: CharacterSet(charactersIn: ",\n")) {
            let trimmed = segment.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else {
                continue
            }
            let dedupeKey = trimmed.lowercased()
            if seen.insert(dedupeKey).inserted {
                result.append(trimmed)
            }
        }
        return result
    }

    /// Formats an array of labels into a readable comma-separated editing string.
    public static func format(_ labels: [String]) -> String {
        labels
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .joined(separator: ", ")
    }
}

/// Shared error classification helpers for GitHub integration flows.
internal enum GitHubErrorClassifier: Sendable {
    /// Distinguishes Observe device credential/grant failures from GitHub-side permission errors.
    ///
    /// Pass `treatForbiddenAsReenrollment: true` for Observe-only write endpoints gated by
    /// `DeviceGrantGitHub` (`POST /v1/integrations/github/connect`, `DELETE .../connection`,
    /// `PUT/DELETE /v1/projects/{project}/github`) so previously enrolled devices without the
    /// `github` grant are routed to re-enrol and upgrade their grants. Keep it `false` for issue
    /// filing and read endpoints where GitHub itself can return HTTP `403` for repository permissions.
    internal static func shouldTriggerReenrollment(
        _ error: ObserveError,
        treatForbiddenAsReenrollment: Bool = false
    ) -> Bool {
        switch error {
        case .fingerprintMismatch:
            return true
        case .unauthorized(let statusCode, _):
            return statusCode == 401 || (treatForbiddenAsReenrollment && statusCode == 403)
        default:
            return false
        }
    }

    internal static func classify(_ error: any Error) -> ObserveError {
        if let observeError = error as? ObserveError {
            return observeError
        }
        if error is CancellationError {
            return .cancelled
        }
        return .transport(message: error.localizedDescription)
    }

    internal static func displayMessage(for error: ObserveError) -> String {
        switch error {
        case .badRequest(_, let message):
            if let message, !message.isEmpty {
                return message
            }
            return error.presentationGuidance().message
        case .unauthorized(let statusCode, let message) where statusCode == 403:
            if let message, !message.isEmpty {
                return message
            }
            return "This device or GitHub account does not have permission for this action."
        case .notFound(let message):
            if let message, !message.isEmpty {
                return message
            }
            return "The requested resource was not found on the Observe server."
        case .rateLimited(let retryAfter, let message):
            if let message, !message.isEmpty {
                return message
            }
            return ObserveError.rateLimited(retryAfter: retryAfter, message: nil).presentationGuidance().message
        default:
            let guidance = error.presentationGuidance()
            if let detail = guidance.detail, !detail.isEmpty {
                return detail
            }
            return guidance.message
        }
    }
}

/// Non-intrusive feedback banner rendered inside GitHub settings and filing sheets.
public struct GitHubBannerMessage: Sendable, Hashable, Identifiable {
    public enum Kind: Sendable, Hashable {
        case success
        case info
        case error
    }

    public let id: UUID
    public let kind: Kind
    public let text: String

    public init(id: UUID = UUID(), kind: Kind, text: String) {
        self.id = id
        self.kind = kind
        self.text = text
    }
}
