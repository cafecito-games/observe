// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardDecoder {
    internal static func requireObject(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> [String: JSONValue] {
        guard let rawValue = object[key], case .object(let nested) = rawValue else {
            throw decodingFailure(path: path, reason: "required JSON object is missing or invalid")
        }
        return nested
    }

    internal static func requireString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String {
        guard let rawValue = object[key], case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "required string is missing or invalid")
        }
        return stringValue
    }

    internal static func requireNonEmptyString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String {
        let stringValue = try requireString(in: object, key: key, path: path)
        let trimmed = stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw decodingFailure(path: path, reason: "required string must not be empty")
        }
        return trimmed
    }

    internal static func requireIdentifierString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String {
        let stringValue = try requireString(in: object, key: key, path: path)
        let trimmed = stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw decodingFailure(path: path, reason: "required identifier must not be empty")
        }
        guard stringValue == trimmed else {
            throw decodingFailure(
                path: path,
                reason: "identifier '\(stringValue)' must not contain leading or trailing whitespace"
            )
        }
        return stringValue
    }

    internal static func optionalNonEmptyString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String? {
        guard let rawValue = object[key], rawValue != .null else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected string")
        }
        return DomainMapper.optionalNonEmpty(stringValue)
    }

    internal static func optionalVerbatimString(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> String? {
        guard let rawValue = object[key], rawValue != .null else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected string")
        }
        return stringValue
    }

    internal static func optionalDurationString(
        in object: [String: JSONValue],
        key: String,
        defaultValue: String,
        path: String
    ) throws -> String {
        guard let rawValue = object[key], rawValue != .null else {
            return defaultValue
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected duration string")
        }
        if stringValue.isEmpty {
            return defaultValue
        }
        let trimmed = stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            throw decodingFailure(path: path, reason: "duration string must not be whitespace-only")
        }
        return trimmed
    }

    internal static func requireTimestamp(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Date {
        let rawString = try requireNonEmptyString(in: object, key: key, path: path)
        let transcoder = ObserveDateTranscoder()
        do {
            return try transcoder.decode(rawString)
        } catch {
            throw decodingFailure(path: path, reason: "invalid RFC 3339 timestamp '\(rawString)'")
        }
    }

    internal static func requirePositiveInt64(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Int64 {
        guard let rawValue = object[key], case .integer(let integerValue) = rawValue else {
            throw decodingFailure(path: path, reason: "required positive integer is missing or invalid")
        }
        guard integerValue > 0 else {
            throw decodingFailure(path: path, reason: "must be positive (got \(integerValue))")
        }
        return integerValue
    }

    internal static func requirePositiveInt(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Int {
        let value = try requirePositiveInt64(in: object, key: key, path: path)
        guard let converted = Int(exactly: value) else {
            throw decodingFailure(path: path, reason: "integer out of range (got \(value))")
        }
        return converted
    }

    internal static func optionalNonNegativeInt(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Int? {
        guard let rawValue = object[key], rawValue != .null else {
            return nil
        }
        guard case .integer(let integerValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected integer")
        }
        guard integerValue >= 0, let converted = Int(exactly: integerValue) else {
            throw decodingFailure(path: path, reason: "must be non-negative (got \(integerValue))")
        }
        return converted
    }

    internal static func optionalBoundedInt(
        in object: [String: JSONValue],
        key: String,
        range: ClosedRange<Int>,
        path: String
    ) throws -> Int? {
        guard let rawValue = object[key], rawValue != .null else {
            return nil
        }
        guard case .integer(let integerValue) = rawValue, let converted = Int(exactly: integerValue) else {
            throw decodingFailure(
                path: path,
                reason: "expected integer between \(range.lowerBound) and \(range.upperBound)"
            )
        }
        guard range.contains(converted) else {
            throw decodingFailure(
                path: path,
                reason: "must be between \(range.lowerBound) and \(range.upperBound) (got \(converted))"
            )
        }
        return converted
    }

    internal static func requireFiniteDouble(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Double {
        guard let value = try optionalFiniteDouble(in: object, key: key, path: path) else {
            throw decodingFailure(path: path, reason: "required finite number is missing")
        }
        return value
    }

    internal static func optionalFiniteDouble(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Double? {
        guard let rawValue = object[key], rawValue != .null else {
            return nil
        }
        switch rawValue {
        case .integer(let integerValue):
            return Double(integerValue)
        case .double(let doubleValue):
            guard doubleValue.isFinite else {
                throw decodingFailure(path: path, reason: "must be a finite number")
            }
            return doubleValue
        default:
            throw decodingFailure(path: path, reason: "expected finite number")
        }
    }

    internal static func optionalBool(
        in object: [String: JSONValue],
        key: String,
        defaultValue: Bool,
        path: String
    ) throws -> Bool {
        guard let rawValue = object[key], rawValue != .null else {
            return defaultValue
        }
        guard case .bool(let boolValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected boolean")
        }
        return boolValue
    }

    internal static func requireEnum<EnumType: RawRepresentable>(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> EnumType where EnumType.RawValue == String {
        let rawString = try requireNonEmptyString(in: object, key: key, path: path)
        guard let parsed = EnumType(rawValue: rawString) else {
            throw decodingFailure(path: path, reason: "unsupported value '\(rawString)'")
        }
        return parsed
    }

    internal static func optionalEnum<EnumType: RawRepresentable>(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> EnumType? where EnumType.RawValue == String {
        guard let rawValue = object[key], rawValue != .null else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected string")
        }
        let trimmed = stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            return nil
        }
        guard let parsed = EnumType(rawValue: trimmed) else {
            throw decodingFailure(path: path, reason: "unsupported value '\(stringValue)'")
        }
        return parsed
    }

    internal static func optionalStrictEnum<EnumType: RawRepresentable>(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> EnumType? where EnumType.RawValue == String {
        guard let rawValue = object[key] else {
            return nil
        }
        guard case .string(let stringValue) = rawValue else {
            throw decodingFailure(path: path, reason: "expected string")
        }
        guard let parsed = EnumType(rawValue: stringValue) else {
            throw decodingFailure(path: path, reason: "unsupported value '\(stringValue)'")
        }
        return parsed
    }

    internal static func optionalEnumArray<EnumType: RawRepresentable>(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> [EnumType] where EnumType.RawValue == String {
        let strings = try optionalStringArray(in: object, key: key, path: path)
        return try strings.enumerated().map { index, stringValue in
            let trimmed = stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
            guard let parsed = EnumType(rawValue: trimmed) else {
                throw decodingFailure(path: "\(path)[\(index)]", reason: "unsupported value '\(stringValue)'")
            }
            return parsed
        }
    }

    internal static func optionalLogLevels(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> [LogLevel] {
        let strings = try optionalStringArray(in: object, key: key, path: path)
        return try strings.enumerated().map { index, rawLevel in
            let normalized = rawLevel.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            switch normalized {
            case "trace":
                return .trace
            case "debug":
                return .debug
            case "info":
                return .info
            case "warn", "warning":
                return .warn
            case "error":
                return .error
            case "fatal":
                return .fatal
            default:
                throw decodingFailure(path: "\(path)[\(index)]", reason: "invalid log level '\(rawLevel)'")
            }
        }
    }

    internal static func optionalEventLevel(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> EventLevel? {
        guard let rawString = try optionalNonEmptyString(in: object, key: key, path: path) else {
            return nil
        }
        do {
            return try EventLevel.fromWire(rawString, typeName: "DashboardWidget")
        } catch {
            throw decodingFailure(path: path, reason: "invalid issue level '\(rawString)'")
        }
    }

    internal static func optionalStringArray(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> [String] {
        guard let rawValue = object[key], rawValue != .null else {
            return []
        }
        guard case .array(let elements) = rawValue else {
            throw decodingFailure(path: path, reason: "expected array of strings")
        }
        return try elements.enumerated().map { index, element in
            guard case .string(let stringValue) = element else {
                throw decodingFailure(path: "\(path)[\(index)]", reason: "expected string")
            }
            return stringValue
        }
    }

    internal static func optionalStringDictionary(
        in object: [String: JSONValue],
        key: String,
        requireNonEmptyKeys: Bool,
        path: String
    ) throws -> [String: String] {
        guard let rawValue = object[key], rawValue != .null else {
            return [:]
        }
        guard case .object(let dictionary) = rawValue else {
            throw decodingFailure(path: path, reason: "expected object of string values")
        }
        var decoded: [String: String] = [:]
        decoded.reserveCapacity(dictionary.count)
        for entryKey in dictionary.keys.sorted() {
            if requireNonEmptyKeys {
                let trimmedKey = entryKey.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !trimmedKey.isEmpty, entryKey == trimmedKey else {
                    throw decodingFailure(path: path, reason: "key '\(entryKey)' must be a non-empty identifier")
                }
            }
            guard case .string(let stringValue) = dictionary[entryKey] else {
                throw decodingFailure(path: joinPath(path, entryKey), reason: "expected string")
            }
            decoded[entryKey] = stringValue
        }
        return decoded
    }
}
