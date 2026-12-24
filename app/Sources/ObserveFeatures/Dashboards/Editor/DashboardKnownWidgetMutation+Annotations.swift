// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardKnownWidgetMutation {
    /// Replaces the widget's `annotations` array while validating bounded limits and finite JSON
    /// numbers and preserving each entry's unknown keys.
    public mutating func setAnnotations(_ annotations: [DashboardWidgetAnnotationDraft]) throws {
        var encoded: [JSONValue] = []
        encoded.reserveCapacity(annotations.count)

        for (index, annotation) in annotations.enumerated() {
            if let limit = annotation.limit, !(0...DashboardWidgetAnnotation.maxLimit).contains(limit) {
                throw DashboardEditError.invalidFieldValue(
                    entity: .widget(id: draft.id, rawType: draft.rawType, field: "annotations[\(index)].limit"),
                    reason:
                        "limit must be between 0 and \(DashboardWidgetAnnotation.maxLimit) (got \(limit))."
                )
            }
            var itemObject = annotation.rawObject
            itemObject["query"] = .string(annotation.query)
            itemObject["kind"] = .string(annotation.kind.rawValue)
            if let label = annotation.label, !label.isEmpty {
                itemObject["label"] = .string(label)
            } else {
                itemObject.removeValue(forKey: "label")
            }
            if let labelField = annotation.labelField, !labelField.isEmpty {
                itemObject["label_field"] = .string(labelField)
            } else {
                itemObject.removeValue(forKey: "label_field")
            }
            if let limit = annotation.limit {
                itemObject["limit"] = .integer(Int64(limit))
            } else {
                itemObject.removeValue(forKey: "limit")
            }
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(itemObject),
                entity: .widget(id: draft.id, rawType: draft.rawType, field: "annotations[\(index)]"),
                path: "annotations[\(index)]"
            )
            encoded.append(.object(itemObject))
        }

        draft.annotations = annotations.enumerated().map { index, annotation in
            var copy = annotation
            if case .object(let updatedObject) = encoded[index] {
                copy.rawObject = updatedObject
            }
            return copy
        }
        if encoded.isEmpty {
            draft.rawObject.removeValue(forKey: "annotations")
        } else {
            draft.rawObject["annotations"] = .array(encoded)
        }
    }
}
