// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Validation failure surfaced when a log predicate field, value, pattern, or set violates
/// Observe's server contract.
public enum LogPredicateValidationError: Error, Sendable, Hashable, LocalizedError {
    case emptyAttributeKey
    case attributeKeyWhitespace
    case attributeKeyContainsEquals
    case attributeKeyControlCharacter
    case attributeKeyTooLong(maxBytes: Int)
    case emptyValue(field: String)
    case unexpectedValueForExists(field: String)
    case valueTooLong(field: String, maxBytes: Int)
    case trailingEscape(field: String)
    case unsupportedEscapeSequence(field: String, character: String)
    case tooManyWildcards(field: String, maxCount: Int)
    case duplicateField(field: String)
    case tooManyPredicates(maxCount: Int)

    public var errorDescription: String? {
        switch self {
        case .emptyAttributeKey:
            return "Enter an attribute key before applying."
        case .attributeKeyWhitespace:
            return "Attribute keys cannot start or end with whitespace."
        case .attributeKeyContainsEquals:
            return "Attribute keys cannot contain '='."
        case .attributeKeyControlCharacter:
            return "Attribute keys cannot contain control characters."
        case .attributeKeyTooLong(let maxBytes):
            return "Attribute key exceeds the \(maxBytes)-byte limit."
        case .emptyValue(let field):
            return "Enter or pick a value for \(field)."
        case .unexpectedValueForExists(let field):
            return "The 'exists' operator for \(field) does not accept a value."
        case .valueTooLong(let field, let maxBytes):
            return "Value for \(field) exceeds the \(maxBytes)-byte limit."
        case .trailingEscape(let field):
            return "Pattern for \(field) ends with an incomplete '\\' escape. Use '\\\\' for a literal backslash."
        case .unsupportedEscapeSequence(let field, let character):
            return "Unsupported escape '\\\(character)' in \(field). Only \\*, \\?, and \\\\ are allowed."
        case .tooManyWildcards(let field, let maxCount):
            return "Pattern for \(field) exceeds the maximum of \(maxCount) wildcards (* or ?)."
        case .duplicateField(let field):
            return "Only one predicate per field (\(field)) is allowed."
        case .tooManyPredicates(let maxCount):
            return "At most \(maxCount) predicates can be active at once."
        }
    }
}

/// Pure validation and literal-escaping helpers mirroring Observe's `server/internal/logpredicate`
/// contract (`*`, `?`, `\*`, `\?`, `\\`, and byte/count limits).
public enum LogGlob: Sendable {
    public static let maxKeyBytes = 128
    public static let maxValueBytes = 256
    public static let maxWildcardCount = 16
    public static let maxPredicateCount = 32

    /// Escapes `*`, `?`, and `\` so an exact literal value is matched verbatim by Observe's
    /// glob-aware log predicate evaluator.
    public static func escapeLiteral(_ literal: String) -> String {
        guard literal.contains(where: { $0 == "\\" || $0 == "*" || $0 == "?" }) else {
            return literal
        }
        var escaped = String()
        escaped.reserveCapacity(literal.utf8.count + 4)
        for scalar in literal.unicodeScalars {
            switch scalar {
            case "\\", "*", "?":
                escaped.append("\\")
                escaped.unicodeScalars.append(scalar)
            default:
                escaped.unicodeScalars.append(scalar)
            }
        }
        return escaped
    }

    /// Reports whether `literal` contains any character with wildcard or escape meaning on the wire.
    public static func containsSpecialCharacters(_ literal: String) -> Bool {
        literal.contains(where: { $0 == "\\" || $0 == "*" || $0 == "?" })
    }

    /// Validates a bare attribute key (without the `attr.` prefix) against Observe's server rules.
    public static func validateAttributeKey(_ key: String) -> LogPredicateValidationError? {
        guard !key.isEmpty else {
            return .emptyAttributeKey
        }
        if key.utf8.count > maxKeyBytes {
            return .attributeKeyTooLong(maxBytes: maxKeyBytes)
        }
        if key.trimmingCharacters(in: .whitespacesAndNewlines) != key {
            return .attributeKeyWhitespace
        }
        if key.contains("=") {
            return .attributeKeyContainsEquals
        }
        if key.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) {
            return .attributeKeyControlCharacter
        }
        return nil
    }

    /// Validates a raw glob pattern for the `.matches` operator.
    public static func validatePattern(
        _ pattern: String,
        fieldLabel: String = "pattern"
    ) -> LogPredicateValidationError? {
        guard !pattern.isEmpty else {
            return .emptyValue(field: fieldLabel)
        }
        if pattern.utf8.count > maxValueBytes {
            return .valueTooLong(field: fieldLabel, maxBytes: maxValueBytes)
        }

        var wildcardCount = 0
        var iterator = pattern.unicodeScalars.makeIterator()
        while let scalar = iterator.next() {
            switch scalar {
            case "\\":
                guard let escaped = iterator.next() else {
                    return .trailingEscape(field: fieldLabel)
                }
                guard escaped == "*" || escaped == "?" || escaped == "\\" else {
                    return .unsupportedEscapeSequence(field: fieldLabel, character: String(escaped))
                }
            case "*", "?":
                wildcardCount += 1
                if wildcardCount > maxWildcardCount {
                    return .tooManyWildcards(field: fieldLabel, maxCount: maxWildcardCount)
                }
            default:
                continue
            }
        }
        return nil
    }

    /// Validates a literal value for `.equals` or `.isNot`, checking both non-emptiness and the
    /// escaped wire byte length against Observe's `MaxValueLength`.
    public static func validateLiteralValue(
        _ value: String,
        fieldLabel: String
    ) -> LogPredicateValidationError? {
        guard !value.isEmpty else {
            return .emptyValue(field: fieldLabel)
        }
        let escaped = escapeLiteral(value)
        if escaped.utf8.count > maxValueBytes {
            return .valueTooLong(field: fieldLabel, maxBytes: maxValueBytes)
        }
        return nil
    }
}
