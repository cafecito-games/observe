// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Selectable bindable target option shown in the iPad diagram inspector target picker while
/// persisting the exact canonical target identifier (`id`).
public struct DashboardDiagramInspectorTargetOption: Sendable, Equatable, Identifiable {
    public let id: String
    public let kind: DashboardMermaidTargetKind
    public let kindBadge: String
    public let displayLabel: String

    public var pickerLabel: String {
        "\(kindBadge) · \(displayLabel)"
    }

    public init(
        id: String,
        kind: DashboardMermaidTargetKind,
        kindBadge: String,
        displayLabel: String
    ) {
        self.id = id
        self.kind = kind
        self.kindBadge = kindBadge
        self.displayLabel = displayLabel
    }
}

/// Resolved bindable targets and read-only ambiguous selector advisories for a Mermaid diagram draft.
public struct DashboardDiagramInspectorTargets: Sendable, Equatable {
    public static let empty = DashboardDiagramInspectorTargets(bindable: [], ambiguousSelectors: [])

    public let bindable: [DashboardDiagramInspectorTargetOption]
    public let ambiguousSelectors: [String]

    public init(
        bindable: [DashboardDiagramInspectorTargetOption],
        ambiguousSelectors: [String]
    ) {
        self.bindable = bindable
        self.ambiguousSelectors = ambiguousSelectors
    }

    public static func resolve(for rawSource: String?) -> DashboardDiagramInspectorTargets {
        guard let source = rawSource,
            !source.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            let parsed = try? DashboardMermaidParser.parse(source),
            DashboardDiagramSyntaxSupport.isEnabled(parsed.syntax)
        else {
            return .empty
        }

        let options = parsed.targets.bindable.map { target in
            DashboardDiagramInspectorTargetOption(
                id: target.id,
                kind: target.kind,
                kindBadge: badge(for: target.kind),
                displayLabel: displayLabel(for: target, in: parsed)
            )
        }
        let ambiguous = parsed.targets.ambiguous.map(\.id)
        return DashboardDiagramInspectorTargets(bindable: options, ambiguousSelectors: ambiguous)
    }

    private static func badge(for kind: DashboardMermaidTargetKind) -> String {
        switch kind {
        case .node: return "Node"
        case .edge: return "Edge"
        case .service: return "Service"
        case .group: return "Group"
        case .connection: return "Connection"
        case .participant: return "Participant"
        case .message: return "Message"
        case .state: return "State"
        case .transition: return "Transition"
        }
    }

    private static func displayLabel(
        for target: DashboardMermaidTarget,
        in document: DashboardMermaidDocument
    ) -> String {
        if let architecture = document.architecture {
            return architectureDisplayLabel(for: target, in: architecture)
        }
        if let flowchart = document.flowchart {
            return flowchartDisplayLabel(for: target, in: flowchart)
        }
        if let sequence = document.sequence {
            return sequenceDisplayLabel(for: target, in: sequence)
        }
        if let state = document.state {
            return stateDisplayLabel(for: target, in: state)
        }
        return target.id
    }

    private static func sequenceDisplayLabel(
        for target: DashboardMermaidTarget,
        in model: DashboardMermaidSequenceModel
    ) -> String {
        switch target.kind {
        case .participant:
            if let participant = model.participants.first(where: { $0.id == target.id }) {
                let alias = participant.label.trimmingCharacters(in: .whitespacesAndNewlines)
                return alias.isEmpty || alias == participant.id ? participant.id : "\(alias) (\(participant.id))"
            }
        case .message:
            if let message = DashboardDiagramOverlayModel.findSequenceMessage(
                observeID: target.id,
                in: model.statements
            ) {
                let text = message.text.trimmingCharacters(in: .whitespacesAndNewlines)
                let summary =
                    text.isEmpty
                    ? "\(message.from) → \(message.to)"
                    : "\(message.from) → \(message.to): \(text)"
                return "\(summary) (\(target.id))"
            }
        default:
            break
        }
        return target.id
    }

