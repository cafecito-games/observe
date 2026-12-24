// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Stable machine-readable diagnostic kind matching Go `mermaid.DiagnosticKind`.
public enum DashboardMermaidDiagnosticKind: String, Sendable, Hashable, CaseIterable, Codable {
    case empty
    case invalidUTF8 = "invalid_utf8"
    case forbiddenControlChar = "forbidden_control_char"
    case sourceTooLarge = "source_too_large"
    case tooManyLines = "too_many_lines"
    case tooManyNodes = "too_many_nodes"
    case tooManyEdges = "too_many_edges"
    case maxDepthExceeded = "max_depth_exceeded"
    case labelTooLong = "label_too_long"
    case identifierTooLong = "identifier_too_long"
    case forbiddenDirective = "forbidden_directive"
    case forbiddenFrontmatter = "forbidden_frontmatter"
    case forbiddenHTML = "forbidden_html"
    case forbiddenInteraction = "forbidden_interaction"
    case forbiddenExternalResource = "forbidden_external_resource"
    case unsupportedSyntax = "unsupported_syntax"
    case unsupportedFeature = "unsupported_feature"
    case syntaxError = "syntax_error"
    case unclosedBlock = "unclosed_block"
    case unclosedString = "unclosed_string"
    case unknownShape = "unknown_shape"
    case invalidDirection = "invalid_direction"
    case invalidPort = "invalid_port"
    case unknownReference = "unknown_reference"
    case duplicateTargetID = "duplicate_target_id"
    case invalidObserveID = "invalid_observe_id"
    case danglingObserveID = "dangling_observe_id"
    case misplacedObserveID = "misplaced_observe_id"
}

/// Structured diagnostic thrown on fail-closed Mermaid parse, security, or resource-limit failures.
public struct DashboardMermaidDiagnostic: Error, Sendable, Hashable, LocalizedError {
    public let kind: DashboardMermaidDiagnosticKind
    public let message: String
    public let span: DashboardMermaidSpan
    public let token: String

    public var errorDescription: String? {
        if span.startOffset == DashboardMermaidSpan.noPosition {
            return "\(kind.rawValue): \(message)"
        }
        return "\(kind.rawValue) at line \(span.startLine), column \(span.startColumn): \(message)"
    }

    public init(
        kind: DashboardMermaidDiagnosticKind,
        message: String,
        span: DashboardMermaidSpan = .noSpan,
        token: String = ""
    ) {
        self.kind = kind
        self.message = message
        self.span = span
        self.token = token
    }

    /// Safely resolves this diagnostic's span to a `Character`-aligned range in `text`.
    public func stringRange(in text: String) -> Range<String.Index>? {
        span.stringRange(in: text)
    }
}
