// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Yams

/// Fail-closed YAML-to-``JSONValue`` parser backed by libyaml via Yams.
///
/// Enforces single mapping document, bounded size/depth/nodes, zero anchors/aliases/custom tags,
/// duplicate-key and non-string-key rejection at every depth, and strict JSON-representable
/// YAML 1.2 Core Schema scalar conversion without leaking raw pasted YAML in diagnostics.
internal enum DashboardYAMLParser: Sendable {
    internal static func parse(
        _ yamlText: String,
        limits: DashboardYAMLLimits = .default
    ) throws -> [String: JSONValue] {
        try DashboardYAMLPreScanner.validate(yamlText, limits: limits)

        let parser: Yams.Parser
        let rootNode: Yams.Node?
        do {
            parser = try Yams.Parser(yaml: yamlText, resolver: .basic)
            rootNode = try parser.singleRoot()
        } catch let yamlError as YamlError {
            throw DashboardYAMLParseError(mapYamlError(yamlError))
        } catch {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .syntaxError,
                    location: nil,
                    message: "Malformed YAML syntax."
                )
            )
        }

        // Keep `parser` strongly alive across the entire node walk so weak `Node.anchor` references
        // remain observable as defense-in-depth behind `DashboardYAMLPreScanner`.
        return try withExtendedLifetime(parser) {
            guard let rootNode else {
                throw DashboardYAMLParseError(
                    DashboardYAMLDiagnostic(
                        kind: .emptyDocument,
                        location: DashboardYAMLLocation(line: 1, column: 1),
                        message: "Dashboard YAML document is empty."
                    )
                )
            }
            var converter = NodeConverter(limits: limits)
            return try converter.convertRoot(rootNode)
        }
    }

    private static func mapYamlError(_ error: YamlError) -> DashboardYAMLDiagnostic {
        switch error {
        case .duplicatedKeysInMapping(let duplicates, let context):
            let formatted = duplicates.sorted().map { "'\($0)'" }.joined(separator: ", ")
            let suffix = formatted.isEmpty ? "" : ": \(formatted)"
            return DashboardYAMLDiagnostic(
                kind: .duplicateKey,
                location: location(from: context.mark),
                message: "Duplicate mapping key\(suffix)."
            )
        case .composer(_, let problem, let mark, _):
            return mapComposerError(problem: problem, mark: mark)
        case .scanner(_, let problem, let mark, _),
            .parser(_, let problem, let mark, _):
            return DashboardYAMLDiagnostic(
                kind: .syntaxError,
                location: location(from: mark),
                message: "YAML syntax error: \(problem)."
            )
        case .reader(let problem, _, _, _):
            return DashboardYAMLDiagnostic(
                kind: .syntaxError,
                location: DashboardYAMLLocation(line: 1, column: 1),
                message: "YAML reader error: \(problem)."
            )
        case .memory:
            return DashboardYAMLDiagnostic(
                kind: .payloadTooLarge,
                location: nil,
                message: "YAML parser exhausted available memory."
            )
        case .dataCouldNotBeDecoded:
            return DashboardYAMLDiagnostic(
                kind: .syntaxError,
                location: DashboardYAMLLocation(line: 1, column: 1),
                message: "YAML input could not be decoded as UTF-8."
            )
        case .no, .writer, .emitter, .representer:
            return DashboardYAMLDiagnostic(kind: .syntaxError, location: nil, message: "YAML parsing failed.")
        }
    }

    private static func mapComposerError(problem: String, mark: Yams.Mark) -> DashboardYAMLDiagnostic {
        let lowered = problem.lowercased()
        if lowered.contains("another document") {
            return DashboardYAMLDiagnostic(
                kind: .multipleDocuments,
                location: location(from: mark),
                message: "Multiple YAML documents are not supported."
            )
        }
        if lowered.contains("alias") {
            return DashboardYAMLDiagnostic(
                kind: .anchorOrAliasNotAllowed,
                location: location(from: mark),
                message: "YAML aliases (*) are not allowed."
            )
        }
        return DashboardYAMLDiagnostic(
            kind: .syntaxError,
            location: location(from: mark),
            message: "YAML syntax error: \(problem)."
        )
    }

    private static func location(from mark: Yams.Mark?) -> DashboardYAMLLocation? {
        guard let mark, mark.line > 0 else {
            return nil
        }
        return DashboardYAMLLocation(line: mark.line, column: max(1, mark.column))
    }
}

