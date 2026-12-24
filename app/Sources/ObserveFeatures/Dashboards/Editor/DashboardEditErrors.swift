// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Identifies the specific edit entity and optional field responsible for a mutation or
/// compilation failure.
public enum DashboardEditEntityRef: Sendable, Hashable, CustomStringConvertible {
    case board(field: String?)
    case glance(field: String?)
    case variable(id: UUID, name: String?, field: String?)
    case namedQuery(id: UUID, name: String?, field: String?)
    case namedFormula(id: UUID, name: String?, field: String?)
    case section(id: UUID, sectionID: String?, field: String?)
    case row(id: UUID, sectionID: String?, rowIndex: Int?, field: String?)
    case widget(id: UUID, rawType: String, field: String?)

    public var field: String? {
        switch self {
        case .board(let field),
            .glance(let field),
            .variable(_, _, let field),
            .namedQuery(_, _, let field),
            .namedFormula(_, _, let field),
            .section(_, _, let field),
            .row(_, _, _, let field),
            .widget(_, _, let field):
            return field
        }
    }

    public var description: String {
        switch self {
        case .board(let field):
            return formatLabel("board", field: field)
        case .glance(let field):
            return formatLabel("glance", field: field)
        case .variable(_, let name, let field):
            let base = name.map { "variable '\($0)'" } ?? "variable"
            return formatLabel(base, field: field)
        case .namedQuery(_, let name, let field):
            let base = name.map { "query '\($0)'" } ?? "query"
            return formatLabel(base, field: field)
        case .namedFormula(_, let name, let field):
            let base = name.map { "formula '\($0)'" } ?? "formula"
            return formatLabel(base, field: field)
        case .section(_, let sectionID, let field):
            let base = sectionID.map { "section '\($0)'" } ?? "section"
            return formatLabel(base, field: field)
        case .row(_, let sectionID, let rowIndex, let field):
            let base: String
            switch (sectionID, rowIndex) {
            case (let sectionID?, let rowIndex?):
                base = "section '\(sectionID)' row \(rowIndex)"
            case (let sectionID?, nil):
                base = "section '\(sectionID)' row"
            case (nil, let rowIndex?):
                base = "row \(rowIndex)"
            case (nil, nil):
                base = "row"
            }
            return formatLabel(base, field: field)
        case .widget(_, let rawType, let field):
            return formatLabel("widget '\(rawType)'", field: field)
        }
    }

    private func formatLabel(_ base: String, field: String?) -> String {
        guard let field, !field.isEmpty else {
            return base
        }
        return "\(base).\(field)"
    }
}

/// Fail-closed errors thrown by ``DashboardEditSession`` and ``DashboardCanonicalCompiler``.
public enum DashboardEditError: Error, Sendable, Hashable, LocalizedError {
    case invalidBaseline(message: String)
    case immutableDashboardName(expected: String, attempted: String)
    case entityNotFound(entity: DashboardEditEntityRef)
    case unsupportedWidgetNotConfigurable(widgetID: UUID, rawType: String)
    case invalidFieldValue(entity: DashboardEditEntityRef, reason: String)
    case nonFiniteNumber(entity: DashboardEditEntityRef, path: String)
    case duplicateIdentifier(entity: DashboardEditEntityRef, identifier: String)
    case structuralInvariantViolation(entity: DashboardEditEntityRef, reason: String)
    case invalidRowSpans(entity: DashboardEditEntityRef, reason: String)
    case compilationFailed(entity: DashboardEditEntityRef, message: String)
    case replacementFailed(message: String)

    public var offendingEntity: DashboardEditEntityRef? {
        switch self {
        case .entityNotFound(let entity),
            .invalidFieldValue(let entity, _),
            .nonFiniteNumber(let entity, _),
            .duplicateIdentifier(let entity, _),
            .structuralInvariantViolation(let entity, _),
            .invalidRowSpans(let entity, _),
            .compilationFailed(let entity, _):
            return entity
        case .immutableDashboardName:
            return .board(field: "dashboard")
        case .unsupportedWidgetNotConfigurable(let widgetID, let rawType):
            return .widget(id: widgetID, rawType: rawType, field: nil)
        case .invalidBaseline, .replacementFailed:
            return nil
        }
    }

