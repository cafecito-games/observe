// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension TraceBundleDecoder {
    internal static func decodeArrayElements<Element>(
        _ rawArray: [Any],
        fieldName: @autoclosure () -> String,
        transform: ([String: Any], Int) throws -> Element
    ) throws -> [Element] {
        var decoded: [Element] = []
        decoded.reserveCapacity(rawArray.count)
        for (index, entry) in rawArray.enumerated() {
            guard let object = entry as? [String: Any] else {
                throw ObserveError.decodingFailed(
                    message: "Type mismatch for '\(fieldName())[\(index)]': expected JSON object"
                )
            }
            decoded.append(try transform(object, index))
        }
        return decoded
    }

    internal static func requireArray(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> [Any] {
        guard let rawValue = object[key] else {
            throw ObserveError.decodingFailed(message: "Missing required key '\(path())'")
        }
        guard !(rawValue is NSNull), let array = rawValue as? [Any] else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected array")
        }
        return array
    }

    internal static func requireString(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> String {
        guard let rawValue = object[key] else {
            throw ObserveError.decodingFailed(message: "Missing required key '\(path())'")
        }
        guard !(rawValue is NSNull), let stringValue = rawValue as? String else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected string")
        }
        return stringValue
    }

    internal static func requireNonEmptyString(
        in object: [String: Any],
        key: String,
        typeName: String,
        path: @autoclosure () -> String
    ) throws -> String {
        let rawString = try requireString(in: object, key: key, path: path())
        return try DomainMapper.requireNonEmpty(rawString, typeName: typeName, field: key)
    }

    internal static func optionalBool(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> Bool? {
        guard let rawValue = object[key], !(rawValue is NSNull) else {
            return nil
        }
        guard let numberValue = rawValue as? NSNumber, CFGetTypeID(numberValue) == CFBooleanGetTypeID() else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected boolean")
        }
        return numberValue.boolValue
    }

    internal static func optionalTrimmedString(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> String? {
        guard let rawValue = object[key], !(rawValue is NSNull) else {
            return nil
        }
        guard let stringValue = rawValue as? String else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected string")
        }
        return DomainMapper.optionalNonEmpty(stringValue)
    }

    internal static func requireInt64(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> Int64 {
        guard let rawValue = object[key] else {
            throw ObserveError.decodingFailed(message: "Missing required key '\(path())'")
        }
        guard let parsed = parseExactInt64(rawValue) else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected integer")
        }
        return parsed
    }

    internal static func optionalInt64(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> Int64? {
        guard let rawValue = object[key], !(rawValue is NSNull) else {
            return nil
        }
        guard let parsed = parseExactInt64(rawValue) else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected integer")
        }
        return parsed
    }

    internal static func requireDouble(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> Double {
        guard let rawValue = object[key] else {
            throw ObserveError.decodingFailed(message: "Missing required key '\(path())'")
        }
        guard let numberValue = rawValue as? NSNumber, CFGetTypeID(numberValue) != CFBooleanGetTypeID() else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected number")
        }
        return numberValue.doubleValue
    }

    internal static func requireTimestamp(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> Date {
        guard let rawValue = object[key] else {
            throw ObserveError.decodingFailed(message: "Missing required key '\(path())'")
        }
        if let stringValue = rawValue as? String {
            if let parsed = ObserveDateTranscoder.parseRFC3339(stringValue) {
                return parsed
            }
            do {
                return try ObserveDateTranscoder().decode(stringValue)
            } catch {
                throw ObserveError.decodingFailed(
                    message: "Corrupted data at '\(path())': Invalid RFC 3339 timestamp: \(stringValue)"
                )
            }
        }
        if let numberValue = rawValue as? NSNumber, CFGetTypeID(numberValue) != CFBooleanGetTypeID() {
            let numericSeconds = numberValue.doubleValue
            if numericSeconds.isFinite {
                return Date(timeIntervalSince1970: numericSeconds)
            }
        }
        throw ObserveError.decodingFailed(
            message: "Corrupted data at '\(path())': Expected RFC 3339 timestamp string or numeric epoch seconds"
        )
    }

    internal static func optionalStringMap(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> [String: String] {
        guard let rawValue = object[key], !(rawValue is NSNull) else {
            return [:]
        }
        guard let dictionary = rawValue as? [String: Any] else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected string dictionary")
        }
        var result: [String: String] = [:]
        result.reserveCapacity(dictionary.count)
        for (entryKey, entryValue) in dictionary {
            guard let stringValue = entryValue as? String else {
                throw ObserveError.decodingFailed(
                    message: "Type mismatch for '\(path()).\(entryKey)': expected string"
                )
            }
            result[entryKey] = stringValue
        }
        return result
    }

    internal static func optionalAttributes(
        in object: [String: Any],
        key: String,
        path: @autoclosure () -> String
    ) throws -> [String: JSONValue] {
        guard let rawValue = object[key], !(rawValue is NSNull) else {
            return [:]
        }
        guard let dictionary = rawValue as? [String: Any] else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path())': expected JSON object")
        }
        return try JSONValue.mapJSONDictionary(dictionary, typeName: "LogRecord", field: "attributes")
    }

    internal static func validateEventSymbolicationFields(
        in eventObject: [String: Any],
        eventIndex: Int
    ) throws {
        if let rawStatus = eventObject["symbolication_status"], !(rawStatus is NSNull) {
            guard
                let statusString = rawStatus as? String,
                Components.Schemas.EventRecord.symbolication_statusPayload(rawValue: statusString) != nil
            else {
                throw ObserveError.decodingFailed(
                    message: "Invalid symbolication_status at 'events[\(eventIndex)].symbolication_status'"
                )
            }
        }
        if let rawExceptions = eventObject["resolved_exceptions"], !(rawExceptions is NSNull) {
            try validateResolvedExceptions(rawExceptions, path: "events[\(eventIndex)].resolved_exceptions")
        }
        if let rawThreads = eventObject["resolved_threads"], !(rawThreads is NSNull) {
            try validateResolvedThreads(rawThreads, path: "events[\(eventIndex)].resolved_threads")
        }
    }

    private static func validateResolvedExceptions(_ rawValue: Any, path: String) throws {
        guard let entries = rawValue as? [Any] else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path)': expected array")
        }
        for (index, entry) in entries.enumerated() {
            guard let object = entry as? [String: Any] else {
                throw ObserveError.decodingFailed(message: "Type mismatch for '\(path)[\(index)]': expected object")
            }
            _ = try optionalTrimmedString(in: object, key: "type", path: "\(path)[\(index)].type")
            _ = try optionalTrimmedString(in: object, key: "value", path: "\(path)[\(index)].value")
            if let rawFrames = object["frames"], !(rawFrames is NSNull) {
                try validateStackFrames(rawFrames, path: "\(path)[\(index)].frames")
            }
        }
    }

    private static func validateResolvedThreads(_ rawValue: Any, path: String) throws {
        guard let entries = rawValue as? [Any] else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path)': expected array")
        }
        for (index, entry) in entries.enumerated() {
            guard let object = entry as? [String: Any] else {
                throw ObserveError.decodingFailed(message: "Type mismatch for '\(path)[\(index)]': expected object")
            }
            _ = try optionalBool(in: object, key: "crashed", path: "\(path)[\(index)].crashed")
            _ = try optionalBool(in: object, key: "current", path: "\(path)[\(index)].current")
            _ = try optionalTrimmedString(in: object, key: "id", path: "\(path)[\(index)].id")
            _ = try optionalTrimmedString(in: object, key: "name", path: "\(path)[\(index)].name")
            if let rawFrames = object["frames"], !(rawFrames is NSNull) {
                try validateStackFrames(rawFrames, path: "\(path)[\(index)].frames")
            }
        }
    }

    private static func validateStackFrames(_ rawValue: Any, path: String) throws {
        guard let entries = rawValue as? [Any] else {
            throw ObserveError.decodingFailed(message: "Type mismatch for '\(path)': expected array")
        }
        let stringKeys = [
            "abs_path", "addr_mode", "comp_dir", "filename", "function", "module", "package", "raw_function",
        ]
        let boolKeys = ["in_app", "resolved"]
        let intKeys = ["colno", "instruction_addr", "lineno", "symbol_addr"]

        for (index, entry) in entries.enumerated() {
            guard let object = entry as? [String: Any] else {
                throw ObserveError.decodingFailed(message: "Type mismatch for '\(path)[\(index)]': expected object")
            }
            for key in stringKeys {
                _ = try optionalTrimmedString(in: object, key: key, path: "\(path)[\(index)].\(key)")
            }
            for key in boolKeys {
                _ = try optionalBool(in: object, key: key, path: "\(path)[\(index)].\(key)")
            }
            for key in intKeys {
                _ = try optionalInt64(in: object, key: key, path: "\(path)[\(index)].\(key)")
            }
        }
    }

    private static func parseExactInt64(_ rawValue: Any) -> Int64? {
        guard let numberValue = rawValue as? NSNumber, CFGetTypeID(numberValue) != CFBooleanGetTypeID() else {
            return nil
        }
        let typeCode = numberValue.objCType.pointee
        if typeCode == 0x64 || typeCode == 0x66 {
            return Int64(exactly: numberValue.doubleValue)
        }
        if typeCode == 0x51 {
            let unsignedValue = numberValue.uint64Value
            guard unsignedValue <= UInt64(Int64.max) else {
                return nil
            }
            return Int64(unsignedValue)
        }
        return numberValue.int64Value
    }
}
