// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Syntax-specific renderer protocol enabling Mermaid diagram syntaxes (flowchart, architecture,
/// sequence, state) to plug into the shared `type: diagram` widget without changing the schema,
/// query planner, overlay model, or card shell.
@MainActor
public protocol DashboardDiagramSyntaxRenderer {
    /// Mermaid syntax family rendered by this implementation.
    var supportedSyntax: DashboardMermaidSyntax { get }

    /// Builds the interactive or fit-only SwiftUI diagram canvas for `document` and `overlay`.
    func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView

    /// Builds the responsive SwiftUI diagram canvas adapted for `widthMode` (`.compact` vs `.regular`).
    func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        widthMode: DashboardLayoutWidthMode,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView
}

extension DashboardDiagramSyntaxRenderer {
    public func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        widthMode: DashboardLayoutWidthMode,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView {
        makeDiagramBody(
            document: document,
            overlay: overlay,
            isInteractive: isInteractive,
            onSelectTarget: onSelectTarget
        )
    }
}

/// Dispatcher mapping parsed ``DashboardMermaidSyntax`` families to concrete local SwiftUI renderers.
@MainActor
public struct DashboardDiagramSyntaxRendererRegistry {
    private var renderers: [DashboardMermaidSyntax: any DashboardDiagramSyntaxRenderer]

    public init(renderers: [any DashboardDiagramSyntaxRenderer] = []) {
        var table: [DashboardMermaidSyntax: any DashboardDiagramSyntaxRenderer] = [:]
        for renderer in renderers {
            table[renderer.supportedSyntax] = renderer
        }
        self.renderers = table
    }

    public var registeredSyntaxes: Set<DashboardMermaidSyntax> {
        Set(renderers.keys)
    }

    public mutating func register(_ renderer: any DashboardDiagramSyntaxRenderer) {
        renderers[renderer.supportedSyntax] = renderer
    }

    public func renderer(for syntax: DashboardMermaidSyntax) -> (any DashboardDiagramSyntaxRenderer)? {
        renderers[syntax]
    }

    /// Default syntax renderer registry wired into `DashboardDiagramWidgetView`.
    public static let `default` = DashboardDiagramSyntaxRendererRegistry(
        renderers: [
            FlowchartDiagramSyntaxRenderer(),
            ArchitectureDiagramSyntaxRenderer(),
            SequenceDiagramSyntaxRenderer(),
            StateDiagramSyntaxRenderer(),
        ]
    )
}

/// Concrete Mermaid `flowchart` / `graph` syntax renderer combining ``FlowchartLayoutEngine``,
/// ``FlowchartDiagramCanvasView``, and ``DashboardDiagramViewportView``.
@MainActor
public struct FlowchartDiagramSyntaxRenderer: DashboardDiagramSyntaxRenderer {
    public var supportedSyntax: DashboardMermaidSyntax { .flowchart }

    public init() {}

    public func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView {
        guard let flowchart = document.flowchart else {
            return AnyView(
                Text("Flowchart diagram model is unavailable.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            )
        }
        let layout = FlowchartLayoutEngine.layout(flowchart)
        return AnyView(
            DashboardDiagramViewportView(contentSize: layout.canvasSize, isInteractive: isInteractive) {
                FlowchartDiagramCanvasView(
                    layout: layout,
                    overlay: overlay,
                    isInteractive: isInteractive,
                    onSelectTarget: onSelectTarget
                )
            }
        )
    }
}

/// Concrete Mermaid `architecture-beta` / `architecture` syntax renderer combining
/// ``ArchitectureLayoutEngine``, ``ArchitectureDiagramCanvasView``, and ``DashboardDiagramViewportView``.
@MainActor
public struct ArchitectureDiagramSyntaxRenderer: DashboardDiagramSyntaxRenderer {
    public var supportedSyntax: DashboardMermaidSyntax { .architecture }

    public init() {}

    public func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView {
        guard let architecture = document.architecture else {
            return AnyView(
                Text("Architecture diagram model is unavailable.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            )
        }
        let layout = ArchitectureLayoutEngine.layout(architecture)
        return AnyView(
            DashboardDiagramViewportView(contentSize: layout.canvasSize, isInteractive: isInteractive) {
                ArchitectureDiagramCanvasView(
                    layout: layout,
                    overlay: overlay,
                    isInteractive: isInteractive,
                    onSelectTarget: onSelectTarget
                )
            }
        )
    }
}

/// Concrete Mermaid `sequenceDiagram` syntax renderer combining ``SequenceDiagramLayoutEngine``,
/// ``SequenceDiagramCanvasView``, and ``DashboardDiagramViewportView``.
@MainActor
public struct SequenceDiagramSyntaxRenderer: DashboardDiagramSyntaxRenderer {
    public var supportedSyntax: DashboardMermaidSyntax { .sequence }

    public init() {}

    public func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView {
        makeDiagramBody(
            document: document,
            overlay: overlay,
            widthMode: .regular,
            isInteractive: isInteractive,
            onSelectTarget: onSelectTarget
        )
    }

    public func makeDiagramBody(
        document: DashboardMermaidDocument,
        overlay: DashboardDiagramOverlayModel,
        widthMode: DashboardLayoutWidthMode,
        isInteractive: Bool,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
    ) -> AnyView {
        guard let sequence = document.sequence else {
            return AnyView(
                Text("Sequence diagram model is unavailable.")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            )
        }
        let layout = SequenceDiagramLayoutEngine.layout(model: sequence, widthMode: widthMode)
        return AnyView(
            DashboardDiagramViewportView(contentSize: layout.canvasSize, isInteractive: isInteractive) {
                SequenceDiagramCanvasView(
                    layout: layout,
                    overlay: overlay,
                    isInteractive: isInteractive,
                    onSelectTarget: onSelectTarget
                )
            }
        )
    }
}
