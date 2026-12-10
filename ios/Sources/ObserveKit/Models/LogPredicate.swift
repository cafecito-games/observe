// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Canonical promoted structured log dimensions indexed directly by Observe.
public enum LogPromotedField: String, Sendable, Hashable, CaseIterable, Comparable, Codable {
    case service = "service"
    case environment = "environment"
    case serverID = "server_id"
    case release = "release"
    case traceID = "trace_id"

    /// Promoted fields surfaced by contextual facet discovery (`GET /v1/logs/facets`).
    public static let discoverableFields: [LogPromotedField] = [
        .service,
        .environment,
        .serverID,
        .release,
    ]

    /// Deterministic sort rank matching Observe's server-side canonical ordering.
    public var sortOrder: Int {
        switch self {
        case .service:
            return 0
        case .environment:
            return 1
        case .serverID:
            return 2
        case .release:
            return 3
        case .traceID:
            return 4
        }
    }

    /// Human-readable title for section rows and VoiceOver announcements.
    public var displayTitle: String {
        switch self {
        case .service:
            return "service"
        case .environment:
            return "environment"
        case .serverID:
            return "server_id"
        case .release:
            return "release"
        case .traceID:
            return "trace_id"
        }
    }

    /// Spoken VoiceOver field name.
    public var accessibleName: String {
        switch self {
        case .service:
            return "service"
        case .environment:
            return "environment"
        case .serverID:
            return "server ID"
        case .release:
            return "release"
        case .traceID:
            return "trace ID"
        }
    }

    public static func < (lhs: LogPromotedField, rhs: LogPromotedField) -> Bool {
        lhs.sortOrder < rhs.sortOrder
    }
}

/// Identifies whether a log facet or predicate targets a promoted column or a custom attribute.
public enum LogFacetFieldKind: String, Sendable, Hashable, CaseIterable, Codable {
    case promoted
    case attribute
}

/// Canonical identity of a filterable log field (promoted dimension or `attr.<key>` attribute).
public enum LogPredicateField: Sendable, Hashable, Comparable, Codable {
    case promoted(LogPromotedField)
    case attribute(String)

    public static let attributePrefix = "attr."

    /// Canonical wire identifier matching Observe's server contract (`service`, `environment`,
    /// `server_id`, `release`, `trace_id`, or `attr.<key>`).
    public var canonicalKey: String {
        switch self {
        case .promoted(let promoted):
            return promoted.rawValue
        case .attribute(let key):
            return "\(Self.attributePrefix)\(key)"
        }
    }

    /// Bare field name without the `attr.` namespace prefix.
    public var bareKey: String {
        switch self {
        case .promoted(let promoted):
            return promoted.rawValue
        case .attribute(let key):
            return key
        }
    }

    /// Whether this field targets a promoted column or a structured attribute.
    public var kind: LogFacetFieldKind {
        switch self {
        case .promoted:
            return .promoted
        case .attribute:
            return .attribute
        }
    }

    /// Concise display key for chips and summaries, prefixing `attr.` only when an attribute key
    /// shares a name with a promoted field so promoted and attribute predicates remain distinct.
    public var displayKey: String {
        switch self {
        case .promoted(let promoted):
            return promoted.displayTitle
        case .attribute(let key):
            if LogPromotedField(rawValue: key) != nil {
                return "\(Self.attributePrefix)\(key)"
            }
            return key
        }
    }

    /// Spoken field label for VoiceOver announcements.
    public var accessibleName: String {
        switch self {
        case .promoted(let promoted):
            return promoted.accessibleName
        case .attribute(let key):
            if LogPromotedField(rawValue: key) != nil {
                return "attribute \(key)"
            }
            return key
        }
    }

    /// Parses a canonical field key (`service`, `environment`, `server_id`, `release`, `trace_id`,
    /// or `attr.<key>`), failing closed on unknown or malformed field identifiers.
    public init?(canonicalKey raw: String) {
        if let promoted = LogPromotedField(rawValue: raw) {
            self = .promoted(promoted)
            return
        }
        if raw.hasPrefix(Self.attributePrefix) {
            let bare = String(raw.dropFirst(Self.attributePrefix.count))
            guard LogGlob.validateAttributeKey(bare) == nil else {
                return nil
            }
            self = .attribute(bare)
            return
        }
        return nil
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        let raw = try container.decode(String.self)
        guard let parsed = LogPredicateField(canonicalKey: raw) else {
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "Invalid canonical log predicate field '\(raw)'."
            )
        }
        self = parsed
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        try container.encode(canonicalKey)
    }

    public static func < (lhs: LogPredicateField, rhs: LogPredicateField) -> Bool {
        switch (lhs, rhs) {
        case (.promoted(let left), .promoted(let right)):
            return left < right
        case (.promoted, .attribute):
            return true
        case (.attribute, .promoted):
            return false
        case (.attribute(let left), .attribute(let right)):
            return left < right
        }
    }
}

/// Client-side log predicate operator vocabulary projected onto Observe's canonical Query API.
public enum LogPredicateOperator: String, Sendable, Hashable, CaseIterable, Codable {
    /// Exact literal equality; wildcard characters (`*`, `?`, `\`) are escaped on the wire.
    case equals = "equals"
    /// Full-value case-sensitive glob pattern supporting `*`, `?`, and `\*`, `\?`, `\\` escapes.
    case matches = "matches"
    /// Exact negated literal equality (`not=field=escapedValue`).
    case isNot = "is_not"
    /// Field presence check (`exists=field`); requires no value.
    case exists = "exists"