    private static func architectureDisplayLabel(
        for target: DashboardMermaidTarget,
        in model: DashboardMermaidArchitectureModel
    ) -> String {
        switch target.kind {
        case .service:
            if let service = model.services.first(where: { $0.id == target.id }) {
                let label = service.label.trimmingCharacters(in: .whitespacesAndNewlines)
                return label.isEmpty ? service.id : "\(label) (\(service.id))"
            }
        case .group:
            if let group = model.groups.first(where: { $0.id == target.id }) {
                let label = group.label.trimmingCharacters(in: .whitespacesAndNewlines)
                return label.isEmpty ? group.id : "\(label) (\(group.id))"
            }
        case .connection:
            if let edge = model.edges.first(where: { $0.selector == target.id }) {
                let leftLabel = endpointLabel(for: edge.leftID, in: model)
                let rightLabel = endpointLabel(for: edge.rightID, in: model)
                return "\(leftLabel):\(edge.leftSide.rawValue) → "
                    + "\(edge.rightSide.rawValue):\(rightLabel) (\(edge.selector))"
            }
        default:
            break
        }
        return target.id
    }

    private static func flowchartDisplayLabel(
        for target: DashboardMermaidTarget,
        in model: DashboardMermaidFlowchartModel
    ) -> String {
        if target.kind == .node {
            if let node = model.nodes.first(where: { $0.id == target.id }) {
                let label = node.label.text.trimmingCharacters(in: .whitespacesAndNewlines)
                return label.isEmpty || label == node.id ? node.id : "\(label) (\(node.id))"
            }
        }
        if target.kind == .edge {
            if let edge = model.edges.first(where: { $0.userDefinedID && $0.id == target.id }) {
                let label = edge.label?.text.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                return label.isEmpty ? edge.id : "\(label) (\(edge.id))"
            }
        }
        return target.id
    }

    private static func stateDisplayLabel(
        for target: DashboardMermaidTarget,
        in model: DashboardMermaidStateModel
    ) -> String {
        if target.kind == .state {
            if let node = model.states.first(where: { $0.id == target.id }) {
                let description = node.descriptions.first?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                return description.isEmpty || description == node.id ? node.id : "\(description) (\(node.id))"
            }
        }
        if target.kind == .transition {
            if let transition = model.transitions.first(where: { $0.selector == target.id }) {
                let trimmedLabel = transition.label.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedLabel.isEmpty {
                    return "\(transition.fromDisplay) → \(transition.toDisplay): \(trimmedLabel)"
                }
                return "\(transition.fromDisplay) → \(transition.toDisplay)"
            }
        }
        return target.id
    }

    private static func endpointLabel(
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

/// Built-in starter Mermaid snippets offered from the iPad diagram inspector without multiplying
/// widget palette types.
public enum DashboardDiagramStarterTemplate: String, CaseIterable, Sendable, Identifiable {
    case flowchart
    case architecture
    case sequence
    case state

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .flowchart: return "Flowchart Starter"
        case .architecture: return "Architecture Starter"
        case .sequence: return "Sequence Diagram Starter"
        case .state: return "State Diagram Starter"
        }
    }

    public var mermaidSource: String {
        switch self {
        case .flowchart:
            return DashboardWidgetSeedFactory.defaultDiagramMermaid
        case .architecture:
            return """
                architecture-beta
                  group prod(cloud)[Production]
                  service api(server)[API] in prod
                  service db(database)[Orders] in prod
                  api:R -- L:db

                """
        case .sequence:
            return """
                sequenceDiagram
                  participant API as Checkout
                  participant DB as Orders
                  %% observe-id: lookup
                  API->>DB: Fetch order
                  DB-->>API: Result

                """
        case .state:
            return """
                stateDiagram-v2
                  [*] --> Lobby
                  Lobby --> Matchmaking: queue
                  Matchmaking --> Playing: matched
                  Playing --> Lobby: return
                  Lobby --> [*]

                """
        }
    }
}