    public var errorDescription: String? {
        switch self {
        case .invalidBaseline(let message):
            return "Cannot open dashboard for editing: \(message)"
        case .immutableDashboardName(let expected, let attempted):
            return
                "Dashboard storage name '\(expected)' is immutable and cannot be changed to '\(attempted)'."
        case .entityNotFound(let entity):
            return "Dashboard edit target not found: \(entity)."
        case .unsupportedWidgetNotConfigurable(_, let rawType):
            return
                "Widget type '\(rawType)' is not supported by this version of Observe and cannot be configured."
        case .invalidFieldValue(let entity, let reason):
            return "Invalid value for \(entity): \(reason)"
        case .nonFiniteNumber(let entity, let path):
            let location = path.isEmpty ? "\(entity)" : "\(entity) (\(path))"
            return "Non-finite numeric value in \(location)."
        case .duplicateIdentifier(let entity, let identifier):
            return "Duplicate identifier '\(identifier)' in \(entity)."
        case .structuralInvariantViolation(let entity, let reason):
            return "Structural dashboard edit rejected for \(entity): \(reason)"
        case .invalidRowSpans(let entity, let reason):
            return "Invalid 12-column layout in \(entity): \(reason)"
        case .compilationFailed(let entity, let message):
            return "Failed to compile dashboard at \(entity): \(message)"
        case .replacementFailed(let message):
            return "Failed to replace dashboard document: \(message)"
        }
    }
}

/// Shared fail-closed validation helpers for dashboard edit sessions and canonical compilation.
public enum DashboardEditValidation: Sendable {
    /// Validates a dashboard storage name or section ID against `^[a-z0-9][a-z0-9_-]{0,63}$`.
    public static func isValidStorageIdentifier(_ value: String) -> Bool {
        guard !value.isEmpty, value.count <= 64 else {
            return false
        }
        var iterator = value.unicodeScalars.makeIterator()
        guard let first = iterator.next(), isLowercaseAlphanumeric(first) else {
            return false
        }
        while let scalar = iterator.next() {
            if !isLowercaseAlphanumeric(scalar) && scalar != "_" && scalar != "-" {
                return false
            }
        }
        return true
    }

    /// Validates that an identifier is non-empty and contains no leading or trailing whitespace.
    public static func requireIdentifier(
        _ value: String,
        entity: DashboardEditEntityRef
    ) throws -> String {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw DashboardEditError.invalidFieldValue(
                entity: entity,
                reason: "identifier must not be empty."
            )
        }
        guard value == trimmed else {
            throw DashboardEditError.invalidFieldValue(
                entity: entity,
                reason: "identifier '\(value)' must not contain leading or trailing whitespace."
            )
        }
        return value
    }

    /// Validates that a required display string is non-empty after trimming whitespace.
    public static func requireNonEmptyString(
        _ value: String,
        entity: DashboardEditEntityRef
    ) throws -> String {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw DashboardEditError.invalidFieldValue(
                entity: entity,
                reason: "value must not be empty."
            )
        }
        return trimmed
    }

    /// Normalizes an optional string, turning empty or whitespace-only values into `nil`.
    public static func normalizeOptionalString(_ value: String?) -> String? {
        guard let value else {
            return nil
        }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// Validates an optional duration string, rejecting non-empty whitespace-only strings.
    public static func normalizeOptionalDuration(
        _ value: String?,
        entity: DashboardEditEntityRef
    ) throws -> String? {
        guard let value else {
            return nil
        }
        if value.isEmpty {
            return nil
        }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw DashboardEditError.invalidFieldValue(
                entity: entity,
                reason: "duration must not be whitespace-only."
            )
        }
        return trimmed
    }

    /// Validates that a numeric value is finite.
    public static func requireFiniteDouble(
        _ value: Double,
        entity: DashboardEditEntityRef,
        path: String
    ) throws -> Double {
        guard value.isFinite else {
            throw DashboardEditError.nonFiniteNumber(entity: entity, path: path)
        }
        return value
    }

    /// Recursively verifies that every number inside a ``JSONValue`` tree is finite.
    public static func validateFiniteNumbers(
        in value: JSONValue,
        entity: DashboardEditEntityRef,
        path: String = ""
    ) throws {
        switch value {
        case .double(let number):
            guard number.isFinite else {
                throw DashboardEditError.nonFiniteNumber(entity: entity, path: path)
            }
        case .array(let elements):
            for (index, element) in elements.enumerated() {
                let childPath = path.isEmpty ? "[\(index)]" : "\(path)[\(index)]"
                try validateFiniteNumbers(in: element, entity: entity, path: childPath)
            }
        case .object(let dictionary):
            for key in dictionary.keys.sorted() {
                if let element = dictionary[key] {
                    let childPath = path.isEmpty ? key : "\(path).\(key)"
                    try validateFiniteNumbers(in: element, entity: entity, path: childPath)
                }
            }
        case .null, .bool, .integer, .string:
            break
        }
    }

    private static func isLowercaseAlphanumeric(_ scalar: UnicodeScalar) -> Bool {
        (scalar >= "a" && scalar <= "z") || (scalar >= "0" && scalar <= "9")
    }
}
