// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Deterministic lossless decoder and canonical JSON compiler for dashboard edit drafts.
///
/// Emits compact UTF-8 JSON with sorted object keys and unescaped forward slashes matching
/// ObserveKit's `DashboardCanonicalJSON` wire format, without ever serializing ephemeral UUIDs
/// or dropping untouched unknown fields or unsupported widgets.
public enum DashboardCanonicalCompiler: Sendable {
    /// Losslessly decodes raw canonical or wire JSON bytes into a mutable ``DashboardDocumentDraft``,
    /// preserving the exact raw JSON object at every nesting level.
    public static func decodeDraft(
        from rawJSON: Data,
        matchingBaseline baseline: DashboardDocumentDraft? = nil
    ) throws -> DashboardDocumentDraft {
        let document: DashboardDocument
        do {
            document = try DashboardDecoder.decodeDocument(from: rawJSON)
        } catch {
            throw DashboardEditError.invalidBaseline(message: error.localizedDescription)
        }
        let rootObject = try decodeRootJSONObject(from: document.rawJSON)
        return buildDraft(from: document, rootObject: rootObject, matchingBaseline: baseline)
    }

    /// Compiles `draft` into canonical UTF-8 JSON bytes and a verified ObserveKit
    /// ``DashboardDocument``, recomputing wire positions strictly at compilation time.
    public static func compile(_ draft: DashboardDocumentDraft) throws -> DashboardCompiledSnapshot {
        let built = try buildCanonicalRootObject(for: draft)
        let canonicalJSON = try encodeCanonicalJSON(built.object, entity: .board(field: nil))
        let decodedDocument: DashboardDocument
        do {
            decodedDocument = try DashboardDecoder.decodeDocument(from: canonicalJSON)
        } catch {
            throw DashboardEditError.compilationFailed(
                entity: .board(field: nil),
                message: error.localizedDescription
            )
        }
        return DashboardCompiledSnapshot(
            canonicalJSON: decodedDocument.rawJSON,
            document: decodedDocument,
            sectionIndicesByID: built.sectionIndicesByID,
            rowPositionsByID: built.rowPositionsByID,
            widgetPositionsByID: built.widgetPositionsByID
        )
    }

    /// Compiles `draft` into its canonical `[String: JSONValue]` dictionary representation.
    public static func canonicalJSONObject(
        for draft: DashboardDocumentDraft
    ) throws -> [String: JSONValue] {
        try buildCanonicalRootObject(for: draft).object
    }

    /// Encodes a `[String: JSONValue]` object into compact canonical UTF-8 JSON with sorted keys,
    /// unescaped forward slashes, and strict finite-number validation.
    public static func encodeCanonicalJSON(
        _ object: [String: JSONValue],
        entity: DashboardEditEntityRef = .board(field: nil)
    ) throws -> Data {
        try DashboardEditValidation.validateFiniteNumbers(
            in: .object(object),
            entity: entity,
            path: ""
        )
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        do {
            return try encoder.encode(JSONValue.object(object))
        } catch {
            throw DashboardEditError.compilationFailed(
                entity: entity,
                message: error.localizedDescription
            )
        }
    }
}

extension DashboardCanonicalCompiler {
    internal struct BuiltDocument {
        let object: [String: JSONValue]
        let sectionIndicesByID: [UUID: Int]
        let rowPositionsByID: [UUID: DashboardRowPosition]
        let widgetPositionsByID: [UUID: DashboardWidgetPosition]
    }

    internal static func buildCanonicalRootObject(
        for draft: DashboardDocumentDraft
    ) throws -> BuiltDocument {
        let header = try validateRootHeader(draft)
        try validateRootUnknownFields(draft)

        var root = draft.rawObject
        root["version"] = .integer(Int64(draft.version))
        root["dashboard"] = .string(header.dashboardID)
        setTrimmedPreservingRaw("title", semanticValue: header.title, in: &root)

        try compileVariables(from: draft, into: &root)
        try compileGlance(from: draft, into: &root)
        try compileNamedQueries(from: draft, into: &root)
        try compileNamedFormulas(from: draft, into: &root)

        let compiledSections = try compileSections(from: draft)
        root["sections"] = .array(compiledSections.sectionValues)

        return BuiltDocument(
            object: root,
            sectionIndicesByID: compiledSections.sectionIndicesByID,
            rowPositionsByID: compiledSections.rowPositionsByID,
            widgetPositionsByID: compiledSections.widgetPositionsByID
        )
    }

