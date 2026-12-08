// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Redacts bearer tokens to a short non-secret recognition prefix suitable for confirmation UI
/// and diagnostic strings without ever revealing the full credential.
public enum ObserveTokenRedactor: Sendable {
    private static let deviceTokenPrefix = "obs_dev_"

    /// Returns a safe recognition prefix for `token` (for example, `"obs_dev_8f3b…"`).
    ///
    /// Guarantees that at least half of any token remains hidden and that short tokens collapse
    /// to `"***"`.
    public static func displayPrefix(for token: String) -> String {
        let trimmed = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.count >= 12 else {
            return "***"
        }
        if trimmed.hasPrefix(deviceTokenPrefix), trimmed.count >= 24 {
            return "\(trimmed.prefix(12))…"
        }
        if trimmed.count >= 16 {
            return "\(trimmed.prefix(8))…"
        }
        return "\(trimmed.prefix(6))…"
    }

    /// Removes any occurrence of `secretToken` from `message`, replacing it with a redacted marker.
    public static func scrub(_ secretToken: String, from message: String) -> String {
        let trimmed = secretToken.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return message
        }
        return message.replacingOccurrences(of: trimmed, with: "<redacted>")
    }
}
