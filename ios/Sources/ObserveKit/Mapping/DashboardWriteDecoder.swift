// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Strict bounded JSON decoders for dashboard write responses and structured 409/422 problems.
internal enum DashboardWriteDecoder: Sendable {
    internal static func decodeSubmissionOutcome(
        from data: Data,
        expectedName: String? = nil,
        expectedDryRun: Bool? = nil,
        maxBytes: Int = DashboardDecoder.defaultMaxResponseBytes
    ) throws -> DashboardSubmissionOutcome {
        let root = try parseBoundedObject(
            from: data,
            maxBytes: maxBytes,
            context: "Dashboard submission response"
        )

        let name = try DashboardDecoder.requireIdentifierString(in: root, key: "name", path: "name")
        if let expectedName, name != expectedName {
            throw ObserveError.decodingFailed(
                message: "Dashboard submission identity mismatch: response name '\(name)' "
                    + "does not match requested '\(expectedName)'."
            )
        }

        let revision = try DashboardDecoder.requirePositiveInt64(in: root, key: "revision", path: "revision")
        let isDryRun = try requireStrictBool(in: root, key: "dry_run", path: "dry_run")
        if let expectedDryRun, isDryRun != expectedDryRun {
            throw ObserveError.decodingFailed(
                message: "Dashboard submission dry_run mismatch: expected \(expectedDryRun), got \(isDryRun)."
            )
        }

        let createdAt = try DashboardDecoder.requireTimestamp(in: root, key: "created_at", path: "created_at")
        let updatedAt = try DashboardDecoder.requireTimestamp(in: root, key: "updated_at", path: "updated_at")
        let updatedBy = try DashboardDecoder.requireString(in: root, key: "updated_by", path: "updated_by")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let diffObject = try DashboardDecoder.requireObject(in: root, key: "diff", path: "diff")
        let diff = try decodeDiff(diffObject, path: "diff")

        return DashboardSubmissionOutcome(
            name: name,
            revision: revision,
            isDryRun: isDryRun,
            createdAt: createdAt,
            updatedAt: updatedAt,
            updatedBy: updatedBy,
            diff: diff
        )
    }

    internal static func decodeDeleteConfirmation(
        from data: Data,
        expectedName: String? = nil,
        maxBytes: Int = DashboardDecoder.defaultMaxResponseBytes
    ) throws -> DashboardDeleteConfirmation {
        let root = try parseBoundedObject(
            from: data,
            maxBytes: maxBytes,
            context: "Dashboard delete response"
        )

        let name = try DashboardDecoder.requireIdentifierString(in: root, key: "name", path: "name")
        if let expectedName, name != expectedName {
            throw ObserveError.decodingFailed(
                message: "Dashboard delete identity mismatch: response name '\(name)' "
                    + "does not match requested '\(expectedName)'."
            )
        }

        let deleted = try requireStrictBool(in: root, key: "deleted", path: "deleted")
        guard deleted else {
            throw ObserveError.decodingFailed(
                message: "Dashboard delete response for '\(name)' reported deleted=false."
            )
        }

        return DashboardDeleteConfirmation(name: name, deleted: true)
    }

    internal static func decodeConflictMetadata(from data: Data) -> DashboardConflictMetadata {
        let trimmedMessage = ObservePipelineTransport.decodeErrorMessage(from: data)
        guard !data.isEmpty,
            let decoded = try? JSONDecoder().decode(JSONValue.self, from: data),
            case .object(let object) = decoded
        else {
            return DashboardConflictMetadata(message: trimmedMessage, currentRevision: 0)
        }

        let currentRevision: Int64
        if case .integer(let revisionValue) = object["revision"], revisionValue >= 0 {
            currentRevision = revisionValue
        } else {
            currentRevision = 0
        }

        let updatedAt: Date?
        if case .string(let rawTimestamp) = object["updated_at"] {
            let trimmed = rawTimestamp.trimmingCharacters(in: .whitespacesAndNewlines)
            updatedAt = trimmed.isEmpty ? nil : try? ObserveDateTranscoder().decode(trimmed)
        } else {
            updatedAt = nil
        }

        let updatedBy: String?
        if case .string(let rawActor) = object["updated_by"] {
            let trimmed = rawActor.trimmingCharacters(in: .whitespacesAndNewlines)
            updatedBy = trimmed.isEmpty ? nil : trimmed
        } else {
            updatedBy = nil
        }

        let message = extractProblemMessage(from: object) ?? trimmedMessage
        return DashboardConflictMetadata(
            message: message,
            currentRevision: currentRevision,
            updatedAt: updatedAt,
            updatedBy: updatedBy
        )
    }

    internal static func decodeValidationFailure(from data: Data) -> DashboardValidationFailure {
        let fallbackMessage = ObservePipelineTransport.decodeErrorMessage(from: data)
        guard !data.isEmpty,
            let decoded = try? JSONDecoder().decode(JSONValue.self, from: data),
            case .object(let object) = decoded
        else {
            return DashboardValidationFailure(message: fallbackMessage, findings: [])
        }

        let message = extractProblemMessage(from: object) ?? fallbackMessage
        var findings: [DashboardValidationFinding] = []

        if case .array(let structuredItems) = object["validation_errors"] {
            for item in structuredItems {
                guard case .object(let findingObject) = item else {
                    continue
                }
                let findingMessage = nonEmptyString(findingObject["message"]) ?? ""
                guard !findingMessage.isEmpty else {
                    continue
                }
                findings.append(
                    DashboardValidationFinding(
                        sectionID: nonEmptyString(findingObject["section_id"]),
                        rowIndex: optionalInt(findingObject["row_index"]),
                        widgetIndex: optionalInt(findingObject["widget_index"]),
                        field: nonEmptyString(findingObject["field"]),
                        message: findingMessage
                    )
                )
            }
        }

        if findings.isEmpty, case .array(let humaErrors) = object["errors"] {
            for item in humaErrors {
                guard case .object(let errorObject) = item else {
                    continue
                }
                let findingMessage = nonEmptyString(errorObject["message"]) ?? ""
                guard !findingMessage.isEmpty else {
                    continue
                }
                findings.append(
                    DashboardValidationFinding(
                        field: nonEmptyString(errorObject["location"]),
                        message: findingMessage
                    )
                )
            }
        }

        return DashboardValidationFailure(message: message, findings: findings)
    }
}