    private static func validateRootHeader(
        _ draft: DashboardDocumentDraft
    ) throws -> (dashboardID: String, title: String) {
        guard draft.version >= 1 else {
            throw DashboardEditError.invalidFieldValue(
                entity: .board(field: "version"),
                reason: "schema version must be at least 1 (got \(draft.version))."
            )
        }
        let dashboardID = try DashboardEditValidation.requireIdentifier(
            draft.dashboard,
            entity: .board(field: "dashboard")
        )
        let title = try DashboardEditValidation.requireNonEmptyString(
            draft.title,
            entity: .board(field: "title")
        )
        if let range = draft.range {
            _ = try DashboardEditValidation.normalizeOptionalDuration(
                range,
                entity: .board(field: "range")
            )
        }
        if let refresh = draft.refresh {
            _ = try DashboardEditValidation.normalizeOptionalDuration(
                refresh,
                entity: .board(field: "refresh")
            )
        }
        return (dashboardID, title)
    }

    private static func validateRootUnknownFields(_ draft: DashboardDocumentDraft) throws {
        for key in draft.rawObject.keys.sorted() where !DashboardEditKnownKeys.document.contains(key) {
            if let value = draft.rawObject[key] {
                try DashboardEditValidation.validateFiniteNumbers(
                    in: value,
                    entity: .board(field: key),
                    path: key
                )
            }
        }
    }

    private static func compileVariables(
        from draft: DashboardDocumentDraft,
        into root: inout [String: JSONValue]
    ) throws {
        if draft.variables.isEmpty {
            if draft.hasMutatedVariables { root.removeValue(forKey: "variables") }
            return
        }
        var compiledVariables: [JSONValue] = []
        compiledVariables.reserveCapacity(draft.variables.count)
        for variable in draft.variables {
            let name = try DashboardEditValidation.requireIdentifier(
                variable.name,
                entity: .variable(id: variable.id, name: variable.name, field: "name")
            )
            var object = variable.rawObject
            object["name"] = .string(name)
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(object),
                entity: .variable(id: variable.id, name: name, field: nil),
                path: "variables.\(name)"
            )
            compiledVariables.append(.object(object))
        }
        root["variables"] = .array(compiledVariables)
    }

    private static func compileGlance(
        from draft: DashboardDocumentDraft,
        into root: inout [String: JSONValue]
    ) throws {
        guard let glance = draft.glance else {
            if draft.hasMutatedGlance { root.removeValue(forKey: "glance") }
            return
        }
        try DashboardEditValidation.validateFiniteNumbers(
            in: .object(glance.rawObject),
            entity: .glance(field: nil),
            path: "glance"
        )
        root["glance"] = .object(glance.rawObject)
    }

    private static func compileNamedQueries(
        from draft: DashboardDocumentDraft,
        into root: inout [String: JSONValue]
    ) throws {
        if draft.queries.isEmpty {
            if draft.hasMutatedQueries { root.removeValue(forKey: "queries") }
            return
        }
        var queryMap: [String: JSONValue] = [:]
        queryMap.reserveCapacity(draft.queries.count)
        for query in draft.queries {
            let name = try DashboardEditValidation.requireIdentifier(
                query.name,
                entity: .namedQuery(id: query.id, name: query.name, field: "name")
            )
            guard queryMap[name] == nil else {
                throw DashboardEditError.duplicateIdentifier(
                    entity: .namedQuery(id: query.id, name: name, field: "name"),
                    identifier: name
                )
            }
            if let top = query.top, top < 0 {
                throw DashboardEditError.invalidFieldValue(
                    entity: .namedQuery(id: query.id, name: name, field: "top"),
                    reason: "must be non-negative (got \(top))."
                )
            }
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(query.rawObject),
                entity: .namedQuery(id: query.id, name: name, field: nil),
                path: "queries.\(name)"
            )
            queryMap[name] = .object(query.rawObject)
        }
        root["queries"] = .object(queryMap)
    }

    internal static func setTrimmedPreservingRaw(
        _ key: String,
        semanticValue: String,
        in object: inout [String: JSONValue]
    ) {
        if case .string(let existing) = object[key] {
            if existing.trimmingCharacters(in: .whitespacesAndNewlines) == semanticValue {
                return
            }
        }
        object[key] = .string(semanticValue)
    }

    private static func compileNamedFormulas(
        from draft: DashboardDocumentDraft,
        into root: inout [String: JSONValue]
    ) throws {
        if draft.formulas.isEmpty {
            if draft.hasMutatedFormulas { root.removeValue(forKey: "formulas") }
            return
        }
        var formulaMap: [String: JSONValue] = [:]
        formulaMap.reserveCapacity(draft.formulas.count)
        for formula in draft.formulas {
            let name = try DashboardEditValidation.requireIdentifier(
                formula.name,
                entity: .namedFormula(id: formula.id, name: formula.name, field: "name")
            )
            guard formulaMap[name] == nil else {
                throw DashboardEditError.duplicateIdentifier(
                    entity: .namedFormula(id: formula.id, name: name, field: "name"),
                    identifier: name
                )
            }
            formulaMap[name] = .string(formula.expression)
        }
        root["formulas"] = .object(formulaMap)
    }
}
