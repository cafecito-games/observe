// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardDiagramOverlayModel {
    internal static func resolveSequenceTargetOrder(
        declaredTargets: [String],
        in document: DashboardMermaidDocument
    ) -> [String] {
        guard let sequence = document.sequence else {
            return declaredTargets
        }
        let declaredSet = Set(declaredTargets)
        var ordered: [String] = []
        ordered.reserveCapacity(declaredTargets.count)
        var emitted: Set<String> = []

        for participant in sequence.participants where declaredSet.contains(participant.id) {
            if emitted.insert(participant.id).inserted {
                ordered.append(participant.id)
            }
        }
        for observeID in collectSequenceAnnotatedMessageIDs(in: sequence.statements)
        where declaredSet.contains(observeID) {
            if emitted.insert(observeID).inserted {
                ordered.append(observeID)
            }
        }
        for target in declaredTargets where emitted.insert(target).inserted {
            ordered.append(target)
        }
        return ordered
    }

    internal static func resolveSequenceDisplayLabel(
        for targetID: String,
        in sequence: DashboardMermaidSequenceModel
    ) -> String? {
        if let participant = sequence.participants.first(where: { $0.id == targetID }) {
            let label = participant.label.trimmingCharacters(in: .whitespacesAndNewlines)
            if !label.isEmpty && label != participant.id {
                return "\(label) (\(participant.id))"
            }
            return participant.id
        }
        if let message = findSequenceMessage(observeID: targetID, in: sequence.statements) {
            let text = message.text.trimmingCharacters(in: .whitespacesAndNewlines)
            return text.isEmpty
                ? "\(message.from) → \(message.to)"
                : "\(message.from) → \(message.to): \(text)"
        }
        return nil
    }

    internal static func findSequenceMessage(
        observeID: String,
        in statements: [DashboardMermaidSequenceStatement]
    ) -> DashboardMermaidSequenceMessage? {
        for statement in statements {
            switch statement {
            case .message(let message) where message.observeID == observeID:
                return message
            case .fragment(let fragment):
                for section in fragment.sections {
                    if let match = findSequenceMessage(observeID: observeID, in: section.statements) {
                        return match
                    }
                }
            case .rect(let rect):
                if let match = findSequenceMessage(observeID: observeID, in: rect.statements) {
                    return match
                }
            case .message, .note, .activation, .autonumber:
                break
            }
        }
        return nil
    }

    private static func collectSequenceAnnotatedMessageIDs(
        in statements: [DashboardMermaidSequenceStatement]
    ) -> [String] {
        var ids: [String] = []
        for statement in statements {
            switch statement {
            case .message(let message) where !message.observeID.isEmpty:
                ids.append(message.observeID)
            case .fragment(let fragment):
                for section in fragment.sections {
                    ids.append(contentsOf: collectSequenceAnnotatedMessageIDs(in: section.statements))
                }
            case .rect(let rect):
                ids.append(contentsOf: collectSequenceAnnotatedMessageIDs(in: rect.statements))
            case .message, .note, .activation, .autonumber:
                break
            }
        }
        return ids
    }
}