extension DashboardWriteDecoder {
    private static func decodeDiff(_ object: [String: JSONValue], path: String) throws -> DashboardDiff {
        let sectionsAdded = try requireStringArray(in: object, key: "sections_added", path: "\(path).sections_added")
        let sectionsRemoved = try requireStringArray(
            in: object,
            key: "sections_removed",
            path: "\(path).sections_removed"
        )
        let widgetsAdded = try requireWidgetChanges(in: object, key: "widgets_added", path: "\(path).widgets_added")
        let widgetsRemoved = try requireWidgetChanges(
            in: object,
            key: "widgets_removed",
            path: "\(path).widgets_removed"
        )
        let widgetsChanged = try requireWidgetChanges(
            in: object,
            key: "widgets_changed",
            path: "\(path).widgets_changed"
        )
        return DashboardDiff(
            sectionsAdded: sectionsAdded,
            sectionsRemoved: sectionsRemoved,
            widgetsAdded: widgetsAdded,
            widgetsRemoved: widgetsRemoved,
            widgetsChanged: widgetsChanged
        )
    }

    private static func requireWidgetChanges(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> [DashboardWidgetChange] {
        guard let rawValue = object[key], case .array(let elements) = rawValue else {
            throw DashboardDecoder.decodingFailure(path: path, reason: "required array of widget changes is missing")
        }
        return try elements.enumerated().map { index, element in
            let itemPath = "\(path)[\(index)]"
            guard case .object(let itemObject) = element else {
                throw DashboardDecoder.decodingFailure(path: itemPath, reason: "expected JSON object")
            }
            let section = try DashboardDecoder.requireString(
                in: itemObject,
                key: "section",
                path: "\(itemPath).section"
            )
            let row = try requireNonNegativeInt(in: itemObject, key: "row", path: "\(itemPath).row")
            let widget = try requireNonNegativeInt(in: itemObject, key: "widget", path: "\(itemPath).widget")
            let type = try DashboardDecoder.optionalNonEmptyString(
                in: itemObject,
                key: "type",
                path: "\(itemPath).type"
            )
            let title = try DashboardDecoder.optionalNonEmptyString(
                in: itemObject,
                key: "title",
                path: "\(itemPath).title"
            )
            return DashboardWidgetChange(
                section: section,
                row: row,
                widget: widget,
                type: type,
                title: title
            )
        }
    }

    private static func requireStringArray(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> [String] {
        guard let rawValue = object[key], case .array(let elements) = rawValue else {
            throw DashboardDecoder.decodingFailure(path: path, reason: "required array of strings is missing")
        }
        return try elements.enumerated().map { index, element in
            guard case .string(let stringValue) = element else {
                throw DashboardDecoder.decodingFailure(path: "\(path)[\(index)]", reason: "expected string")
            }
            return stringValue
        }
    }

    private static func requireStrictBool(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Bool {
        guard let rawValue = object[key], case .bool(let boolValue) = rawValue else {
            throw DashboardDecoder.decodingFailure(path: path, reason: "required boolean is missing or invalid")
        }
        return boolValue
    }

    private static func requireNonNegativeInt(
        in object: [String: JSONValue],
        key: String,
        path: String
    ) throws -> Int {
        guard let rawValue = object[key], case .integer(let integerValue) = rawValue,
            integerValue >= 0, let converted = Int(exactly: integerValue)
        else {
            throw DashboardDecoder.decodingFailure(
                path: path,
                reason: "required non-negative integer is missing or invalid"
            )
        }
        return converted
    }

    private static func parseBoundedObject(
        from data: Data,
        maxBytes: Int,
        context: String
    ) throws -> [String: JSONValue] {
        guard maxBytes > 0 else {
            throw ObserveError.decodingFailed(message: "\(context) max size must be positive.")
        }
        guard !data.isEmpty else {
            throw ObserveError.decodingFailed(message: "\(context) body is empty.")
        }
        guard data.count <= maxBytes else {
            throw ObserveError.decodingFailed(
                message: "\(context) exceeds maximum allowed size of \(maxBytes) bytes."
            )
        }

        let decoded: JSONValue
        do {
            decoded = try JSONDecoder().decode(JSONValue.self, from: data)
        } catch {
            throw ObserveError.decodingFailed(
                message: "Malformed \(context.lowercased()) JSON: \(ObserveError.classify(error).localizedDescription)"
            )
        }
        try DashboardCanonicalJSON.validateFiniteNumbers(in: decoded, path: "")
        guard case .object(let object) = decoded else {
            throw ObserveError.decodingFailed(message: "\(context) must be a JSON object.")
        }
        return object
    }

    private static func extractProblemMessage(from object: [String: JSONValue]) -> String? {
        for key in ["detail", "error", "title"] {
            if let value = nonEmptyString(object[key]) {
                return value
            }
        }
        return nil
    }

    private static func nonEmptyString(_ value: JSONValue?) -> String? {
        guard case .string(let stringValue) = value else {
            return nil
        }
        let trimmed = stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func optionalInt(_ value: JSONValue?) -> Int? {
        guard case .integer(let integerValue) = value else {
            return nil
        }
        return Int(exactly: integerValue)
    }
}
