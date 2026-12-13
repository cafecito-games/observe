// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lossless mutable draft of one `timeseries` event annotation entry preserving unrecognized
/// sibling keys.
public struct DashboardWidgetAnnotationDraft: Sendable, Hashable, Identifiable {
    public let id: UUID
    public internal(set) var query: String
    public internal(set) var kind: DashboardAnnotationKind
    public internal(set) var label: String?
    public internal(set) var labelField: String?
    public internal(set) var limit: Int?
    public internal(set) var rawObject: [String: JSONValue]

    public var unknownFields: [String: JSONValue] {
        DashboardEditKnownKeys.extractUnknown(
            from: rawObject,
            knownKeys: DashboardEditKnownKeys.widgetAnnotation
        )
    }

    public init(
        id: UUID = UUID(),
        query: String,
        kind: DashboardAnnotationKind,
        label: String? = nil,
        labelField: String? = nil,
        limit: Int? = nil,
        rawObject: [String: JSONValue]? = nil
    ) {
        self.id = id
        self.query = query
        self.kind = kind
        self.label = label
        self.labelField = labelField
        self.limit = limit
        if let rawObject {
            self.rawObject = rawObject
        } else {
            var object: [String: JSONValue] = [
                "query": .string(query),
                "kind": .string(kind.rawValue),
            ]
            if let label, !label.isEmpty { object["label"] = .string(label) }
            if let labelField, !labelField.isEmpty { object["label_field"] = .string(labelField) }
            if let limit { object["limit"] = .integer(Int64(limit)) }
            self.rawObject = object
        }
    }

    public func duplicateWithFreshIdentity(newID: UUID = UUID()) -> DashboardWidgetAnnotationDraft {
        DashboardWidgetAnnotationDraft(
            id: newID,
            query: query,
            kind: kind,
            label: label,
            labelField: labelField,
            limit: limit,
            rawObject: rawObject
        )
    }
}

/// Transactional mutation helper for ``DashboardWidgetAnnotationDraft`` preserving unknown keys.
public struct DashboardWidgetAnnotationMutation: Sendable {
    internal var draft: DashboardWidgetAnnotationDraft
    private let widgetID: UUID
    private let rawType: String

    public var query: String { draft.query }
    public var kind: DashboardAnnotationKind { draft.kind }
    public var label: String? { draft.label }
    public var labelField: String? { draft.labelField }
    public var limit: Int? { draft.limit }

    public init(
        draft: DashboardWidgetAnnotationDraft,
        widgetID: UUID = UUID(),
        rawType: String = DashboardWidgetType.timeseries.rawValue
    ) {
        self.draft = draft
        self.widgetID = widgetID
        self.rawType = rawType
    }

    public mutating func setQuery(_ newQuery: String) {
        guard newQuery != draft.query else { return }
        draft.query = newQuery
        draft.rawObject["query"] = .string(newQuery)
    }

    public mutating func setKind(_ newKind: DashboardAnnotationKind) {
        guard newKind != draft.kind else { return }
        draft.kind = newKind
        draft.rawObject["kind"] = .string(newKind.rawValue)
    }

    public mutating func setLabel(_ newLabel: String?) {
        let normalized = newLabel.flatMap { $0.isEmpty ? nil : $0 }
        guard normalized != draft.label else { return }
        draft.label = normalized
        if let normalized {
            draft.rawObject["label"] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: "label")
        }
    }

    public mutating func setLabelField(_ newLabelField: String?) {
        let normalized = newLabelField.flatMap { $0.isEmpty ? nil : $0 }
        guard normalized != draft.labelField else { return }
        draft.labelField = normalized
        if let normalized {
            draft.rawObject["label_field"] = .string(normalized)
        } else {
            draft.rawObject.removeValue(forKey: "label_field")
        }
    }

    public mutating func setLimit(_ newLimit: Int?) throws {
        if let newLimit {
            guard (0...DashboardWidgetAnnotation.maxLimit).contains(newLimit) else {
                throw DashboardEditError.invalidFieldValue(
                    entity: .widget(id: widgetID, rawType: rawType, field: "annotations"),
                    reason: "limit must be between 0 and \(DashboardWidgetAnnotation.maxLimit) (got \(newLimit))."
                )
            }
        }
        guard newLimit != draft.limit else { return }
        draft.limit = newLimit
        if let newLimit {
            draft.rawObject["limit"] = .integer(Int64(newLimit))
        } else {
            draft.rawObject.removeValue(forKey: "limit")
        }
    }

    public func build() -> DashboardWidgetAnnotationDraft {
        draft
    }
}

extension DashboardCanonicalCompiler {
    internal static func buildAnnotations(
        _ annotations: [DashboardWidgetAnnotation],
        rawWidget: [String: JSONValue]
    ) -> [DashboardWidgetAnnotationDraft] {
        let rawAnnotations = rawWidget["annotations"]?.arrayValue ?? []
        return annotations.enumerated().map { index, annotation in
            let rawObject = (index < rawAnnotations.count ? rawAnnotations[index].objectValue : nil)
            return DashboardWidgetAnnotationDraft(
                query: annotation.query,
                kind: annotation.kind,
                label: annotation.label,
                labelField: annotation.labelField,
                limit: annotation.limit,
                rawObject: rawObject
            )
        }
    }
}