    /// User-facing operator label shown in the filter composer.
    public var displayTitle: String {
        switch self {
        case .equals:
            return "equals"
        case .matches:
            return "matches"
        case .isNot:
            return "is not"
        case .exists:
            return "exists"
        }
    }

    /// Whether this operator requires a non-empty value or pattern.
    public var requiresValue: Bool {
        self != .exists
    }
}

/// Canonical client-side structured log filter predicate with stable field-based identity.
public struct LogPredicate: Sendable, Hashable, Identifiable, Comparable, Codable {
    public let field: LogPredicateField
    public let `operator`: LogPredicateOperator
    public let value: String?

    /// Stable identity derived from canonical field identity (`service`, `attr.region`, etc.),
    /// never list index.
    public var id: String {
        field.canonicalKey
    }

    public init(
        field: LogPredicateField,
        operator: LogPredicateOperator,
        value: String? = nil
    ) {
        self.field = field
        self.operator = `operator`
        self.value = `operator` == .exists ? nil : value
    }

    /// Convenience factory for exact literal equality.
    public static func equals(_ field: LogPredicateField, _ value: String) -> LogPredicate {
        LogPredicate(field: field, operator: .equals, value: value)
    }

    /// Convenience factory for wildcard pattern matching.
    public static func matches(_ field: LogPredicateField, _ pattern: String) -> LogPredicate {
        LogPredicate(field: field, operator: .matches, value: pattern)
    }

    /// Convenience factory for exact negated equality.
    public static func isNot(_ field: LogPredicateField, _ value: String) -> LogPredicate {
        LogPredicate(field: field, operator: .isNot, value: value)
    }

    /// Convenience factory for field existence.
    public static func exists(_ field: LogPredicateField) -> LogPredicate {
        LogPredicate(field: field, operator: .exists, value: nil)
    }

    /// Wire-encoded pattern projected onto Observe's server glob contract.
    public var wirePattern: String? {
        switch `operator` {
        case .equals, .isNot:
            return value.map(LogGlob.escapeLiteral)
        case .matches:
            return value
        case .exists:
            return nil
        }
    }

    /// Compact production syntax rendered in filter chips and saved-filter summaries.
    public var displayText: String {
        let key = field.displayKey
        switch `operator` {
        case .equals:
            return "\(key)=\(value ?? "")"
        case .matches:
            return "\(key)~\(value ?? "")"
        case .isNot:
            return "\(key)!=\(value ?? "")"
        case .exists:
            return "\(key) exists"
        }
    }

    /// Spoken description used in VoiceOver labels for Edit and Remove actions.
    public var accessibilityDescription: String {
        let name = field.accessibleName
        switch `operator` {
        case .equals:
            return "\(name) equals \(value ?? "")"
        case .matches:
            return "\(name) matches \(value ?? "")"
        case .isNot:
            return "\(name) is not \(value ?? "")"
        case .exists:
            return "\(name) exists"
        }
    }

    /// Validates this predicate against Observe's server contract, returning `nil` when valid.
    public func validationError() -> LogPredicateValidationError? {
        if case .attribute(let key) = field, let keyError = LogGlob.validateAttributeKey(key) {
            return keyError
        }
        let fieldLabel = field.displayKey
        switch `operator` {
        case .equals, .isNot:
            guard let value else {
                return .emptyValue(field: fieldLabel)
            }
            return LogGlob.validateLiteralValue(value, fieldLabel: fieldLabel)
        case .matches:
            guard let value else {
                return .emptyValue(field: fieldLabel)
            }
            return LogGlob.validatePattern(value, fieldLabel: fieldLabel)
        case .exists:
            if let value, !value.isEmpty {
                return .unexpectedValueForExists(field: fieldLabel)
            }
            return nil
        }
    }

    public static func < (lhs: LogPredicate, rhs: LogPredicate) -> Bool {
        lhs.field < rhs.field
    }

    private enum CodingKeys: String, CodingKey {
        case field
        case `operator`
        case value
    }

    public init(from decoder: any Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let field = try container.decode(LogPredicateField.self, forKey: .field)
        let op = try container.decode(LogPredicateOperator.self, forKey: .operator)
        let rawValue = try container.decodeIfPresent(String.self, forKey: .value)
        if op == .exists, let rawValue, !rawValue.isEmpty {
            throw DecodingError.dataCorruptedError(
                forKey: .value,
                in: container,
                debugDescription: "Operator 'exists' must not carry a value."
            )
        }
        let predicate = LogPredicate(field: field, operator: op, value: rawValue)
        if let validationError = predicate.validationError() {
            throw DecodingError.dataCorrupted(
                DecodingError.Context(
                    codingPath: decoder.codingPath,
                    debugDescription: validationError.localizedDescription
                )
            )
        }
        self = predicate
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(field, forKey: .field)
        try container.encode(`operator`, forKey: .operator)
        if let value {
            try container.encode(value, forKey: .value)
        }
    }
}
