// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete Mermaid `stateDiagram` / `stateDiagram-v2` syntax renderer combining
/// ``StateDiagramLayoutEngine``, ``StateDiagramCanvasView``, and ``DashboardDiagramViewportView``.
@MainActor
public struct StateDiagramSyntaxRenderer: DashboardDiagramSyntaxRenderer {
    public var supportedSyntax: DashboardMermaidSyntax { .state }

    public init() {}

    public func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView {
        guard let stateModel = document.state else {
            return AnyView(
                Text("State diagram model is unavailable.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            )
        }
        let layout = StateDiagramLayoutEngine.layout(stateModel)
        let containerLabel = Self.accessibilityContainerLabel(for: stateModel)
        let viewport = DashboardDiagramViewportView(
            contentSize: layout.canvasSize,
            isInteractive: isInteractive
        ) {
            StateDiagramCanvasView(
                layout: layout,
                overlay: overlay,
                isInteractive: isInteractive,
                onSelectTarget: onSelectTarget
            )
        }

        if let containerLabel {
            return AnyView(
                viewport
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel(containerLabel)
            )
        }
        return AnyView(viewport)
    }

    /// Combines `accTitle` and `accDescr` from `stateModel` into a VoiceOver container label when present.
    public static func accessibilityContainerLabel(for stateModel: DashboardMermaidStateModel) -> String? {
        let title = stateModel.accTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        let description = stateModel.accDescr.trimmingCharacters(in: .whitespacesAndNewlines)
        if !title.isEmpty && !description.isEmpty {
            return "\(title). \(description)"
        }
        if !title.isEmpty {
            return title
        }
        if !description.isEmpty {
            return description
        }
        return nil
    }
}
