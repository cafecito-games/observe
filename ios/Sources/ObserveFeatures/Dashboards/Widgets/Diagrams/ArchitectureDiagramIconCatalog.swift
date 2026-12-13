// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Pure local icon glyph resolved for an architecture group or service with zero network access.
public enum ArchitectureDiagramIconGlyph: Sendable, Equatable, Hashable {
    /// Local Apple SF Symbol name rendered via `Image(systemName:)`.
    case symbol(String)
    /// Sanitized local text badge rendered from `service id "text"[Label]`.
    case text(String)
    /// Explicitly blank or omitted icon.
    case none
}

/// Pure local lookup catalog mapping Mermaid architecture icon identifiers and custom text icons
/// to Apple SF Symbols or local text badges without constructing URLs or making network requests.
public enum ArchitectureDiagramIconCatalog: Sendable {
    public static let fallbackSymbol = "cube.fill"
    public static let invalidSymbol = "questionmark.square.dashed"

    private static let builtInSymbols: [String: String?] = [
        "cloud": "cloud.fill",
        "database": "cylinder.split.1x2.fill",
        "disk": "internaldrive.fill",
        "internet": "globe",
        "server": "server.rack",
        "unknown": "questionmark.square.dashed",
        "blank": nil,
    ]

    private static let packAliasGroups: [(keywords: Set<String>, symbol: String)] = [
        (["postgres", "postgresql", "mysql", "sqlite", "db", "rds", "database"], "cylinder.split.1x2.fill"),
        (["redis", "cache", "memcached"], "bolt.horizontal.circle.fill"),
        (["kafka", "queue", "sqs", "nats", "rabbitmq"], "tray.full.fill"),
        (["nginx", "envoy", "gateway", "lb", "proxy"], "arrow.triangle.branch"),
        (["cdn", "dns", "edge", "globe"], "network"),
        (["docker", "k8s", "kubernetes", "worker", "compute", "cpu"], "cpu.fill"),
        (["s3", "bucket", "storage", "blob"], "externaldrive.fill"),
        (["auth", "lock", "shield", "vault"], "lock.shield.fill"),
        (["mobile", "ios", "client", "user"], "iphone"),
        (["server"], "server.rack"),
        (["cloud", "vpc"], "cloud.fill"),
        (["disk"], "internaldrive.fill"),
    ]

    private static let forbiddenSchemes = ["http:", "https:", "file:", "data:", "javascript:"]

    /// Resolves a local glyph from a service or group's `icon` identifier and optional `iconText`.
    public static func resolve(icon: String, iconText: String = "") -> ArchitectureDiagramIconGlyph {
        let trimmedText = iconText.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedText.isEmpty {
            return resolveTextIcon(trimmedText)
        }
        let trimmedIcon = icon.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedIcon.isEmpty {
            return .none
        }
        guard let symbol = symbolName(for: trimmedIcon) else {
            return .none
        }
        return .symbol(symbol)
    }

    /// Resolves an SF Symbol name for a Mermaid architecture icon identifier, returning `nil` for
    /// `blank` (or empty) and `questionmark.square.dashed` for rejected URL/path strings.
    public static func symbolName(for rawIcon: String) -> String? {
        let trimmed = rawIcon.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            return nil
        }
        let lowercased = trimmed.lowercased()
        if containsUnsafeResourceReference(lowercased) {
            return invalidSymbol
        }
        if let builtIn = builtInSymbols[lowercased] {
            return builtIn
        }
        return resolvePackAlias(lowercased) ?? fallbackSymbol
    }

    /// Reports whether `rawValue` contains a URL scheme or path traversal sequence rejected
    /// locally as defense-in-depth against external resource references.
    public static func containsUnsafeResourceReference(_ rawValue: String) -> Bool {
        let lowercased = rawValue.lowercased()
        let forbiddenTokens = ["://", "/", "\\", ".."]
        if forbiddenTokens.contains(where: { lowercased.contains($0) }) {
            return true
        }
        return forbiddenSchemes.contains { lowercased.hasPrefix($0) }
    }

    private static func resolveTextIcon(_ rawText: String) -> ArchitectureDiagramIconGlyph {
        if containsUnsafeResourceReference(rawText) {
            return .symbol(invalidSymbol)
        }
        let sanitized = String(
            rawText.unicodeScalars.filter { scalar in
                !CharacterSet.controlCharacters.contains(scalar)
            }
        ).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !sanitized.isEmpty else {
            return .none
        }
        let capped = String(sanitized.prefix(6))
        return .text(capped)
    }

    private static func resolvePackAlias(_ lowercasedIcon: String) -> String? {
        let suffix: String
        if let colonIndex = lowercasedIcon.lastIndex(of: ":") {
            suffix = String(lowercasedIcon[lowercasedIcon.index(after: colonIndex)...])
        } else {
            suffix = lowercasedIcon
        }
        guard !suffix.isEmpty else { return nil }

        let tokens = Set(
            suffix.split(whereSeparator: { !$0.isLetter && !$0.isNumber }).map(String.init)
        )
        for group in packAliasGroups {
            if !tokens.isDisjoint(with: group.keywords) {
                return group.symbol
            }
            if group.keywords.contains(where: { keyword in
                keyword.count >= 3 && suffix.contains(keyword)
            }) {
                return group.symbol
            }
        }
        return nil
    }
}
