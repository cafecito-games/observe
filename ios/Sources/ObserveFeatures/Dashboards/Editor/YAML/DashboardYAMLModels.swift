// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Resource limits enforced fail-closed before and during dashboard YAML parsing and emission.
public struct DashboardYAMLLimits: Sendable, Hashable {
    /// Default maximum YAML byte length (1 MiB, matching the server write payload cap).
    public static let defaultMaxBytes = 1 << 20
    /// Default maximum nesting depth for mappings and sequences.
    public static let defaultMaxDepth = 64
    /// Default maximum total YAML AST nodes visited during conversion or emission.
    public static let defaultMaxNodes = 20_000

    public static let `default` = DashboardYAMLLimits()

    public let maxBytes: Int
    public let maxDepth: Int
    public let maxNodes: Int

    public init(
        maxBytes: Int = DashboardYAMLLimits.defaultMaxBytes,
        maxDepth: Int = DashboardYAMLLimits.defaultMaxDepth,
        maxNodes: Int = DashboardYAMLLimits.defaultMaxNodes
    ) {
        self.maxBytes = max(1, maxBytes)
        self.maxDepth = max(1, maxDepth)
        self.maxNodes = max(1, maxNodes)
    }
}

/// 1-based line and column location in a YAML source document.
public struct DashboardYAMLLocation: Sendable, Hashable, CustomStringConvertible {
    public let line: Int
    public let column: Int

    public var description: String {
        "line \(line), column \(column)"
    }

    public init(line: Int, column: Int) {
        self.line = max(1, line)
        self.column = max(1, column)
    }
}

/// Machine-readable classification for a dashboard YAML parse, safety, or projection error.
public enum DashboardYAMLDiagnosticKind: String, Sendable, Hashable, CaseIterable {
    case emptyDocument = "empty_document"
    case payloadTooLarge = "payload_too_large"
    case multipleDocuments = "multiple_documents"
    case nonMappingRoot = "non_mapping_root"
    case syntaxError = "syntax_error"
    case duplicateKey = "duplicate_key"
    case nonStringKey = "non_string_key"
    case anchorOrAliasNotAllowed = "anchor_or_alias_not_allowed"
    case customTagNotAllowed = "custom_tag_not_allowed"
    case nonFiniteNumber = "non_finite_number"
    case integerOutOfRange = "integer_out_of_range"
    case unsupportedScalar = "unsupported_scalar"
    case maxDepthExceeded = "max_depth_exceeded"
    case maxNodesExceeded = "max_nodes_exceeded"
    case projectionFailed = "projection_failed"
}

/// Structured YAML diagnostic with optional 1-based location. Never contains raw pasted YAML text.
public struct DashboardYAMLDiagnostic: Error, Sendable, Hashable, LocalizedError {
    public let kind: DashboardYAMLDiagnosticKind
    public let location: DashboardYAMLLocation?
    public let message: String

    public var formattedDescription: String {
        if let location {
            return "\(location): \(message)"
        }
        return message
    }

    public var errorDescription: String? {
        formattedDescription
    }

    public init(
        kind: DashboardYAMLDiagnosticKind,
        location: DashboardYAMLLocation? = nil,
        message: String
    ) {
        self.kind = kind
        self.location = location
        self.message = message
    }
}

extension DashboardYAMLDiagnostic: CustomStringConvertible, CustomDebugStringConvertible {
    public var description: String {
        formattedDescription
    }

    public var debugDescription: String {
        let loc = location?.description ?? "none"
        return "DashboardYAMLDiagnostic(kind: \(kind.rawValue), location: \(loc), message: \(message))"
    }
}

/// Collection of one or more YAML parse, shape, safety, or projection diagnostics.
///
/// Descriptions are safe to display and log and never include raw pasted YAML content.
public struct DashboardYAMLParseError: Error, Sendable, Hashable, LocalizedError {
    public let diagnostics: [DashboardYAMLDiagnostic]

    public var primaryDiagnostic: DashboardYAMLDiagnostic? {
        diagnostics.first
    }

    public var errorDescription: String? {
        diagnostics.map(\.formattedDescription).joined(separator: "\n")
    }

    public init(diagnostics: [DashboardYAMLDiagnostic]) {
        self.diagnostics = diagnostics
    }

    public init(_ diagnostic: DashboardYAMLDiagnostic) {
        self.diagnostics = [diagnostic]
    }
}

extension DashboardYAMLParseError: CustomStringConvertible, CustomDebugStringConvertible {
    public var description: String {
        errorDescription ?? "Dashboard YAML error"
    }

    public var debugDescription: String {
        "DashboardYAMLParseError(count: \(diagnostics.count), kinds: \(diagnostics.map(\.kind.rawValue)))"
    }
}

/// Safe, bounded, lossless YAML codec for Observe dashboard documents.
///
/// Parses exactly one safe YAML mapping into ``JSONValue`` while preserving unknown fields verbatim,
/// and projects lossless in-memory JSON into deterministic two-space-indented YAML without anchors or tags.
public enum DashboardYAMLCodec: Sendable {
    /// Safely parses a single YAML mapping document into a lossless `[String: JSONValue]` dictionary.
    public static func parseToJSONObject(
        _ yamlText: String,
        limits: DashboardYAMLLimits = .default
    ) throws -> [String: JSONValue] {
        try DashboardYAMLParser.parse(yamlText, limits: limits)
    }

    /// Safely parses a single YAML mapping document and encodes it as canonical compact UTF-8 JSON.
    public static func parseToCanonicalJSON(
        _ yamlText: String,
        limits: DashboardYAMLLimits = .default
    ) throws -> Data {
        let rootObject = try DashboardYAMLParser.parse(yamlText, limits: limits)
        do {
            return try DashboardCanonicalCompiler.encodeCanonicalJSON(rootObject)
        } catch {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .projectionFailed,
                    location: nil,
                    message: "Failed to compile parsed YAML to canonical JSON: \(error.localizedDescription)"
                )
            )
        }
    }

    /// Emits a deterministic two-space-indented YAML projection from a lossless JSON object.
    public static func emitYAML(
        from object: [String: JSONValue],
        limits: DashboardYAMLLimits = .default
    ) throws -> String {
        try DashboardYAMLEmitter.emit(object, limits: limits)
    }

    /// Decodes lossless canonical or wire JSON bytes and emits a deterministic two-space-indented YAML projection.
    public static func emitYAML(
        fromJSONData data: Data,
        limits: DashboardYAMLLimits = .default
    ) throws -> String {
        guard !data.isEmpty else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .projectionFailed,
                    message: "Cannot project empty JSON document to YAML."
                )
            )
        }
        let decoded: JSONValue
        do {
            decoded = try JSONDecoder().decode(JSONValue.self, from: data)
        } catch {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .projectionFailed,
                    message: "Cannot project malformed JSON document to YAML."
                )
            )
        }
        guard case .object(let rootObject) = decoded else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .projectionFailed,
                    message: "Cannot project non-object JSON document to YAML."
                )
            )
        }
        return try DashboardYAMLEmitter.emit(rootObject, limits: limits)
    }
}