private struct NodeConverter {
    let limits: DashboardYAMLLimits
    var visitedNodes: Int = 0

    mutating func convertRoot(_ rootNode: Yams.Node) throws -> [String: JSONValue] {
        try rejectAnchorOrAlias(rootNode)
        switch rootNode {
        case .mapping(let mapping):
            try validateMappingTag(mapping.tag, mark: mapping.mark)
            return try convertMapping(mapping, depth: 1)
        case .scalar(let scalar):
            try validateScalarTag(scalar)
            if scalar.style == .plain, DashboardYAMLScalarResolver.isNullLiteral(scalar.string) {
                throw DashboardYAMLParseError(
                    DashboardYAMLDiagnostic(
                        kind: .emptyDocument,
                        location: location(from: scalar.mark),
                        message: "Dashboard YAML document is empty."
                    )
                )
            }
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .nonMappingRoot,
                    location: location(from: scalar.mark),
                    message: "Dashboard YAML document must be a mapping at the root."
                )
            )
        case .sequence(let sequence):
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .nonMappingRoot,
                    location: location(from: sequence.mark),
                    message: "Dashboard YAML document must be a mapping at the root."
                )
            )
        case .alias(let alias):
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .anchorOrAliasNotAllowed,
                    location: location(from: alias.mark),
                    message: "YAML aliases (*) are not allowed."
                )
            )
        }
    }

    private mutating func convertNode(_ node: Yams.Node, depth: Int) throws -> JSONValue {
        try recordNodeVisit(depth: depth, mark: node.mark)
        try rejectAnchorOrAlias(node)

        switch node {
        case .mapping(let mapping):
            try validateMappingTag(mapping.tag, mark: mapping.mark)
            return .object(try convertMapping(mapping, depth: depth))
        case .sequence(let sequence):
            try validateSequenceTag(sequence.tag, mark: sequence.mark)
            return .array(try convertSequence(sequence, depth: depth))
        case .scalar(let scalar):
            try validateScalarTag(scalar)
            return try convertScalarValue(scalar)
        case .alias(let alias):
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .anchorOrAliasNotAllowed,
                    location: location(from: alias.mark),
                    message: "YAML aliases (*) are not allowed."
                )
            )
        }
    }

    private mutating func convertMapping(_ mapping: Yams.Node.Mapping, depth: Int) throws -> [String: JSONValue] {
        if depth == 1 {
            try recordNodeVisit(depth: depth, mark: mapping.mark)
        }

        var result: [String: JSONValue] = [:]
        result.reserveCapacity(mapping.count)
        var seenLocations: [String: DashboardYAMLLocation?] = [:]
        seenLocations.reserveCapacity(mapping.count)

        for (keyNode, valueNode) in mapping {
            let key = try convertMappingKey(keyNode, depth: depth + 1)
            if let existingLocation = seenLocations[key] {
                let firstDetail = existingLocation.map { " (already defined at \($0))" } ?? ""
                throw DashboardYAMLParseError(
                    DashboardYAMLDiagnostic(
                        kind: .duplicateKey,
                        location: location(from: keyNode.mark),
                        message: "Duplicate mapping key '\(key)'\(firstDetail)."
                    )
                )
            }
            seenLocations[key] = location(from: keyNode.mark)
            result[key] = try convertNode(valueNode, depth: depth + 1)
        }
        return result
    }

    private mutating func convertSequence(_ sequence: Yams.Node.Sequence, depth: Int) throws -> [JSONValue] {
        var elements: [JSONValue] = []
        elements.reserveCapacity(sequence.count)
        for elementNode in sequence {
            elements.append(try convertNode(elementNode, depth: depth + 1))
        }
        return elements
    }

    private mutating func convertMappingKey(_ keyNode: Yams.Node, depth: Int) throws -> String {
        try recordNodeVisit(depth: depth, mark: keyNode.mark)
        try rejectAnchorOrAlias(keyNode)

        guard case .scalar(let scalar) = keyNode else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .nonStringKey,
                    location: location(from: keyNode.mark),
                    message: "Mapping keys must be strings; complex keys are not allowed."
                )
            )
        }
        try validateScalarTag(scalar)

        if scalar.style != .plain {
            return scalar.string
        }

        if scalar.string == "<<" {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .unsupportedScalar,
                    location: location(from: scalar.mark),
                    message: "YAML merge keys (<<) are not allowed."
                )
            )
        }

        let resolved = try DashboardYAMLScalarResolver.resolvePlainScalar(
            scalar.string,
            location: location(from: scalar.mark)
        )
        guard case .string(let keyString) = resolved else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .nonStringKey,
                    location: location(from: scalar.mark),
                    message: "Mapping keys must be strings; quote non-string literals to use them as keys."
                )
            )
        }
        return keyString
    }

    private func convertScalarValue(_ scalar: Yams.Node.Scalar) throws -> JSONValue {
        if scalar.style != .plain {
            return .string(scalar.string)
        }
        return try DashboardYAMLScalarResolver.resolvePlainScalar(
            scalar.string,
            location: location(from: scalar.mark)
        )
    }

    private mutating func recordNodeVisit(depth: Int, mark: Yams.Mark?) throws {
        guard depth <= limits.maxDepth else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .maxDepthExceeded,
                    location: location(from: mark),
                    message: "YAML nesting depth exceeds maximum allowed depth of \(limits.maxDepth)."
                )
            )
        }
        visitedNodes += 1
        guard visitedNodes <= limits.maxNodes else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .maxNodesExceeded,
                    location: location(from: mark),
                    message: "YAML document exceeds maximum allowed node count of \(limits.maxNodes)."
                )
            )
        }
    }

    private func rejectAnchorOrAlias(_ node: Yams.Node) throws {
        if case .alias(let alias) = node {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .anchorOrAliasNotAllowed,
                    location: location(from: alias.mark),
                    message: "YAML aliases (*) are not allowed."
                )
            )
        }
        if node.anchor != nil {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .anchorOrAliasNotAllowed,
                    location: location(from: node.mark),
                    message: "YAML anchors (&) are not allowed."
                )
            )
        }
    }

    private func validateMappingTag(_ tag: Yams.Tag, mark: Yams.Mark?) throws {
        let rawTag = tag.rawValue
        guard rawTag.isEmpty || rawTag == Yams.Tag.Name.map.rawValue else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .customTagNotAllowed,
                    location: location(from: mark),
                    message: "Explicit YAML tags are not allowed."
                )
            )
        }
    }

    private func validateSequenceTag(_ tag: Yams.Tag, mark: Yams.Mark?) throws {
        let rawTag = tag.rawValue
        guard rawTag.isEmpty || rawTag == Yams.Tag.Name.seq.rawValue else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .customTagNotAllowed,
                    location: location(from: mark),
                    message: "Explicit YAML tags are not allowed."
                )
            )
        }
    }

    private func validateScalarTag(_ scalar: Yams.Node.Scalar) throws {
        // Explicit `!` tags are rejected upfront by `DashboardYAMLPreScanner`; under `Resolver.basic`,
        // Yams mutates implicit scalar tags to `.str` when hashing mapping keys in `checkDuplicates`.
        let rawTag = scalar.tag.rawValue
        guard rawTag.isEmpty || rawTag == Yams.Tag.Name.str.rawValue else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .customTagNotAllowed,
                    location: location(from: scalar.mark),
                    message: "Explicit YAML tags are not allowed."
                )
            )
        }
    }

    private func location(from mark: Yams.Mark?) -> DashboardYAMLLocation? {
        guard let mark, mark.line > 0 else {
            return nil
        }
        return DashboardYAMLLocation(line: mark.line, column: max(1, mark.column))
    }
}
