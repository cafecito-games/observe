// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

extension JSONValue {
    private enum PathSegment {
        case key(String)
        case index(Int)
    }

    private struct DeferredMappingFailure: Error {
        let reversedPath: [PathSegment]
        let reason: String

        func appending(_ segment: PathSegment) -> DeferredMappingFailure {
            var updatedPath = reversedPath
            updatedPath.append(segment)
            return DeferredMappingFailure(reversedPath: updatedPath, reason: reason)
        }

        func intoMappingError(typeName: String, rootField: String) -> MappingError {
            var formattedPath = rootField
            for segment in reversedPath.reversed() {
                switch segment {
                case .key(let key):
                    formattedPath += ".\(key)"
                case .index(let index):
                    formattedPath += "[\(index)]"
                }
            }
            return MappingError(typeName: typeName, field: formattedPath, reason: reason)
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
        return try mapDeferred(typeName: typeName, field: field) {
            try mapSendableDictionary(container.value)
        }
    }

    internal static func mapOpenAPIValueDictionary(
        _ dictionary: [String: OpenAPIValueContainer]?,
        typeName: String,
        field: String
    ) throws -> [String: JSONValue] {
        guard let dictionary else {
            return [:]
        }
        return try mapDeferred(typeName: typeName, field: field) {
            var mapped: [String: JSONValue] = [:]
            mapped.reserveCapacity(dictionary.count)
            for (key, container) in dictionary {
                do {
                    mapped[key] = try mapAnySendable(container.value)
                } catch let failure as DeferredMappingFailure {
                    throw failure.appending(.key(key))
                }
            }
            return mapped
        }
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
            throw MappingError(typeName: typeName, field: field, reason: "expected JSON object")
        }
        return try mapDeferred(typeName: typeName, field: field) {
            try mapSendableDictionary(dictionary)
        }
    }

    internal static func mapJSONObject(
        _ rawValue: Any?,
        typeName: String,
        field: String
    ) throws -> [String: JSONValue] {
        guard let rawValue, !(rawValue is NSNull) else {
            return [:]
        }
        guard let dictionary = rawValue as? [String: Any] else {
            throw MappingError(typeName: typeName, field: field, reason: "expected JSON object")
        }
        return try mapDeferred(typeName: typeName, field: field) {
            try mapRawJSONDictionary(dictionary)
        }
    }

    internal static func mapJSONDictionary(
        _ dictionary: [String: Any],
        typeName: String,
        field: String
    ) throws -> [String: JSONValue] {
        try mapDeferred(typeName: typeName, field: field) {
            try mapRawJSONDictionary(dictionary)
        }
    }

    private static func mapDeferred<Result>(
        typeName: String,
        field: String,
        _ work: () throws -> Result
    ) throws -> Result {
        do {
            return try work()
        } catch let failure as DeferredMappingFailure {
            throw failure.intoMappingError(typeName: typeName, rootField: field)
        }
    }

    private static func mapSendableDictionary(
        _ dictionary: [String: (any Sendable)?]
    ) throws -> [String: JSONValue] {
        var mapped: [String: JSONValue] = [:]
        mapped.reserveCapacity(dictionary.count)
        for (key, rawValue) in dictionary {
            do {
                mapped[key] = try mapAnySendable(rawValue)
            } catch let failure as DeferredMappingFailure {
                throw failure.appending(.key(key))
            }
        }
        return mapped
    }

    private static func mapAnySendable(_ rawValue: (any Sendable)?) throws -> JSONValue {
        guard let value = rawValue, !(value is NSNull) else {
            return .null
        }
        if let scalar = try mapScalar(value) {
            return scalar
        }
        if let arrayValue = value as? [(any Sendable)?] {
            var mapped: [JSONValue] = []
            mapped.reserveCapacity(arrayValue.count)
            for (index, element) in arrayValue.enumerated() {
                do {
                    mapped.append(try mapAnySendable(element))
                } catch let failure as DeferredMappingFailure {
                    throw failure.appending(.index(index))
                }
            }
            return .array(mapped)
        }
        if let dictionaryValue = value as? [String: (any Sendable)?] {
            return .object(try mapSendableDictionary(dictionaryValue))
        }
        throw DeferredMappingFailure(
            reversedPath: [],
            reason: "unsupported JSON value of type \(type(of: value))"
        )
    }

    private static func mapScalar(_ value: any Sendable) throws -> JSONValue? {
        if let stringValue = value as? String {
            return .string(stringValue)
        }
        if type(of: value) == Bool.self, let boolValue = value as? Bool {
            return .bool(boolValue)
        }
        if type(of: value) == Int.self, let intValue = value as? Int {
            return .integer(Int64(intValue))
        }
        if type(of: value) == Int64.self, let int64Value = value as? Int64 {
            return .integer(int64Value)
        }
        if type(of: value) == Double.self, let doubleValue = value as? Double {
            guard doubleValue.isFinite else {
                throw DeferredMappingFailure(reversedPath: [], reason: "must be a finite number")
            }
            return .double(doubleValue)
        }
        if let numberValue = value as? NSNumber {
            return try mapNSNumber(numberValue)
        }
        return nil
    }

    private static func mapRawJSONDictionary(_ dictionary: [String: Any]) throws -> [String: JSONValue] {
        var mapped: [String: JSONValue] = [:]
        mapped.reserveCapacity(dictionary.count)
        for (key, rawValue) in dictionary {
            do {
                mapped[key] = try mapRawJSONValue(rawValue)
            } catch let failure as DeferredMappingFailure {
                throw failure.appending(.key(key))
            }
        }
        return mapped
    }

    private static func mapRawJSONValue(_ rawValue: Any) throws -> JSONValue {
        if rawValue is NSNull {
            return .null
        }
        if let stringValue = rawValue as? String {
            return .string(stringValue)
        }
        if let numberValue = rawValue as? NSNumber {
            return try mapNSNumber(numberValue)
        }
        if let dictionaryValue = rawValue as? [String: Any] {
            return .object(try mapRawJSONDictionary(dictionaryValue))
        }
        if let arrayValue = rawValue as? [Any] {
            var mapped: [JSONValue] = []
            mapped.reserveCapacity(arrayValue.count)
            for (index, element) in arrayValue.enumerated() {
                do {
                    mapped.append(try mapRawJSONValue(element))
                } catch let failure as DeferredMappingFailure {
                    throw failure.appending(.index(index))
                }
            }
            return .array(mapped)
        }
        throw DeferredMappingFailure(
            reversedPath: [],
            reason: "unsupported JSON value of type \(type(of: rawValue))"
        )
    }

    private static func mapNSNumber(_ numberValue: NSNumber) throws -> JSONValue {
        if CFGetTypeID(numberValue) == CFBooleanGetTypeID() {
            return .bool(numberValue.boolValue)
        }
        let typeCode = numberValue.objCType.pointee
        if typeCode == 0x64 || typeCode == 0x66 {
            let doubleValue = numberValue.doubleValue
            guard doubleValue.isFinite else {
                throw DeferredMappingFailure(reversedPath: [], reason: "must be a finite number")
            }
            return .double(doubleValue)
        }
        if typeCode == 0x51 {
            let unsignedValue = numberValue.uint64Value
            if unsignedValue <= UInt64(Int64.max) {
                return .integer(Int64(unsignedValue))
            }
            let doubleValue = numberValue.doubleValue
            guard doubleValue.isFinite else {
                throw DeferredMappingFailure(reversedPath: [], reason: "must be a finite number")
            }
            return .double(doubleValue)
        }
        return .integer(numberValue.int64Value)
    }
}
