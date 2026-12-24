// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Thread-safe holder for the client's optional bearer token so updates take effect
/// immediately without rebuilding the underlying `URLSession`.
internal final class BearerTokenStore: Sendable {
    private let tokenLock: LockedValue<String?>

    internal init(initialToken: String?) {
        self.tokenLock = LockedValue(Self.normalize(initialToken))
    }

    internal var currentToken: String? {
        tokenLock.withLock { $0 }
    }

    internal func update(_ token: String?) {
        let normalized = Self.normalize(token)
        tokenLock.withLock { state in
            state = normalized
        }
    }

    private static func normalize(_ token: String?) -> String? {
        guard let trimmed = token?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
