// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Resource bounds enforced by `DashboardMermaidParser` on untrusted Mermaid source.
public struct DashboardMermaidLimits: Sendable, Equatable, Hashable, Codable {
    public let maxSourceBytes: Int
    public let maxLines: Int
    public let maxNodes: Int
    public let maxEdges: Int
    public let maxNestingDepth: Int
    public let maxLabelBytes: Int
    public let maxIdentifierBytes: Int

    /// Default hard upper bounds matching Go `mermaid.DefaultLimits`.
    public static let `default` = DashboardMermaidLimits(
        maxSourceBytes: 32768,
        maxLines: 500,
        maxNodes: 128,
        maxEdges: 256,
        maxNestingDepth: 8,
        maxLabelBytes: 512,
        maxIdentifierBytes: 128
    )

    public init(
        maxSourceBytes: Int = 32768,
        maxLines: Int = 500,
        maxNodes: Int = 128,
        maxEdges: Int = 256,
        maxNestingDepth: Int = 8,
        maxLabelBytes: Int = 512,
        maxIdentifierBytes: Int = 128
    ) {
        self.maxSourceBytes = maxSourceBytes
        self.maxLines = maxLines
        self.maxNodes = maxNodes
        self.maxEdges = maxEdges
        self.maxNestingDepth = maxNestingDepth
        self.maxLabelBytes = maxLabelBytes
        self.maxIdentifierBytes = maxIdentifierBytes
    }

    internal func clampedToDefaults() -> DashboardMermaidLimits {
        func clamp(_ value: Int, hardMax: Int) -> Int {
            value <= 0 || value > hardMax ? hardMax : value
        }
        let defaults = Self.default
        return DashboardMermaidLimits(
            maxSourceBytes: clamp(maxSourceBytes, hardMax: defaults.maxSourceBytes),
            maxLines: clamp(maxLines, hardMax: defaults.maxLines),
            maxNodes: clamp(maxNodes, hardMax: defaults.maxNodes),
            maxEdges: clamp(maxEdges, hardMax: defaults.maxEdges),
            maxNestingDepth: clamp(maxNestingDepth, hardMax: defaults.maxNestingDepth),
            maxLabelBytes: clamp(maxLabelBytes, hardMax: defaults.maxLabelBytes),
            maxIdentifierBytes: clamp(maxIdentifierBytes, hardMax: defaults.maxIdentifierBytes)
        )
    }
}

/// Configuration options for `DashboardMermaidParser.parse(_:options:)`.
public struct DashboardMermaidOptions: Sendable, Equatable, Hashable {
    public let limits: DashboardMermaidLimits

    public static let `default` = DashboardMermaidOptions(limits: .default)

    public init(limits: DashboardMermaidLimits = .default) {
        self.limits = limits
    }
}
