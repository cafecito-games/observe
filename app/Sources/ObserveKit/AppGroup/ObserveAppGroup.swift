// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

#if os(macOS)
    import Security
#endif

/// Platform-aware App Group identifier and container resolution shared by the Observe host apps
/// and the `ObserveWidgets` extension.
///
/// Apple enforces distinct App Group identifier formats across platforms:
/// - **iOS / iPadOS**: `group.games.cafecito.platform.observe` (registered in Apple Developer).
/// - **macOS**: `$(TeamIdentifierPrefix)group.games.cafecito.platform.observe` (bound to the
///   binary's signing Team ID so Developer ID and sandboxed builds resolve shared containers
///   without triggering cross-app data TCC prompts).
public enum ObserveAppGroup: Sendable {
    /// Base reverse-DNS App Group identifier used directly on iOS and suffixed onto
    /// `$(TeamIdentifierPrefix)` on macOS.
    public static let baseIdentifier = "group.games.cafecito.platform.observe"

    /// Entitlement key carrying App Group identifiers in signed Apple binaries.
    public static let entitlementKey = "com.apple.security.application-groups"

    /// Whether the active platform requires a `<TeamID>.` prefix ahead of ``baseIdentifier``.
    public static var requiresTeamIdentifierPrefix: Bool {
        #if os(macOS)
            return true
        #else
            return false
        #endif
    }

    /// Resolves the App Group identifier for the current platform and process.
    ///
    /// - Parameters:
    ///   - requiresTeamPrefix: Platform toggle defaulting to ``requiresTeamIdentifierPrefix``.
    ///   - teamID: Optional explicit 10-character Apple Developer Team ID (with or without a
    ///     trailing `.`). When omitted on macOS, the identifier is discovered from the running
    ///     binary's `com.apple.security.application-groups` entitlement or signing Team ID.
    ///   - entitledGroups: Optional injected entitlement list for deterministic unit testing.
    /// - Returns: The resolved App Group identifier, or `nil` on macOS when neither an entitled
    ///   group nor a Team ID is available (for example, an unsigned test binary).
    public static func resolvedIdentifier(
        requiresTeamPrefix: Bool = ObserveAppGroup.requiresTeamIdentifierPrefix,
        teamID: String? = nil,
        entitledGroups: [String]? = nil
    ) -> String? {
        if !requiresTeamPrefix {
            return baseIdentifier
        }

        let groups = entitledGroups ?? currentProcessEntitledAppGroups()
        let suffixedBase = ".\(baseIdentifier)"
        if let matched = groups.first(where: { group in
            let trimmed = group.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.hasSuffix(suffixedBase) && trimmed.count > suffixedBase.count
        }) {
            return matched.trimmingCharacters(in: .whitespacesAndNewlines)
        }

        if let normalizedTeam = normalizedTeamIdentifier(teamID ?? currentProcessTeamIdentifier()) {
            return "\(normalizedTeam).\(baseIdentifier)"
        }

        return nil
    }

    /// Resolves the shared App Group container directory URL using an injectable lookup seam.
    ///
    /// Returns `nil` when no valid App Group identifier can be resolved for the current process
    /// or when the system does not grant access to the container.
    public static func containerURL(
        requiresTeamPrefix: Bool = ObserveAppGroup.requiresTeamIdentifierPrefix,
        teamID: String? = nil,
        entitledGroups: [String]? = nil,
        resolver: (String) -> URL? = { identifier in
            FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: identifier)
        }
    ) -> URL? {
        guard
            let identifier = resolvedIdentifier(
                requiresTeamPrefix: requiresTeamPrefix,
                teamID: teamID,
                entitledGroups: entitledGroups
            )
        else {
            return nil
        }
        return resolver(identifier)
    }

    /// Reads the `com.apple.security.application-groups` entitlement embedded in the current
    /// signed process on macOS, returning an empty array on iOS or when unsigned.
    public static func currentProcessEntitledAppGroups() -> [String] {
        #if os(macOS)
            guard let info = currentProcessSigningInformation(),
                let entitlements = info[kSecCodeInfoEntitlementsDict as String] as? [String: Any],
                let groups = entitlements[entitlementKey] as? [String]
            else {
                return []
            }
            return groups
        #else
            return []
        #endif
    }

    /// Reads the signing Team ID embedded in the current process on macOS, returning `nil` on iOS
    /// or when unsigned.
    public static func currentProcessTeamIdentifier() -> String? {
        #if os(macOS)
            guard let info = currentProcessSigningInformation(),
                let teamID = info[kSecCodeInfoTeamIdentifier as String] as? String
            else {
                return nil
            }
            return normalizedTeamIdentifier(teamID)
        #else
            return nil
        #endif
    }

    private static func normalizedTeamIdentifier(_ rawValue: String?) -> String? {
        guard let rawValue else {
            return nil
        }
        var trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        while trimmed.hasSuffix(".") {
            trimmed.removeLast()
        }
        guard !trimmed.isEmpty,
            trimmed.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber) })
        else {
            return nil
        }
        return trimmed
    }

    #if os(macOS)
        private static func currentProcessSigningInformation() -> [String: Any]? {
            var code: SecCode?
            guard SecCodeCopySelf([], &code) == errSecSuccess, let code else {
                return nil
            }
            var staticCode: SecStaticCode?
            guard SecCodeCopyStaticCode(code, [], &staticCode) == errSecSuccess, let staticCode else {
                return nil
            }
            var infoCF: CFDictionary?
            let flags = SecCSFlags(rawValue: kSecCSSigningInformation)
            guard SecCodeCopySigningInformation(staticCode, flags, &infoCF) == errSecSuccess else {
                return nil
            }
            return infoCF as? [String: Any]
        }
    #endif
}
