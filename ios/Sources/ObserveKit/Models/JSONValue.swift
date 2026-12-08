// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

/// A strictly `Sendable`, value-semantic JSON node used for structured telemetry attributes
/// and raw event/transaction payloads without exposing OpenAPI runtime container types.
public enum JSONValue: Sendable, Hashable, Codable {
    case null
    case bool(Bool)
    case integer(Int64)
    case double(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() {
            self = .null
        } else if let boolValue = try? container.decode(Bool.self) {
            self = .bool(boolValue)
        } else if let intValue = try? container.decode(Int64.self) {
            self = .integer(intValue)
        } else if let doubleValue = try? container.decode(Double.self) {
            self = .double(doubleValue)
        } else if let stringValue = try? container.decode(String.self) {
            self = .string(stringValue)
        } else if let arrayValue = try? container.decode([JSONValue].self) {
            self = .array(arrayValue)
        } else if let objectValue = try? container.decode([String: JSONValue].self) {
            self = .object(objectValue)
        } else {
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "Unsupported JSON value"
            )
        }
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .null:
            try container.encodeNil()
        case .bool(let value):
            try container.encode(value)
        case .integer(let value):
            try container.encode(value)
        case .double(let value):
            try container.encode(value)
        case .string(let value):
            try container.encode(value)
        case .array(let value):
            try container.encode(value)
        case .object(let value):
            try container.encode(value)
        }
    }

    /// Returns the underlying string if this value is `.string`.
    public var stringValue: String? {
        if case .string(let value) = self {
            return value
        }
        return nil
    }

    /// Returns the underlying boolean if this value is `.bool`.
    public var boolValue: Bool? {
        if case .bool(let value) = self {
            return value
        }
        return nil
    }

    /// Returns an `Int64` if this value is `.integer`, or an exact integer `.double`.
    public var int64Value: Int64? {
        switch self {
        case .integer(let value):
            return value
        case .double(let value) where value.isFinite && value.rounded() == value:
            return Int64(exactly: value)
        default:
            return nil
        }
    }

    /// Returns a `Double` if this value is numeric (`.double` or `.integer`).
    public var doubleValue: Double? {
        switch self {
        case .double(let value):
            return value
        case .integer(let value):
            return Double(value)
        default:
            return nil
        }
    }

    /// Returns the underlying array if this value is `.array`.
    public var arrayValue: [JSONValue]? {
        if case .array(let value) = self {
            return value
        }
        return nil
    }

    /// Returns the underlying dictionary if this value is `.object`.
    public var objectValue: [String: JSONValue]? {
        if case .object(let value) = self {
            return value
        }
        return nil
    }

    /// Compact string rendering suitable for attribute tables and search previews.
    public var displayString: String {
        switch self {
        case .null:
            return "null"
        case .bool(let value):
            return value ? "true" : "false"
        case .integer(let value):
            return String(value)
        case .double(let value):
            if value.isFinite, value.rounded() == value, abs(value) < Double(Int64.max) {
                return String(Int64(value))
            }
            return String(value)
        case .string(let value):
            return value
        case .array(let values):
            return "[\(values.map(\.displayString).joined(separator: ", "))]"
        case .object(let dictionary):
            let pairs = dictionary.keys.sorted().map { key in
                let rendered = dictionary[key]?.displayString ?? "null"
                return "\(key): \(rendered)"
            }
            return "{\(pairs.joined(separator: ", "))}"
        }
    }

    internal static func mapOpenAPIObject(
        _ container: OpenAPIObjectContainer?,
        typeName: String,
        field: String
    ) throws -> [String: JSONValue] {
        guard let container else {
            return [:]
        }
        return try mapDictionary(container.value, typeName: typeName, field: field)
    }

    internal static func mapOpenAPIValueDictionary(
        _ dictionary: [String: OpenAPIValueContainer]?,
        typeName: String,
        field: String
    ) throws -> [String: JSONValue] {
        guard let dictionary else {
            return [:]
        }
        var mapped: [String: JSONValue] = [:]
        mapped.reserveCapacity(dictionary.count)
        for (key, container) in dictionary {
            mapped[key] = try mapAnySendable(container.value, typeName: typeName, field: "\(field).\(key)")
        }
        return mapped
    }

    internal static func mapOpenAPIValueObject(
        _ container: OpenAPIValueContainer?,
        typeName: String,
        field: String
    ) throws -> [String: JSONValue] {
        guard let rawValue = container?.value, !(rawValue is NSNull) else {
            return [:]
        }
        guard let dictionary = rawValue as? [String: (any Sendable)?] else {
            throw MappingError(
                typeName: typeName,
                field: field,
                reason: "expected JSON object"
            )
        }
        return try mapDictionary(dictionary, typeName: typeName, field: field)
    }

    private static func mapDictionary(
        _ dictionary: [String: (any Sendable)?],
        typeName: String,
        field: String
    ) throws -> [String: JSONValue] {
        var mapped: [String: JSONValue] = [:]
        mapped.reserveCapacity(dictionary.count)
        for (key, rawValue) in dictionary {
            mapped[key] = try mapAnySendable(rawValue, typeName: typeName, field: "\(field).\(key)")
        }
        return mapped
    }

    private static func mapAnySendable(
        _ rawValue: (any Sendable)?,
        typeName: String,
        field: String
    ) throws -> JSONValue {
        guard let value = rawValue, !(value is NSNull) else {
            return .null
        }
        if let scalar = try mapScalar(value, typeName: typeName, field: field) {
            return scalar
        }
        if let arrayValue = value as? [(any Sendable)?] {
            return .array(
                try arrayValue.enumerated().map { index, element in
                    try mapAnySendable(element, typeName: typeName, field: "\(field)[\(index)]")
                }
            )
        }
        if let dictionaryValue = value as? [String: (any Sendable)?] {
            return .object(try mapDictionary(dictionaryValue, typeName: typeName, field: field))
        }
        throw MappingError(
            typeName: typeName,
            field: field,
            reason: "unsupported JSON value of type \(type(of: value))"
        )
    }

    private static func mapScalar(
        _ value: any Sendable,
        typeName: String,
        field: String
    ) throws -> JSONValue? {
        if let boolValue = value as? Bool {
            return .bool(boolValue)
        }
        if let intValue = value as? Int {
            return .integer(Int64(intValue))
        }
        if let int64Value = value as? Int64 {
            return .integer(int64Value)
        }
        if let doubleValue = value as? Double {
            guard doubleValue.isFinite else {
                throw MappingError(typeName: typeName, field: field, reason: "must be a finite number")
            }
            return .double(doubleValue)
        }
        if let stringValue = value as? String {
            return .string(stringValue)
        }
        if let numberValue = value as? NSNumber {
            return try mapNSNumber(numberValue, typeName: typeName, field: field)
        }
        return nil
    }

    private static func mapNSNumber(
        _ numberValue: NSNumber,
        typeName: String,
        field: String
    ) throws -> JSONValue {
        if CFGetTypeID(numberValue) == CFBooleanGetTypeID() {
            return .bool(numberValue.boolValue)
        }
        let doubleValue = numberValue.doubleValue
        guard doubleValue.isFinite else {
            throw MappingError(typeName: typeName, field: field, reason: "must be a finite number")
        }
        let objCType = String(cString: numberValue.objCType)
        if objCType != "d", objCType != "f", let exactInt = Int64(exactly: doubleValue) {
            return .integer(exactInt)
        }
        return .double(doubleValue)
    }
}
