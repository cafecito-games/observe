// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardDiagramOverlayModel {
    internal static func resolveDisplayLabel(
        for targetID: String,
        in document: DashboardMermaidDocument
    ) -> String {
        if let label = document.flowchart.flatMap({ resolveFlowchartDisplayLabel(for: targetID, in: $0) }) {
            return label
        }
        if let label = document.architecture.flatMap({ resolveArchitectureDisplayLabel(for: targetID, in: $0) }) {
            return label
        }
        if let participant = document.sequence?.participants.first(where: { $0.id == targetID }) {
            return participant.label.isEmpty ? participant.id : participant.label
        }
        if let state = document.state, let label = resolveStateDisplayLabel(for: targetID, in: state) {
            return label
        }
        return targetID
    }

    private static func resolveStateDisplayLabel(
        for targetID: String,
        in state: DashboardMermaidStateModel
    ) -> String? {
        if let node = state.states.first(where: { $0.id == targetID }) {
            let description = node.descriptions.first?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return description.isEmpty ? node.id : description
        }
        if let transition = state.transitions.first(where: { $0.selector == targetID }) {
            let trimmedLabel = transition.label.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmedLabel.isEmpty {
                return "\(transition.fromDisplay) to \(transition.toDisplay) (\(trimmedLabel))"
            }
            return "\(transition.fromDisplay) to \(transition.toDisplay)"
        }
        return nil
    }

    private static func resolveFlowchartDisplayLabel(
        for targetID: String,
        in flowchart: DashboardMermaidFlowchartModel
    ) -> String? {
        if let node = flowchart.nodes.first(where: { $0.id == targetID }) {
            let text = node.label.text.trimmingCharacters(in: .whitespacesAndNewlines)
            return text.isEmpty ? node.id : text
        }
        if let edge = flowchart.edges.first(where: { $0.userDefinedID && $0.id == targetID }) {
            let text = edge.label?.text.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return text.isEmpty ? edge.id : text
        }
        return nil
    }

    private static func resolveArchitectureDisplayLabel(
        for targetID: String,
        in architecture: DashboardMermaidArchitectureModel
    ) -> String? {
        if let service = architecture.services.first(where: { $0.id == targetID }) {
            return service.label.isEmpty ? service.id : service.label
        }
        if let group = architecture.groups.first(where: { $0.id == targetID }) {
            return group.label.isEmpty ? group.id : group.label
        }
        if let edge = architecture.edges.first(where: { $0.selector == targetID }) {
            let leftLabel = architectureEndpointLabel(for: edge.leftID, in: architecture)
            let rightLabel = architectureEndpointLabel(for: edge.rightID, in: architecture)
            let base = "\(leftLabel) to \(rightLabel)"
            let trimmedLabel = edge.label.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmedLabel.isEmpty ? base : "\(base) (\(trimmedLabel))"
        }
        return nil
    }

    private static func architectureEndpointLabel(
        for endpointID: String,
        in model: DashboardMermaidArchitectureModel
    ) -> String {
        if let service = model.services.first(where: { $0.id == endpointID }), !service.label.isEmpty {
            return service.label
        }
        if let group = model.groups.first(where: { $0.id == endpointID }), !group.label.isEmpty {
            return group.label
        }
        return endpointID
    }
}
